package app

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/transport"
)

// TestSSHRecentHostsFillForm: the panel lists up to 5 SSH recents
// under Host; clicking one fills the form fields only (no dial).
func TestSSHRecentHostsFillForm(t *testing.T) {
	a := newPanelTestApp(t)
	a.settings.Recent = []RecentProject{
		{Kind: "local", Path: "C:\\proj"},
		{Kind: "ssh", Host: "rumian", User: "wuren", Port: 2222, Key: "C:\\keys\\rumian", Root: "/home/wuren/proj"},
		{Kind: "ssh", Host: "plain.example.com", User: "", Port: 22, Root: "/srv/code"},
		{Kind: "ssh", Host: "h3", User: "u3", Port: 0, Root: ""},
		{Kind: "ssh", Host: "h4", User: "u4", Port: 22, Root: "/r4"},
		{Kind: "ssh", Host: "h5", User: "u5", Port: 22, Root: "/r5"},
		{Kind: "ssh", Host: "h6-overflow", User: "u6", Port: 22, Root: "/r6"},
	}
	a.sshOpen.Set(true)
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(100 * time.Millisecond)

	label := sshRecentLabel(a.settings.Recent[1])
	if label != "wuren@rumian:2222  /home/wuren/proj" {
		t.Fatalf("recent label = %q", label)
	}
	if _, ok := tt.Find(label); !ok {
		t.Fatalf("recent row %q not rendered; texts=%q", label, tt.Texts())
	}
	if _, ok := tt.Find(sshRecentLabel(a.settings.Recent[2])); !ok {
		t.Fatalf("second recent row missing; texts=%q", tt.Texts())
	}
	if _, ok := tt.Find("u6@h6-overflow  /r6"); ok {
		t.Fatal("sixth SSH recent rendered, want cap of 5")
	}
	if err := tt.Click(label); err != nil {
		t.Fatalf("recent row click: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(50 * time.Millisecond)
	if got := a.sshHost.Peek(); got != "rumian" {
		t.Errorf("host after fill = %q, want rumian", got)
	}
	if got := a.sshUser.Peek(); got != "wuren" {
		t.Errorf("user after fill = %q, want wuren", got)
	}
	if got := a.sshPort.Peek(); got != "2222" {
		t.Errorf("port after fill = %q, want 2222", got)
	}
	if got := a.sshKey.Peek(); got != `C:\keys\rumian` {
		t.Errorf("key after fill = %q", got)
	}
	if got := a.sshRoot.Peek(); got != "/home/wuren/proj" {
		t.Errorf("root after fill = %q, want /home/wuren/proj", got)
	}
	if _, ok := tt.Find("Identity file"); !ok {
		t.Errorf("recent pick did not land in form state; texts=%q", tt.Texts())
	}
	if a.sshConnecting.Peek() || a.remoteState.Peek() != "" {
		t.Errorf("fill started a dial: connecting=%v state=%q", a.sshConnecting.Peek(), a.remoteState.Peek())
	}
}

// TestSSHRecentHostsHiddenWithoutProfiles: no SSH recents -> no section.
func TestSSHRecentHostsHiddenWithoutProfiles(t *testing.T) {
	a := newPanelTestApp(t)
	a.settings.Recent = []RecentProject{{Kind: "local", Path: "C:\\proj"}}
	a.sshOpen.Set(true)
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(100 * time.Millisecond)
	if _, ok := tt.Find("Recent hosts"); ok {
		t.Fatalf("Recent hosts section rendered with no SSH profiles; texts=%q", tt.Texts())
	}
}

// TestSSHPanelEnterSubmits: Enter in a form field runs connectSSH.
func TestSSHPanelEnterSubmits(t *testing.T) {
	a := newPanelTestApp(t)
	dir := t.TempDir()
	var dials atomic.Int32
	a.dialTransport = func(cfg transport.SSHConfig) (transport.Transport, error) {
		dials.Add(1)
		return transport.NewLocal(dir)
	}
	a.sshHost.Set("enterhost")
	a.sshOpen.Set(true)
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(100 * time.Millisecond)

	rect, ok := tt.Find("Host")
	if !ok {
		t.Fatalf("Host label not found; texts=%q", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: rect.X + 160, Y: rect.Y + rect.H/2})
	tt.Advance(50 * time.Millisecond)
	tt.Key(0, ui.KeyEnter)
	waitRemoteState(t, tt, a, remoteStateConnected)
	if dials.Load() != 1 {
		t.Fatalf("dials = %d, want 1 (Enter must submit once)", dials.Load())
	}
	if a.sshOpen.Peek() {
		t.Fatal("SSH panel still open after Enter-submitted connect")
	}
}

// TestSSHPanelCancelInflightDial: a dial blocked on ctx.Done is
// truly cancelled; the panel and fields survive, state returns to
// the pre-dial "" (no session -> no disconnect banner), and the
// retained password copy is dropped.
func TestSSHPanelCancelInflightDial(t *testing.T) {
	a := newPanelTestApp(t)
	started := make(chan struct{})
	var once atomic.Bool
	a.dialTransportCtx = func(ctx context.Context, cfg transport.SSHConfig) (transport.Transport, error) {
		if once.CompareAndSwap(false, true) {
			close(started)
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	a.sshHost.Set("slowhost")
	a.sshUser.Set("someuser")
	a.sshPass.Set("secret")
	a.sshOpen.Set(true)
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(100 * time.Millisecond)

	if err := tt.Click("Connect"); err != nil {
		t.Fatalf("Connect click: %v; texts=%q", err, tt.Texts())
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("fake dial never started")
	}
	tt.Advance(100 * time.Millisecond)
	if !a.sshConnecting.Peek() {
		t.Fatal("sshConnecting = false while dial blocked")
	}
	if _, ok := tt.Find("Connecting…"); !ok {
		t.Fatalf("Connecting… state not shown; texts=%q", tt.Texts())
	}
	if _, ok := tt.Find("Cancel"); !ok {
		t.Fatalf("Cancel button missing while connecting; texts=%q", tt.Texts())
	}
	if err := tt.Click("Cancel"); err != nil {
		t.Fatalf("Cancel click: %v; texts=%q", err, tt.Texts())
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && a.sshConnecting.Peek() {
		time.Sleep(10 * time.Millisecond)
		tt.Advance(50 * time.Millisecond)
	}
	if a.sshConnecting.Peek() {
		t.Fatal("dial still connecting after Cancel")
	}
	if got := a.remoteState.Peek(); got != "" {
		t.Errorf("remoteState after cancel = %q, want empty (no session)", got)
	}
	if a.remoteBannerVisible() {
		t.Error("disconnect banner visible after a cancelled first connect")
	}
	if !a.sshOpen.Peek() {
		t.Error("SSH panel closed after cancel, want it retained for retry")
	}
	if got := a.sshHost.Peek(); got != "slowhost" {
		t.Errorf("host field after cancel = %q, want preserved slowhost", got)
	}
	if got := a.sshPendingCfg.Password; got != "" {
		t.Errorf("retained dial copy still holds password %q after cancel", got)
	}
}

// TestSSHFolderBrowserUseThisFolder: Browse dials a temporary
// transport from the form, lists directories, navigates, and
// "Use this folder" writes the relative path back into Remote
// folder and closes the browser transport.
func TestSSHFolderBrowserUseThisFolder(t *testing.T) {
	a := newPanelTestApp(t)
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "sub", "inner"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "root.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.dialTransport = func(cfg transport.SSHConfig) (transport.Transport, error) {
		return transport.NewLocal(dir)
	}
	a.sshHost.Set("browsehost")
	a.sshRoot.Set(".")
	a.sshOpen.Set(true)
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(100 * time.Millisecond)

	a.openSSHBrowser()
	waitBrowse := func(wantPath string, wantEntry string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			tt.Advance(50 * time.Millisecond)
			if a.sshBrowsePath.Peek() == wantPath && !a.sshBrowseLoading.Peek() && a.sshBrowseErr.Peek() == "" {
				for _, e := range a.sshBrowseEntries.Peek() {
					if e.Name == wantEntry {
						return
					}
				}
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("browser never reached %q with %q: path=%q entries=%v err=%q texts=%q",
			wantPath, wantEntry, a.sshBrowsePath.Peek(), a.sshBrowseEntries.Peek(), a.sshBrowseErr.Peek(), tt.Texts())
	}
	waitBrowse(".", "sub")
	for _, e := range a.sshBrowseEntries.Peek() {
		if e.Name == "root.txt" {
			t.Fatal("browser listed a file, want directories only")
		}
	}
	if err := tt.Click("sub"); err != nil {
		t.Fatalf("sub click: %v; texts=%q", err, tt.Texts())
	}
	waitBrowse("sub", "inner")
	if err := tt.Click("Use this folder"); err != nil {
		t.Fatalf("Use this folder click: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(50 * time.Millisecond)
	if got := a.sshRoot.Peek(); got != "sub" {
		t.Errorf("root after Use this folder = %q, want sub", got)
	}
	if a.sshBrowseOpen.Peek() || a.sshBrowseTransport != nil {
		t.Errorf("browser still open (open=%v transport=%v), want closed and transport released",
			a.sshBrowseOpen.Peek(), a.sshBrowseTransport != nil)
	}
}

// TestSSHFolderBrowserDialErrorInline: a failed browse dial shows
// the error inside the browser area (no toast storm, panel stays).
func TestSSHFolderBrowserDialErrorInline(t *testing.T) {
	a := newPanelTestApp(t)
	a.dialTransport = func(cfg transport.SSHConfig) (transport.Transport, error) {
		return nil, context.DeadlineExceeded
	}
	a.sshHost.Set("badhost")
	a.sshRoot.Set(".")
	a.sshOpen.Set(true)
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(100 * time.Millisecond)

	a.openSSHBrowser()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && a.sshBrowseErr.Peek() == "" {
		tt.Advance(50 * time.Millisecond)
		time.Sleep(10 * time.Millisecond)
	}
	if a.sshBrowseErr.Peek() == "" {
		t.Fatalf("browse error never surfaced inline; texts=%q", tt.Texts())
	}
	tt.Advance(50 * time.Millisecond)
	if !tt.HasText(a.sshBrowseErr.Peek()) {
		t.Fatalf("browse error %q not rendered; texts=%q", a.sshBrowseErr.Peek(), tt.Texts())
	}
	if !a.sshOpen.Peek() {
		t.Error("SSH panel closed after browse dial failure")
	}
	a.closeSSHPanel()
}

// TestSSHBrowseWrittenPath pins the write-back rule: relative
// typed roots take the browsed relative path; absolute/~ bases join.
func TestSSHBrowseWrittenPath(t *testing.T) {
	cases := []struct{ base, rel, want string }{
		{".", "sub", "sub"},
		{"", "sub", "sub"},
		{".", ".", "."},
		{"", ".", "."},
		{"/home/u/proj", "sub", "/home/u/proj/sub"},
		{"~/proj", "sub", "~/proj/sub"},
		{"/home/u/proj", ".", "/home/u/proj"},
	}
	for _, c := range cases {
		if got := sshBrowseWrittenPath(c.base, c.rel); got != c.want {
			t.Errorf("sshBrowseWrittenPath(%q,%q) = %q, want %q", c.base, c.rel, got, c.want)
		}
	}
}

// connectFakeRemote puts a on a connected fake remote project.
func connectFakeRemote(t *testing.T, a *App, dir string, tt *ui.Tester) {
	t.Helper()
	a.dialTransport = func(cfg transport.SSHConfig) (transport.Transport, error) {
		return transport.NewLocal(dir)
	}
	a.dialPanelSSH(transport.SSHConfig{Host: "rumian", User: "wuren", Root: dir}, "rumian")
	waitRemoteState(t, tt, a, remoteStateConnected)
}

// TestCloseRemoteReturnsToWelcome: Close Remote tears the project
// down to the welcome page, clears Last (no auto-redial) and keeps
// the SSH Recent profile.
func TestCloseRemoteReturnsToWelcome(t *testing.T) {
	a, dir := newRemoteTestApp(t)
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(100 * time.Millisecond)
	connectFakeRemote(t, a, dir, tt)
	a.openRel("a.txt", nil, false)
	tt.Advance(50 * time.Millisecond)
	if a.settings.Last == nil || a.settings.Last.Kind != "ssh" {
		t.Fatalf("Last after connect = %+v, want ssh profile", a.settings.Last)
	}

	cmd, ok := a.commandByID("workbench.action.remote.closeRemote")
	if !ok {
		t.Fatal("workbench.action.remote.closeRemote not registered")
	}
	if cmd.Title != "Remote: Close Remote Window" || cmd.DefaultKey != 0 || cmd.KeybindingText() != "" {
		t.Fatalf("closeRemote command = %+v, want title Remote: Close Remote Window, no keybinding", cmd)
	}
	cmd.Run()
	tt.Advance(100 * time.Millisecond)

	if a.hasProject.Peek() {
		t.Error("hasProject = true after Close Remote")
	}
	if got := a.remoteHost.Peek(); got != "" {
		t.Errorf("remoteHost = %q, want empty", got)
	}
	if got := a.remoteState.Peek(); got != "" {
		t.Errorf("remoteState = %q, want empty", got)
	}
	if got := a.projectName.Peek(); got != "" {
		t.Errorf("projectName = %q, want empty", got)
	}
	if got := a.activeRel.Peek(); got != "" {
		t.Errorf("activeRel = %q, want empty", got)
	}
	if len(a.tabs.Peek()) != 0 {
		t.Errorf("tabs = %d, want 0", len(a.tabs.Peek()))
	}
	if a.bufs != nil {
		t.Error("bufs non-nil after Close Remote")
	}
	if a.proj != nil {
		t.Error("proj non-nil after Close Remote")
	}
	if got := a.serverText.Peek(); got != "" {
		t.Errorf("serverText = %q, want empty", got)
	}
	if a.settings.Last != nil {
		t.Errorf("settings.Last = %+v after Close Remote, want nil", a.settings.Last)
	}
	foundSSH := false
	for _, r := range a.settings.Recent {
		if r.Kind == "ssh" && r.Host == "rumian" {
			foundSSH = true
		}
	}
	if !foundSSH {
		t.Error("SSH Recent profile lost on Close Remote, want it kept for reconnect")
	}
	if !tt.HasText("Open a folder to get started") {
		t.Errorf("welcome page not visible after Close Remote; texts=%q", tt.Texts())
	}
	if !tt.HasText("No project open.") {
		t.Errorf("sidebar empty state missing; texts=%q", tt.Texts())
	}
	if a.remoteBannerVisible() {
		t.Error("disconnect banner visible after Close Remote")
	}
}

// TestCloseRemoteDirtyConfirmCancel: with dirty buffers, declining
// the confirm keeps the remote project untouched; accepting closes.
func TestCloseRemoteDirtyConfirmCancel(t *testing.T) {
	a, dir := newRemoteTestApp(t)
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(100 * time.Millisecond)
	connectFakeRemote(t, a, dir, tt)
	a.openRel("a.txt", nil, false)
	d, ok := a.bufs.Get("a.txt")
	if !ok {
		t.Fatal("a.txt not open")
	}
	d.Buffer.Set("draft")
	if !d.Buffer.Modified() {
		t.Fatal("buffer not modified")
	}

	var gotMsg, gotLabel string
	allow := false
	a.confirmDialog = func(msg, label string) bool {
		gotMsg, gotLabel = msg, label
		return allow
	}
	a.clearRemoteProject()
	tt.Advance(50 * time.Millisecond)
	if gotLabel != "Close Remote" {
		t.Errorf("confirm label = %q, want Close Remote", gotLabel)
	}
	if gotMsg == "" {
		t.Error("confirm message empty")
	}
	if !a.hasProject.Peek() || a.remoteHost.Peek() != "wuren@rumian" {
		t.Fatalf("project closed despite declined confirm: hasProject=%v host=%q",
			a.hasProject.Peek(), a.remoteHost.Peek())
	}
	if _, ok := a.bufs.Get("a.txt"); !ok {
		t.Fatal("dirty doc lost despite declined confirm")
	}

	allow = true
	a.clearRemoteProject()
	tt.Advance(50 * time.Millisecond)
	if a.hasProject.Peek() || a.remoteHost.Peek() != "" {
		t.Fatalf("project still open after accepted confirm: hasProject=%v host=%q",
			a.hasProject.Peek(), a.remoteHost.Peek())
	}
}

// TestCloseRemoteNoSession: without a remote session the command
// toasts and changes nothing.
func TestCloseRemoteNoSession(t *testing.T) {
	a := newPanelTestApp(t)
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(50 * time.Millisecond)
	a.clearRemoteProject()
	tt.Advance(50 * time.Millisecond)
	if a.hasProject.Peek() {
		t.Error("hasProject became true with no session to close")
	}
	if a.remoteHost.Peek() != "" {
		t.Errorf("remoteHost = %q, want empty", a.remoteHost.Peek())
	}
}
