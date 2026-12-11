package transport

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	osuser "os/user"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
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
}

// errClosed is returned by every operation attempted after Close.
var errClosed = fmt.Errorf("ssh: transport closed")

// Closed reports whether Close has run.
func (s *SSH) Closed() bool { return s.closed.Load() }

// PauseKeepAlive stops keepalive probes without closing the
// connection (app park). ResumeKeepAlive re-arms them.
func (s *SSH) PauseKeepAlive()  { s.keepAlivePaused.Store(true) }
func (s *SSH) ResumeKeepAlive() { s.keepAlivePaused.Store(false) }

func (c SSHConfig) logf(format string, args ...any) {
	if c.Logf != nil {
		c.Logf(format, args...)
	}
}

func userCurrent() (string, error) {
	u, err := osuser.Current()
	if err != nil {
		return "", err
	}
	return u.Username, nil
}

// agentSigner wraps an agent-provided signer so a signing failure
// (hardware-key touch declined, agent confirm denied, agent gone
// mid-auth) is logged instead of vanishing into x/crypto/ssh's
// per-method error handling, which tries the next method silently.
// The log line carries "failed" so the app's sshLogf surfaces it.
type agentSigner struct {
	ssh.Signer
	logf func(format string, args ...any)
}

func (s agentSigner) Sign(rnd io.Reader, challenge []byte) (*ssh.Signature, error) {
	sig, err := s.Signer.Sign(rnd, challenge)
	if err != nil && s.logf != nil {
		s.logf("ssh: agent signing failed (%v); confirm/touch the key in your agent, or use another auth method", err)
	}
	return sig, err
}

// SignWithAlgorithm keeps algorithm negotiation (x/crypto/ssh calls
// this when the signer supports it, e.g. RSA SHA-2) while preserving
// the failure logging above.
func (s agentSigner) SignWithAlgorithm(rnd io.Reader, challenge []byte, algo string) (*ssh.Signature, error) {
	if as, ok := s.Signer.(ssh.AlgorithmSigner); ok {
		sig, err := as.SignWithAlgorithm(rnd, challenge, algo)
		if err != nil && s.logf != nil {
			s.logf("ssh: agent signing failed (%v); confirm/touch the key in your agent, or use another auth method", err)
		}
		return sig, err
	}
	return s.Sign(rnd, challenge)
}

func wrapAgentSigners(signers []ssh.Signer, logf func(format string, args ...any)) []ssh.Signer {
	out := make([]ssh.Signer, len(signers))
	for i, sg := range signers {
		out[i] = agentSigner{Signer: sg, logf: logf}
	}
	return out
}

// isSKIdentityFile reports whether an identity file is a FIDO2
// security-key key (ssh-keygen -t ed25519-sk/-ecdsa-sk): such files
// can never be parsed as plain private keys — the key material
// lives on the device and the file only works through an agent
// (ssh-add -K). Detection is by file name (sk-* prefix, _sk
// suffix, .sk suffix) or by content: the public section of an
// openssh-key-v1 blob is plaintext even for encrypted keys and
// names the sk-* type verbatim.
func isSKIdentityFile(filePath string, keyBytes []byte) bool {
	base := strings.ToLower(filepath.Base(filePath))
	if strings.HasPrefix(base, "sk-") || strings.HasSuffix(base, "_sk") || strings.HasSuffix(base, ".sk") {
		return true
	}
	block, _ := pem.Decode(keyBytes)
	if block == nil {
		return false
	}
	return bytes.Contains(block.Bytes, []byte("sk-ed25519")) || bytes.Contains(block.Bytes, []byte("sk-ecdsa"))
}

