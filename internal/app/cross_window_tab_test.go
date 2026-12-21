package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
	"vsgo/internal/transport"
)

func writeCrossWindowFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	var b strings.Builder
	for range 100 {
		b.WriteString("line\n")
	}
	if err := os.WriteFile(filepath.Join(dir, "big.txt"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "small.txt"), []byte("small body\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func openCrossWindowApp(t *testing.T) (*App, *ui.Tester, string) {
	t.Helper()
	tempSettingsFile(t)
	dir := writeCrossWindowFixture(t)
	a, tt := openViewsApp(t, dir)
	return a, tt, dir
}

func secondWindow(t *testing.T, a *App) (*App, *ui.Tester) {
	t.Helper()
	e := a.Orchestrator().openWindow(a)
	closeAppOnCleanup(t, e.app)
	tt := ui.NewTester(e.app.View, 1200, 800)
	tt.Advance(150 * time.Millisecond)
	return e.app, tt
}

func TestCrossWindowMoveTabLastDocTransfers(t *testing.T) {
	a, tt, _ := openCrossWindowApp(t)
	d := a.openRel("big.txt", nil, false)
	if d == nil || d.State == nil {
		t.Fatal("precondition: big.txt did not open")
	}
	tt.Advance(150 * time.Millisecond)
	d.State.GoTo(editor.Pos{Line: 40, Col: 2})
	d.State.ScrollTo(35)
	tt.Advance(150 * time.Millisecond)
	g := a.focusedGroupPeek()
	snap := a.captureTabViewSnapshot(g, fileGroupTab("big.txt"))
	if snap.Cursor.Line != 40 {
		t.Fatalf("precondition cursor line = %d, want 40", snap.Cursor.Line)
	}
	key := a.activeBundle.key
	wantBody := d.Buffer.String()

	dst, dt := secondWindow(t, a)
	if !a.reopenTabInWindow(dst, g, fileGroupTab("big.txt")) {
		t.Fatal("reopenTabInWindow(last doc -> blank window) = false")
	}
	tt.Advance(100 * time.Millisecond)
	dt.Advance(200 * time.Millisecond)

	if a.bundleByKey(key) != nil {
		t.Fatal("source window still holds the transferred project")
	}
	if owner, ok := a.hub.projectOwnerSlot(key); !ok || owner != dst.slotID() {
		t.Fatalf("project owner = %q/%v, want %q", owner, ok, dst.slotID())
	}
	dst.saveSessionSoon()
	ses, ok := dst.settings.Sessions[key]
	if !ok {
		t.Fatalf("target session for %q missing (sessions: %v)", key, dst.settings.Sessions)
	}
	found := false
	for _, rel := range ses.OpenFiles {
		if rel == "big.txt" {
			found = true
		}
	}
	if !found {
		t.Fatalf("target session OpenFiles = %v, want big.txt retained", ses.OpenFiles)
	}
	td, ok := dst.bufs.Get("big.txt")
	if !ok {
		t.Fatalf("target window did not reopen big.txt: %v", dst.bufs.Docs())
	}
	if td.Buffer.String() != wantBody {
		t.Fatal("target content differs from source snapshot")
	}
	if dst.focusedGroupPeek().activeRel() != "big.txt" {
		t.Fatalf("target active tab = %q, want big.txt", dst.focusedGroupPeek().activeRel())
	}
	if td.State == nil || td.State.CursorPos().Line != 40 {
		t.Fatalf("target cursor = %+v, want line 40", td.State.CursorPos())
	}
	a.Orchestrator().closeWindow(secondEntryID(t, a, dst))
}

func secondEntryID(t *testing.T, a *App, dst *App) int {
	t.Helper()
	e := a.Orchestrator().entryForApp(dst)
	if e == nil {
		t.Fatal("target entry not registered")
	}
	return e.id
}

func TestCrossWindowMoveTabBlockedWithOtherTabs(t *testing.T) {
	a, tt, _ := openCrossWindowApp(t)
	a.openRel("big.txt", nil, false)
	a.openRel("small.txt", nil, false)
	tt.Advance(150 * time.Millisecond)
	key := a.activeBundle.key
	dst, _ := secondWindow(t, a)

	if a.reopenTabInWindow(dst, a.focusedGroupPeek(), fileGroupTab("big.txt")) {
		t.Fatal("move with sibling tabs open = true, want ownership refusal")
	}
	tt.Advance(100 * time.Millisecond)
	if _, ok := a.bufs.Get("big.txt"); !ok {
		t.Fatal("source tab vanished after refused move")
	}
	if dst.bundleByKey(key) != nil {
		t.Fatal("target opened the project despite source ownership")
	}
	if !tt.HasText("single-window ownership") {
		t.Fatalf("ownership toast missing; texts=%q", tt.Texts())
	}
	a.Orchestrator().closeWindow(secondEntryID(t, a, dst))
}

func TestCrossWindowMoveTabTargetClosed(t *testing.T) {
	a, tt, _ := openCrossWindowApp(t)
	a.openRel("big.txt", nil, false)
	tt.Advance(150 * time.Millisecond)
	dst, _ := secondWindow(t, a)
	a.Orchestrator().closeWindow(secondEntryID(t, a, dst))

	if a.reopenTabInWindow(dst, a.focusedGroupPeek(), fileGroupTab("big.txt")) {
		t.Fatal("move to a closed window = true")
	}
	if _, ok := a.bufs.Get("big.txt"); !ok {
		t.Fatal("source tab vanished after move-to-closed refusal")
	}
}

func TestCrossWindowMoveTabDirtyCancelDiscardSave(t *testing.T) {
	// Cancel keeps the tab; discard moves the on-disk content.
	a, tt, _ := openCrossWindowApp(t)
	d := a.openRel("big.txt", nil, false)
	tt.Advance(100 * time.Millisecond)
	d.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "x"})
	dst, dt := secondWindow(t, a)

	a.closeDialog = func(*buffers.Doc) closeChoice { return closeCancel }
	if a.reopenTabInWindow(dst, a.focusedGroupPeek(), fileGroupTab("big.txt")) {
		t.Fatal("dirty move with cancel = true")
	}
	if _, ok := a.bufs.Get("big.txt"); !ok {
		t.Fatal("source tab vanished after cancel")
	}
	if dst.bundleByKey(a.activeBundle.key) != nil {
		t.Fatal("target opened project after cancel")
	}

	a.closeDialog = func(*buffers.Doc) closeChoice { return closeDiscard }
	if !a.reopenTabInWindow(dst, a.focusedGroupPeek(), fileGroupTab("big.txt")) {
		t.Fatal("dirty move with discard = false")
	}
	dt.Advance(200 * time.Millisecond)
	td, ok := dst.bufs.Get("big.txt")
	if !ok {
		t.Fatal("target did not reopen big.txt after discard move")
	}
	if strings.HasPrefix(td.Buffer.String(), "x") {
		t.Fatal("discarded edit leaked into the target snapshot")
	}
	a.Orchestrator().closeWindow(secondEntryID(t, a, dst))
}

