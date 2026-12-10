package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/transport"
)

// remoteOpenHarness drives a fake remote session over a real
// directory tree: dials are intercepted, the cfg seen by the seam
// is recorded, and the returned transport is a Local rooted at
// cfg.Root (so a folder switch lands on a real new root).
type remoteOpenHarness struct {
	dials  atomic.Int32
	mu     sync.Mutex
	last   transport.SSHConfig
	dir    string
	target string // ToSlash(dir/sub), the expected switch cfg.Root
}

func (h *remoteOpenHarness) dial(cfg transport.SSHConfig) (transport.Transport, error) {
	h.dials.Add(1)
	h.mu.Lock()
	h.last = cfg
	h.mu.Unlock()
	root := cfg.Root
	if root == "" {
		root = h.dir
	}
	return transport.NewLocal(root)
}

func (h *remoteOpenHarness) lastCfg() transport.SSHConfig {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.last
}

func newRemoteOpenHarness(t *testing.T, a *App, dir string) *remoteOpenHarness {
	t.Helper()
	for _, sub := range []string{"sub/inner", "other"} {
		if err := os.MkdirAll(filepath.Join(dir, filepath.FromSlash(sub)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "root.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := &remoteOpenHarness{dir: dir, target: filepath.ToSlash(filepath.Join(dir, "sub"))}
	a.dialTransport = h.dial
	return h
}

func connectRemoteOpenApp(t *testing.T, a *App, tt *ui.Tester, h *remoteOpenHarness, password string) {
	t.Helper()
	tt.Advance(100 * time.Millisecond)
	a.dialPanelSSH(transport.SSHConfig{Host: "rumian", User: "wuren", Password: password, Root: h.dir}, "rumian")
	waitRemoteState(t, tt, a, remoteStateConnected)
	if h.dials.Load() != 1 {
		t.Fatalf("dials after connect = %d, want 1", h.dials.Load())
	}
}

func waitRemoteBrowse(t *testing.T, tt *ui.Tester, a *App, wantPath, wantEntry string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		tt.Advance(50 * time.Millisecond)
		if a.remoteBrowseOpen.Peek() && a.remoteBrowsePath.Peek() == wantPath &&
			!a.remoteBrowseLoading.Peek() && a.remoteBrowseErr.Peek() == "" {
			for _, e := range a.remoteBrowseEntries.Peek() {
				if e.Name == wantEntry {
					return
				}
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("remote browser never reached %q with %q: open=%v path=%q entries=%v err=%q texts=%q",
		wantPath, wantEntry, a.remoteBrowseOpen.Peek(), a.remoteBrowsePath.Peek(),
		a.remoteBrowseEntries.Peek(), a.remoteBrowseErr.Peek(), tt.Texts())
}

func waitForRemoteOpen(t *testing.T, tt *ui.Tester, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		tt.Advance(50 * time.Millisecond)
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s; texts=%q", what, tt.Texts())
}

// TestOpenFolderDispatchRemote: with a remote session marker the
// title button reads "Open Remote Folder…" and openFolder opens
// the remote browser (never the local dialog). Without a marker
// the title stays "Open Folder…" and the browser stays shut —
// the local branch itself is not invoked here because it would
// raise the native dialog in the tester.
func TestOpenFolderDispatchRemote(t *testing.T) {
	a, dir := newRemoteTestApp(t)
	h := newRemoteOpenHarness(t, a, dir)
	tt := ui.NewTester(a.View, 1280, 800)
	connectRemoteOpenApp(t, a, tt, h, "")

	if !tt.HasText("Open Remote Folder…") {
		t.Fatalf("title button not relabeled for remote session; texts=%q", tt.Texts())
	}
	if cmd, ok := a.commandByID("workbench.action.files.openLocalFolder"); !ok || !strings.Contains(cmd.Title, "Open Local Folder") {
		t.Fatalf("openLocalFolder command missing/mislabeled: %+v ok=%v", cmd, ok)
	}

	a.openFolder()
	tt.Advance(100 * time.Millisecond)
	if !a.remoteBrowseOpen.Peek() {
		t.Fatalf("remote browser did not open; texts=%q", tt.Texts())
	}
	if !tt.HasText("Folder: . (current project root)") {
		t.Fatalf("browser root path line missing; texts=%q", tt.Texts())
	}

	// Fresh app with no remote marker: local title, no browser.
	a2, _ := newRemoteTestApp(t)
	tt2 := ui.NewTester(a2.View, 1280, 800)
	tt2.Advance(100 * time.Millisecond)
	if tt2.HasText("Open Remote Folder…") {
		t.Fatalf("title relabeled without a remote session; texts=%q", tt2.Texts())
	}
	if !tt2.HasText("Open Folder…") {
		t.Fatalf("plain Open Folder title missing; texts=%q", tt2.Texts())
	}
	if a2.remoteBrowseOpen.Peek() {
		t.Fatal("remote browser open without a remote session")
	}
}

// TestRemoteFolderBrowserNavigation: directories only, no ".." at
// the root, ".." back to the root from a subdirectory.
func TestRemoteFolderBrowserNavigation(t *testing.T) {
	a, dir := newRemoteTestApp(t)
	h := newRemoteOpenHarness(t, a, dir)
	tt := ui.NewTester(a.View, 1280, 800)
	connectRemoteOpenApp(t, a, tt, h, "")

	a.openFolder()
	waitRemoteBrowse(t, tt, a, ".", "sub")
	for _, e := range a.remoteBrowseEntries.Peek() {
		if e.Name == "root.txt" {
			t.Fatal("browser listed a file, want directories only")
		}
	}
	if _, ok := tt.Find(".."); ok {
		t.Fatalf("'..' row shown at the root; texts=%q", tt.Texts())
	}

	if err := tt.Click("remoteDir:sub"); err != nil {
		t.Fatalf("sub click: %v; texts=%q", err, tt.Texts())
	}
	waitRemoteBrowse(t, tt, a, "sub", "inner")

	if err := tt.Click("remoteUp"); err != nil {
		t.Fatalf("'..' click: %v; texts=%q", err, tt.Texts())
	}
	waitRemoteBrowse(t, tt, a, ".", "sub")
}

// TestRemoteFolderSwitchRelative: choosing a subdirectory and
// confirming redials with cfg.Root = RootAbs-joined target; the
// project key moves to the new root and the remote marker stays.
func TestRemoteFolderSwitchRelative(t *testing.T) {
	a, dir := newRemoteTestApp(t)
	h := newRemoteOpenHarness(t, a, dir)
	tt := ui.NewTester(a.View, 1280, 800)
	connectRemoteOpenApp(t, a, tt, h, "")

	a.openFolder()
	waitRemoteBrowse(t, tt, a, ".", "sub")
	if err := tt.Click("remoteDir:sub"); err != nil {
		t.Fatalf("sub click: %v; texts=%q", err, tt.Texts())
	}
	waitRemoteBrowse(t, tt, a, "sub", "inner")
	if err := tt.Click("Open This Folder"); err != nil {
		t.Fatalf("open click: %v; texts=%q", err, tt.Texts())
	}
	waitForRemoteOpen(t, tt, "switch dial", func() bool { return h.dials.Load() == 2 })
	waitRemoteState(t, tt, a, remoteStateConnected)

	if got := h.lastCfg().Root; got != h.target {
		t.Fatalf("dial cfg.Root = %q, want %q (RootAbs-joined target)", got, h.target)
	}
	wantKey := "local|" + filepath.Clean(filepath.Join(dir, "sub"))
	if a.projectKey != wantKey {
		t.Fatalf("projectKey = %q, want %q", a.projectKey, wantKey)
	}
	if got := a.remoteHost.Peek(); got != "wuren@rumian" {
		t.Fatalf("remoteHost after switch = %q, want wuren@rumian", got)
	}
	if a.remoteBrowseOpen.Peek() {
		t.Fatal("browser still open after switch")
	}
}

// TestRemoteFolderSwitchAbsolute: a non-empty absolute-path input
// wins over the browsed relative path.
func TestRemoteFolderSwitchAbsolute(t *testing.T) {
	a, dir := newRemoteTestApp(t)
	h := newRemoteOpenHarness(t, a, dir)
	tt := ui.NewTester(a.View, 1280, 800)
	connectRemoteOpenApp(t, a, tt, h, "")

	a.openFolder()
	waitRemoteBrowse(t, tt, a, ".", "sub")
	absTarget := filepath.ToSlash(filepath.Join(dir, "other"))
	a.remoteBrowseAbs.Set(absTarget)
	tt.Advance(50 * time.Millisecond)
	if err := tt.Click("Open This Folder"); err != nil {
		t.Fatalf("open click: %v; texts=%q", err, tt.Texts())
	}
	waitForRemoteOpen(t, tt, "switch dial", func() bool { return h.dials.Load() == 2 })
	waitRemoteState(t, tt, a, remoteStateConnected)

	if got := h.lastCfg().Root; got != absTarget {
		t.Fatalf("dial cfg.Root = %q, want absolute input %q", got, absTarget)
	}
	wantKey := "local|" + filepath.Clean(filepath.Join(dir, "other"))
	if a.projectKey != wantKey {
		t.Fatalf("projectKey = %q, want %q", a.projectKey, wantKey)
	}
}

// TestRemoteFolderSwitchPasswordSession: a password session is
// never silently redialed — no dial, SSH panel opens prefilled
// with the target root, and a toast says the password is needed.
func TestRemoteFolderSwitchPasswordSession(t *testing.T) {
	a, dir := newRemoteTestApp(t)
	h := newRemoteOpenHarness(t, a, dir)
	tt := ui.NewTester(a.View, 1280, 800)
	connectRemoteOpenApp(t, a, tt, h, "secret")
	if !a.remoteHadPassword {
		t.Fatal("remoteHadPassword = false after a password dial")
	}

	a.openFolder()
	waitRemoteBrowse(t, tt, a, ".", "sub")
	if err := tt.Click("remoteDir:sub"); err != nil {
		t.Fatalf("sub click: %v; texts=%q", err, tt.Texts())
	}
	waitRemoteBrowse(t, tt, a, "sub", "inner")
	if err := tt.Click("Open This Folder"); err != nil {
		t.Fatalf("open click: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(150 * time.Millisecond)

	if got := h.dials.Load(); got != 1 {
		t.Fatalf("password switch dialed (dials=%d), want no dial", got)
	}
	if a.remoteBrowseOpen.Peek() {
		t.Fatal("browser still open after password switch")
	}
	if !a.sshOpen.Peek() {
		t.Fatal("SSH panel not opened for password re-entry")
	}
	if got := a.sshRoot.Peek(); got != h.target {
		t.Fatalf("prefilled sshRoot = %q, want target %q", got, h.target)
	}
	if got := a.sshHost.Peek(); got != "rumian" {
		t.Fatalf("prefilled host = %q, want rumian", got)
	}
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "password that is not saved") {
		t.Fatalf("password toast missing; texts=%q", tt.Texts())
	}
}

// TestOpenFolderDisconnectedReconnects: in disconnected state
// openFolder does not open the (dead) browser; it triggers the
// existing reconnect path instead (two-step: browse after).
func TestOpenFolderDisconnectedReconnects(t *testing.T) {
	a, dir := newRemoteTestApp(t)
	h := newRemoteOpenHarness(t, a, dir)
	tt := ui.NewTester(a.View, 1280, 800)
	connectRemoteOpenApp(t, a, tt, h, "")

	a.remoteDisconnect()
	tt.Advance(100 * time.Millisecond)
	if a.remoteState.Peek() != remoteStateDisconnected {
		t.Fatalf("state = %q, want disconnected", a.remoteState.Peek())
	}

	a.openFolder()
	if a.remoteBrowseOpen.Peek() {
		t.Fatal("browser opened over a disconnected session")
	}
	waitForRemoteOpen(t, tt, "reconnect dial", func() bool { return h.dials.Load() == 2 })
	waitRemoteState(t, tt, a, remoteStateConnected)
	if a.remoteBrowseOpen.Peek() {
		t.Fatal("browser auto-opened after reconnect, want two-step (user clicks again)")
	}
	if got := a.remoteHost.Peek(); got != "wuren@rumian" {
		t.Fatalf("remoteHost after reconnect = %q, want wuren@rumian", got)
	}
}

// TestRemoteFolderBrowserBoundedAndSorted: with many directories
// (incl. a hidden one) the action row stays inside the window
// (bounded scroll list — the old unbounded column pushed
// Open/Cancel below the window edge), entries are sorted
// visible-first alphabetical with hidden dirs last, and Esc
// closes the browser from anywhere.
func TestRemoteFolderBrowserBoundedAndSorted(t *testing.T) {
	a, dir := newRemoteTestApp(t)
	h := newRemoteOpenHarness(t, a, dir)
	tt := ui.NewTester(a.View, 1280, 800)
	connectRemoteOpenApp(t, a, tt, h, "")
	for _, sub := range []string{"zeta", "Alpha", ".hiddenDir"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 30; i++ {
		if err := os.MkdirAll(filepath.Join(dir, fmt.Sprintf("d%02d", i)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	a.openFolder()
	waitRemoteBrowse(t, tt, a, ".", "sub")

	entries := a.remoteBrowseEntries.Peek()
	if len(entries) < 30 {
		t.Fatalf("entries = %d, want 30+", len(entries))
	}
	if entries[0].Name != "Alpha" {
		t.Fatalf("first entry = %q, want Alpha (visible alphabetical first)", entries[0].Name)
	}
	if last := entries[len(entries)-1].Name; last != ".hiddenDir" {
		t.Fatalf("last entry = %q, want .hiddenDir (hidden dirs last)", last)
	}
	rect, ok := tt.Find("Open This Folder")
	if !ok {
		t.Fatalf("Open This Folder not found; texts=%q", tt.Texts())
	}
	if rect.Y+rect.H > 800 {
		t.Fatalf("Open This Folder rect %+v overflows the 800px window (unbounded list)", rect)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(150 * time.Millisecond)
	if a.remoteBrowseOpen.Peek() {
		t.Fatal("Esc did not close the remote browser")
	}
}

// TestRemoteFolderBrowserLocalReturn: the way back to the local
// host is visible in the title bar during a remote session
// (user-directed placement: top panel only, not duplicated in
// the browser footer) — previously it existed only as a command.
func TestRemoteFolderBrowserLocalReturn(t *testing.T) {
	a, dir := newRemoteTestApp(t)
	h := newRemoteOpenHarness(t, a, dir)
	tt := ui.NewTester(a.View, 1280, 800)
	connectRemoteOpenApp(t, a, tt, h, "")
	if !tt.HasText("Open Local Folder…") {
		t.Fatalf("title-bar local return missing in remote session; texts=%q", tt.Texts())
	}
	a.openFolder()
	waitRemoteBrowse(t, tt, a, ".", "sub")
	if !tt.HasText("Open Local Folder…") {
		t.Fatalf("title-bar local return missing while browser open; texts=%q", tt.Texts())
	}
}
