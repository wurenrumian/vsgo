package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// Fresh file-only launch: the current window becomes editor-only,
// the parent dir is not a visible/persisted project, the file is a
// normal editable doc, and no workbench chrome renders.
func TestOpenFileOnlyLaunchFreshWindow(t *testing.T) {
	tempSettingsFile(t)
	dir := t.TempDir()
	file := writeLaunchFile(t, dir, "note.txt")
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenFileOnlyLaunch([]string{file}, false)
	if !a.isEditorOnly() {
		t.Fatal("fresh file-only launch did not set editorOnly")
	}
	tt := ui.NewTester(a.View, 1100, 750)
	tt.Advance(200 * time.Millisecond)
	if got := a.activeRel.Peek(); got != "note.txt" {
		t.Fatalf("activeRel = %q, want note.txt", got)
	}
	if a.activeBundle == nil || !a.activeBundle.editorRoot {
		t.Fatal("synthetic editorRoot bundle missing")
	}
	// No activity bar / sidebar / status bar; header + editor remain.
	if tt.HasText("✓ 0") {
		t.Fatalf("status bar rendered in editor-only view: %q", tt.Texts())
	}
	if tt.HasText("Explorer") {
		t.Fatalf("activity bar/sidebar rendered in editor-only view: %q", tt.Texts())
	}
	if !tt.HasText("Open Folder…") {
		t.Fatalf("editor header missing Open Folder…: %q", tt.Texts())
	}
	if !tt.HasText("note.txt") {
		t.Fatalf("editor tab/header missing file name: %q", tt.Texts())
	}
	// Editable and saved through the synthetic root.
	d, ok := a.bufs.Get("note.txt")
	if !ok {
		t.Fatal("note.txt not opened")
	}
	if d.External() {
		t.Fatal("editor-only file opened as read-only external")
	}
	d.Buffer.Set("edited in editor window\n")
	if !a.saveDoc(d) {
		t.Fatal("saveDoc failed in editor-only window")
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "edited in editor window\n" {
		t.Fatalf("saved content = %q", data)
	}
	// Parent dir never became a persisted project.
	for _, r := range a.settings.Recent {
		if r.Kind == "local" && sameLocalRootPath(r.Path, dir) {
			t.Fatalf("editor parent recorded as recent project: %+v", a.settings.Recent)
		}
	}
	if _, ok := a.settings.Sessions[localSessionKey(dir)]; ok {
		t.Fatal("editor parent got a persisted session")
	}
	// ...and never joins the project shortcut row.
	for _, r := range a.settings.ProjectShortcuts {
		if r.Kind == "local" && sameLocalRootPath(r.Path, dir) {
			t.Fatalf("file-only launch pinned its parent as a shortcut: %+v", a.settings.ProjectShortcuts)
		}
	}
	// Choosing the parent folder as the project promotes it: now it does
	// join the row.
	a.openProjectLocal(dir)
	if !a.atLocalRoot(dir) || a.isEditorOnly() {
		t.Fatalf("same-root promotion failed: editorOnly=%v root=%q", a.isEditorOnly(), a.projectName.Peek())
	}
	found := false
	for _, r := range a.settings.ProjectShortcuts {
		if r.Kind == "local" && sameLocalRootPath(r.Path, dir) {
			found = true
		}
	}
	if !found {
		t.Fatalf("promoted project missing from shortcuts: %+v", a.settings.ProjectShortcuts)
	}
}

// Running instance with an empty (mounted) window converts it in
// place without another View mount.
func TestOpenFileOnlyLaunchMountedEmptyWindow(t *testing.T) {
	tempSettingsFile(t)
	dir := t.TempDir()
	file := writeLaunchFile(t, dir, "m.txt")
	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1100, 750)
	tt.Advance(150 * time.Millisecond)
	a.OpenFileOnlyLaunch([]string{file}, false)
	tt.Advance(150 * time.Millisecond)
	if !a.isEditorOnly() {
		t.Fatal("mounted empty window did not become editor-only")
	}
	if got := a.activeRel.Peek(); got != "m.txt" {
		t.Fatalf("activeRel = %q, want m.txt", got)
	}
}

