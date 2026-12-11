package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Batch33 W1 (T-0081) regression tests: window-close persistence,
// parked-bundle dirty scan, skeleton guards, second-instance routing,
// delete capture/recycle gating, transient-panel close on switch.

// Fix 1: closing a window (removeEntry -> disposeForClose) must
// preserve OpenProjects/ActiveProject and flush the pending
// debounced session/settings save instead of writing an empty
// project list and dropping the timer.
func TestWindowClosePreservesOpenProjectsAndFlushes(t *testing.T) {
	p := tempSettingsFile(t)
	a, tt := newBundleTesterApp(t, 1200)
	dirA := bundleProjDir(t, "alpha", map[string]string{"a.txt": "a\n"})
	dirB := bundleProjDir(t, "beta", map[string]string{"b.txt": "b\n"})

	bA := openBundleDir(t, a, dirA)
	da := a.openRel("a.txt", nil, false)
	if da == nil {
		t.Fatal("a.txt did not open")
	}
	da.Buffer.Set("dirty a\n")

	// Switch to B (A parks with its dirty doc).
	a.postRun(func() { openBundleDir(t, a, dirB) })
	tt.Advance(100 * time.Millisecond)
	bB := a.activeBundle
	if bB == nil || bB == bA {
		t.Fatal("B did not become the active bundle")
	}
	db := a.openRel("b.txt", nil, false)
	if db == nil {
		t.Fatal("b.txt did not open")
	}
	// Pending debounced write that a bare stopSettingsWatch would drop.
	a.settings.EditorFontSize = 20
	a.saveSettingsSoon()
	if !a.hub.hasPendingSave(a) {
		t.Fatal("saveSettingsSoon left no pending timer to flush")
	}
	if len(a.settings.OpenProjects) != 2 {
		t.Fatalf("precondition: in-memory OpenProjects = %v, want 2 entries", a.settings.OpenProjects)
	}

	o := a.Orchestrator()
	e := o.ensureRegistered(a)
	if !o.removeEntry(e.id) {
		t.Fatal("removeEntry = false")
	}
	if len(a.bundles) != 0 || a.bufs != nil || a.proj != nil || a.lspm != nil {
		t.Fatalf("post-close state not disposed: bundles=%d bufs=%v proj=%v lspm=%v",
			len(a.bundles), a.bufs != nil, a.proj != nil, a.lspm != nil)
	}
	if a.hub.hasPendingSave(a) {
		t.Fatal("save timer not drained on close")
	}

	got := loadSettings(p)
	if len(got.OpenProjects) != 2 {
		t.Fatalf("persisted OpenProjects = %v, want both projects preserved", got.OpenProjects)
	}
	if got.ActiveProject != bB.key {
		t.Fatalf("persisted ActiveProject = %q, want %q (B)", got.ActiveProject, bB.key)
	}
	if got.EditorFontSize != 20 {
		t.Fatalf("pending pref flush lost: EditorFontSize = %d, want 20", got.EditorFontSize)
	}
	ses, ok := got.Sessions[bB.key]
	if !ok || !strings.Contains(strings.Join(ses.OpenFiles, ","), "b.txt") {
		t.Fatalf("active session not flushed synchronously: %+v", got.Sessions[bB.key])
	}
}

