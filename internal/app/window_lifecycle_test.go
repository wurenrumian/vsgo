package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"vsgo/internal/transport"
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

// Fix 3 (multi-window): a non-main slot must never rewrite the
// top-level OpenProjects/ActiveProject mirror (that is main's);
// its own projects live in Windows[]. Recent/Last are shared.
func TestSecondarySlotGuardsTopLevelOpenProjects(t *testing.T) {
	file := tempSettingsFile(t)
	a := New()
	closeAppOnCleanup(t, a)
	o := a.Orchestrator()
	e := o.openWindow(a)
	na := e.app
	closeAppOnCleanup(t, na)
	keep := RecentProject{Kind: "local", Path: "/keep/proj"}
	na.bundles = append(na.bundles, &projectBundle{key: "local|/keep/proj", desc: keep})
	na.recordOpenProjects()
	got := loadSettings(file)
	for _, p := range got.OpenProjects {
		if p.Path == "/keep/proj" {
			t.Fatalf("secondary project leaked into top-level OpenProjects: %v", got.OpenProjects)
		}
	}
	w, ok := got.WindowStateByID("main-2")
	if !ok || len(w.OpenProjects) != 1 || w.OpenProjects[0].Path != "/keep/proj" {
		t.Fatalf("main-2 snapshot = %+v ok=%v, want keep project", w, ok)
	}
	// Recent is shared state: any window may fold into it.
	na.recordRecent(RecentProject{Kind: "local", Path: "/other/proj"})
	if len(na.settings.Recent) == 0 || na.settings.Recent[0].Path != "/other/proj" {
		t.Fatalf("secondary recordRecent did not persist shared Recent: %v", na.settings.Recent)
	}
	o.closeWindow(e.id)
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
	a.performDeleteCaptured(context.Background(), capturedT, capturedB, "missing.txt", false, true, false, nil)
	tt.Advance(100 * time.Millisecond)
	if len(toasts) != 0 {
		t.Fatalf("inactive-bundle postRun toasted %v, want the guard to swallow it", toasts)
	}

	// Delete victim.txt through captured A: A's copy goes, B's stays.
	a.performDeleteCaptured(context.Background(), capturedT, capturedB, "victim.txt", false, true, false, nil)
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
	recycleBin = func(context.Context, string, bool) error { calls++; return nil }

	a.performDeleteCaptured(context.Background(), a.proj.T, a.activeBundle, "gone.txt", false, true, false, nil)
	tt.Advance(100 * time.Millisecond)
	if calls != 0 {
		t.Fatalf("recycleBin attempted %d times with canRecycle=false, want 0", calls)
	}
	if _, err := os.Stat(filepath.Join(dir, "gone.txt")); !os.IsNotExist(err) {
		t.Fatalf("permanent delete stat err = %v, want gone", err)
	}
}

type removeCountingTransport struct {
	transport.Transport
	removes atomic.Int32
}

func (c *removeCountingTransport) Remove(rel string) error {
	c.removes.Add(1)
	return c.Transport.Remove(rel)
}

func TestDeleteRecycleFailureKeepsFileUntilConfirmed(t *testing.T) {
	a, tt := newBundleTesterApp(t, 1200)
	dir := bundleProjDir(t, "alpha", map[string]string{"victim.txt": "x\n"})
	openBundleDir(t, a, dir)
	ct := &removeCountingTransport{Transport: a.proj.T}

	orig := recycleBin
	t.Cleanup(func() { recycleBin = orig })
	origConfirm := confirmPermanentDelete
	t.Cleanup(func() { confirmPermanentDelete = origConfirm })
	recycleBin = func(context.Context, string, bool) error { return errors.New("boom") }

	var toasts []string
	a.toast = func(msg string) { toasts = append(toasts, msg) }
	confirmed := false
	var confirmMsg string
	confirmPermanentDelete = func(a *App, message string) bool {
		confirmMsg = message
		return confirmed
	}

	a.performDeleteCaptured(context.Background(), ct, a.activeBundle, "victim.txt", false, true, true, nil)
	tt.Advance(100 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(dir, "victim.txt")); err != nil {
		t.Fatalf("recycle failure without confirmation must keep file: %v", err)
	}
	if ct.removes.Load() != 0 {
		t.Fatalf("Remove called %d times before confirmation, want 0", ct.removes.Load())
	}
	if !strings.Contains(confirmMsg, "Delete it permanently?") {
		t.Fatalf("confirm message = %q, want permanent-delete prompt", confirmMsg)
	}
	foundToast := false
	for _, m := range toasts {
		if strings.Contains(m, "Could not move victim.txt to the Recycle Bin") {
			foundToast = true
		}
	}
	if !foundToast {
		t.Fatalf("toasts = %v, want recycle-failure toast before confirm", toasts)
	}

	confirmed = true
	a.performDeleteCaptured(context.Background(), ct, a.activeBundle, "victim.txt", false, true, true, nil)
	if !pollUntil(tt, func() bool {
		_, err := os.Stat(filepath.Join(dir, "victim.txt"))
		return os.IsNotExist(err)
	}) {
		t.Fatal("confirmed permanent delete should remove the file")
	}
	if ct.removes.Load() != 1 {
		t.Fatalf("Remove calls after confirmation = %d, want 1", ct.removes.Load())
	}
}