// sshAuthMethods builds the auth chain. The returned hint (possibly
// "") explains a security-key identity file that could not be used
// directly; the caller merges it into any dial error so the remedy
// (ssh-add -K) reaches the connection error surface, not only the
// log. A hint never aborts the dial by itself: agent/password
// methods may still succeed (the key may already be loaded in the
// agent), in which case the hint is dropped.
func sshAuthMethods(cfg SSHConfig) ([]ssh.AuthMethod, string, error) {
	var methods []ssh.AuthMethod
	var skHint string
	// Agent first where available (unix socket, or the Windows OpenSSH
	// agent named pipe).
	if conn, err := dialAgent(); err == nil && conn != nil {
		ag := agent.NewClient(conn)
		methods = append(methods, ssh.PublicKeysCallback(func() ([]ssh.Signer, error) {
			signers, err := ag.Signers()
			if err != nil {
				cfg.logf("ssh: agent signer list failed (%v); trying other auth methods", err)
				return nil, err
			}
			return wrapAgentSigners(signers, cfg.logf), nil
		}))
		cfg.logf("ssh: using agent")
	}
	if cfg.IdentityFile != "" {
		keyBytes, err := os.ReadFile(expandHome(cfg.IdentityFile))
		if err != nil {
			return nil, "", fmt.Errorf("ssh: reading identity file: %w", err)
		}
		signer, err := ssh.ParsePrivateKey(keyBytes)
		if err != nil && cfg.Password != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase(keyBytes, []byte(cfg.Password))
		}
		if err != nil {
			if isSKIdentityFile(cfg.IdentityFile, keyBytes) {
				skHint = fmt.Sprintf("identity file %s is a security-key (sk-*) key and cannot be used directly; load it into your SSH agent first (ssh-add -K %s)", cfg.IdentityFile, cfg.IdentityFile)
				cfg.logf("ssh: %s; trying other auth methods", skHint)
			} else {
				// A passphrase-protected key we cannot unlock must not
				// abort the whole dial: agent/default-key/password
				// methods may still succeed.
				cfg.logf("ssh: identity file unusable (%v); trying other auth methods", err)
			}
		} else {
			methods = append(methods, ssh.PublicKeys(signer))
		}
	} else {
		// Default key files, best effort.
		for _, candidate := range []string{"~/.ssh/id_ed25519", "~/.ssh/id_ecdsa", "~/.ssh/id_rsa"} {
			keyBytes, err := os.ReadFile(expandHome(candidate))
			if err != nil {
				continue
			}
			signer, err := ssh.ParsePrivateKey(keyBytes)
			if err != nil {
				continue // encrypted or broken: password prompt below can still work
			}
			methods = append(methods, ssh.PublicKeys(signer))
			break
		}
	}
	if cfg.Password != "" {
		pw := cfg.Password
		methods = append(methods, ssh.PasswordCallback(func() (string, error) { return pw, nil }))
	}
	if len(methods) == 0 {
		if skHint != "" {
			return nil, "", fmt.Errorf("ssh: no authentication methods available: %s", skHint)
		}
		return nil, "", fmt.Errorf("ssh: no authentication methods available (set a key file or password)")
	}
	return methods, skHint, nil
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			if p == "~" {
				return home
			}
			return home + p[1:]
		}
	}
	return p
}

// NewSSH dials with a background context (see NewSSHContext).
func NewSSH(cfg SSHConfig) (*SSH, error) {
	return NewSSHContext(context.Background(), cfg)
}

