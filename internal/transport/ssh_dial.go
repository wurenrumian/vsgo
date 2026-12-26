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
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// agentDial opens the default SSH agent connection (test seam: var).
var agentDial = dialAgent

// agentDialAt opens a custom IdentityAgent socket/pipe (test seam: var).
var agentDialAt = dialAgentAt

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

func collectIdentityFiles(cfg SSHConfig) []string {
	var out []string
	seen := map[string]bool{}
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	add(cfg.IdentityFile)
	for _, p := range cfg.IdentityFiles {
		add(p)
	}
	return out
}

func identityAllowedPubKeys(files []string, password string) map[string]bool {
	allowed := map[string]bool{}
	for _, f := range files {
		expanded := expandHome(f)
		if pubBytes, err := os.ReadFile(expanded + ".pub"); err == nil {
			if pub, _, _, _, perr := ssh.ParseAuthorizedKey(pubBytes); perr == nil {
				allowed[string(pub.Marshal())] = true
				continue
			}
		}
		if keyBytes, err := os.ReadFile(expanded); err == nil {
			signer, perr := ssh.ParsePrivateKey(keyBytes)
			if perr != nil && password != "" {
				signer, perr = ssh.ParsePrivateKeyWithPassphrase(keyBytes, []byte(password))
			}
			if perr == nil && signer != nil {
				allowed[string(signer.PublicKey().Marshal())] = true
			}
		}
	}
	return allowed
}