func TestDeleteRemoteAlwaysPermanent(t *testing.T) {
	if msg := deleteConfirmMessage("sub/x.txt", false); !strings.Contains(msg, "permanently") || strings.Contains(msg, "Recycle Bin") {
		t.Fatalf("non-recycle confirm = %q, want permanent wording without Recycle Bin", msg)
	}
	if msg := deleteConfirmMessage("sub/x.txt", true); !strings.Contains(msg, "Move sub/x.txt to the Recycle Bin?") {
		t.Fatalf("recycle confirm = %q, want Move-to-Recycle-Bin wording", msg)
	}
	if supportsRecycleBinOn(false, "windows") {
		t.Fatal("remote transport must not support the Recycle Bin")
	}

	a, tt := newBundleTesterApp(t, 1200)
	dir := bundleProjDir(t, "alpha", map[string]string{"gone.txt": "x\n"})
	openBundleDir(t, a, dir)
	orig := recycleBin
	t.Cleanup(func() { recycleBin = orig })
	calls := 0
	recycleBin = func(context.Context, string, bool) error { calls++; return nil }

	a.performDeleteCaptured(context.Background(), a.proj.T, a.activeBundle, "gone.txt", false, false, false, nil)
	tt.Advance(100 * time.Millisecond)
	if calls != 0 {
		t.Fatalf("recycleBin attempted %d times for permanent delete, want 0", calls)
	}
	if _, err := os.Stat(filepath.Join(dir, "gone.txt")); !os.IsNotExist(err) {
		t.Fatalf("permanent delete stat err = %v, want gone", err)
	}
}

func TestRecycleBinHonoursCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	err := recycleBin(ctx, filepath.Join(t.TempDir(), "x.txt"), false)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("recycleBin(canceled ctx) err = %v, want context.Canceled", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("recycleBin(canceled ctx) took %v, want immediate return", elapsed)
	}
}

func TestDeleteRecycleFailureAbandonedAfterProjectSwitch(t *testing.T) {
	a, tt := newBundleTesterApp(t, 1200)
	dirA := bundleProjDir(t, "alpha", map[string]string{"victim.txt": "a\n"})
	dirB := bundleProjDir(t, "beta", map[string]string{"victim.txt": "b\n"})
	bA := openBundleDir(t, a, dirA)
	ct := &removeCountingTransport{Transport: a.proj.T}

	orig := recycleBin
	t.Cleanup(func() { recycleBin = orig })
	origConfirm := confirmPermanentDelete
	t.Cleanup(func() { confirmPermanentDelete = origConfirm })
	recycleBin = func(context.Context, string, bool) error { return errors.New("boom") }
	confirmCalls := 0
	confirmPermanentDelete = func(a *App, message string) bool { confirmCalls++; return true }

	a.postRun(func() { openBundleDir(t, a, dirB) })
	tt.Advance(100 * time.Millisecond)
	if a.activeBundle == bA {
		t.Fatal("B did not become active")
	}

	a.performDeleteCaptured(context.Background(), ct, bA, "victim.txt", false, true, true, nil)
	tt.Advance(100 * time.Millisecond)
	if confirmCalls != 0 {
		t.Fatalf("confirmPermanentDelete called %d times after switch, want 0", confirmCalls)
	}
	if ct.removes.Load() != 0 {
		t.Fatalf("Remove called %d times after switch, want 0", ct.removes.Load())
	}
	if _, err := os.Stat(filepath.Join(dirA, "victim.txt")); err != nil {
		t.Fatalf("origin file must survive abandoned delete: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dirB, "victim.txt")); err != nil {
		t.Fatalf("new project file must survive: %v", err)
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
