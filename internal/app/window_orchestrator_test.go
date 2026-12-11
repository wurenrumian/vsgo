package app

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// T-0050 A4 tranche 1: two Apps in one process must not share
// mutable state. The former package-level sync.Map registries
// (app-icon signals, settings-panel states) are per-App fields
// now; settings/watcher state was always per-App and stays so —
// this test locks the seam-level independence the orchestrator
// relies on (in-memory faces; the shared settings FILE still
// converges through the A2 merge layer + watcher, by design).
func TestTwoAppInstancesAreIndependent(t *testing.T) {
	tempSettingsFile(t)
	a1 := New()
	closeAppOnCleanup(t, a1)
	a2 := New()
	closeAppOnCleanup(t, a2)

	// Settings face: a pref write on a1 does not move a2's.
	if err := a1.setUserPref("editorFontSize", json.RawMessage("22")); err != nil {
		t.Fatal(err)
	}
	if a1.settings.EditorFontSize != 22 {
		t.Fatalf("a1 EditorFontSize = %d, want 22", a1.settings.EditorFontSize)
	}
	if a2.settings.EditorFontSize == 22 {
		t.Fatal("a2 EditorFontSize moved with a1's pref write")
	}
	a1.stopSettingsWatch()
	a2.stopSettingsWatch() // keep the debounced merge saves out of cleanup races

	// Signals: theme mode is per-App.
	a1.themeMode.Set("dark")
	if a2.themeMode.Peek() == "dark" {
		t.Fatal("a2 themeMode moved with a1's signal write")
	}

	// App-icon signal registry: distinct signals, distinct faces.
	restore := applyAppIconToWindows
	applyAppIconToWindows = func([]byte) {}
	t.Cleanup(func() { applyAppIconToWindows = restore })
	a1.settings.AppIcon = "b2"
	a1.applyAppIcon()
	if a1.appIconSignal() == a2.appIconSignal() {
		t.Fatal("a1 and a2 share one app-icon signal")
	}
	if got := a1.appIconSignal().Peek(); got != "b2" {
		t.Fatalf("a1 icon signal = %q, want b2", got)
	}
	if got := a2.appIconSignal().Peek(); got == "b2" {
		t.Fatal("a2 icon signal moved with a1's applyAppIcon")
	}

	// Settings-panel state: distinct per-App state objects.
	a1.panelState().scope.Set(1)
	if a1.panelState() == a2.panelState() {
		t.Fatal("a1 and a2 share one settings panel state")
	}
	if got := a2.panelState().scope.Peek(); got != 0 {
		t.Fatalf("a2 panel scope = %d, want 0 (untouched)", got)
	}
}