// Fix 2: dirtyDocs scans parked bundles, deduped by Doc pointer, so
// confirmQuit/confirmAllQuit prompt for a parked project's edits.
func TestDirtyDocsScansParkedBundles(t *testing.T) {
	a, tt := newBundleTesterApp(t, 1200)
	dirA := bundleProjDir(t, "alpha", map[string]string{"a.txt": "a\n"})
	dirB := bundleProjDir(t, "beta", map[string]string{"b.txt": "b\n"})

	openBundleDir(t, a, dirA)
	da := a.openRel("a.txt", nil, false)
	if da == nil {
		t.Fatal("a.txt did not open")
	}
	da.Buffer.Set("dirty a\n")

	a.postRun(func() { openBundleDir(t, a, dirB) })
	tt.Advance(100 * time.Millisecond)
	// B is active and clean; the only dirty doc lives in parked A.
	dirty := a.dirtyDocs()
	if len(dirty) != 1 || dirty[0] != da {
		t.Fatalf("dirtyDocs = %v, want exactly the parked A doc", dirty)
	}

	// confirmQuit must prompt for the parked doc (previously: 0 prompts).
	var asked []string
	a.confirmDialog = func(msg, _ string) bool { asked = append(asked, msg); return true }
	if !a.confirmQuit() {
		t.Fatal("confirmQuit = false, want true (parked doc discarded)")
	}
	if len(asked) != 1 || !strings.Contains(asked[0], "a.txt") {
		t.Fatalf("confirmQuit dialogs = %v, want one for a.txt", asked)
	}
	// A cancel on the parked doc must abort the quit.
	a.confirmDialog = func(string, string) bool { return false }
	if a.confirmQuit() {
		t.Fatal("confirmQuit = true, want false (parked doc cancel aborts)")
	}

	// Dedup: dirtying the active doc adds it once, never twice.
	db := a.openRel("b.txt", nil, false)
	if db == nil {
		t.Fatal("b.txt did not open")
	}
	db.Buffer.Set("dirty b\n")
	dirty = a.dirtyDocs()
	if len(dirty) != 2 {
		t.Fatalf("dirtyDocs = %d docs, want 2 (active + parked, deduped)", len(dirty))
	}
	counts := map[string]int{}
	for _, d := range dirty {
		counts[d.Rel]++
	}
	if counts["a.txt"] != 1 || counts["b.txt"] != 1 {
		t.Fatalf("dirtyDocs rels = %v, want a.txt and b.txt exactly once", counts)
	}

	// confirmAllQuit inherits the scan: a parked-doc cancel aborts all-quit.
	o := newWindowOrchestrator()
	o.ensureRegistered(a)
	a.confirmDialog = func(string, string) bool { return false }
	if o.confirmAllQuit() {
		t.Fatal("confirmAllQuit = true, want false (parked dirty doc cancels)")
	}
}

// Fix 3: a skeleton window must never rewrite OpenProjects/
// ActiveProject or Recent/Last.
func TestSkeletonGuardsOpenProjectsAndRecent(t *testing.T) {
	tempSettingsFile(t)
	a := New()
	closeAppOnCleanup(t, a)
	a.skeletonWindow = true
	keep := RecentProject{Kind: "local", Path: "/keep/proj"}
	a.settings.OpenProjects = []RecentProject{keep}
	a.settings.ActiveProject = "local|/keep/proj"
	a.settings.Recent = []RecentProject{keep}
	a.settings.Last = &keep
	// A resident bundle exists but persistence must still not move:
	// recordOpenProjects would otherwise fold the (empty) bundle list.
	a.recordOpenProjects()
	if len(a.settings.OpenProjects) != 1 || a.settings.OpenProjects[0].Path != "/keep/proj" {
		t.Fatalf("skeleton recordOpenProjects rewrote OpenProjects: %v", a.settings.OpenProjects)
	}
	if a.settings.ActiveProject != "local|/keep/proj" {
		t.Fatalf("skeleton recordOpenProjects rewrote ActiveProject: %q", a.settings.ActiveProject)
	}
	a.recordRecent(RecentProject{Kind: "local", Path: "/other/proj"})
	if len(a.settings.Recent) != 1 || a.settings.Recent[0].Path != "/keep/proj" {
		t.Fatalf("skeleton recordRecent rewrote Recent: %v", a.settings.Recent)
	}
	if a.settings.Last == nil || a.settings.Last.Path != "/keep/proj" {
		t.Fatalf("skeleton recordRecent rewrote Last: %+v", a.settings.Last)
	}

	// Control: without the skeleton flag the same calls persist.
	a.skeletonWindow = false
	a.recordRecent(RecentProject{Kind: "local", Path: "/other/proj"})
	if len(a.settings.Recent) == 0 || a.settings.Recent[0].Path != "/other/proj" {
		t.Fatalf("non-skeleton recordRecent did not persist: %v", a.settings.Recent)
	}
}

