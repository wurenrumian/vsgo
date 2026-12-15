package transport

import (
	"fmt"
	"io"
	"net/url"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// SSHConfig describes one SSH connection. Password is memory-only;
// callers must never persist it.
type SSHConfig struct {
	Host           string // hostname, IP, or ssh_config alias if resolvable by caller
	User           string
	Port           int // 0 means 22
	IdentityFile   string
	IdentityFiles  []string // additional identity files from ssh_config
	IdentitiesOnly bool     // only offer explicitly configured identity files
	IdentityAgent  string   // custom agent socket/pipe path, "none", or ""/SSH_AUTH_SOCK
	ProxyJump      string   // comma-separated jump hosts [user@]host[:port], or "none"
	SSHConfigPath  string   // optional ssh_config path for resolving ProxyJump aliases
	Password       string
	// Root: absolute, "~"-relative, or "."/"" = SFTP login directory.
	Root string
	Logf func(format string, args ...any)
	// HostKeyCallback overrides verification; nil = strict known_hosts.
	HostKeyCallback ssh.HostKeyCallback
	// InsecureIgnoreHostKey skips verification; production leaves it false.
	InsecureIgnoreHostKey bool
	// KnownHostsPath overrides ~/.ssh/known_hosts; empty = default.
	KnownHostsPath string
	// KeepAliveSeconds: keepalive probe interval (0 disables, no default
	// invented).
	KeepAliveSeconds int
	// KeepAliveInterval (>0) takes precedence over KeepAliveSeconds;
	// allows sub-second intervals. <=0 falls back to KeepAliveSeconds.
	KeepAliveInterval time.Duration
	// KeepAliveCountMax is consecutive keepalive timeouts tolerated before
	// disconnecting (<=0 defaults to 3). Hard transport errors close immediately.
	KeepAliveCountMax int
}

// ConnState: ConnConnected -> ConnLost (keepalive death) or
// ConnClosed (intentional Close, terminal).
type ConnState int32

const (
	ConnConnected ConnState = iota
	ConnLost
	ConnClosed
)

func (c ConnState) String() string {
	switch c {
	case ConnConnected:
		return "connected"
	case ConnLost:
		return "lost"
	case ConnClosed:
		return "closed"
	default:
		return "unknown"
	}
}

// SSH is one SSH connection as a Transport (SFTP + exec sessions).
type SSH struct {
	cfg           SSHConfig
	conn          *ssh.Client
	sftp          *sftp.Client
	root          string // absolute POSIX path on the remote
	home          string // remote login directory (SFTP Getwd at connect)
	lookMu        sync.Mutex
	lookCache     map[string]string       // command -> resolved path ("" = not found)
	lookInflight  map[string]*resolveCall // per-command singleflight
	keepAliveStop chan struct{}
	keepAliveOnce sync.Once
	// keepAlivePaused: parked bundles do not probe or report disconnect.
	keepAlivePaused atomic.Bool
	closeOnce       sync.Once
	closeErr        error
	closed          atomic.Bool
	// intentionalClose: only keepalive teardown may fire onDisconnect.
	intentionalClose atomic.Bool
	connState        atomic.Int32
	agentConn        io.Closer
	jumpConns        []*ssh.Client
	jumpAgentConns   []io.Closer
	// onDisconnect: fired at most once, never on intentional Close.
	disconnectMu   sync.Mutex
	onDisconnect   func(error)
	disconnectOnce sync.Once
	disconnectErr  error
}

var errClosed = fmt.Errorf("ssh: transport closed")

func (s *SSH) Closed() bool { return s.closed.Load() }

// State is a lock-free atomic read of the connection lifecycle.
func (s *SSH) State() ConnState { return ConnState(s.connState.Load()) }

// SetOnDisconnect runs fn at most once on keepalive-detected death
// (never on intentional Close); late registration fires immediately.
func (s *SSH) SetOnDisconnect(fn func(error)) {
	s.disconnectMu.Lock()
	s.onDisconnect = fn
	fired := s.disconnectErr
	s.disconnectMu.Unlock()
	if fired != nil && fn != nil {
		fn(fired)
	}
}

// User returns the authenticated user (local account if caller left it empty).
func (s *SSH) User() string { return s.cfg.User }

func (s *SSH) Host() string { return s.cfg.Host }

// Port returns the stored port (0 normalized to 22 at connect).
func (s *SSH) Port() int { return s.cfg.Port }

// IdentityFile returns the configured key path ("" = agent/default keys).
func (s *SSH) IdentityFile() string { return s.cfg.IdentityFile }

func (s *SSH) RootAbs() string { return s.root }

// HomeAbs returns the remote login directory resolved at connect.
func (s *SSH) HomeAbs() string { return s.home }

func (s *SSH) RelToAbs(rel string) string {
	cleaned, err := CleanRel(rel)
	if err != nil {
		cleaned = "."
	}
	if cleaned == "." {
		return s.root
	}
	return path.Join(s.root, cleaned)
}

func (s *SSH) AbsURI(abs string) string {
	escaped := escapePathPreservingSlashes(strings.ReplaceAll(abs, "\\", "/"))
	if !strings.HasPrefix(escaped, "/") {
		escaped = "/" + escaped
	}
	return "file://" + escaped
}

func (s *SSH) RelURI(rel string) string { return s.AbsURI(s.RelToAbs(rel)) }

func (s *SSH) sshURIPathParts(uri string) (p, host string, ok bool) {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" {
		return "", "", false
	}
	p = u.Path
	if !strings.HasPrefix(s.root, "/") {
		p = strings.TrimPrefix(p, "/")
	}
	return p, u.Host, true
}