// Running instance with a project: an unowned file opens a new
// editor-only window (not in Windows[]), a second file in the same
// folder reuses it, and a file owned by the project focuses the
// owner instead.
func TestOpenFileOnlyLaunchNewWindowAndReuse(t *testing.T) {
	tempSettingsFile(t)
	a := New()
	closeAppOnCleanup(t, a)
	at := ui.NewTester(a.View, 1200, 800)
	at.Advance(150 * time.Millisecond)
	projDir := t.TempDir()
	projFile := writeLaunchFile(t, projDir, "owned.txt")
	a.openProjectLocal(projDir)
	at.Advance(150 * time.Millisecond)
	o := a.Orchestrator()
	o.ensureRegistered(a)
	before := o.len()
	edDir := t.TempDir()
	edFile := writeLaunchFile(t, edDir, "solo.txt")
	a.OpenFileOnlyLaunch([]string{edFile}, false)
	if o.len() != before+1 {
		t.Fatalf("windows = %d, want %d after file-only launch with project", o.len(), before+1)
	}
	ea := o.active()
	if ea == a || ea == nil {
		t.Fatal("file-only launch did not activate a new window")
	}
	closeAppOnCleanup(t, ea)
	if !ea.isEditorOnly() {
		t.Fatal("new window is not editor-only")
	}
	if got := ea.editorWindowTitle(); got != "solo.txt" {
		t.Fatalf("new editor window title = %q, want solo.txt (pending must precede native creation)", got)
	}
	// Editor-only entry stays out of the Windows[] capture.
	for _, st := range o.captureAllWindows() {
		if st.ID == ea.slotID() {
			t.Fatalf("editor-only slot %q entered Windows[]: %+v", ea.slotID(), st)
		}
	}
	et := ui.NewTester(ea.View, 1100, 750)
	et.Advance(200 * time.Millisecond)
	if got := ea.activeRel.Peek(); got != "solo.txt" {
		t.Fatalf("editor activeRel = %q, want solo.txt", got)
	}

	// Second file in the same folder reuses the editor window.
	second := writeLaunchFile(t, edDir, "second.txt")
	a.OpenFileOnlyLaunch([]string{second}, false)
	if o.len() != before+1 {
		t.Fatalf("reuse spawned a window: windows = %d", o.len())
	}
	if _, ok := ea.bufs.Get("second.txt"); !ok {
		t.Fatalf("second file not opened in editor window: %v", ea.bufs.Docs())
	}

	// -n forces a fresh editor window even though one exists.
	third := writeLaunchFile(t, edDir, "third.txt")
	a.OpenFileOnlyLaunch([]string{third}, true)
	if o.len() != before+2 {
		t.Fatalf("-n did not force a new editor window: windows = %d", o.len())
	}
	if na := o.active(); na == ea || na == nil || !na.isEditorOnly() {
		t.Fatal("-n window is not a fresh editor-only window")
	} else {
		closeAppOnCleanup(t, na)
	}

	// A file owned by the project focuses the owner, opens there,
	// and spawns nothing.
	nWin := o.len()
	a.OpenFileOnlyLaunch([]string{projFile}, false)
	if o.len() != nWin {
		t.Fatal("owned file spawned a window")
	}
	if o.active() != a {
		t.Fatal("owned file did not focus its owner window")
	}
	if _, ok := a.bufs.Get("owned.txt"); !ok {
		t.Fatalf("owned file not opened in owner: %v", a.bufs.Docs())
	}
	// The owner's project kept its Windows[] entry throughout.
	found := false
	for _, st := range o.captureAllWindows() {
		if st.ID == a.slotID() {
			found = true
		}
	}
	if !found {
		t.Fatal("workbench window dropped from Windows[] capture")
	}
}