// Fix 4: ActiveOrSelf routes to the active live window's App after
// the first window closed; focusActive is false headless (main then
// falls back to focusFirstWindow).
func TestActiveOrSelfAfterFirstWindowCloses(t *testing.T) {
	tempSettingsFile(t)
	a1 := New()
	closeAppOnCleanup(t, a1)
	o := a1.Orchestrator()
	e1 := o.ensureRegistered(a1)
	if got := a1.ActiveOrSelf(); got != a1 {
		t.Fatal("ActiveOrSelf before any second window must be a1")
	}

	e2 := o.openWindow(a1)
	if e2 == nil || e2.app == a1 {
		t.Fatal("openWindow did not mint a second App")
	}
	closeAppOnCleanup(t, e2.app)
	if got := a1.ActiveOrSelf(); got != e2.app {
		t.Fatal("ActiveOrSelf with Window 2 active must return Window 2's App")
	}
	if a1.FocusActiveWindow() {
		t.Fatal("FocusActiveWindow headless = true, want false (fallback needed)")
	}

	// Close Window 1 while Window 2 is active: routing must not
	// land in the disposed Window 1 App.
	o.activate(e2.id)
	if !o.removeEntry(e1.id) {
		t.Fatal("removeEntry(first) = false")
	}
	if got := a1.ActiveOrSelf(); got != e2.app {
		t.Fatal("ActiveOrSelf after first window closed must return the live Window 2 App")
	}
	if o.entryForApp(a1) != nil {
		t.Fatal("closed first window still registered")
	}
}

// Fix 5a: performDeleteCaptured deletes through the CAPTURED
// transport (same rel in both projects: only the origin project's
// copy goes), and its postRun is inert after a project switch.
func TestPerformDeleteCapturedTransportAndPostRunGuard(t *testing.T) {
	a, tt := newBundleTesterApp(t, 1200)
	dirA := bundleProjDir(t, "alpha", map[string]string{"victim.txt": "a\n", "keep.txt": "k\n"})
	dirB := bundleProjDir(t, "beta", map[string]string{"victim.txt": "b\n"})

	bA := openBundleDir(t, a, dirA)
	tA := a.proj.T
	// Capture exactly as deleteNode does on the UI thread.
	capturedT, capturedB := tA, bA

	// Switch to B before the background delete lands.
	a.postRun(func() { openBundleDir(t, a, dirB) })
	tt.Advance(100 * time.Millisecond)
	if a.activeBundle == bA {
		t.Fatal("B did not become active")
	}

	var toasts []string
	a.toast = func(msg string) { toasts = append(toasts, msg) }

	// Delete a MISSING file through the captured A transport: the
	// error toast must be swallowed by the bundle guard, not shown
	// against project B.
	a.performDeleteCaptured(capturedT, capturedB, "missing.txt", false, true, false)
	tt.Advance(100 * time.Millisecond)
	if len(toasts) != 0 {
		t.Fatalf("inactive-bundle postRun toasted %v, want the guard to swallow it", toasts)
	}

	// Delete victim.txt through captured A: A's copy goes, B's stays.
	a.performDeleteCaptured(capturedT, capturedB, "victim.txt", false, true, false)
	tt.Advance(100 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(dirA, "victim.txt")); !os.IsNotExist(err) {
		t.Fatalf("origin project copy stat err = %v, want deleted", err)
	}
	if _, err := os.Stat(filepath.Join(dirB, "victim.txt")); err != nil {
		t.Fatalf("new project copy must survive a captured delete: %v", err)
	}
}

