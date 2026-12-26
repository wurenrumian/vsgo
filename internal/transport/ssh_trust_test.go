package transport_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"vsgo/internal/transport"
)

func writeSSHConfig(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestResolveSSHConfig(t *testing.T) {
	cases := []struct {
		name    string
		content string
		alias   string
		want    transport.SSHConfigHost
		found   bool
	}{
		{
			name: "exact",
			content: "Host myhost\n" +
				"    HostName example.com\n" +
				"    User alice\n" +
				"    Port 2222\n" +
				"    IdentityFile ~/.ssh/mykey\n",
			alias: "myhost",
			want:  transport.SSHConfigHost{HostName: "example.com", User: "alice", Port: 2222, IdentityFile: "~/.ssh/mykey"},
			found: true,
		},
		{
			name:    "exact miss",
			content: "Host myhost\n    HostName example.com\n",
			alias:   "other",
			want:    transport.SSHConfigHost{},
			found:   false,
		},
		{
			name:    "star wildcard",
			content: "Host *.corp\n    HostName internal.example.com\n",
			alias:   "web.corp",
			want:    transport.SSHConfigHost{HostName: "internal.example.com"},
			found:   true,
		},
		{
			name:    "question wildcard",
			content: "Host web?\n    HostName webx.example.com\n",
			alias:   "web1",
			want:    transport.SSHConfigHost{HostName: "webx.example.com"},
			found:   true,
		},
		{
			name:    "question wildcard miss",
			content: "Host web?\n    HostName webx.example.com\n",
			alias:   "web12",
			want:    transport.SSHConfigHost{},
			found:   false,
		},
		{
			name:    "negation excludes",
			content: "Host * !secret\n    HostName catchall.example.com\n",
			alias:   "secret",
			want:    transport.SSHConfigHost{},
			found:   false,
		},
		{
			name:    "negation still matches others",
			content: "Host * !secret\n    HostName catchall.example.com\n",
			alias:   "public",
			want:    transport.SSHConfigHost{HostName: "catchall.example.com"},
			found:   true,
		},
		{
			name: "global section supplies defaults",
			content: "User globaluser\n" +
				"Port 2200\n" +
				"\n" +
				"Host specific\n" +
				"    HostName spec.example.com\n",
			alias: "specific",
			// First-obtained wins: the global block comes first,
			// so its User/Port are the effective values.
			want:  transport.SSHConfigHost{HostName: "spec.example.com", User: "globaluser", Port: 2200},
			found: true,
		},
		{
			name: "global only",
			content: "User globaluser\n" +
				"\n" +
				"Host specific\n" +
				"    HostName spec.example.com\n",
			alias: "unlisted",
			want:  transport.SSHConfigHost{User: "globaluser"},
			found: true,
		},
		{
			name: "first value wins across blocks",
			content: "Host api\n" +
				"    HostName first.example.com\n" +
				"    User firstuser\n" +
				"Host api\n" +
				"    HostName second.example.com\n" +
				"    User seconduser\n" +
				"    Port 2222\n",
			alias: "api",
			want:  transport.SSHConfigHost{HostName: "first.example.com", User: "firstuser", Port: 2222},
			found: true,
		},
		{
			name: "first value wins within a block",
			content: "Host api\n" +
				"    HostName first.example.com\n" +
				"    HostName second.example.com\n",
			alias: "api",
			want:  transport.SSHConfigHost{HostName: "first.example.com"},
			found: true,
		},
		{
			name: "case-insensitive keys and equals separator",
			content: "host MiXeD\n" +
				"    hostname=lower.example.com\n" +
				"    USER = Bob\n" +
				"    pOrT=2201\n" +
				"    identityfile ~/.ssh/k2\n",
			alias: "mixed",
			want:  transport.SSHConfigHost{HostName: "lower.example.com", User: "Bob", Port: 2201, IdentityFile: "~/.ssh/k2"},
			found: true,
		},
		{
			name: "invalid port ignored, later port wins",
			content: "Host api\n" +
				"    Port notaport\n" +
				"Host api\n" +
				"    Port 2202\n",
			alias: "api",
			want:  transport.SSHConfigHost{Port: 2202},
			found: true,
		},
		{
			name:    "comments and blanks ignored",
			content: "# a comment\n\nHost api\n    # another\n    HostName api.example.com\n",
			alias:   "api",
			want:    transport.SSHConfigHost{HostName: "api.example.com"},
			found:   true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := writeSSHConfig(t, tc.content)
			got, found, err := transport.ResolveSSHConfig(path, tc.alias)
			if err != nil {
				t.Fatal(err)
			}
			if found != tc.found {
				t.Errorf("found = %v, want %v (got %+v)", found, tc.found, got)
			}
			if got != tc.want {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestResolveSSHConfigMissingFile(t *testing.T) {
	got, found, err := transport.ResolveSSHConfig(filepath.Join(t.TempDir(), "nope", "config"), "anything")
	if err != nil || found || got != (transport.SSHConfigHost{}) {
		t.Fatalf("missing file: got %+v found=%v err=%v, want zero/false/nil", got, found, err)
	}
}

func genPubKey(t *testing.T) ssh.PublicKey {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return signer.PublicKey()
}

func TestWriteRemoveKnownHost(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", ".ssh", "known_hosts")
	key := genPubKey(t)
	if err := transport.WriteKnownHost(path, "example.com:2222", key); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	line := strings.TrimSpace(string(data))
	if !strings.HasPrefix(line, "[example.com]:2222 "+key.Type()+" ") {
		t.Fatalf("line = %q, want normalized addr + type prefix", line)
	}
	if runtime.GOOS != "windows" {
		if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("known_hosts perm = %v err=%v, want 0600", fi.Mode().Perm(), err)
		}
	}
	// Idempotent: writing the same line again adds nothing.
	if err := transport.WriteKnownHost(path, "example.com:2222", key); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(path)
	if n := strings.Count(strings.TrimSpace(string(data)), "\n"); n != 0 {
		t.Fatalf("after idempotent rewrite lines=%d data=%q", n+1, data)
	}
	// A second host appends; removing the first preserves the rest.
	other := genPubKey(t)
	if err := transport.WriteKnownHost(path, "other.example.com", other); err != nil {
		t.Fatal(err)
	}
	if err := transport.RemoveKnownHost(path, "example.com:2222"); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(path)
	got := strings.TrimSpace(string(data))
	if strings.Contains(got, "example.com]:2222") || !strings.HasPrefix(got, "other.example.com "+other.Type()+" ") {
		t.Fatalf("after remove data=%q", got)
	}
	// Removing an absent addr and removing from a missing file are no-ops.
	if err := transport.RemoveKnownHost(path, "absent.example.com"); err != nil {
		t.Fatal(err)
	}
	if err := transport.RemoveKnownHost(filepath.Join(t.TempDir(), "missing"), "x.example.com"); err != nil {
		t.Fatal(err)
	}
}

// TestSSHHostKeyTrustFlow drives the real in-process server through
// the fail-closed states: unknown (missing file) -> trust -> dial ok ->
// wrong trusted key -> mismatch error with both fingerprints ->
// replace -> dial ok.
func TestSSHHostKeyTrustFlow(t *testing.T) {
	port := startTestSSHServer(t)
	root := filepath.ToSlash(t.TempDir())
	kh := filepath.Join(t.TempDir(), "sub", "known_hosts")
	mkCfg := func() transport.SSHConfig {
		return transport.SSHConfig{
			Host: "127.0.0.1", Port: port, User: "test", Password: "testpass",
			Root: root, KnownHostsPath: kh,
		}
	}

	// 1. No known_hosts file: fail closed with a typed error carrying the key.
	_, err := transport.NewSSH(mkCfg())
	var unk *transport.UnknownHostKeyError
	if !errors.As(err, &unk) {
		t.Fatalf("missing known_hosts: err=%v, want UnknownHostKeyError", err)
	}
	if unk.Key == nil || !strings.HasPrefix(unk.Fingerprint, "SHA256:") {
		t.Fatalf("unknown error = %+v, want key + SHA256 fingerprint", unk)
	}
	if !strings.Contains(unk.Addr, "127.0.0.1") {
		t.Fatalf("unknown addr = %q", unk.Addr)
	}

	// 2. Trust it (twice: idempotent), then strict dial succeeds.
	if err := transport.WriteKnownHost(kh, unk.Addr, unk.Key); err != nil {
		t.Fatal(err)
	}
	if err := transport.WriteKnownHost(kh, unk.Addr, unk.Key); err != nil {
		t.Fatal(err)
	}
	st, err := transport.NewSSH(mkCfg())
	if err != nil {
		t.Fatalf("dial after trust: %v", err)
	}
	st.Close()
	if data, _ := os.ReadFile(kh); strings.Count(strings.TrimSpace(string(data)), "\n") != 0 {
		t.Fatalf("known_hosts should hold exactly one line, got %q", data)
	}

	// 3. A different trusted key for the same addr: mismatch with both sides.
	other := genPubKey(t)
	if err := transport.RemoveKnownHost(kh, unk.Addr); err != nil {
		t.Fatal(err)
	}
	if err := transport.WriteKnownHost(kh, unk.Addr, other); err != nil {
		t.Fatal(err)
	}
	_, err = transport.NewSSH(mkCfg())
	var mism *transport.HostKeyMismatchError
	if !errors.As(err, &mism) {
		t.Fatalf("mismatch: err=%v, want HostKeyMismatchError", err)
	}
	if mism.GotFingerprint != unk.Fingerprint {
		t.Errorf("got fingerprint = %q, want server %q", mism.GotFingerprint, unk.Fingerprint)
	}
	if len(mism.WantFingerprints) != 1 || mism.WantFingerprints[0] != ssh.FingerprintSHA256(other) {
		t.Errorf("want fingerprints = %v, want [%s]", mism.WantFingerprints, ssh.FingerprintSHA256(other))
	}
	if mism.Key == nil || ssh.FingerprintSHA256(mism.Key) != mism.GotFingerprint {
		t.Errorf("mismatch Key = %v, want the presented server key", mism.Key)
	}

	// 4. Replace & trust the presented key; dial succeeds again.
	if err := transport.RemoveKnownHost(kh, mism.Addr); err != nil {
		t.Fatal(err)
	}
	if err := transport.WriteKnownHost(kh, mism.Addr, mism.Key); err != nil {
		t.Fatal(err)
	}
	st, err = transport.NewSSH(mkCfg())
	if err != nil {
		t.Fatalf("dial after replace: %v", err)
	}
	st.Close()
}

// Unknown must also fire when known_hosts exists but has no record for
// the host (Want empty), not only when the file is missing.
func TestSSHHostKeyUnknownWithExistingFile(t *testing.T) {
	port := startTestSSHServer(t)
	root := filepath.ToSlash(t.TempDir())
	kh := filepath.Join(t.TempDir(), "known_hosts")
	if err := transport.WriteKnownHost(kh, "unrelated.example.com", genPubKey(t)); err != nil {
		t.Fatal(err)
	}
	_, err := transport.NewSSH(transport.SSHConfig{
		Host: "127.0.0.1", Port: port, User: "test", Password: "testpass",
		Root: root, KnownHostsPath: kh,
	})
	if _, ok := errors.AsType[*transport.UnknownHostKeyError](err); !ok {
		t.Fatalf("err=%v, want UnknownHostKeyError", err)
	}
	if mism, ok := errors.AsType[*transport.HostKeyMismatchError](err); ok {
		t.Fatalf("err misclassified as mismatch: %+v", mism)
	}
}

// InsecureIgnoreHostKey is the explicit opt-out: with it (and only
// with it) dialing against a missing known_hosts succeeds.
func TestSSHInsecureIgnoreHostKeyExplicit(t *testing.T) {
	port := startTestSSHServer(t)
	st, err := transport.NewSSH(transport.SSHConfig{
		Host: "127.0.0.1", Port: port, User: "test", Password: "testpass",
		Root:                  filepath.ToSlash(t.TempDir()),
		KnownHostsPath:        filepath.Join(t.TempDir(), "missing", "known_hosts"),
		InsecureIgnoreHostKey: true,
	})
	if err != nil {
		t.Fatalf("explicit insecure dial: %v", err)
	}
	st.Close()
}