// The orchestrator: the newWindow command mints a second blank App
// in slot main-2 (headless under Tester — no native window), blank
// windows do not restore Last, and closing the entry disposes it
// and re-activates the first.
func TestOrchestratorNewWindowCommand(t *testing.T) {
	tempSettingsFile(t)
	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)

	if !a.runCommandByID("workbench.action.newWindow") {
		t.Fatal("workbench.action.newWindow not in the registry / did not run")
	}
	o := a.Orchestrator()
	if o.len() != 2 {
		t.Fatalf("orchestrator entries = %d, want 2 (main + blank)", o.len())
	}
	e2 := o.entriesSnapshot()[1]
	if e2.app == a {
		t.Fatal("second entry reuses the first window's App")
	}
	if e2.slot != "main-2" || e2.app.slot != "main-2" || e2.app.windowID != 2 {
		t.Fatalf("second entry slot = %q/%q id %d, want main-2/2", e2.slot, e2.app.slot, e2.app.windowID)
	}
	if e2.win != nil {
		t.Fatal("headless Tester entry must not carry a native window")
	}
	if o.active() != e2.app {
		t.Fatal("active window did not move to the new entry")
	}
	// apps()/activate(): the registry view and the explicit active
	// switch (activate also focuses the native window natively;
	// headless it only moves the mark).
	if got := o.apps(); len(got) != 2 || got[0] != a || got[1] != e2.app {
		t.Fatalf("apps() = %v, want [main blank]", got)
	}
	if !o.activate(1) || o.active() != a {
		t.Fatal("activate(1) did not make the main window active")
	}
	if o.activate(999) {
		t.Fatal("activate(999) = true, want false for a missing id")
	}
	o.activate(e2.id)
	closeAppOnCleanup(t, e2.app)
	tt2 := ui.NewTester(e2.app.View, 1200, 800)
	tt2.Advance(200 * time.Millisecond)

	// A blank window stays off until a project is opened: no Last
	// restore and no session writes (see the promotion test).
	e2.app.settings.Last = &RecentProject{Kind: "local", Path: t.TempDir()}
	e2.app.restoreLastProject()
	if e2.app.hasProject.Peek() {
		t.Fatal("blank window restored a project from Last")
	}
	e2.app.projectKey = "local|nowhere"
	e2.app.saveSessionSoon()
	if len(e2.app.settings.Sessions) != 0 {
		t.Fatalf("blank window persisted a session: %v", e2.app.settings.Sessions)
	}
	// Framework window-state keys: main keeps "main", skeletons get
	// unique keys.
	if windowStateKey(1) != "main" || windowStateKey(2) != "main-2" || windowStateKey(2) == windowStateKey(3) {
		t.Fatalf("windowStateKey = %q/%q/%q, want main/main-2/unique",
			windowStateKey(1), windowStateKey(2), windowStateKey(3))
	}

	// Pref writes on the blank window do not move the main App's face.
	if err := e2.app.setUserPref("editorFontSize", json.RawMessage("19")); err != nil {
		t.Fatal(err)
	}
	if a.settings.EditorFontSize == 19 {
		t.Fatal("main App's EditorFontSize moved with the skeleton's pref write")
	}

	// Close: entry drops, watcher/timer disposed, active falls back.
	if !o.closeWindow(e2.id) {
		t.Fatal("closeWindow(second) = false")
	}
	if o.len() != 1 || o.active() != a {
		t.Fatalf("after close: entries=%d active!=main", o.len())
	}
	if e2.app.hub.contains(e2.app) {
		t.Fatal("closed window still registered in hub")
	}
	// Slots are reused: the next window takes the smallest free slot.
	e3 := o.openWindow(a)
	if e3.id != 2 || e3.slot != "main-2" {
		t.Fatalf("third entry id/slot = %d/%q, want 2/main-2 (reused)", e3.id, e3.slot)
	}
	closeAppOnCleanup(t, e3.app)
	o.closeWindow(e3.id)
}

// A blank independent window opens a project directly: sessions
// write under the plain project key (single-window ownership), and
// the process-wide top-level OpenProjects stays main-owned.
func TestSecondaryWindowPromotesOnProjectOpen(t *testing.T) {
	tempSettingsFile(t)
	a := New()
	closeAppOnCleanup(t, a)
	o := a.Orchestrator()
	e := o.openWindow(a)
	na := e.app
	closeAppOnCleanup(t, na)
	if na.slot != "main-2" || na.windowID != 2 {
		t.Fatalf("new window slot/id = %q/%d, want main-2/2", na.slot, na.windowID)
	}

	dir := t.TempDir()
	// Render the clone like a real second window first: this installs
	// the UI post queue so the project's background work cannot race
	// the View mount.
	nt := ui.NewTester(na.View, 1200, 800)
	nt.Advance(150 * time.Millisecond)
	na.openProjectLocal(dir)
	nt.Advance(150 * time.Millisecond)
	if !na.hasProject.Peek() || na.projectKey == "" {
		t.Fatalf("project did not open: hasProject=%v key=%q", na.hasProject.Peek(), na.projectKey)
	}
	wantKey := na.projectKey
	if na.sessionKey != wantKey {
		t.Fatalf("sessionKey = %q, want %q", na.sessionKey, wantKey)
	}
	na.saveSessionSoon()
	if _, ok := na.settings.Sessions[wantKey]; !ok {
		t.Fatalf("no session under %q: %v", wantKey, na.settings.Sessions)
	}
	if na.bufs == nil || na.bufs == a.bufs {
		t.Fatal("secondary window does not have an independent buffer manager")
	}
	o.closeWindow(e.id)
}