// Fix 5b: recycle support is Windows-local only; with
// canRecycle=false the recycle seam is never attempted and the
// delete is permanent.
func TestSupportsRecycleBinMatrixAndPermanentDelete(t *testing.T) {
	if !supportsRecycleBinOn(true, "windows") {
		t.Error("supportsRecycleBinOn(local, windows) = false, want true")
	}
	if supportsRecycleBinOn(true, "linux") || supportsRecycleBinOn(true, "darwin") {
		t.Error("supportsRecycleBinOn(local, non-windows) = true, want false")
	}
	if supportsRecycleBinOn(false, "windows") {
		t.Error("supportsRecycleBinOn(remote, windows) = true, want false")
	}

	a, tt := newBundleTesterApp(t, 1200)
	dir := bundleProjDir(t, "alpha", map[string]string{"gone.txt": "x\n"})
	openBundleDir(t, a, dir)
	orig := recycleBin
	t.Cleanup(func() { recycleBin = orig })
	calls := 0
	recycleBin = func(string, bool) error { calls++; return nil }

	a.performDeleteCaptured(a.proj.T, a.activeBundle, "gone.txt", false, true, false)
	tt.Advance(100 * time.Millisecond)
	if calls != 0 {
		t.Fatalf("recycleBin attempted %d times with canRecycle=false, want 0", calls)
	}
	if _, err := os.Stat(filepath.Join(dir, "gone.txt")); !os.IsNotExist(err) {
		t.Fatalf("permanent delete stat err = %v, want gone", err)
	}
}

// Fix 6: parkBundle and resetToWelcome close the transient
// prompt/rename panels so they can never execute against the next
// project; resetToWelcome also drops the Markdown preview toggle.
func TestParkAndResetCloseTransientPrompts(t *testing.T) {
	a, tt := newBundleTesterApp(t, 1200)
	dirA := bundleProjDir(t, "alpha", map[string]string{"a.txt": "a\n"})
	dirB := bundleProjDir(t, "beta", map[string]string{"b.txt": "b\n"})
	openBundleDir(t, a, dirA)
	doc := a.openRel("a.txt", nil, false)
	if doc == nil {
		t.Fatal("a.txt did not open")
	}

	openTransients := func() {
		a.promptOpen.Set(true)
		a.promptDone = func(string) {}
		a.renameOpen.Set(true)
		a.renameDoc = doc
	}
	assertClosed := func(where string) {
		t.Helper()
		if a.promptOpen.Peek() || a.promptDone != nil {
			t.Errorf("%s: prompt panel still open (open=%v done=%v)", where, a.promptOpen.Peek(), a.promptDone != nil)
		}
		if a.renameOpen.Peek() || a.renameDoc != nil {
			t.Errorf("%s: rename panel still open (open=%v doc=%v)", where, a.renameOpen.Peek(), a.renameDoc != nil)
		}
	}

	openTransients()
	a.postRun(func() { openBundleDir(t, a, dirB) })
	tt.Advance(100 * time.Millisecond)
	if a.activeBundle == nil || a.activeBundle.desc.Path != dirB {
		t.Fatal("B did not become active")
	}
	assertClosed("after park")

	openTransients()
	a.mdPreview.Set(true)
	a.resetToWelcome()
	assertClosed("after resetToWelcome")
	if a.mdPreview.Peek() {
		t.Error("resetToWelcome left the Markdown preview toggled on")
	}
}

// Fix 1 companion: explicit closeBundle still persists (the
// non-persisting teardown is window-close only).
func TestCloseBundleStillPersistsOpenProjects(t *testing.T) {
	p := tempSettingsFile(t)
	a, tt := newBundleTesterApp(t, 1200)
	dirA := bundleProjDir(t, "alpha", map[string]string{"a.txt": "a\n"})
	dirB := bundleProjDir(t, "beta", map[string]string{"b.txt": "b\n"})
	bA := openBundleDir(t, a, dirA)
	a.postRun(func() { openBundleDir(t, a, dirB) })
	tt.Advance(100 * time.Millisecond)
	bB := a.activeBundle

	// Explicitly close parked A: persisted list drops A, keeps B active.
	a.closeBundle(bA)
	got := loadSettings(p)
	if len(got.OpenProjects) != 1 || got.OpenProjects[0].Path != dirB {
		t.Fatalf("after explicit close OpenProjects = %v, want only B", got.OpenProjects)
	}
	if got.ActiveProject != bB.key {
		t.Fatalf("ActiveProject = %q, want B %q", got.ActiveProject, bB.key)
	}
}
