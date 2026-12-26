package transport

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// UnknownHostKeyError: no known_hosts record for the host. Extract via errors.As.
type UnknownHostKeyError struct {
	Addr        string // host:port the callback was asked about
	Host        string
	Fingerprint string // SHA256 fingerprint of Key
	Key         ssh.PublicKey
}

func (e *UnknownHostKeyError) Error() string {
	if e.Key != nil {
		return fmt.Sprintf("ssh: unknown host key for %s (%s %s): not in known_hosts", e.Addr, e.Key.Type(), e.Fingerprint)
	}
	return fmt.Sprintf("ssh: unknown host key for %s (%s): not in known_hosts", e.Addr, e.Fingerprint)
}

// HostKeyMismatchError: known_hosts record differs from the presented key.
type HostKeyMismatchError struct {
	Addr             string // host:port the callback was asked about
	Host             string
	WantFingerprints []string
	GotFingerprint   string
	Key              ssh.PublicKey
}

func (e *HostKeyMismatchError) Error() string {
	return fmt.Sprintf("ssh: host key mismatch for %s: got %s, trusted %s", e.Addr, e.GotFingerprint, strings.Join(e.WantFingerprints, ", "))
}

// DefaultKnownHostsPath returns ~/.ssh/known_hosts.
func DefaultKnownHostsPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".ssh", "known_hosts"), nil
}

// hostKeyRecorder captures the callback error so errors.As finds the typed error.
type hostKeyRecorder struct {
	mu  sync.Mutex
	err error
}

func (r *hostKeyRecorder) record(err error) {
	if r == nil || err == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err == nil {
		r.err = err
	}
}

func (r *hostKeyRecorder) recorded() error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.err
}

func hostOnly(addr string) string {
	if h, _, err := net.SplitHostPort(addr); err == nil {
		return h
	}
	return addr
}

func callbackAddr(hostport string, remote net.Addr) string {
	if hostport != "" {
		return hostport
	}
	if remote != nil {
		return remote.String()
	}
	return ""
}

// hostKeyCallback builds strict verification; InsecureIgnoreHostKey opts out explicitly.
func hostKeyCallback(cfg SSHConfig) (ssh.HostKeyCallback, *hostKeyRecorder, error) {
	if cfg.InsecureIgnoreHostKey {
		cfg.logf("ssh: WARNING: host key verification disabled (InsecureIgnoreHostKey)")
		return ssh.InsecureIgnoreHostKey(), nil, nil
	}
	khPath := cfg.KnownHostsPath
	if khPath == "" {
		p, err := DefaultKnownHostsPath()
		if err != nil {
			return nil, nil, err
		}
		khPath = p
	}
	rec := &hostKeyRecorder{}
	if _, err := os.Stat(khPath); err != nil {
		if !os.IsNotExist(err) {
			return nil, nil, fmt.Errorf("ssh: known_hosts: %w", err)
		}
		cfg.logf("ssh: %s not found; host keys will fail closed (unknown-host) until trusted", khPath)
		return func(hostport string, remote net.Addr, key ssh.PublicKey) error {
			addr := callbackAddr(hostport, remote)
			typed := &UnknownHostKeyError{
				Addr:        addr,
				Host:        hostOnly(addr),
				Fingerprint: ssh.FingerprintSHA256(key),
				Key:         key,
			}
			rec.record(typed)
			return typed
		}, rec, nil
	}
	cb, err := knownhosts.New(khPath)
	if err != nil {
		return nil, nil, fmt.Errorf("ssh: known_hosts: %w", err)
	}
	return func(hostport string, remote net.Addr, key ssh.PublicKey) error {
		if err := cb(hostport, remote, key); err != nil {
			addr := callbackAddr(hostport, remote)
			if ke, ok := errors.AsType[*knownhosts.KeyError](err); ok {
				if len(ke.Want) == 0 {
					typed := &UnknownHostKeyError{
						Addr:        addr,
						Host:        hostOnly(addr),
						Fingerprint: ssh.FingerprintSHA256(key),
						Key:         key,
					}
					cfg.logf("ssh: unknown host key for %s: %s %s", addr, key.Type(), typed.Fingerprint)
					rec.record(typed)
					return typed
				}
				want := make([]string, 0, len(ke.Want))
				for _, w := range ke.Want {
					if w.Key != nil {
						want = append(want, ssh.FingerprintSHA256(w.Key))
					}
				}
				typed := &HostKeyMismatchError{
					Addr:             addr,
					Host:             hostOnly(addr),
					WantFingerprints: want,
					GotFingerprint:   ssh.FingerprintSHA256(key),
					Key:              key,
				}
				cfg.logf("ssh: host key mismatch for %s: got %s trusted %s", addr, typed.GotFingerprint, strings.Join(want, ", "))
				rec.record(typed)
				return typed
			}
			cfg.logf("ssh: host key check failed for %s: %v", addr, err)
			return err
		}
		return nil
	}, rec, nil
}