// NewSSHContext is NewSSH with a cancellable dial: x/crypto/ssh has
// no package-level DialContext, so (like ssh.Dial's own recipe) the
// TCP leg runs through net.Dialer.DialContext and the handshake
// through ssh.NewClientConn. Cancelling ctx aborts a hung connect
// (the app's SSH panel Cancel); ctx is not retained by the result.
func NewSSHContext(ctx context.Context, cfg SSHConfig) (*SSH, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if cfg.Host == "" {
		return nil, fmt.Errorf("ssh: host is required")
	}
	if cfg.User == "" {
		if u, err := userCurrent(); err == nil {
			cfg.User = u
		}
	}
	if cfg.Port == 0 {
		cfg.Port = 22
	}
	methods, authHint, err := sshAuthMethods(cfg)
	if err != nil {
		return nil, err
	}
	// Merge the security-key remedy into connect-phase failures so
	// it surfaces on the error the panel shows; dropped on success.
	withHint := func(err error) error {
		if authHint == "" {
			return err
		}
		return fmt.Errorf("%w; note: %s", err, authHint)
	}
	hkcb := cfg.HostKeyCallback
	var hkRec *hostKeyRecorder
	if hkcb == nil {
		var err error
		hkcb, hkRec, err = hostKeyCallback(cfg)
		if err != nil {
			return nil, err
		}
	}
	clientCfg := &ssh.ClientConfig{
		User:            cfg.User,
		Auth:            methods,
		HostKeyCallback: hkcb,
		Timeout:         15 * time.Second,
	}
	addr := cfg.Host + ":" + strconv.Itoa(cfg.Port)
	dialer := net.Dialer{Timeout: clientCfg.Timeout}
	rawConn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("ssh: dial %s: %w", addr, ctxErr)
		}
		return nil, withHint(fmt.Errorf("ssh: dial %s: %w", addr, err))
	}
	// Bound every connect phase after TCP dial. clientCfg.Timeout
	// covers only the TCP leg (x/crypto/ssh ClientConfig.Timeout);
	// the handshake (server banner, host-key check, auth incl. an
	// agent touch wait), the SFTP open and the root probe could
	// otherwise hang forever on a stalled-but-accepting server.
	// Each phase gets a 15s deadline; ctx cancellation closes the
	// raw conn at any phase (AfterFunc parks no goroutine and is
	// stopped on return — ctx is not retained by the result).
	stopCtx := context.AfterFunc(ctx, func() { _ = rawConn.Close() })
	defer stopCtx()
	_ = rawConn.SetDeadline(time.Now().Add(clientCfg.Timeout))
	sshConn, chans, reqs, err := ssh.NewClientConn(rawConn, addr, clientCfg)
	_ = rawConn.SetDeadline(time.Time{})
	if err != nil {
		_ = rawConn.Close()
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("ssh: dial %s: %w", addr, ctxErr)
		}
		// Prefer the callback's own typed error so errors.As finds
		// UnknownHostKeyError/HostKeyMismatchError even if the
		// handshake wrapped the callback error opaquely.
		if typed := hkRec.recorded(); typed != nil {
			return nil, fmt.Errorf("ssh: dial %s: %w", addr, typed)
		}
		return nil, withHint(fmt.Errorf("ssh: dial %s: %w", addr, err))
	}
	conn := ssh.NewClient(sshConn, chans, reqs)
	if err := ctx.Err(); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("ssh: dial %s: %w", addr, err)
	}
	_ = rawConn.SetDeadline(time.Now().Add(clientCfg.Timeout))
	sftpClient, err := sftp.NewClient(conn)
	_ = rawConn.SetDeadline(time.Time{})
	if err != nil {
		conn.Close()
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("ssh: dial %s: %w", addr, ctxErr)
		}
		return nil, withHint(fmt.Errorf("ssh: sftp: %w", err))
	}
	s := &SSH{cfg: cfg, conn: conn, sftp: sftpClient, lookCache: map[string]string{}}
	_ = rawConn.SetDeadline(time.Now().Add(clientCfg.Timeout))
	root, err := s.resolveRoot(cfg.Root)
	_ = rawConn.SetDeadline(time.Time{})
	if err != nil {
		s.Close()
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("ssh: dial %s: %w", addr, ctxErr)
		}
		return nil, withHint(err)
	}
	s.root = root
	cfg.logf("ssh: connected %s@%s, root %s", cfg.User, addr, root)
	s.startKeepAlive()
	return s, nil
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

// startKeepAlive runs the keepalive loop when the caller asked for it.
// A failed probe closes the client: keepalive only detects a dead
// connection, it never retries here (reconnect is the app's job).
func (s *SSH) startKeepAlive() {
	if s.cfg.KeepAliveSeconds <= 0 || s.conn == nil {
		return
	}
	s.keepAliveStop = make(chan struct{})
	interval := time.Duration(s.cfg.KeepAliveSeconds) * time.Second
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-s.keepAliveStop:
				return
			case <-ticker.C:
				if s.keepAlivePaused.Load() || s.closed.Load() {
					continue // parked (app-level pause) or closing
				}
				if err := s.probeKeepAlive(interval); err != nil {
					if s.closed.Load() {
						return // closing: Close owns teardown/logging
					}
					s.cfg.logf("ssh: keepalive failed: %v", err)
					// Full Close, not just conn.Close: closed must
					// be set so later ops fail cleanly with
					// errClosed instead of hitting the dead SFTP
					// client, and the app's git probe / reconnect
					// chain sees the same closed surface as a
					// user Close. The loop goroutine ends here.
					_ = s.Close()
					return
				}
			}
		}
	}()
}