// "Move Project to New Window" reopens the project from its session
// snapshot in a fresh App; the source window no longer holds it.
func TestMoveProjectToNewWindowReopensProject(t *testing.T) {
	a, _ := openTreeApp(t)
	if a.activeBundle == nil {
		t.Fatal("precondition: no active bundle")
	}
	key := a.activeBundle.key
	srcBufs := a.bufs
	o := a.Orchestrator()
	o.ensureRegistered(a)
	before := o.len()
	a.moveBundleToNewWindow(a.activeBundle)
	if o.len() != before+1 {
		t.Fatalf("window count = %d, want %d", o.len(), before+1)
	}
	na := o.active()
	if na == a {
		t.Fatal("active window did not move to the new window")
	}
	closeAppOnCleanup(t, na)
	nt := ui.NewTester(na.View, 1200, 800)
	nt.Advance(150 * time.Millisecond)
	if !na.hasProject.Peek() || na.projectKey == "" {
		t.Fatalf("moved project did not open: hasProject=%v key=%q", na.hasProject.Peek(), na.projectKey)
	}
	if na.sessionKey != key {
		t.Fatalf("moved sessionKey = %q, want %q", na.sessionKey, key)
	}
	if na.bufs == nil || na.bufs == srcBufs {
		t.Fatal("moved window shares the source buffer manager")
	}
	if na.slot != "main-2" {
		t.Fatalf("moved window slot = %q, want main-2", na.slot)
	}
	if a.bundleByKey(key) != nil {
		t.Fatal("source window still holds the moved project")
	}
	o.closeWindow(o.activeID)
}

// Exit-confirm aggregation across windows (confirmAllQuit): dirty
// docs in ANY window run the per-document flow and any cancel
// aborts; a fully clean tree with the setting on asks exactly once.
func TestConfirmAllQuitAggregatesAcrossWindows(t *testing.T) {
	a, _ := openTreeApp(t)
	da := a.openRel("README.md", nil, false)
	if da == nil {
		t.Fatal("README.md did not open in a")
	}
	da.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "x"})
	b, _ := openTreeApp(t)
	db := b.openRel("README.md", nil, false)
	if db == nil {
		t.Fatal("README.md did not open in b")
	}
	db.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "y"})

	o := newWindowOrchestrator()
	o.ensureRegistered(a)
	o.ensureRegistered(b)
	var calls []string
	a.confirmDialog = func(msg, ok string) bool {
		calls = append(calls, "a:"+msg)
		return true
	}
	b.confirmDialog = func(msg, ok string) bool {
		calls = append(calls, "b:"+msg)
		return false
	}
	if o.confirmAllQuit() {
		t.Fatal("confirmAllQuit = true, want false (b cancels its dirty doc)")
	}
	if len(calls) != 2 || !strings.Contains(calls[0], "a:") || !strings.Contains(calls[1], "b:") {
		t.Fatalf("dialogs = %v, want one per dirty doc across both windows", calls)
	}
	b.confirmDialog = func(msg, ok string) bool { return true }
	if !o.confirmAllQuit() {
		t.Fatal("confirmAllQuit = false, want true (both dirty docs discarded)")
	}

	// Clean tree everywhere + setting on in one window: exactly one
	// total confirm, asked by the window that asks.
	c := New()
	closeAppOnCleanup(t, c)
	c.settings.ConfirmBeforeQuit = true
	d := New()
	closeAppOnCleanup(t, d)
	o2 := newWindowOrchestrator()
	o2.ensureRegistered(c)
	o2.ensureRegistered(d)
	asked := 0
	c.confirmDialog = func(msg, ok string) bool { asked++; return false }
	d.confirmDialog = func(msg, ok string) bool {
		t.Error("clean window without the setting was asked to confirm")
		return true
	}
	if o2.confirmAllQuit() {
		t.Fatal("confirmAllQuit = true, want false (c cancels the total confirm)")
	}
	if asked != 1 {
		t.Fatalf("total confirm asked %d times, want exactly 1", asked)
	}
}