func TestCrossWindowMoveTabDirtySave(t *testing.T) {
	a, tt, dir := openCrossWindowApp(t)
	d := a.openRel("big.txt", nil, false)
	tt.Advance(100 * time.Millisecond)
	d.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "saved-"})
	dst, dt := secondWindow(t, a)
	a.closeDialog = func(*buffers.Doc) closeChoice { return closeSave }

	if !a.reopenTabInWindow(dst, a.focusedGroupPeek(), fileGroupTab("big.txt")) {
		t.Fatal("dirty move with save = false")
	}
	dt.Advance(200 * time.Millisecond)
	td, ok := dst.bufs.Get("big.txt")
	if !ok || !strings.HasPrefix(td.Buffer.String(), "saved-") {
		t.Fatalf("target content = %v, want saved edit", td)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "big.txt"))
	if err != nil || !strings.HasPrefix(string(raw), "saved-") {
		t.Fatalf("disk content missing saved edit: %v %q", err, raw[:8])
	}
	a.Orchestrator().closeWindow(secondEntryID(t, a, dst))
}

func TestCrossWindowMoveTabRemoteDegrades(t *testing.T) {
	a, tt, _ := openCrossWindowApp(t)
	a.openRel("big.txt", nil, false)
	tt.Advance(100 * time.Millisecond)
	// Mark the bundle remote: a remote project may only move to a
	// window that already has it connected.
	a.activeBundle.desc.Kind = "ssh"
	dst, _ := secondWindow(t, a)

	if a.reopenTabInWindow(dst, a.focusedGroupPeek(), fileGroupTab("big.txt")) {
		t.Fatal("remote relinquish move = true, want degradation refusal")
	}
	if _, ok := a.bufs.Get("big.txt"); !ok {
		t.Fatal("source tab vanished after remote refusal")
	}
	if dst.bundleByKey(a.activeBundle.key) != nil {
		t.Fatal("target opened the remote project")
	}
	tt.Advance(80 * time.Millisecond)
	if !tt.HasText("Remote tabs can only be reopened") {
		t.Fatalf("remote degradation toast missing; texts=%q", tt.Texts())
	}
	a.Orchestrator().closeWindow(secondEntryID(t, a, dst))
}

