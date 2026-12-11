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

// agentDial opens the SSH agent connection (test seam: var).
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

// agentSigner logs signing failures x/crypto/ssh would swallow per-method.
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

// SignWithAlgorithm preserves failure logging across algorithm negotiation.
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

// isSKIdentityFile detects FIDO2 sk-* keys: never parseable as plain
// keys; usable only via agent (ssh-add -K). By name or blob type.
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

// keyboardInteractiveAuth answers password prompts only; echo prompts
// (one-time codes) get "" so the password never leaks into them.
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

// sshAuthMethods builds the auth chain. The hint explains an unusable
// security-key file (never aborts alone). Returned closer owns the
// agent connection: caller stores it or closes it on any failure.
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
				// Unusable key must not abort: other methods may succeed.
				cfg.logf("ssh: identity file unusable (%v); trying other auth methods", err)
			}
		} else {
			methods = append(methods, ssh.PublicKeys(signer))
		}
	} else {
		// Collect EVERY parseable default key (first may be for another host).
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

// NewSSH dials with a background context.
func NewSSH(cfg SSHConfig) (*SSH, error) {
	return NewSSHContext(context.Background(), cfg)
}

// NewSSHContext dials with cancellable ctx (TCP via DialContext,
// handshake via NewClientConn); ctx is not retained by the result.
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
	// Transport owns agentConn on success; failure paths close it.
	agentKept := false
	defer func() {
		if !agentKept && agentConn != nil {
			_ = agentConn.Close()
		}
	}()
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
	// ClientConfig.Timeout covers only TCP; bound handshake/SFTP/
	// root-probe phases (15s each) and close raw conn on ctx cancel.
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
		// Prefer the callback's typed error so errors.As finds it.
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
		return path.Clean(strings.ReplaceAll(root, "\\", "/")), nil
	default:
		return path.Clean(wd + "/" + root), nil
	}
}