// probeKeepAlive sends one keepalive global request and waits at
// most timeout for the reply. SendRequest itself has no deadline:
// a server that accepts TCP but never answers would otherwise pin
// the loop goroutine (and the whole transport) forever. On timeout
// the caller closes the transport, which unblocks the in-flight
// SendRequest goroutine (its result goes to a buffered channel).
// A nil error from the stop case means "shutting down", not
// "healthy": the caller loops back to the stop select and exits.
func (s *SSH) probeKeepAlive(timeout time.Duration) error {
	done := make(chan error, 1)
	go func() {
		_, _, err := s.conn.SendRequest("keepalive@openssh.com", true, nil)
		done <- err
	}()
	select {
	case err := <-done:
		return err
	case <-s.keepAliveStop:
		return nil
	case <-time.After(timeout):
		return fmt.Errorf("ssh: keepalive timed out after %s waiting for a reply", timeout)
	}
}

// stopKeepAlive ends the probe loop (idempotent: Close may run twice).
func (s *SSH) stopKeepAlive() {
	if s.keepAliveStop == nil {
		return
	}
	s.keepAliveOnce.Do(func() { close(s.keepAliveStop) })
}

// resolveRoot normalizes cfg.Root to an absolute remote POSIX path.
func (s *SSH) resolveRoot(root string) (string, error) {
	wd, err := s.sftp.Getwd()
	if err != nil {
		return "", fmt.Errorf("ssh: getwd: %w", err)
	}
	wd = strings.ReplaceAll(wd, "\\", "/")
	s.home = path.Clean(wd)
	root = strings.TrimSpace(root)
	switch {
	case root == "" || root == ".":
		return path.Clean(wd), nil
	case root == "~":
		return path.Clean(wd), nil
	case strings.HasPrefix(root, "~/"):
		return path.Clean(wd + "/" + strings.TrimPrefix(root, "~/")), nil
	case strings.HasPrefix(root, "/"), len(root) > 2 && root[1] == ':':
		// POSIX absolute, or a Windows-form absolute path (a Windows
		// OpenSSH server's repo path typed into the connect dialog).
		return path.Clean(strings.ReplaceAll(root, "\\", "/")), nil
	default:
		// Relative to the login directory.
		return path.Clean(wd + "/" + root), nil
	}
}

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

func (s *SSH) List(rel string) ([]DirEntry, error) {
	if s.closed.Load() {
		return nil, errClosed
	}
	fis, err := s.sftp.ReadDir(s.RelToAbs(rel))
	if err != nil {
		return nil, err
	}
	out := make([]DirEntry, 0, len(fis))
	for _, fi := range fis {
		out = append(out, DirEntry{Name: fi.Name(), IsDir: fi.IsDir(), Size: fi.Size()})
	}
	return out, nil
}

func (s *SSH) Stat(rel string) (Info, error) {
	if s.closed.Load() {
		return Info{}, errClosed
	}
	fi, err := s.sftp.Stat(s.RelToAbs(rel))
	if err != nil {
		return Info{}, err
	}
	return Info{IsDir: fi.IsDir(), Size: fi.Size(), ModTime: fi.ModTime()}, nil
}