// The target-owns branch needs a fixture production ownership cannot
// produce (both windows holding one project), so the source bundle is
// built bypassing claim while the target legitimately claimed first.
func TestCrossWindowMoveTabToOwningWindow(t *testing.T) {
	tempSettingsFile(t)
	dir := writeCrossWindowFixture(t)
	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(150 * time.Millisecond)
	dst, dt := secondWindow(t, a)
	dst.openProjectLocal(dir)
	dt.Advance(150 * time.Millisecond)
	if dst.activeBundle == nil {
		t.Fatal("precondition: target did not claim the project")
	}
	key := dst.activeBundle.key
	if key == "" {
		t.Fatal("precondition: target project key is empty")
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	b := a.buildBundle(lt, descForTransport(lt))
	if !a.activateBundle(b) {
		t.Fatal("precondition: source bundle did not activate")
	}
	a.openRel("big.txt", nil, false)
	tt.Advance(150 * time.Millisecond)
	if _, ok := a.bufs.Get("big.txt"); !ok {
		t.Fatal("precondition: source tab missing")
	}

	if !a.reopenTabInWindow(dst, a.focusedGroupPeek(), fileGroupTab("big.txt")) {
		t.Fatal("move to owning window = false")
	}
	dt.Advance(150 * time.Millisecond)
	if _, ok := dst.bufs.Get("big.txt"); !ok {
		t.Fatalf("owning target did not open big.txt: %v", dst.bufs.Docs())
	}
	if _, ok := a.bufs.Get("big.txt"); ok {
		t.Fatal("source tab survived the move")
	}
	if a.bundleByKey(key) == nil {
		t.Fatal("existing-mode move destroyed the source bundle")
	}
	a.Orchestrator().closeWindow(secondEntryID(t, a, dst))
}

func TestCrossWindowMoveTabCommandPicker(t *testing.T) {
	a, tt, _ := openCrossWindowApp(t)
	a.openRel("big.txt", nil, false)
	tt.Advance(100 * time.Millisecond)

	// Single window: the command toasts instead of opening a picker.
	if !a.runCommandByID("workbench.action.moveTabToWindow") {
		t.Fatal("moveTabToWindow command not registered")
	}
	tt.Advance(80 * time.Millisecond)
	if a.pickerOpen.Peek() {
		t.Fatal("picker opened with no other window")
	}
	if !tt.HasText("No compatible workbench window; use Move Editor to New Window.") {
		t.Fatalf("no-compatible-window toast missing; texts=%q", tt.Texts())
	}

	dst, _ := secondWindow(t, a)
	items := a.moveTabWindowItems(a.focusedGroupPeek(), fileGroupTab("big.txt"))
	if len(items) != 1 || items[0].WinSlot != dst.slotID() {
		t.Fatalf("window items = %+v, want [%s]", items, dst.slotID())
	}
	if !a.runCommandByID("workbench.action.moveTabToWindow") {
		t.Fatal("moveTabToWindow command did not run")
	}
	if a.pickerMode.Peek() != "moveTab" || !a.pickerOpen.Peek() {
		t.Fatalf("picker mode/open = %q/%v", a.pickerMode.Peek(), a.pickerOpen.Peek())
	}
	a.chooseMoveTabWindow(dst.slotID())
	if _, ok := dst.bufs.Get("big.txt"); !ok {
		t.Fatalf("picker reopen did not land in target: %v", dst.bufs.Docs())
	}
	a.Orchestrator().closeWindow(secondEntryID(t, a, dst))
}

func TestCrossWindowAtPoint(t *testing.T) {
	wins := []crossWindowRect{
		{Slot: "main", Rect: screenRect{X: 0, Y: 0, W: 1200, H: 800}},
		{Slot: "main-2", Rect: screenRect{X: 1200, Y: 100, W: 1000, H: 700}},
	}
	cases := []struct {
		x, y int
		want string
	}{
		{0, 0, "main"},
		{1199, 799, "main"},
		{1200, 99, ""},
		{1200, 100, "main-2"},
		{2199, 799, "main-2"},
		{2200, 400, ""},
		{-1, 10, ""},
	}
	for _, c := range cases {
		if got := crossWindowAt(c.x, c.y, wins); got != c.want {
			t.Fatalf("crossWindowAt(%d,%d) = %q, want %q", c.x, c.y, got, c.want)
		}
	}
	if got := crossWindowAt(10, 10, nil); got != "" {
		t.Fatalf("empty windows hit = %q, want empty", got)
	}
}

func TestTabDragOutToEditorWindow(t *testing.T) {
	a, tt, _ := openCrossWindowApp(t)
	a.openRel("big.txt", nil, false)
	tt.Advance(150 * time.Millisecond)
	key := a.activeBundle.key
	o := a.Orchestrator()
	o.ensureRegistered(a)
	before := o.len()
	var opened *editorWindow
	g := a.focusedGroupPeek()
	from := tabChipCenter(t, a, g, fileGroupTab("big.txt").ID)
	tt.Drag(from, ui.Point{X: -80, Y: -60})
	tt.Advance(200 * time.Millisecond)

	opened = a.editorWindowFor("big.txt")
	if opened == nil {
		t.Fatalf("drag-out did not open an editor window (editorWindows=%d)", len(o.editorWindows))
	}
	if o.len() != before {
		t.Fatalf("workbench window count = %d, want %d (editor window is a satellite)", o.len(), before)
	}
	if _, ok := g.fileTab("big.txt"); ok {
		t.Fatal("torn-out tab still in source group")
	}
	if _, ok := a.bufs.Get("big.txt"); !ok {
		t.Fatal("drag-out closed the Doc instead of live-detaching")
	}
	if a.bundleByKey(key) == nil {
		t.Fatal("source lost the project on drag-out")
	}
	a.closeEditorWindow(opened, true)
	if _, ok := g.fileTab("big.txt"); !ok {
		t.Fatal("closing the editor window did not return the tab")
	}
}

func TestCrossWindowReopenPickerFiltersIncompatible(t *testing.T) {
	a, tt, _ := openCrossWindowApp(t)
	a.openRel("big.txt", nil, false)
	a.openRel("small.txt", nil, false)
	tt.Advance(150 * time.Millisecond)
	dst, _ := secondWindow(t, a)
	g := a.focusedGroupPeek()
	if items := a.moveTabWindowItems(g, fileGroupTab("big.txt")); len(items) != 0 {
		t.Fatalf("items for non-owning target with sibling tabs = %+v, want none", items)
	}
	a.openMoveTabWindowPickerFor(g, fileGroupTab("big.txt"))
	tt.Advance(80 * time.Millisecond)
	if a.pickerOpen.Peek() {
		t.Fatal("picker opened with no compatible window")
	}
	if !tt.HasText("No compatible workbench window; use Move Editor to New Window.") {
		t.Fatalf("no-compatible toast missing; texts=%q", tt.Texts())
	}
	a.Orchestrator().closeWindow(secondEntryID(t, a, dst))
}

func TestCrossWindowReopenPickerListsLastDoc(t *testing.T) {
	a, tt, _ := openCrossWindowApp(t)
	a.openRel("big.txt", nil, false)
	tt.Advance(150 * time.Millisecond)
	dst, _ := secondWindow(t, a)
	g := a.focusedGroupPeek()
	if a.reopenTabInWindow(nil, g, fileGroupTab("big.txt")) {
		t.Fatal("reopen with nil target = true, want guard refusal")
	}
	items := a.moveTabWindowItems(g, fileGroupTab("big.txt"))
	if len(items) != 1 || items[0].WinSlot != dst.slotID() {
		t.Fatalf("items for last doc = %+v, want [%s]", items, dst.slotID())
	}
	a.Orchestrator().closeWindow(secondEntryID(t, a, dst))
}

func TestCrossWindowReopenRemoteDoesNotBlockUI(t *testing.T) {
	tempSettingsFile(t)
	dir := writeCrossWindowFixture(t)
	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(150 * time.Millisecond)
	dst, dt := secondWindow(t, a)

	ltDst, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	gate := &remoteIOTestGate{rel: "big.txt"}
	gate.arm()
	dst.openProject(&remoteIOTestTransport{Transport: ltDst, gate: gate})
	dt.Advance(150 * time.Millisecond)
	if dst.activeBundle == nil {
		t.Fatal("target did not open the project")
	}
	key := dst.activeBundle.key

	ltSrc, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	b := a.buildBundle(ltSrc, descForTransport(ltSrc))
	if !a.activateBundle(b) {
		t.Fatal("source bundle did not activate")
	}
	d := a.openRel("big.txt", nil, false)
	if d == nil || d.State == nil {
		t.Fatal("source big.txt did not open")
	}
	d.State.GoTo(editor.Pos{Line: 40, Col: 2})
	d.State.ScrollTo(35)
	tt.Advance(150 * time.Millisecond)

	g := a.focusedGroupPeek()
	returned := make(chan bool, 1)
	go func() { returned <- a.reopenTabInWindow(dst, g, fileGroupTab("big.txt")) }()
	select {
	case ok := <-returned:
		if !ok {
			t.Fatal("reopenTabInWindow refused remote move")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("reopenTabInWindow blocked on target remote Read")
	}
	waitEntered(t, gate.entered, "cross-window remote reopen read")
	if _, open := dst.bufs.Get("big.txt"); open {
		t.Fatal("target opened big.txt synchronously before the read finished")
	}
	if _, open := a.bufs.Get("big.txt"); !open {
		t.Fatal("source tab detached before the target read finished")
	}
	close(gate.release)
	if !pollUntil(dt, func() bool {
		td, open := dst.bufs.Get("big.txt")
		if !open || td.State == nil || td.State.CursorPos().Line != 40 {
			return false
		}
		_, stillOpen := a.bufs.Get("big.txt")
		return !stillOpen && dst.bundleByKey(key) != nil
	}) {
		t.Fatalf("remote reopen did not settle: targetDocs=%v", dst.bufs.Docs())
	}
	tt.Advance(50 * time.Millisecond)
	a.Orchestrator().closeWindow(secondEntryID(t, a, dst))
}

func TestCrossWindowReopenPickerListsOwningWindow(t *testing.T) {
	tempSettingsFile(t)
	dir := writeCrossWindowFixture(t)
	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(150 * time.Millisecond)
	dst, dt := secondWindow(t, a)
	dst.openProjectLocal(dir)
	dt.Advance(150 * time.Millisecond)
	if dst.activeBundle == nil {
		t.Fatal("precondition: target did not claim the project")
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	b := a.buildBundle(lt, descForTransport(lt))
	if !a.activateBundle(b) {
		t.Fatal("precondition: source bundle did not activate")
	}
	a.openRel("big.txt", nil, false)
	a.openRel("small.txt", nil, false)
	tt.Advance(150 * time.Millisecond)
	items := a.moveTabWindowItems(a.focusedGroupPeek(), fileGroupTab("big.txt"))
	if len(items) != 1 || items[0].WinSlot != dst.slotID() {
		t.Fatalf("items for owning target = %+v, want [%s]", items, dst.slotID())
	}
	a.Orchestrator().closeWindow(secondEntryID(t, a, dst))
}

func TestTabDragOutFailedDetachCreatesNoWorkbenchWindow(t *testing.T) {
	a, tt, _ := openCrossWindowApp(t)
	d := a.openRel("big.txt", nil, false)
	if d == nil {
		t.Fatal("precondition: big.txt did not open")
	}
	tt.Advance(150 * time.Millisecond)
	key := a.activeBundle.key
	o := a.Orchestrator()
	o.ensureRegistered(a)
	before := o.len()
	g := a.focusedGroupPeek()
	d.IsBinary = true
	a.dropTabOutsideWindow(&tabDragState{Tab: fileGroupTab("big.txt"), From: g.ID}, ui.Point{X: -80, Y: -60})
	tt.Advance(150 * time.Millisecond)
	if o.len() != before {
		t.Fatalf("workbench window count = %d, want %d (no snapshot fallback)", o.len(), before)
	}
	if a.editorWindowFor("big.txt") != nil {
		t.Fatal("editor window created for a rejected detach")
	}
	if _, ok := g.fileTab("big.txt"); !ok {
		t.Fatal("tab vanished after failed drag-out")
	}
	if a.bundleByKey(key) == nil {
		t.Fatal("source lost the project after failed drag-out")
	}
}
