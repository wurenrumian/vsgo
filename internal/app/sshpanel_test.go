package app

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"

	"vsgo/internal/transport"
)

// newPanelTestApp isolates settings and the ~/.ssh/{config,known_hosts}
// seams into a temp dir so tests never touch the real ones.
func newPanelTestApp(t *testing.T) *App {
	t.Helper()
	t.Setenv("VSGO_SETTINGS", filepath.Join(t.TempDir(), "settings.json"))
	a := New()
	closeAppOnCleanup(t, a)
	a.sshConfigPath = filepath.Join(t.TempDir(), "config")
	a.sshKnownHostsPath = filepath.Join(t.TempDir(), "known_hosts")
	return a
}

// waitConnectSettled advances the tester until the dial goroutine's
// postRun has cleared the "connecting to ..." status (or timeout).
func waitConnectSettled(t *testing.T, tt *ui.Tester, a *App) {
	t.Helper()
	if !pollUntil(tt, func() bool { return a.serverText.Peek() == "" }) {
		// fall through to the assert below, which reports the state
	}
	tt.Advance(150 * time.Millisecond)
	if a.serverText.Peek() != "" {
		t.Fatalf("connect never settled; serverText=%q texts=%q", a.serverText.Peek(), tt.Texts())
	}
}

func genTestPubKey(t *testing.T) ssh.PublicKey {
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

// TestSSHPanelConnectReachable is the T-0024 regression: at 1280x800 the
// Connect button must sit inside the window, nothing may cover it, and
// Tester.Click must reach it. Pre-fix the panel was in-flow above the
// Fill-height editor pane and Connect (y≈316) was painted over.
// The dial targets a closed local port so it fails fast; the panel
// fields must survive the failure.
func TestSSHPanelConnectReachable(t *testing.T) {
	a := newPanelTestApp(t)
	a.sshHost.Set("127.0.0.1")
	a.sshUser.Set("someuser")
	a.sshPort.Set("1")
	a.sshOpen.Set(true)

	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(200 * time.Millisecond)

	rect, ok := tt.Find("Connect")
	if !ok {
		t.Fatalf("Connect button not found; texts=%q", tt.Texts())
	}
	t.Logf("Connect rect=%+v", rect)
	if rect.X < 0 || rect.Y < 0 || rect.X+rect.W > 1280 || rect.Y+rect.H > 800 {
		t.Fatalf("Connect rect %+v outside 1280x800 window", rect)
	}
	if err := tt.Click("Connect"); err != nil {
		t.Fatalf("Connect not clickable (covered/outside?): %v; rect=%+v texts=%q", err, rect, tt.Texts())
	}
	waitConnectSettled(t, tt, a)
	if got := a.sshHost.Peek(); got != "127.0.0.1" {
		t.Errorf("host field after failed connect = %q, want preserved 127.0.0.1", got)
	}
	if got := a.sshUser.Peek(); got != "someuser" {
		t.Errorf("user field after failed connect = %q, want preserved someuser", got)
	}
	if !a.sshOpen.Peek() {
		t.Error("SSH panel closed after failed connect, want it to stay open for retry")
	}
}

// TestSSHPanelAliasFillsEmptyFields: typing an ssh_config alias fills
// only the empty User/Port/Identity fields (visibly, in the form),
// dials the resolved HostName (here a closed local port, so the dial
// fails fast either way), and leaves the typed alias in Host.
func TestSSHPanelAliasFillsEmptyFields(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config")
	content := "Host myalias\n" +
		"    HostName 127.0.0.1\n" +
		"    User aliasuser\n" +
		"    Port 1\n" +
		"    IdentityFile ~/.ssh/alias-key\n"
	if err := os.WriteFile(cfgPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	run := func(t *testing.T, presetUser string) *App {
		a := newPanelTestApp(t)
		a.sshConfigPath = cfgPath
		a.sshHost.Set("myalias")
		if presetUser != "" {
			a.sshUser.Set(presetUser)
		}
		a.sshOpen.Set(true)
		tt := ui.NewTester(a.View, 1280, 800)
		tt.Advance(150 * time.Millisecond)
		// T-0052: the config entry opens the panel in list state;
		// Custom… enters the manual form where the alias is typed.
		if err := tt.Click("Custom…"); err != nil {
			t.Fatalf("Custom… click: %v; texts=%q", err, tt.Texts())
		}
		tt.Advance(50 * time.Millisecond)
		if err := tt.Click("Connect"); err != nil {
			t.Fatalf("Connect click: %v", err)
		}
		// Fills happen synchronously in connectSSH.
		wantUser := "aliasuser"
		if presetUser != "" {
			wantUser = presetUser
		}
		if got := a.sshUser.Peek(); got != wantUser {
			t.Errorf("user field = %q, want %q", got, wantUser)
		}
		if got := a.sshPort.Peek(); got != "1" {
			t.Errorf("port field = %q, want alias-filled 1", got)
		}
		if got := a.sshKey.Peek(); got != "~/.ssh/alias-key" {
			t.Errorf("identity field = %q, want alias-filled ~/.ssh/alias-key", got)
		}
		if got := a.sshHost.Peek(); got != "myalias" {
			t.Errorf("host field = %q, want the typed alias preserved", got)
		}
		waitConnectSettled(t, tt, a)
		if got := a.sshHost.Peek(); got != "myalias" {
			t.Errorf("host field after failure = %q, want myalias", got)
		}
		return a
	}

	run(t, "")
	t.Run("preset user not overwritten", func(t *testing.T) { run(t, "typeduser") })
}

// TestSSHPanelTrustUnknownFlow: an UnknownHostKeyError shows the
// fingerprint + Trust & Remember; clicking writes known_hosts (temp
// seam), clears the prompt, retries (closed port -> fails, panel and
// fields preserved).
func TestSSHPanelTrustUnknownFlow(t *testing.T) {
	a := newPanelTestApp(t)
	pub := genTestPubKey(t)
	fp := ssh.FingerprintSHA256(pub)
	kh := a.sshKnownHostsPath
	a.sshTrustUnknown.Set(&transport.UnknownHostKeyError{
		Addr: "127.0.0.1:1", Host: "127.0.0.1", Fingerprint: fp, Key: pub,
	})
	a.sshPendingCfg = transport.SSHConfig{
		Host: "127.0.0.1", Port: 1, User: "test", KnownHostsPath: kh,
	}
	a.sshPendingHost = "127.0.0.1"
	a.sshHost.Set("127.0.0.1")
	a.sshUser.Set("test")
	a.sshOpen.Set(true)

	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(200 * time.Millisecond)
	if !tt.HasText("Fingerprint: " + fp) {
		t.Fatalf("fingerprint prompt not shown; texts=%q", tt.Texts())
	}
	rect, ok := tt.Find("Trust & Remember")
	if !ok || rect.Y < 0 || rect.Y+rect.H > 800 {
		t.Fatalf("Trust button rect=%+v ok=%v", rect, ok)
	}
	if err := tt.Click("Trust & Remember"); err != nil {
		t.Fatalf("Trust click: %v texts=%q", err, tt.Texts())
	}
	waitConnectSettled(t, tt, a)
	data, err := os.ReadFile(kh)
	if err != nil {
		t.Fatalf("known_hosts not written: %v", err)
	}
	if !strings.Contains(string(data), pub.Type()) || !strings.Contains(string(data), "[127.0.0.1]:1") {
		t.Fatalf("known_hosts = %q, want normalized addr + key type", data)
	}
	if a.sshTrustUnknown.Peek() != nil {
		t.Error("trust prompt still set after trust+retry")
	}
	if got := a.sshHost.Peek(); got != "127.0.0.1" {
		t.Errorf("host field after trust retry failure = %q, want preserved", got)
	}
	if !a.sshOpen.Peek() {
		t.Error("panel closed after failed trust retry, want open")
	}
}

// TestSSHPanelReplaceTrustFlow: a mismatch shows trusted vs new
// fingerprints; Replace & Trust swaps the known_hosts line and retries.
func TestSSHPanelReplaceTrustFlow(t *testing.T) {
	a := newPanelTestApp(t)
	oldKey := genTestPubKey(t)
	newKey := genTestPubKey(t)
	kh := a.sshKnownHostsPath
	if err := transport.WriteKnownHost(kh, "127.0.0.1:1", oldKey); err != nil {
		t.Fatal(err)
	}
	a.sshTrustMismatch.Set(&transport.HostKeyMismatchError{
		Addr: "127.0.0.1:1", Host: "127.0.0.1",
		WantFingerprints: []string{ssh.FingerprintSHA256(oldKey)},
		GotFingerprint:   ssh.FingerprintSHA256(newKey),
		Key:              newKey,
	})
	a.sshPendingCfg = transport.SSHConfig{
		Host: "127.0.0.1", Port: 1, User: "test", KnownHostsPath: kh,
	}
	a.sshPendingHost = "127.0.0.1"
	a.sshHost.Set("127.0.0.1")
	a.sshOpen.Set(true)

	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(200 * time.Millisecond)
	if !tt.HasText("Trusted: " + ssh.FingerprintSHA256(oldKey)) {
		t.Fatalf("trusted fingerprint not shown; texts=%q", tt.Texts())
	}
	if !tt.HasText("New: " + ssh.FingerprintSHA256(newKey)) {
		t.Fatalf("new fingerprint not shown; texts=%q", tt.Texts())
	}
	if err := tt.Click("Replace & Trust"); err != nil {
		t.Fatalf("Replace click: %v texts=%q", err, tt.Texts())
	}
	waitConnectSettled(t, tt, a)
	data, err := os.ReadFile(kh)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 1 {
		t.Fatalf("known_hosts lines = %d (%q), want exactly the replaced line", len(lines), data)
	}
	// The surviving line must carry the NEW key blob, not the old.
	if !strings.Contains(string(data), base64.StdEncoding.EncodeToString(newKey.Marshal())) {
		t.Fatalf("known_hosts lacks new key blob: %q", data)
	}
	if strings.Contains(string(data), base64.StdEncoding.EncodeToString(oldKey.Marshal())) {
		t.Fatalf("known_hosts still references old key: %q", data)
	}
	if a.sshTrustMismatch.Peek() != nil {
		t.Error("mismatch prompt still set after replace+retry")
	}
}
