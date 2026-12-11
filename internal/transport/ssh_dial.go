package transport

import (
	"bytes"
	"context"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"os"
	osuser "os/user"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// agentDial opens the SSH agent connection (platform impl in
// ssh_agent_*.go). A var seam so tests can substitute a tracking
// fake and prove the connection is closed (it leaked before).
var agentDial = dialAgent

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

// keyboardInteractiveAuth answers keyboard-interactive prompts with
// the password: servers with PasswordAuthentication no +
// KbdInteractiveAuthentication yes (PAM: most Ubuntu/macOS sshd
// defaults) reject ssh.Password but accept this. Non-echo prompts
// (passwords) get the password; echo prompts (one-time codes the
// user never typed) get an empty answer rather than leaking the
// password into them. No questions -> no answers, immediately.
func keyboardInteractiveAuth(password string) ssh.AuthMethod {
	return ssh.KeyboardInteractive(func(name, instructions string, questions []string, echos []bool) ([]string, error) {
		answers := make([]string, len(questions))
		for i := range questions {
			if i < len(echos) && !echos[i] {
				answers[i] = password
			}
		}
		return answers, nil
	})
}

// sshAuthMethods builds the auth chain. The returned hint (possibly
// "") explains a security-key identity file that could not be used
// directly; the caller merges it into any dial error so the remedy
// (ssh-add -K) reaches the connection error surface, not only the
// log. A hint never aborts the dial by itself: agent/password
// methods may still succeed (the key may already be loaded in the
// agent), in which case the hint is dropped.
//
// The returned closer owns the agent socket/pipe connection (nil
// when no agent answered): the caller must store it on the SSH
// transport and close it with the transport, or close it itself
// on any dial failure. On error returns any opened agent
// connection is already closed here and the closer is nil.
func sshAuthMethods(cfg SSHConfig) ([]ssh.AuthMethod, io.Closer, string, error) {
	var methods []ssh.AuthMethod
	var agentConn io.Closer
	var skHint string
	fail := func(err error) ([]ssh.AuthMethod, io.Closer, string, error) {
		if agentConn != nil {
			_ = agentConn.Close()
		}
		return nil, nil, "", err
	}
	// Agent first where available (unix socket, or the Windows OpenSSH
	// agent named pipe).
	if conn, err := agentDial(); err == nil && conn != nil {
		agentConn = conn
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
			return fail(fmt.Errorf("ssh: reading identity file: %w", err))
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
		// Default key files, best effort: collect EVERY parseable
		// key into one PublicKeys method (no early break — the
		// first key on disk may belong to a different host).
		// Encrypted keys get one passphrase try with the login
		// password when present.
		var signers []ssh.Signer
		for _, candidate := range []string{"~/.ssh/id_ed25519", "~/.ssh/id_ecdsa", "~/.ssh/id_rsa"} {
			keyBytes, err := os.ReadFile(expandHome(candidate))
			if err != nil {
				continue
			}
			signer, err := ssh.ParsePrivateKey(keyBytes)
			if err != nil && cfg.Password != "" {
				signer, err = ssh.ParsePrivateKeyWithPassphrase(keyBytes, []byte(cfg.Password))
			}
			if err != nil {
				continue // encrypted or broken: password prompt below can still work
			}
			signers = append(signers, signer)
		}
		if len(signers) > 0 {
			methods = append(methods, ssh.PublicKeys(signers...))
		}
	}
	if cfg.Password != "" {
		pw := cfg.Password
		methods = append(methods, ssh.PasswordCallback(func() (string, error) { return pw, nil }))
		methods = append(methods, keyboardInteractiveAuth(pw))
	}
	if len(methods) == 0 {
		if skHint != "" {
			return fail(fmt.Errorf("ssh: no authentication methods available: %s", skHint))
		}
		return fail(fmt.Errorf("ssh: no authentication methods available (set a key file or password)"))
	}
	return methods, agentConn, skHint, nil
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
	methods, agentConn, authHint, err := sshAuthMethods(cfg)
	if err != nil {
		return nil, err
	}
	// The agent connection is owned by the returned transport on
	// success; every failure path below closes it (it leaked an
	// OS handle per dial before).
	agentKept := false
	defer func() {
		if !agentKept && agentConn != nil {
			_ = agentConn.Close()
		}
	}()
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
	addr := net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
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
	s := &SSH{cfg: cfg, conn: conn, sftp: sftpClient, lookCache: map[string]string{}, agentConn: agentConn}
	s.connState.Store(int32(ConnConnected))
	agentKept = true // Close (incl. the resolveRoot failure below) owns it now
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