// ReadAbs reads abs (a remote absolute POSIX path, possibly outside
// the project root) over SFTP.
func (s *SSH) ReadAbs(abs string) ([]byte, error) {
	if s.closed.Load() {
		return nil, errClosed
	}
	f, err := s.sftp.Open(abs)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

func (s *SSH) Read(rel string) ([]byte, error) {
	return s.ReadAbs(s.RelToAbs(rel))
}

func (s *SSH) Write(rel string, data []byte) error {
	if s.closed.Load() {
		return errClosed
	}
	abs := s.RelToAbs(rel)
	dir := path.Dir(abs)
	tmpName := path.Join(dir, ".vsgo-tmp-"+randomSuffix())
	f, err := s.sftp.Create(tmpName)
	if err != nil {
		return err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = s.sftp.Remove(tmpName)
		}
	}()
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if fi, err := s.sftp.Stat(abs); err == nil {
		_ = s.sftp.Chmod(tmpName, fi.Mode().Perm())
	}
	if err := s.renameOver(tmpName, abs); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// renameOver renames, replacing the destination when it exists. Plain
// SSH_FXP_RENAME refuses to overwrite on OpenSSH servers; the
// posix-rename@openssh.com extension overwrites atomically. The last
// resort is a backup swap: move the destination aside to a unique
// sibling, rename the source in, and put the destination back if
// that rename fails — the destination is never deleted mid-flight.
func (s *SSH) renameOver(oldPath, newPath string) error {
	if err := s.sftp.PosixRename(oldPath, newPath); err == nil {
		return nil
	}
	origErr := s.sftp.Rename(oldPath, newPath)
	if origErr == nil {
		return nil
	}
	if _, err := s.sftp.Stat(newPath); err != nil {
		// No destination to preserve: surface the rename failure.
		return origErr
	}
	backupPath := newPath + ".vsgo-backup-" + randomSuffix()
	if err := s.sftp.Rename(newPath, backupPath); err != nil {
		// Destination untouched: never got moved aside.
		return origErr
	}
	if err := s.sftp.Rename(oldPath, newPath); err != nil {
		_ = s.sftp.Rename(backupPath, newPath) // best-effort restore
		return err
	}
	_ = s.sftp.RemoveAll(backupPath) // best-effort cleanup
	return nil
}

func randomSuffix() string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "fallback"
	}
	return hex.EncodeToString(b[:])
}

func (s *SSH) MkdirAll(rel string) error {
	if s.closed.Load() {
		return errClosed
	}
	return s.sftp.MkdirAll(s.RelToAbs(rel))
}

// Remove deletes rel under the project root. Empty, root ("."),
// escaping ("../x") and absolute rels are refused before any SFTP
// call: RelToAbs maps all of them onto the root itself, so a direct
// RemoveAll(RelToAbs(rel)) would delete the whole remote project.
func (s *SSH) Remove(rel string) error {
	cleaned, err := CleanRel(rel)
	if err != nil || cleaned == "." || cleaned == "" {
		return fmt.Errorf("remove: refusing to remove invalid or root path %q", rel)
	}
	if s.closed.Load() {
		return errClosed
	}
	return s.sftp.RemoveAll(path.Join(s.root, cleaned))
}

func (s *SSH) Rename(oldRel, newRel string) error {
	if s.closed.Load() {
		return errClosed
	}
	return s.renameOver(s.RelToAbs(oldRel), s.RelToAbs(newRel))
}

// shellQuote quotes one argument for a POSIX shell command line.
func shellQuote(s string) string {
	if s == "" {
		return "''"
	}
	if strings.IndexFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("_@%+=:,./-", r))
	}) == -1 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// newSession opens an exec session and honours ctx cancellation:
// when ctx is done the session is closed. The returned stop func
// MUST be called when the session is finished — it unregisters the
// cancellation hook. The old goroutine-per-session design leaked
// one goroutine per exec forever when ctx was Background (its Done
// channel is nil, so the goroutine blocked for the process life)
// and until bundle teardown for cancellable ctxs; context.AfterFunc
// parks no goroutine while waiting and the stop func bounds its
// registration to the session's life.
func (s *SSH) newSession(ctx context.Context, dirRel string) (*ssh.Session, func(), error) {
	if s.closed.Load() {
		return nil, nil, errClosed
	}
	sess, err := s.conn.NewSession()
	if err != nil {
		return nil, nil, err
	}
	stop := func() {}
	if ctx != nil && ctx.Done() != nil {
		af := context.AfterFunc(ctx, func() { sess.Close() })
		stop = func() { af() }
	}
	_ = dirRel // working directory is applied via `cd` in the command (see execCommand)
	return sess, stop, nil
}

// execCommand builds the remote command line: cd into the dir, then run.
func (s *SSH) execCommand(dirRel, name string, args []string) string {
	parts := make([]string, 0, len(args)+1)
	parts = append(parts, shellQuote(name))
	for _, a := range args {
		parts = append(parts, shellQuote(a))
	}
	return "cd -- " + shellQuote(s.RelToAbs(dirRel)) + " && " + strings.Join(parts, " ")
}