// A file launch from another directory while an editor-only window
// is open mints a new editor-only window at that file's parent
// (queued before its first View) and activates it, instead of
// only toasting that the file is outside the editor folder.
func TestOpenFileOnlyLaunchCrossDirCreatesNewWindow(t *testing.T) {
	tempSettingsFile(t)
	a := New()
	closeAppOnCleanup(t, a)
	at := ui.NewTester(a.View, 1200, 800)
	at.Advance(150 * time.Millisecond)
	projDir := t.TempDir()
	a.openProjectLocal(projDir)
	at.Advance(150 * time.Millisecond)
	o := a.Orchestrator()
	o.ensureRegistered(a)
	before := o.len()

	edDir := t.TempDir()
	edFile := writeLaunchFile(t, edDir, "solo.txt")
	a.OpenFileOnlyLaunch([]string{edFile}, false)
	if o.len() != before+1 {
		t.Fatalf("windows = %d, want %d after first file-only launch", o.len(), before+1)
	}
	ea := o.active()
	if ea == a || ea == nil || !ea.isEditorOnly() {
		t.Fatal("first file-only launch did not activate a new editor-only window")
	}
	closeAppOnCleanup(t, ea)
	et := ui.NewTester(ea.View, 1100, 750)
	et.Advance(200 * time.Millisecond)
	if got := ea.activeRel.Peek(); got != "solo.txt" {
		t.Fatalf("editor activeRel = %q, want solo.txt", got)
	}

	// Same-directory file appends to the existing editor window.
	second := writeLaunchFile(t, edDir, "second.txt")
	a.OpenFileOnlyLaunch([]string{second}, false)
	if o.len() != before+1 {
		t.Fatalf("same-dir launch spawned a window: windows = %d", o.len())
	}
	if _, ok := ea.bufs.Get("second.txt"); !ok {
		t.Fatalf("second file not opened in existing editor window: %v", ea.bufs.Docs())
	}

	// Cross-directory file creates and activates a new editor-only
	// window rooted at its parent instead of being dropped.
	otherDir := t.TempDir()
	other := writeLaunchFile(t, otherDir, "other.txt")
	a.OpenFileOnlyLaunch([]string{other}, false)
	if o.len() != before+2 {
		t.Fatalf("cross-dir launch windows = %d, want %d (new editor-only window)", o.len(), before+2)
	}
	na := o.active()
	if na == ea || na == a || na == nil || !na.isEditorOnly() {
		t.Fatal("cross-dir launch did not activate a fresh editor-only window")
	}
	closeAppOnCleanup(t, na)
	if got := na.editorWindowTitle(); got != "other.txt" {
		t.Fatalf("new editor window title = %q, want other.txt", got)
	}
	nt := ui.NewTester(na.View, 1100, 750)
	nt.Advance(200 * time.Millisecond)
	if got := na.activeRel.Peek(); got != "other.txt" {
		t.Fatalf("new editor activeRel = %q, want other.txt", got)
	}
	if _, ok := ea.bufs.Get("other.txt"); ok {
		t.Fatal("cross-dir file opened in the first editor window")
	}
}

// Multiple files from different folders: the first folder roots the
// editor window, in-root files join, the rest are reported+skipped.
func TestOpenFileOnlyLaunchMultiDirSkipsOutOfRoot(t *testing.T) {
	tempSettingsFile(t)
	dir1 := t.TempDir()
	dir2 := t.TempDir()
	f1 := writeLaunchFile(t, dir1, "one.txt")
	f2 := writeLaunchFile(t, dir1, "two.txt")
	f3 := writeLaunchFile(t, dir2, "far.txt")
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenFileOnlyLaunch([]string{f1, f2, f3}, false)
	tt := ui.NewTester(a.View, 1100, 750)
	tt.Advance(200 * time.Millisecond)
	if n := len(a.tabs.Peek()); n != 2 {
		t.Fatalf("tabs = %d, want the 2 in-root files", n)
	}
	if _, ok := a.bufs.Get("far.txt"); ok {
		t.Fatal("out-of-root file opened")
	}
	if !tt.HasText("outside the opened folder") {
		t.Fatalf("skipped file was not reported: %q", tt.Texts())
	}
}

// Open Folder upgrade: dirty synthetic docs settle first (cancel
// keeps editor-only), then the real project activates, the flag
// clears after activation, and the synthetic bundle is destroyed.
func TestEditorOnlyOpenFolderUpgrade(t *testing.T) {
	tempSettingsFile(t)
	dir := t.TempDir()
	file := writeLaunchFile(t, dir, "up.txt")
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenFileOnlyLaunch([]string{file}, false)
	tt := ui.NewTester(a.View, 1100, 750)
	tt.Advance(200 * time.Millisecond)
	d, ok := a.bufs.Get("up.txt")
	if !ok {
		t.Fatal("up.txt not opened")
	}
	d.Buffer.Set("dirty upgrade\n")

	answer := false
	a.confirmDialog = func(string, string) bool { return answer }
	other := t.TempDir()
	a.openProjectLocal(other)
	if !a.isEditorOnly() {
		t.Fatal("canceled upgrade cleared editorOnly")
	}
	if got := a.projectName.Peek(); got != "" && sameLocalRootPath(got, other) {
		t.Fatal("canceled upgrade switched project")
	}

	answer = true
	a.openProjectLocal(other)
	tt.Advance(200 * time.Millisecond)
	if a.isEditorOnly() {
		t.Fatal("successful upgrade left editorOnly set")
	}
	if got := a.projectName.Peek(); !sameLocalRootPath(got, other) {
		t.Fatalf("projectName = %q, want upgraded %q", got, other)
	}
	if a.bundleByKey(localSessionKey(dir)) != nil {
		t.Fatal("synthetic bundle survived the upgrade")
	}
	if !tt.HasText("✓ 0") {
		t.Fatalf("workbench chrome missing after upgrade: %q", tt.Texts())
	}
}