func dialAgentForConfig(cfg SSHConfig) (io.ReadWriteCloser, error) {
	ia := strings.TrimSpace(cfg.IdentityAgent)
	if strings.EqualFold(ia, "none") {
		return nil, nil
	}
	if ia == "" || ia == "SSH_AUTH_SOCK" || ia == "$SSH_AUTH_SOCK" {
		return agentDial()
	}
	return agentDialAt(ia)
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
	idFiles := collectIdentityFiles(cfg)
	var allowedAgentPubs map[string]bool
	if cfg.IdentitiesOnly && len(idFiles) > 0 {
		allowedAgentPubs = identityAllowedPubKeys(idFiles, cfg.Password)
	}
	if conn, err := dialAgentForConfig(cfg); err == nil && conn != nil {
		if !cfg.IdentitiesOnly || len(allowedAgentPubs) > 0 {
			agentConn = conn
			ag := agent.NewClient(conn)
			methods = append(methods, ssh.PublicKeysCallback(func() ([]ssh.Signer, error) {
				signers, err := ag.Signers()
				if err != nil {
					cfg.logf("ssh: agent signer list failed (%v); trying other auth methods", err)
					return nil, err
				}
				if len(allowedAgentPubs) > 0 {
					filtered := make([]ssh.Signer, 0, len(signers))
					for _, sg := range signers {
						if allowedAgentPubs[string(sg.PublicKey().Marshal())] {
							filtered = append(filtered, sg)
						}
					}
					signers = filtered
				}
				return wrapAgentSigners(signers, cfg.logf), nil
			}))
			cfg.logf("ssh: using agent")
		} else {
			_ = conn.Close()
		}
	}
	if len(idFiles) > 0 {
		// Preserve strict error when caller explicitly passed a single cfg.IdentityFile
		// (not a multi-file ssh_config list).
		strictSingle := len(idFiles) == 1 && len(cfg.IdentityFiles) == 0
		var fileSigners []ssh.Signer
		for _, idPath := range idFiles {
			keyBytes, err := os.ReadFile(expandHome(idPath))
			if err != nil {
				if strictSingle {
					return fail(fmt.Errorf("ssh: reading identity file: %w", err))
				}
				continue
			}
			signer, err := ssh.ParsePrivateKey(keyBytes)
			if err != nil && cfg.Password != "" {
				signer, err = ssh.ParsePrivateKeyWithPassphrase(keyBytes, []byte(cfg.Password))
			}
			if err != nil {
				if isSKIdentityFile(idPath, keyBytes) {
					skHint = fmt.Sprintf("identity file %s is a security-key (sk-*) key and cannot be used directly; load it into your SSH agent first (ssh-add -K %s)", idPath, idPath)
					cfg.logf("ssh: %s; trying other auth methods", skHint)
				} else {
					cfg.logf("ssh: identity file %s unusable (%v); trying other auth methods", idPath, err)
				}
				continue
			}
			fileSigners = append(fileSigners, signer)
		}
		if len(fileSigners) > 0 {
			methods = append(methods, ssh.PublicKeys(fileSigners...))
		}
	} else if !cfg.IdentitiesOnly {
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
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			if p == "~" {
				return home
			}
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

// closeOnTimeout closes c when d elapses unless disarmed first. Its
// stop returns whether the timeout fired. Jump-host connections are
// channel-backed and ignore SetDeadline ("deadline not supported"), so
// this timer is what actually bounds handshake/SFTP/root-probe phases.
func closeOnTimeout(c io.Closer, d time.Duration) (stop func() bool) {
	var hit atomic.Bool
	t := time.AfterFunc(d, func() {
		hit.Store(true)
		_ = c.Close()
	})
	return func() bool {
		t.Stop()
		return hit.Load()
	}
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
	var (
		rawConn        net.Conn
		jumpConns      []*ssh.Client
		jumpAgentConns []io.Closer
	)
	jumpsKept := false
	defer func() {
		if !jumpsKept {
			for _, jumpConn := range slices.Backward(jumpConns) {
				_ = jumpConn.Close()
			}
			for _, ac := range jumpAgentConns {
				_ = ac.Close()
			}
		}
	}()
	if pj := strings.TrimSpace(cfg.ProxyJump); pj != "" && !strings.EqualFold(pj, "none") {
		rawConn, jumpConns, jumpAgentConns, err = dialViaProxyJump(ctx, cfg, addr, clientCfg.Timeout)
	} else {
		dialer := net.Dialer{Timeout: clientCfg.Timeout}
		rawConn, err = dialer.DialContext(ctx, "tcp", addr)
	}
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
	stopTimer := closeOnTimeout(rawConn, clientCfg.Timeout)
	sshConn, chans, reqs, err := ssh.NewClientConn(rawConn, addr, clientCfg)
	timedOut := stopTimer()
	if err != nil {
		_ = rawConn.Close()
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("ssh: dial %s: %w", addr, ctxErr)
		}
		if timedOut {
			return nil, fmt.Errorf("ssh: dial %s: %w", addr, context.DeadlineExceeded)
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
	stopTimer = closeOnTimeout(rawConn, clientCfg.Timeout)
	sftpClient, err := sftp.NewClient(conn)
	timedOut = stopTimer()
	if err != nil {
		conn.Close()
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("ssh: dial %s: %w", addr, ctxErr)
		}
		if timedOut {
			return nil, fmt.Errorf("ssh: dial %s: %w", addr, context.DeadlineExceeded)
		}
		return nil, withHint(fmt.Errorf("ssh: sftp: %w", err))
	}
	s := &SSH{
		cfg:            cfg,
		conn:           conn,
		sftp:           sftpClient,
		lookCache:      map[string]string{},
		agentConn:      agentConn,
		jumpConns:      jumpConns,
		jumpAgentConns: jumpAgentConns,
	}
	s.connState.Store(int32(ConnConnected))
	agentKept = true // Close (incl. the resolveRoot failure below) owns it now
	jumpsKept = true
	stopTimer = closeOnTimeout(rawConn, clientCfg.Timeout)
	root, err := s.resolveRoot(cfg.Root)
	timedOut = stopTimer()
	if err != nil {
		s.Close()
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("ssh: dial %s: %w", addr, ctxErr)
		}
		if timedOut {
			return nil, fmt.Errorf("ssh: dial %s: %w", addr, context.DeadlineExceeded)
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