// AbsFromURI rejects URIs with a host segment other than the dial
// host or "localhost": own AbsURI never emits one.
func (s *SSH) AbsFromURI(uri string) (string, bool) {
	p, host, ok := s.sshURIPathParts(uri)
	if !ok || p == "" {
		return "", false
	}
	if host != "" && host != "localhost" && !strings.EqualFold(host, s.cfg.Host) {
		return "", false
	}
	return p, true
}

func (s *SSH) URIToRel(uri string) (string, bool) {
	p, _, ok := s.sshURIPathParts(uri)
	if !ok {
		return "", false
	}
	if rel, err := relBetween(s.root, p); err == nil {
		cleaned, cerr := CleanRel(rel)
		if cerr == nil {
			return cleaned, true
		}
	}
	return "", false
}

func relBetween(from, to string) (string, error) {
	if from == to {
		return ".", nil
	}
	prefix := strings.TrimSuffix(from, "/") + "/"
	if strings.HasPrefix(to, prefix) {
		return strings.TrimPrefix(to, prefix), nil
	}
	return "", fmt.Errorf("outside root")
}

func (s *SSH) Close() error {
	s.intentionalClose.Store(true)
	s.connState.Store(int32(ConnClosed))
	return s.closeInternal()
}

// closeInternal tears down; closed is set first so racing ops fail with errClosed.
func (s *SSH) closeInternal() error {
	first := false
	s.closeOnce.Do(func() {
		first = true
		s.closed.Store(true)
		s.stopKeepAlive()
		// Close the underlying SSH connection before SFTP so a dead/stalled
		// peer cannot block sftp.Close waiting for a channel-close reply.
		if s.conn != nil {
			s.closeErr = s.conn.Close()
		}
		if s.sftp != nil {
			_ = s.sftp.Close()
		}
		for i := len(s.jumpConns) - 1; i >= 0; i-- {
			_ = s.jumpConns[i].Close()
		}
		if s.agentConn != nil {
			_ = s.agentConn.Close()
		}
		for _, ac := range s.jumpAgentConns {
			_ = ac.Close()
		}
	})
	if !first {
		return nil
	}
	return s.closeErr
}