// Closing an editor-only window runs the dirty confirm: cancel
// keeps it open, confirm lets it close.
func TestEditorOnlyCloseDirtyConfirm(t *testing.T) {
	tempSettingsFile(t)
	dir := t.TempDir()
	file := writeLaunchFile(t, dir, "close.txt")
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenFileOnlyLaunch([]string{file}, false)
	tt := ui.NewTester(a.View, 1100, 750)
	tt.Advance(200 * time.Millisecond)
	d, ok := a.bufs.Get("close.txt")
	if !ok {
		t.Fatal("close.txt not opened")
	}
	d.Buffer.Set("unsaved\n")

	answer := false
	a.confirmDialog = func(string, string) bool { return answer }
	o := a.Orchestrator()
	o.ensureRegistered(a)
	if o.confirmCloseFor(a) {
		t.Fatal("dirty editor-only close confirmed despite cancel")
	}
	answer = true
	if !o.confirmCloseFor(a) {
		t.Fatal("dirty editor-only close refused despite confirm")
	}
}

// Editor-only windows participate in the global quit confirm once.
func TestEditorOnlyConfirmAllQuit(t *testing.T) {
	tempSettingsFile(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "q.txt")
	if err := os.WriteFile(file, []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.Orchestrator().ensureRegistered(a)
	a.OpenFileOnlyLaunch([]string{file}, false)
	tt := ui.NewTester(a.View, 1100, 750)
	tt.Advance(200 * time.Millisecond)
	d, ok := a.bufs.Get("q.txt")
	if !ok {
		t.Fatal("q.txt not opened")
	}
	d.Buffer.Set("dirty quit\n")
	calls := 0
	answer := false
	a.confirmDialog = func(string, string) bool { calls++; return answer }
	if a.Orchestrator().confirmAllQuit() {
		t.Fatal("global quit confirmed despite cancel")
	}
	answer = true
	if !a.Orchestrator().confirmAllQuit() {
		t.Fatal("global quit refused despite confirm")
	}
	if calls != 2 {
		t.Fatalf("confirm calls = %d, want one per quit attempt (no double-confirm)", calls)
	}
}

// Same-root Open Folder: choosing the synthetic parent itself
// promotes it — full chrome returns and the bundle is a real project.
func TestEditorOnlyOpenFolderSameRootUpgrade(t *testing.T) {
	tempSettingsFile(t)
	dir := t.TempDir()
	file := writeLaunchFile(t, dir, "same.txt")
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenFileOnlyLaunch([]string{file}, false)
	tt := ui.NewTester(a.View, 1100, 750)
	tt.Advance(200 * time.Millisecond)
	if !a.isEditorOnly() || a.activeBundle == nil || !a.activeBundle.editorRoot {
		t.Fatal("precondition: not an editor-only synthetic bundle")
	}
	a.openProjectLocal(dir)
	tt.Advance(200 * time.Millisecond)
	if a.isEditorOnly() {
		t.Fatal("same-root upgrade left editorOnly set")
	}
	if a.activeBundle == nil || a.activeBundle.editorRoot {
		t.Fatal("same-root upgrade left bundle editorRoot")
	}
	if _, ok := a.bufs.Get("same.txt"); !ok {
		t.Fatal("same-root upgrade lost the open file")
	}
	if !tt.HasText("✓ 0") {
		t.Fatalf("workbench chrome missing after same-root upgrade: %q", tt.Texts())
	}
}

// Same-root upgrade before the first View: the queued synthetic
// root must build a real (non-editorRoot) bundle, not keep the stamp.
func TestEditorOnlyOpenFolderSameRootBeforeMount(t *testing.T) {
	tempSettingsFile(t)
	dir := t.TempDir()
	file := writeLaunchFile(t, dir, "pre.txt")
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenFileOnlyLaunch([]string{file}, false)
	a.openProjectLocal(dir)
	if a.isEditorOnly() {
		t.Fatal("pending same-root upgrade left editorOnly set")
	}
	if a.pendingEditorRoot {
		t.Fatal("pending same-root upgrade left pendingEditorRoot set")
	}
	tt := ui.NewTester(a.View, 1100, 750)
	tt.Advance(200 * time.Millisecond)
	if a.activeBundle == nil || a.activeBundle.editorRoot {
		t.Fatal("pending same-root bundle kept editorRoot stamp")
	}
	if got := a.activeRel.Peek(); got != "pre.txt" {
		t.Fatalf("activeRel = %q, want pre.txt", got)
	}
	if !tt.HasText("✓ 0") {
		t.Fatalf("workbench chrome missing after pending same-root upgrade: %q", tt.Texts())
	}
}