// WriteKnownHost appends one known_hosts line (0600, idempotent).
func WriteKnownHost(path string, addr string, key ssh.PublicKey) error {
	if strings.TrimSpace(path) == "" {
		return fmt.Errorf("ssh: known_hosts path is required")
	}
	if strings.TrimSpace(addr) == "" {
		return fmt.Errorf("ssh: known_hosts addr is required")
	}
	if key == nil {
		return fmt.Errorf("ssh: known_hosts key is required")
	}
	line := knownhosts.Normalize(addr) + " " + key.Type() + " " + base64.StdEncoding.EncodeToString(key.Marshal())
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("ssh: known_hosts dir: %w", err)
		}
	}
	existing, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("ssh: known_hosts read: %w", err)
	}
	for l := range strings.SplitSeq(string(existing), "\n") {
		if strings.TrimRight(l, "\r") == line {
			return nil // already trusted: idempotent
		}
	}
	prefix := ""
	if len(existing) > 0 && !strings.HasSuffix(string(existing), "\n") {
		prefix = "\n"
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("ssh: known_hosts append: %w", err)
	}
	if _, err := f.WriteString(prefix + line + "\n"); err != nil {
		_ = f.Close()
		return fmt.Errorf("ssh: known_hosts append: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("ssh: known_hosts append: %w", err)
	}
	_ = os.Chmod(path, 0o600) // best effort; a pre-existing file may be looser
	return nil
}

// knownHostCandidates lists every plaintext spelling (normalized, bare,
// [host]:port): hashed entries hash exactly one of them.
func knownHostCandidates(addr string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(s string) {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	add(knownhosts.Normalize(addr))
	if h, port, err := net.SplitHostPort(addr); err == nil {
		if port == "" || port == "22" {
			add(h)
		}
		add("[" + h + "]:" + port)
	} else {
		add(addr)
		add(hostOnly(addr))
	}
	return out
}

// hashedHostMatches checks a "|1|salt|hash" entry: HMAC-SHA1(salt, candidate).
func hashedHostMatches(entryHost, candidate string) bool {
	parts := strings.Split(entryHost, "|")
	if len(parts) != 4 || parts[0] != "" || parts[1] != "1" {
		return false
	}
	salt, err := base64.StdEncoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	want, err := base64.StdEncoding.DecodeString(parts[3])
	if err != nil {
		return false
	}
	mac := hmac.New(sha1.New, salt)
	mac.Write([]byte(candidate))
	return subtle.ConstantTimeCompare(mac.Sum(nil), want) == 1
}

// knownHostEntryMatches reports a plaintext or hashed match for addr.
func knownHostEntryMatches(entryHosts string, candidates []string) bool {
	for a := range strings.SplitSeq(entryHosts, ",") {
		for _, c := range candidates {
			if a == c || hashedHostMatches(a, c) {
				return true
			}
		}
	}
	return false
}

// writeKnownHostsAtomic rewrites via same-dir temp (0600) + rename.
func writeKnownHostsAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".known_hosts-*")
	if err != nil {
		return fmt.Errorf("ssh: known_hosts rewrite: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op after a successful rename
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("ssh: known_hosts rewrite: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("ssh: known_hosts rewrite: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("ssh: known_hosts rewrite: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("ssh: known_hosts rewrite: %w", err)
	}
	return nil
}

// RemoveKnownHost deletes lines naming addr (plain or "|1|" hashed);
// other lines preserved; atomic rewrite; missing file is a no-op.
func RemoveKnownHost(path string, addr string) error {
	if strings.TrimSpace(path) == "" {
		return fmt.Errorf("ssh: known_hosts path is required")
	}
	if strings.TrimSpace(addr) == "" {
		return fmt.Errorf("ssh: known_hosts addr is required")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("ssh: known_hosts read: %w", err)
	}
	candidates := knownHostCandidates(addr)
	var kept []string
	removed := false
	for _, ln := range strings.SplitAfter(string(data), "\n") {
		trimmed := strings.TrimSpace(ln)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			kept = append(kept, ln)
			continue
		}
		fields := strings.Fields(trimmed)
		if len(fields) == 0 {
			kept = append(kept, ln)
			continue
		}
		if knownHostEntryMatches(fields[0], candidates) {
			removed = true
			continue
		}
		kept = append(kept, ln)
	}
	if !removed {
		return nil
	}
	return writeKnownHostsAtomic(path, []byte(strings.Join(kept, "")))
}
