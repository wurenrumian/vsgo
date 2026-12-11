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

// SSHConfig describes one SSH connection. Password is held in memory only
// and must never be persisted by callers.
type SSHConfig struct {
	Host         string // hostname, IP, or ssh_config alias if resolvable by caller
	User         string
	Port         int // 0 means 22
	IdentityFile string
	Password     string
	// Root is the remote project directory: absolute, "~"-relative, or
	// "."/"" for the SFTP default working directory (the login home).
	Root string
	// Logf receives host-key and connection diagnostics.
	Logf func(format string, args ...any)
	// HostKeyCallback overrides known_hosts verification. Production
	// callers leave it nil (strict known_hosts, fail-closed); tests
	// inject InsecureIgnoreHostKey for the in-process server.
	HostKeyCallback ssh.HostKeyCallback
	// InsecureIgnoreHostKey, when true, skips host-key verification
	// entirely. It replaces the old silent fallback: missing
	// known_hosts is an UnknownHostKeyError, never a silent accept.
	// Production UI callers must leave this false.
	InsecureIgnoreHostKey bool
	// KnownHostsPath overrides the default ~/.ssh/known_hosts used
	// by strict verification (and by trust prompts). Empty = default.
	KnownHostsPath string
	// KeepAliveSeconds is the interval for keepalive@openssh.com
	// probes on the live connection. 0 disables keepalive; the
	// transport never invents a default (the app layer asks for 30).
	// A failed probe closes the underlying client so later SFTP/exec
	// calls fail naturally and the app can enter its disconnected
	// state.
	KeepAliveSeconds int
	// KeepAliveInterval, when > 0, is the keepalive probe interval
	// and takes precedence over KeepAliveSeconds. It exists for
	// sub-second intervals (tests) without waiting whole seconds;
	// when <= 0, KeepAliveSeconds is used exactly as before.
	KeepAliveInterval time.Duration
}

// ConnState is the connection lifecycle state reported by State.
// Transitions: ConnConnected -> ConnLost when the keepalive loop
// detects a dead connection, ConnConnected -> ConnClosed on an
// intentional Close. ConnClosed is terminal: an intentional Close
// after a loss also reports ConnClosed.
type ConnState int32

const (
	ConnConnected ConnState = iota
	ConnLost
	ConnClosed
)

// String returns a short name for the state, for logs and errors.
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

// SSH is a Transport over one SSH connection: SFTP for files, exec
// sessions for commands, and a long-lived exec session per language
// server. This mirrors VS Code Remote: the workspace tooling runs on
// the hosting machine, the editor only speaks protocols to it.
type SSH struct {
	cfg       SSHConfig
	conn      *ssh.Client
	sftp      *sftp.Client
	root      string // absolute POSIX path on the remote
	home      string // remote login directory (SFTP Getwd at connect)
	lookMu    sync.Mutex
	lookCache map[string]string // command -> resolved path ("" = not found)
	// keepalive (KeepAliveSeconds > 0): stop closes the probe loop.
	keepAliveStop chan struct{}
	keepAliveOnce sync.Once
	// keepAlivePaused (app park/activate): parked bundles stop
	// probing — a dead parked connection is detected on activate
	// by the app's git probe instead (single detection path).
	keepAlivePaused atomic.Bool
	// closeOnce makes Close idempotent; closed makes every entry
	// point fail cleanly instead of touching dead clients.
	closeOnce sync.Once
	closeErr  error
	closed    atomic.Bool
	// intentionalClose marks a user/app Close (vs the keepalive
	// loop's own teardown): only the latter may fire onDisconnect.
	intentionalClose atomic.Bool
	// connState backs State(): ConnConnected (zero value, set at
	// dial) -> ConnLost on keepalive death (notifyDisconnect) ->
	// ConnClosed on intentional Close.
	connState atomic.Int32
	// agentConn is the SSH-agent socket/pipe opened for auth; owned
	// by this transport and closed on Close / failed dial paths.
	agentConn io.Closer
	// Disconnect notification (keepalive-detected death): set via
	// SetOnDisconnect, fired at most once, never on intentional
	// Close.
	disconnectMu   sync.Mutex
	onDisconnect   func(error)
	disconnectOnce sync.Once
	disconnectErr  error
}

