package app

import (
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func captureToasts(a *App) *[]string {
	got := &[]string{}
	a.toast = func(m string) { *got = append(*got, m) }
	a.toastAction = func(string, string, func()) {}
	return got
}

func TestCopyActiveFilePathCommands(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("main.go", nil, false)
	tt.Advance(100 * time.Millisecond)

	tt.Key(ui.Shift|ui.Alt, ui.KeyC)
	tt.Advance(100 * time.Millisecond)
	wantAbs := filepath.Join(dir, "main.go")
	if got := tt.Clipboard(); got != wantAbs {
		t.Fatalf("clipboard after Shift+Alt+C = %q, want %q", got, wantAbs)
	}
	// The relative-path command has no chord: drive it through the
	// palette (direct calls have no ui.Current for the clipboard).
	tt.Key(ui.Cmd|ui.Shift, ui.KeyP)
	tt.Advance(150 * time.Millisecond)
	tt.Type("Copy Relative Path of Active File")
	tt.Advance(150 * time.Millisecond)
	tt.Key(0, ui.KeyEnter)
	tt.Advance(150 * time.Millisecond)
	if got := tt.Clipboard(); got != "main.go" {
		t.Fatalf("clipboard after copyRelativePath = %q, want main.go", got)
	}

	toasts := captureToasts(a)
	a.newUntitledFile()
	tt.Advance(100 * time.Millisecond)
	if !a.runCommandByID("workbench.action.files.copyPath") {
		t.Fatal("copyPath not registered")
	}
	if len(*toasts) == 0 || (*toasts)[len(*toasts)-1] != "No active file to copy a path from." {
		t.Fatalf("untitled copy toasts = %q, want no-active-file toast", *toasts)
	}
}

func TestRevealActiveFileInOSCommand(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("main.go", nil, false)
	tt.Advance(100 * time.Millisecond)
	name, args := stubReveal(t)

	if !a.runCommandByID("workbench.action.revealInOSFileManager") {
		t.Fatal("revealInOSFileManager not registered")
	}
	wantName, wantArgs := revealCommandFor(runtime.GOOS, filepath.Join(dir, "main.go"))
	if *name != wantName || !reflect.DeepEqual(*args, wantArgs) {
		t.Fatalf("reveal = %q %v, want %q %v", *name, *args, wantName, wantArgs)
	}

	*name, *args = "", nil
	toasts := captureToasts(a)
	a.newUntitledFile()
	tt.Advance(100 * time.Millisecond)
	if !a.runCommandByID("workbench.action.revealInOSFileManager") {
		t.Fatal("revealInOSFileManager not registered")
	}
	if *name != "" {
		t.Fatalf("untitled reveal launched %q %v, want no launch", *name, *args)
	}
	if len(*toasts) == 0 || !strings.Contains((*toasts)[len(*toasts)-1], "OS file manager") {
		t.Fatalf("untitled reveal toasts = %q, want cannot-reveal toast", *toasts)
	}
}

func TestNextPrevDiagnosticCommands(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	main := a.openRel("main.go", nil, false)
	deep := a.openRel("src/sub/deep.go", nil, false)
	tt.Advance(150 * time.Millisecond)

	mainOff := strings.Index(main.Snapshot().String(), "func")
	deepOff := strings.Index(deep.Snapshot().String(), "Deep")
	injectDiag(t, a, "main.go", editor.Diagnostic{Start: mainOff, End: mainOff + 4, Severity: editor.SeverityError, Message: "main problem"})
	injectDiag(t, a, "src/sub/deep.go", editor.Diagnostic{Start: deepOff, End: deepOff + 4, Severity: editor.SeverityWarning, Message: "deep problem"})
	tt.Advance(100 * time.Millisecond)

	if !a.runCommandByID("editor.action.nextMarker") {
		t.Fatal("nextMarker not registered")
	}
	tt.Advance(150 * time.Millisecond)
	d := a.activeDoc()
	if d == nil || d.Rel != "src/sub/deep.go" || d.State.Cursor() != deepOff {
		t.Fatalf("nextMarker landed doc=%v, want src/sub/deep.go @%d", d, deepOff)
	}
	tt.Key(0, ui.KeyF8)
	tt.Advance(150 * time.Millisecond)
	d = a.activeDoc()
	if d == nil || d.Rel != "main.go" || d.State.Cursor() != mainOff {
		t.Fatalf("F8 landed doc=%v, want main.go @%d", d, mainOff)
	}
	tt.Key(ui.Shift, ui.KeyF8)
	tt.Advance(150 * time.Millisecond)
	d = a.activeDoc()
	if d == nil || d.Rel != "src/sub/deep.go" || d.State.Cursor() != deepOff {
		t.Fatalf("Shift+F8 landed doc=%v, want src/sub/deep.go @%d", d, deepOff)
	}
}

func TestNextDiagnosticNoDiagnosticsToast(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("main.go", nil, false)
	tt.Advance(100 * time.Millisecond)
	toasts := captureToasts(a)
	if !a.runCommandByID("editor.action.nextMarker") {
		t.Fatal("nextMarker not registered")
	}
	if len(*toasts) == 0 || (*toasts)[len(*toasts)-1] != "No diagnostics found." {
		t.Fatalf("toasts = %q, want no-diagnostics toast", *toasts)
	}
}

func TestMoveEditorToPreviousGroupCommand(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("main.go", nil, false)
	a.openRel("note.md", nil, false)
	a.splitEditorRight()
	tt.Advance(100 * time.Millisecond)
	left, right := a.groupAt(0), a.groupAt(1)

	a.focusGroup(left)
	a.activateTab("note.md")
	tt.Advance(50 * time.Millisecond)
	if !a.runCommandByID("workbench.action.moveEditorToPreviousGroup") {
		t.Fatal("moveEditorToPreviousGroup not registered")
	}
	tt.Advance(100 * time.Millisecond)
	if a.focusedGroupPeek().ID != right.ID || right.activeRel() != "note.md" {
		t.Fatalf("prev-group focused=%d active=%q, want right group on note.md", a.focusedGroupPeek().ID, right.activeRel())
	}
	if _, ok := left.fileTab("note.md"); ok {
		t.Fatal("note.md still in left group after previous-group move")
	}
}

func TestToggleFullScreenCommand(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	calls := 0
	orig := toggleFullScreenCmd
	t.Cleanup(func() { toggleFullScreenCmd = orig })
	toggleFullScreenCmd = func(w *mygo.Window) { calls++ }
	if !a.runCommandByID("workbench.action.toggleFullScreen") {
		t.Fatal("toggleFullScreen not registered")
	}
	if calls != 1 {
		t.Fatalf("toggleFullScreenCmd calls = %d, want 1", calls)
	}
}

func TestSplitEditorLeftUpCommands(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("main.go", nil, false)
	tt.Advance(100 * time.Millisecond)

	if !a.runCommandByID("workbench.action.splitEditorLeft") {
		t.Fatal("splitEditorLeft not registered")
	}
	tt.Advance(150 * time.Millisecond)
	if a.groupCount() != 2 {
		t.Fatalf("groups = %d, want 2 after split left", a.groupCount())
	}
	if a.layout.Axis != splitAxisRow {
		t.Fatalf("layout axis = %q, want row", a.layout.Axis)
	}
	if fg := a.focusedGroupPeek(); fg.ID != a.groupAt(0).ID || fg.activeRel() != "main.go" {
		t.Fatalf("split left focused group = %d active %q, want first group on main.go", fg.ID, fg.activeRel())
	}

	if !a.runCommandByID("workbench.action.splitEditorUp") {
		t.Fatal("splitEditorUp not registered")
	}
	tt.Advance(150 * time.Millisecond)
	if a.groupCount() != 3 {
		t.Fatalf("groups = %d, want 3 after split up", a.groupCount())
	}
	if fg := a.focusedGroupPeek(); fg.ID != a.groupAt(0).ID || fg.activeRel() != "main.go" {
		t.Fatalf("split up focused group = %d active %q, want first group on main.go", fg.ID, fg.activeRel())
	}
}

func tabRels(g *editorGroup) []string {
	rels := make([]string, len(g.Tabs))
	for i, t := range g.Tabs {
		rels[i] = t.Rel
	}
	return rels
}

func TestMoveTabInGroupCommands(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("main.go", nil, false)
	a.openRel("note.md", nil, false)
	a.openRel("src/sub/deep.go", nil, false)
	tt.Advance(100 * time.Millisecond)
	g := a.focusedGroupPeek()

	a.activateTab("note.md")
	tt.Advance(50 * time.Millisecond)
	if !a.runCommandByID("workbench.action.moveTabLeftInGroup") {
		t.Fatal("moveTabLeftInGroup not registered")
	}
	if got, want := tabRels(g), []string{"note.md", "main.go", "src/sub/deep.go"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("tabs after move left = %v, want %v", got, want)
	}
	if !a.runCommandByID("workbench.action.moveTabLeftInGroup") {
		t.Fatal("moveTabLeftInGroup not registered")
	}
	if got, want := tabRels(g), []string{"note.md", "main.go", "src/sub/deep.go"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("tabs after clamped move left = %v, want %v", got, want)
	}
	if !a.runCommandByID("workbench.action.moveTabRightInGroup") {
		t.Fatal("moveTabRightInGroup not registered")
	}
	if !a.runCommandByID("workbench.action.moveTabRightInGroup") {
		t.Fatal("moveTabRightInGroup not registered")
	}
	if got, want := tabRels(g), []string{"main.go", "src/sub/deep.go", "note.md"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("tabs after move right x2 = %v, want %v", got, want)
	}
	if tab, ok := g.activeTab(); !ok || tab.Rel != "note.md" {
		t.Fatalf("active tab = %+v want note.md", tab)
	}
	_ = a.runCommandByID("workbench.action.moveTabRightInGroup")
	if got, want := tabRels(g), []string{"main.go", "src/sub/deep.go", "note.md"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("tabs after clamped move right = %v, want %v", got, want)
	}
}

func TestActivateLastTabInGroupCommand(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("main.go", nil, false)
	a.openRel("note.md", nil, false)
	a.openRel("src/sub/deep.go", nil, false)
	tt.Advance(100 * time.Millisecond)

	a.activateTab("main.go")
	tt.Advance(50 * time.Millisecond)
	tt.Key(ui.Alt, ui.Key0)
	tt.Advance(100 * time.Millisecond)
	if got := a.focusedGroupPeek().activeRel(); got != "src/sub/deep.go" {
		t.Fatalf("Alt+0 active = %q, want last tab src/sub/deep.go", got)
	}
}

func TestActivateLastTabSingleTabNoop(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("main.go", nil, false)
	tt.Advance(100 * time.Millisecond)
	if !a.runCommandByID("workbench.action.activateLastTabInGroup") {
		t.Fatal("activateLastTabInGroup not registered")
	}
	tt.Advance(50 * time.Millisecond)
	if got := a.focusedGroupPeek().activeRel(); got != "main.go" {
		t.Fatalf("single-tab Alt+0 active = %q, want main.go unchanged", got)
	}
}
