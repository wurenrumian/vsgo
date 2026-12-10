package app

import (
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/transport"
)

// newRemoteTestApp isolates settings and gives the fake remote project
// a real file to open (the injected dial returns a Local transport
// rooted there, so the whole reconnect rebuild runs for real).
func newRemoteTestApp(t *testing.T) (*App, string) {
	t.Helper()
	a := newPanelTestApp(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	return a, dir
}

// waitRemoteState advances the tester until the app reaches want (the
// dial runs on a goroutine and its callback posts back to the UI).
func waitRemoteState(t *testing.T, tt *ui.Tester, a *App, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if a.remoteState.Peek() == want {
			tt.Advance(30 * time.Millisecond)
			return
		}
		time.Sleep(10 * time.Millisecond)
		tt.Advance(50 * time.Millisecond)
	}
	t.Fatalf("remoteState = %q, want %q; texts=%q", a.remoteState.Peek(), want, tt.Texts())
}

// TestRemoteSessionDisconnectReconnect drives the T-0025 state machine:
// connect -> connected host chip (independent of serverText) -> dirty
// document -> Disconnect -> banner visible -> Reconnect -> state
// restored with the unsaved text kept -> switching local clears it.
func TestRemoteSessionDisconnectReconnect(t *testing.T) {
	a, dir := newRemoteTestApp(t)
	var dials atomic.Int32
	a.dialTransport = func(cfg transport.SSHConfig) (transport.Transport, error) {
		dials.Add(1)
		return transport.NewLocal(dir)
	}
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(100 * time.Millisecond)

	a.dialPanelSSH(transport.SSHConfig{Host: "rumian", User: "wuren", Root: dir}, "rumian")
	waitRemoteState(t, tt, a, remoteStateConnected)
	if dials.Load() != 1 {
		t.Fatalf("dials = %d, want 1", dials.Load())
	}
	if got := a.remoteHost.Peek(); got != "wuren@rumian" {
		t.Fatalf("remoteHost = %q, want wuren@rumian", got)
	}
	if !tt.HasText("SSH wuren@rumian") {
		t.Fatalf("status chip missing; texts=%q", tt.Texts())
	}

	// An LSP status must not cover the persistent host identity.
	a.serverText.Set("gopls running")
	tt.Advance(50 * time.Millisecond)
	if got := a.remoteHost.Peek(); got != "wuren@rumian" {
		t.Fatalf("serverText overwrote remoteHost: %q", got)
	}
	if !tt.HasText("SSH wuren@rumian") {
		t.Fatalf("host chip disappeared after serverText set; texts=%q", tt.Texts())
	}

	// Dirty an open document.
	a.openRel("a.txt", nil, false)
	d, ok := a.bufs.Get("a.txt")
	if !ok {
		t.Fatal("a.txt not open")
	}
	d.Buffer.Set("draft")
	if !d.Buffer.Modified() {
		t.Fatal("buffer not modified after Set")
	}

	// Disconnect keeps the project and document; the banner appears.
	a.remoteDisconnect()
	tt.Advance(100 * time.Millisecond)
	if a.remoteState.Peek() != remoteStateDisconnected {
		t.Fatalf("state after disconnect = %q", a.remoteState.Peek())
	}
	if !a.remoteBannerVisible() {
		t.Fatalf("banner state not visible; texts=%q", tt.Texts())
	}
	if _, ok := tt.Find("Reconnect"); !ok {
		t.Fatalf("Reconnect button missing; texts=%q", tt.Texts())
	}
	if _, ok := a.bufs.Get("a.txt"); !ok {
		t.Fatal("document closed on disconnect")
	}

	// Reconnect via the banner button.
	if err := tt.Click("Reconnect"); err != nil {
		t.Fatalf("Reconnect click: %v; texts=%q", err, tt.Texts())
	}
	waitRemoteState(t, tt, a, remoteStateConnected)
	if dials.Load() != 2 {
		t.Fatalf("dials after reconnect = %d, want 2", dials.Load())
	}
	if got := a.remoteHost.Peek(); got != "wuren@rumian" {
		t.Fatalf("remoteHost after reconnect = %q", got)
	}
	if _, ok := tt.Find("Reconnect"); ok || a.remoteBannerVisible() {
		t.Fatalf("banner still visible after reconnect; texts=%q", tt.Texts())
	}
	d2, ok := a.bufs.Get("a.txt")
	if !ok {
		t.Fatal("a.txt missing after reconnect")
	}
	if got := d2.Buffer.String(); got != "draft" || !d2.Buffer.Modified() {
		t.Fatalf("unsaved edits lost: text=%q modified=%v", got, d2.Buffer.Modified())
	}

	// Opening a local project clears host identity and state.
	// The reconnected doc is still dirty ("draft"): opening a local
	// project now settles first (T-0059), so drive the confirm seam.
	a.confirmDialog = func(string, string) bool { return true }
	a.openProjectLocal(t.TempDir())
	tt.Advance(100 * time.Millisecond)
	if got := a.remoteHost.Peek(); got != "" {
		t.Fatalf("remoteHost after local open = %q, want empty", got)
	}
	if got := a.remoteState.Peek(); got != "" {
		t.Fatalf("remoteState after local open = %q, want empty", got)
	}
	if tt.HasText("SSH wuren@rumian") {
		t.Fatalf("stale host chip after local open; texts=%q", tt.Texts())
	}
}