func (s *SSH) Run(ctx context.Context, dirRel, name string, args ...string) ([]byte, error) {
	if s.closed.Load() {
		return nil, errClosed
	}
	if resolved := s.resolve(name); resolved != "" {
		name = resolved
	}
	sess, stop, err := s.newSession(ctx, dirRel)
	if err != nil {
		return nil, err
	}
	defer stop()
	defer sess.Close()
	var stdout, stderr bytes.Buffer
	sess.Stdout = &stdout
	sess.Stderr = &stderr
	if err := sess.Run(s.execCommand(dirRel, name, args)); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return stdout.Bytes(), fmt.Errorf("ssh exec %s: %s (%v)", name, msg, err)
		}
		return stdout.Bytes(), err
	}
	return stdout.Bytes(), nil
}

func (s *SSH) Launch(ctx context.Context, dirRel, name string, args ...string) (io.WriteCloser, io.Reader, func() error, error) {
	if s.closed.Load() {
		return nil, nil, nil, errClosed
	}
	if resolved := s.resolve(name); resolved != "" {
		name = resolved
	}
	sess, stop, err := s.newSession(ctx, dirRel)
	if err != nil {
		return nil, nil, nil, err
	}
	stdin, err := sess.StdinPipe()
	if err != nil {
		stop()
		sess.Close()
		return nil, nil, nil, err
	}
	stdout, err := sess.StdoutPipe()
	if err != nil {
		stop()
		sess.Close()
		return nil, nil, nil, err
	}
	if err := sess.Start(s.execCommand(dirRel, name, args)); err != nil {
		stop()
		sess.Close()
		return nil, nil, nil, err
	}
	wait := func() error {
		err := sess.Wait()
		stop()
		sess.Close()
		return err
	}
	return stdin, stdout, wait, nil
}

func (s *SSH) LookPath(name string) bool { return s.resolve(name) != "" }

// resolve finds a command on the remote: PATH first, then the usual
// install locations that a non-login SSH session's PATH misses
// (~/go/bin is the classic: `go install` lands there, sshd's PATH
// typically does not include it).
func (s *SSH) resolve(name string) string {
	if strings.Contains(name, "/") {
		return name
	}
	if s.closed.Load() {
		return ""
	}
	// Single flight per name: lookMu is held across the probe, so
	// concurrent first-time Runs for the same command share one
	// probe sequence instead of racing duplicate exec sessions
	// (runRaw never takes lookMu, so no re-entry deadlock). Probes
	// for different names serialize too — first-probe cost only,
	// every later call is a cache hit.
	s.lookMu.Lock()
	defer s.lookMu.Unlock()
	if cached, seen := s.lookCache[name]; seen {
		return cached
	}
	resolved := ""
	// Raw probe without resolve() recursion: run the session directly.
	out, err := s.runRaw(context.Background(), ".", "command", "-v", name)
	if err == nil && len(bytes.TrimSpace(out)) > 0 {
		resolved = name // on PATH; let the shell find it
	} else {
		candidates := []string{
			s.home + "/go/bin/" + name,
			s.home + "/.local/bin/" + name,
			"/usr/local/bin/" + name,
			s.home + "/bin/" + name,
		}
		for _, cand := range candidates {
			if _, err := s.runRaw(context.Background(), ".", "test", "-x", cand); err == nil {
				resolved = cand
				break
			}
		}
	}
	s.lookCache[name] = resolved
	return resolved
}

// runRaw is Run without command resolution (used by resolve itself).
func (s *SSH) runRaw(ctx context.Context, dirRel, name string, args ...string) ([]byte, error) {
	sess, stop, err := s.newSession(ctx, dirRel)
	if err != nil {
		return nil, err
	}
	defer stop()
	defer sess.Close()
	var stdout, stderr bytes.Buffer
	sess.Stdout = &stdout
	sess.Stderr = &stderr
	if err := sess.Run(s.execCommand(dirRel, name, args)); err != nil {
		return stdout.Bytes(), err
	}
	return stdout.Bytes(), nil
}

// Close is idempotent: the first call tears down (and returns the
// conn error, if any); later calls return nil. closed is set before
// teardown so racing operations fail with errClosed instead of
// touching dying clients, and the keepalive loop exits via stop.
func (s *SSH) Close() error {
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
	})
	if !first {
		return nil
	}
	return s.closeErr
}
