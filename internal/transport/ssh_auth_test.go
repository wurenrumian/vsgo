package transport_test

import (
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"vsgo/internal/transport"
)

// T-0021 T5: a security-key (sk-*) identity file can never be parsed
// as a plain private key; the dial must say so and point at
// `ssh-add -K` instead of silently falling through to the next
// auth method. Detection is by file name or by the sk-* type string
// in the (plaintext) public section of the openssh-key-v1 blob.

func writeIdentityFile(t *testing.T, name string, content []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, content, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func skContentPEM(t *testing.T) []byte {
	t.Helper()
	// Minimal openssh-key-v1-shaped blob whose public section names
	// the sk type verbatim; ParsePrivateKey rejects it, but the
	// content detector must still fire.
	body := append([]byte("openssh-key-v1\x00"), []byte("sk-ed25519@openssh.com")...)
	return pem.EncodeToMemory(&pem.Block{Type: "OPENSSH PRIVATE KEY", Bytes: body})
}

func TestSSHSKIdentityFileByNameGivesAgentHint(t *testing.T) {
	t.Setenv("SSH_AUTH_SOCK", "") // unix deterministic: no agent method
	key := writeIdentityFile(t, "sk-ed25519", []byte("not a key"))
	var logs []string
	_, err := transport.NewSSH(transport.SSHConfig{
		Host:         "127.0.0.1",
		Port:         1,
		User:         "test",
		IdentityFile: key,
		Root:         filepath.ToSlash(t.TempDir()),
		Logf: func(format string, args ...any) {
			logs = append(logs, fmt.Sprintf(format, args...))
		},
	})
	if err == nil {
		t.Fatal("dial with sk-* identity file succeeded, want hint error")
	}
	if !strings.Contains(err.Error(), "security-key") || !strings.Contains(err.Error(), "ssh-add -K") {
		t.Fatalf("err = %q, want security-key + ssh-add -K guidance", err)
	}
	if joined := strings.Join(logs, "\n"); !strings.Contains(joined, "ssh-add -K") {
		t.Fatalf("logs = %q, want ssh-add -K guidance in log surface too", joined)
	}
}

func TestSSHSKIdentityFileByContentGivesAgentHint(t *testing.T) {
	t.Setenv("SSH_AUTH_SOCK", "")
	key := writeIdentityFile(t, "identity", skContentPEM(t))
	_, err := transport.NewSSH(transport.SSHConfig{
		Host:         "127.0.0.1",
		Port:         1,
		User:         "test",
		IdentityFile: key,
		Root:         filepath.ToSlash(t.TempDir()),
	})
	if err == nil {
		t.Fatal("dial with sk content identity file succeeded, want hint error")
	}
	if !strings.Contains(err.Error(), "security-key") || !strings.Contains(err.Error(), "ssh-add -K") {
		t.Fatalf("err = %q, want security-key + ssh-add -K guidance", err)
	}
}

// When another method exists but auth still fails, the sk remedy is
// merged into the dial error (the log line alone is easy to miss).
func TestSSHSKHintMergedIntoAuthFailure(t *testing.T) {
	port := startTestSSHServer(t)
	key := writeIdentityFile(t, "id_ed25519_sk", []byte("not a key"))
	_, err := transport.NewSSH(transport.SSHConfig{
		Host:            "127.0.0.1",
		Port:            port,
		User:            "test",
		Password:        "wrongpass",
		IdentityFile:    key,
		Root:            filepath.ToSlash(t.TempDir()),
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), // in-process test server only
	})
	if err == nil {
		t.Fatal("dial with wrong password succeeded, want auth failure")
	}
	if !strings.Contains(err.Error(), "ssh-add -K") {
		t.Fatalf("err = %q, want merged ssh-add -K hint", err)
	}
}

// Ordinary broken keys keep the existing generic surface: no sk
// guidance, and (with no agent/password fallback) the long-standing
// "no authentication methods available" error.
func TestSSHOrdinaryBadKeyKeepsExistingError(t *testing.T) {
	t.Setenv("SSH_AUTH_SOCK", "")
	key := writeIdentityFile(t, "id_ed25519", []byte("not a key"))
	_, err := transport.NewSSH(transport.SSHConfig{
		Host:         "127.0.0.1",
		Port:         1,
		User:         "test",
		IdentityFile: key,
		Root:         filepath.ToSlash(t.TempDir()),
	})
	if err == nil {
		t.Fatal("dial with broken identity file succeeded")
	}
	if strings.Contains(err.Error(), "ssh-add") {
		t.Fatalf("err = %q, ordinary bad key must not get sk guidance", err)
	}
	// Deterministic on unix (SSH_AUTH_SOCK cleared above); on
	// Windows a live OpenSSH agent pipe would add a method and the
	// dial fails at TCP instead — either shape is acceptable, the
	// invariant is only the absence of sk guidance.
	if !strings.Contains(err.Error(), "no authentication methods available") &&
		!strings.Contains(err.Error(), "dial") {
		t.Fatalf("err = %q, want existing no-methods or dial error", err)
	}
}