// TestRemoteReconnectPasswordProfile: a session authenticated with a
// password (never persisted) must not silently "reconnect" — it opens
// the prefilled SSH panel and does not dial.
func TestRemoteReconnectPasswordProfile(t *testing.T) {
	a, dir := newRemoteTestApp(t)
	var dials atomic.Int32
	a.dialTransport = func(cfg transport.SSHConfig) (transport.Transport, error) {
		dials.Add(1)
		return transport.NewLocal(dir)
	}
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(100 * time.Millisecond)

	a.dialPanelSSH(transport.SSHConfig{Host: "rumian", User: "wuren", Password: "secret", Root: dir}, "rumian")
	waitRemoteState(t, tt, a, remoteStateConnected)
	if !a.remoteHadPassword {
		t.Fatal("remoteHadPassword = false after a password dial")
	}
	a.remoteDisconnect()
	tt.Advance(50 * time.Millisecond)

	before := dials.Load()
	a.remoteReconnect()
	tt.Advance(100 * time.Millisecond)
	if got := dials.Load(); got != before {
		t.Fatalf("password reconnect dialed (%d -> %d), want no dial", before, got)
	}
	if a.remoteState.Peek() != remoteStateDisconnected {
		t.Fatalf("state = %q, want disconnected", a.remoteState.Peek())
	}
	if !a.sshOpen.Peek() {
		t.Fatal("SSH panel not opened for password re-entry")
	}
	if got := a.sshHost.Peek(); got != "rumian" {
		t.Fatalf("prefilled host = %q, want rumian", got)
	}
	if got := a.sshPass.Peek(); got != "" {
		t.Fatalf("password prefilled = %q, want empty", got)
	}
	if !tt.HasText("Connect to SSH host") {
		t.Fatalf("SSH panel not visible; texts=%q", tt.Texts())
	}
}

// TestRemoteStateTransitionsOnDial: the state goes connecting ->
// connected, and a failed dial lands in disconnected.
func TestRemoteStateTransitionsOnDial(t *testing.T) {
	a, _ := newRemoteTestApp(t)
	a.dialTransport = func(cfg transport.SSHConfig) (transport.Transport, error) {
		return nil, os.ErrDeadlineExceeded
	}
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(100 * time.Millisecond)

	a.dialPanelSSH(transport.SSHConfig{Host: "rumian", User: "wuren"}, "rumian")
	waitRemoteState(t, tt, a, remoteStateDisconnected)
	if got := a.remoteHost.Peek(); got != "" {
		t.Fatalf("remoteHost after failed first dial = %q, want empty", got)
	}
	if a.remoteBannerVisible() {
		t.Fatal("banner visible without an established session")
	}
}