// errClosed is returned by every operation attempted after Close.
var errClosed = fmt.Errorf("ssh: transport closed")

// Closed reports whether Close has run.
func (s *SSH) Closed() bool { return s.closed.Load() }

// State reports the connection lifecycle state (see ConnState).
// It is a lock-free atomic read, safe from any goroutine.
func (s *SSH) State() ConnState { return ConnState(s.connState.Load()) }

// SetOnDisconnect registers fn to run at most once when the
// keepalive loop detects a dead connection and closes the
// transport. It is NOT called on an intentional Close (user
// disconnect, park teardown, bundle rebuild) — those callers
// already know. If the disconnect already fired before fn was
// set, fn runs immediately with the recorded error. Safe for
// concurrent use; fn must not block (the keepalive goroutine
// calls it — hand off via a queue/postRun as the app does).
func (s *SSH) SetOnDisconnect(fn func(error)) {
	s.disconnectMu.Lock()
	s.onDisconnect = fn
	fired := s.disconnectErr
	s.disconnectMu.Unlock()
	if fired != nil && fn != nil {
		fn(fired)
	}
}

// User returns the authenticated user name (defaulted to the local
// account at connect when the caller left it empty).
func (s *SSH) User() string { return s.cfg.User }

// Host returns the dial host stored at connect (an ssh_config alias
// has already been resolved to its HostName by the caller layer).
func (s *SSH) Host() string { return s.cfg.Host }

// Port returns the dial port stored at connect (NewSSHContext
// normalizes 0 to 22 before storing, so a live transport never
// reports 0; key builders still normalize defensively).
func (s *SSH) Port() int { return s.cfg.Port }

// IdentityFile returns the configured private-key path ("" when the
// dial used the agent/default keys). Bundle persistence (T-0061)
// needs it to rebuild a RecentProject-shaped desc from a live SSH
// transport, mirroring User/Host/Port above.
func (s *SSH) IdentityFile() string { return s.cfg.IdentityFile }

func (s *SSH) RootAbs() string { return s.root }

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

// sshURIPathParts parses a file URI the way URIToRel always has: the
// path part, with the Windows-form-root leading-slash trim. It also
// returns the host segment so AbsFromURI can judge ownership;
// URIToRel ignores the host, exactly as before.
func (s *SSH) sshURIPathParts(uri string) (p, host string, ok bool) {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" {
		return "", "", false
	}
	p = u.Path
	// A Windows-form root ("E:/...") yields URIs "file:///E:/..." whose
	// parsed path gains a leading slash; drop it when the root has none.
	if !strings.HasPrefix(s.root, "/") {
		p = strings.TrimPrefix(p, "/")
	}
	return p, u.Host, true
}

// AbsFromURI: our own AbsURI never emits a host segment (it is always
// "file:///..."), so a URI carrying one names some other machine —
// unless it is this connection's dial host or "localhost". Both
// spellings are accepted for the dial host (cfg.Host is stored
// resolved by the caller layer).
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

// relBetween returns to relative to from (both POSIX absolute paths).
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

// Close is idempotent (intentional: never fires onDisconnect).
func (s *SSH) Close() error {
	s.intentionalClose.Store(true)
	s.connState.Store(int32(ConnClosed))
	return s.closeInternal()
}

// closeInternal is Close's teardown shared with the keepalive
// loop's dead-connection teardown (public Close marks the close
// intentional first; the loop's caller notifies afterwards).
// closed is set before teardown so racing operations fail with
// errClosed instead of touching dying clients, and the keepalive
// loop exits via stop.
func (s *SSH) closeInternal() error {
	first := false
	s.closeOnce.Do(func() {
		first = true
		s.closed.Store(true)
		s.stopKeepAlive()
		if s.sftp != nil {
			_ = s.sftp.Close()
		}
		if s.conn != nil {
			s.closeErr = s.conn.Close()
		}
		if s.agentConn != nil {
			_ = s.agentConn.Close()
		}
	})
	if !first {
		return nil
	}
	return s.closeErr
}
