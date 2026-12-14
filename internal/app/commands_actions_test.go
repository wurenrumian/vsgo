package app

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/lsp"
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

func TestGitWriteCommandsPack(t *testing.T) {
	a, tt := openGitFixture(t)
	dir := a.proj.T.RootAbs()
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n// v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "extra.txt"), []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.refreshGit()
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		return st != nil && st.Files["main.go"].Worktree == 'M' && st.Files["extra.txt"].Untracked
	}) {
		t.Fatalf("fixture git status never settled: %+v", a.gitState.status.Peek())
	}

	a.openRel("main.go", nil, false)
	tt.Advance(100 * time.Millisecond)

	// git.stageActiveFile stages the active file only (no default key).
	if !a.runCommandByID("git.stageActiveFile") {
		t.Fatal("git.stageActiveFile missing")
	}
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		return st != nil && st.Files["main.go"].Staged == 'M'
	}) {
		t.Fatalf("git.stageActiveFile did not stage main.go; status=%+v", a.gitState.status.Peek())
	}
	if st := a.gitState.status.Peek(); st.Files["extra.txt"].Staged == 'A' {
		t.Fatalf("git.stageActiveFile unexpectedly staged extra.txt")
	}

	// git.unstageActiveFile unstages main.go.
	if !a.runCommandByID("git.unstageActiveFile") {
		t.Fatal("git.unstageActiveFile missing")
	}
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		return st != nil && (st.Files["main.go"].Staged == '.' || st.Files["main.go"].Staged == ' ' || st.Files["main.go"].Staged == 0)
	}) {
		t.Fatalf("git.unstageActiveFile did not unstage main.go; status=%+v", a.gitState.status.Peek())
	}

	// git.stageAll stages both files, git.unstageAll unstages both.
	if !a.runCommandByID("git.stageAll") {
		t.Fatal("git.stageAll missing")
	}
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		return st != nil && st.Files["main.go"].Staged == 'M' && st.Files["extra.txt"].Staged == 'A'
	}) {
		t.Fatalf("git.stageAll did not stage both files; status=%+v", a.gitState.status.Peek())
	}
	if !a.runCommandByID("git.unstageAll") {
		t.Fatal("git.unstageAll missing")
	}
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		unstaged := func(c byte) bool { return c == '.' || c == ' ' || c == 0 }
		return st != nil && unstaged(st.Files["main.go"].Staged) &&
			(st.Files["extra.txt"].Untracked || unstaged(st.Files["extra.txt"].Staged))
	}) {
		t.Fatalf("git.unstageAll did not unstage both files; status=%+v", a.gitState.status.Peek())
	}

	// git.commit reveals SCM sidebar and focuses the commit message field.
	a.setSidebarVisible(false)
	tt.Advance(50 * time.Millisecond)
	if !a.runCommandByID("git.commit") {
		t.Fatal("git.commit missing")
	}
	if !pollUntil(tt, func() bool {
		return a.sidebarVisible.Peek() && a.activity.Peek() == "git" && a.gitState.msgEl.Focused()
	}) {
		t.Fatalf("git.commit did not reveal SCM + focus msg: visible=%v activity=%q focused=%v",
			a.sidebarVisible.Peek(), a.activity.Peek(), a.gitState.msgEl.Focused())
	}
}

func TestPromotedEditorCommands(t *testing.T) {
	dir := writeViewsFixture(t)
	if err := os.WriteFile(filepath.Join(dir, "lines.txt"), []byte("cherry  \napple\nbanana\napple\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a, tt := openViewsApp(t, dir)
	d := a.openRel("lines.txt", nil, false)
	if d == nil || d.State == nil {
		t.Fatal("openRel failed")
	}
	d.Transient = true
	a.previewRel = d.Rel
	tt.Advance(100 * time.Millisecond)

	// Pure selection command must not pin a transient preview tab.
	d.State.Run(editor.SelectAll)
	tt.Key(ui.Shift|ui.Alt, ui.KeyI)
	tt.Advance(50 * time.Millisecond)
	if !d.Transient {
		t.Fatal("Shift+Alt+I (selection-only) pinned transient preview tab")
	}
	if n := len(d.State.Selections()); n < 2 {
		t.Fatalf("Shift+Alt+I selections = %d, want multiple cursors", n)
	}

	// Trim trailing whitespace + Sort + Unique mutate buffer and pin preview.
	d.State.Run(editor.SelectAll)
	if !a.runCommandByID("editor.action.trimTrailingWhitespace") {
		t.Fatal("trimTrailingWhitespace missing")
	}
	if d.Transient {
		t.Fatal("text-mutating command did not pin transient preview tab")
	}
	if strings.Contains(d.Buffer.String(), "  \n") {
		t.Fatalf("trailing whitespace remained: %q", d.Buffer.String())
	}

	d.State.Run(editor.SelectAll)
	if !a.runCommandByID("editor.action.sortLinesAscending") {
		t.Fatal("sortLinesAscending missing")
	}
	d.State.Run(editor.SelectAll)
	if !a.runCommandByID("editor.action.uniqueLines") {
		t.Fatal("uniqueLines missing")
	}
	got := strings.TrimSpace(d.Buffer.String())
	if got != "apple\nbanana\ncherry" {
		t.Fatalf("after sort+unique = %q, want %q", got, "apple\nbanana\ncherry")
	}

	// Transform to uppercase via command palette registry.
	d.State.Run(editor.SelectAll)
	if !a.runCommandByID("editor.action.transformToUppercase") {
		t.Fatal("transformToUppercase missing")
	}
	if got := strings.TrimSpace(d.Buffer.String()); got != "APPLE\nBANANA\nCHERRY" {
		t.Fatalf("after uppercase = %q, want %q", got, "APPLE\nBANANA\nCHERRY")
	}
}

func TestOpenFileCommandInsideAndOutsideProject(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	inside := filepath.Join(dir, "main.go")
	a.openFileDialog = func() ([]string, error) {
		return []string{inside}, nil
	}
	tt.Key(ui.Cmd, ui.KeyO)
	tt.Advance(150 * time.Millisecond)
	if d := a.activeDoc(); d == nil || d.Rel != "main.go" {
		t.Fatalf("Cmd+O inside project active = %v, want main.go", d)
	}

	// Empty window opens a picked file through OpenFileOnlyLaunch.
	extDir := t.TempDir()
	extFile := filepath.Join(extDir, "note.txt")
	if err := os.WriteFile(extFile, []byte("hello outside\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a2 := New()
	closeAppOnCleanup(t, a2)
	tt2 := ui.NewTester(a2.View, 1000, 700)
	t.Cleanup(tt2.Close)
	tt2.Advance(100 * time.Millisecond)
	a2.openFileDialog = func() ([]string, error) {
		return []string{extFile}, nil
	}
	tt2.Key(ui.Cmd, ui.KeyO)
	if !pollUntil(tt2, func() bool {
		d := a2.activeDoc()
		return d != nil && d.Rel == "note.txt"
	}) {
		t.Fatalf("Cmd+O on empty window did not open note.txt; active=%v", a2.activeDoc())
	}
}

func TestQuickFixCommandAppliesChosenEditAndEmptyToasts(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	d := a.openRel("main.go", nil, false)
	if d == nil {
		t.Fatal("openRel failed")
	}
	d.Buffer.Edit(editor.Edit{Start: 0, End: d.Buffer.Len(), Text: "package main\nfunc foo() {}\n"})
	tt.Advance(100 * time.Millisecond)
	toasts := captureToasts(a)

	var gotStart, gotEnd int
	a.codeActionSource = func(_ context.Context, uri string, startOff, endOff int) ([]lsp.CodeAction, error) {
		gotStart, gotEnd = startOff, endOff
		return []lsp.CodeAction{
			{
				Title: "Rename foo to bar",
				Kind:  "quickfix",
				Edits: []lsp.Edit{{
					URI: uri, StartLine: 1, StartChar: 5, EndLine: 1, EndChar: 8,
					NewText: "bar", Encoding: "utf-8",
				}},
			},
		}, nil
	}
	d.State.GoTo(editor.Pos{Line: 1, Col: 5})
	tt.Key(ui.Cmd, ui.KeyPeriod)
	if !pollUntil(tt, func() bool {
		return a.pickerOpen.Peek() && a.pickerMode.Peek() == "codeactions" && tt.HasText("Rename foo to bar")
	}) {
		t.Fatalf("Cmd+. did not show Quick Fix picker: open=%v mode=%q texts=%q",
			a.pickerOpen.Peek(), a.pickerMode.Peek(), tt.Texts())
	}
	if gotStart != gotEnd || gotStart <= 0 {
		t.Fatalf("caret codeAction range = [%d,%d], want caret offset > 0", gotStart, gotEnd)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Advance(100 * time.Millisecond)
	if !strings.Contains(d.Buffer.String(), "func bar()") {
		t.Fatalf("Quick Fix edit not applied: %q", d.Buffer.String())
	}

	// No available actions -> toast, picker stays closed.
	a.codeActionSource = func(context.Context, string, int, int) ([]lsp.CodeAction, error) {
		return nil, nil
	}
	a.QuickFixActive()
	if !pollUntil(tt, func() bool { return len(*toasts) > 0 }) {
		t.Fatal("empty Quick Fix did not toast")
	}
	if a.pickerOpen.Peek() {
		t.Fatal("empty Quick Fix opened picker")
	}
}

func TestFormatSelectionCommandAndUnsupportedFallback(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	d := a.openRel("main.go", nil, false)
	if d == nil {
		t.Fatal("openRel failed")
	}
	d.Buffer.Edit(editor.Edit{Start: 0, End: d.Buffer.Len(), Text: "package main\nvar   x=1\nvar y = 2\n"})
	tt.Advance(100 * time.Millisecond)
	toasts := captureToasts(a)

	var gotStart, gotEnd int
	a.rangeFormatSource = func(_ context.Context, uri string, startOff, endOff, tabSize int, insertSpaces bool) ([]lsp.Edit, error) {
		gotStart, gotEnd = startOff, endOff
		return []lsp.Edit{{
			URI: uri, StartLine: 1, StartChar: 0, EndLine: 1, EndChar: 9,
			NewText: "var x = 1", Encoding: "utf-8",
		}}, nil
	}
	// Empty selection on line 1 expands to the full line.
	d.State.GoTo(editor.Pos{Line: 1, Col: 3})
	if !a.runCommandByID("editor.action.formatSelection") {
		t.Fatal("formatSelection not registered")
	}
	if !pollUntil(tt, func() bool {
		return strings.Contains(d.Buffer.String(), "var x = 1")
	}) {
		t.Fatalf("Format Selection did not apply edit: %q", d.Buffer.String())
	}
	if gotEnd <= gotStart {
		t.Fatalf("empty-selection Format Selection range = [%d,%d], want expanded line", gotStart, gotEnd)
	}

	// Unsupported server -> friendly toast.
	a.rangeFormatSource = func(context.Context, string, int, int, int, bool) ([]lsp.Edit, error) {
		return nil, lsp.ErrUnsupportedRangeFormat
	}
	a.FormatSelectionActive()
	if !pollUntil(tt, func() bool { return len(*toasts) > 0 }) {
		t.Fatal("unsupported Format Selection did not toast")
	}
	if !strings.Contains((*toasts)[len(*toasts)-1], "range formatting") {
		t.Fatalf("unsupported toast = %q, want range formatting message", (*toasts)[len(*toasts)-1])
	}
}

func TestWorkspaceSymbolsCommandPickerJumpAndUnsupported(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	d := a.openRel("main.go", nil, false)
	if d == nil {
		t.Fatal("openRel failed")
	}
	d.Buffer.Edit(editor.Edit{Start: 0, End: d.Buffer.Len(), Text: "package main\n\nfunc TargetSym() {}\n"})
	tt.Advance(100 * time.Millisecond)
	toasts := captureToasts(a)

	a.wsSymbolSource = func(_ context.Context, query string) ([]lsp.WorkspaceSymbol, error) {
		return []lsp.WorkspaceSymbol{{
			Name:      "TargetSym",
			Container: "main",
			Location:  lsp.Location{URI: d.URI(), Line: 2, Character: 5, Encoding: "utf-8"},
		}}, nil
	}
	tt.Key(ui.Cmd, ui.KeyT)
	if !pollUntil(tt, func() bool {
		return a.pickerOpen.Peek() && a.pickerMode.Peek() == "wsSymbols" && tt.HasText("TargetSym")
	}) {
		t.Fatalf("Cmd+T did not show workspace symbols: open=%v mode=%q texts=%q",
			a.pickerOpen.Peek(), a.pickerMode.Peek(), tt.Texts())
	}
	// Pressing Cmd+T again toggles closed.
	tt.Key(ui.Cmd, ui.KeyT)
	tt.Advance(100 * time.Millisecond)
	if a.pickerOpen.Peek() {
		t.Fatal("second Cmd+T did not close workspace symbols picker")
	}
	// Reopen and jump to symbol line 2.
	tt.Key(ui.Cmd, ui.KeyT)
	if !pollUntil(tt, func() bool { return tt.HasText("TargetSym") }) {
		t.Fatal("reopen Cmd+T missing TargetSym")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Advance(150 * time.Millisecond)
	if got := d.Buffer.Pos(d.State.Cursor()).Line; got != 2 {
		t.Fatalf("cursor line after workspace symbol jump = %d, want 2", got)
	}

	// Unsupported server closes picker and toasts.
	a.wsSymbolSource = func(context.Context, string) ([]lsp.WorkspaceSymbol, error) {
		return nil, lsp.ErrUnsupportedWorkspaceSymbol
	}
	tt.Key(ui.Cmd, ui.KeyT)
	if !pollUntil(tt, func() bool { return len(*toasts) > 0 && !a.pickerOpen.Peek() }) {
		t.Fatalf("unsupported workspace symbols did not toast and close: toasts=%q open=%v", *toasts, a.pickerOpen.Peek())
	}
}

func TestShowHoverCommandTriggersOnHoverAtCaret(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	d := a.openRel("main.go", nil, false)
	if d == nil || d.State == nil {
		t.Fatal("openRel failed")
	}
	d.Buffer.Edit(editor.Edit{Start: 0, End: d.Buffer.Len(), Text: "package main\nfunc alpha() {}\n"})
	tt.Advance(100 * time.Millisecond)

	hoverOff := -1
	d.State.OnHover = func(r editor.HoverRequest) {
		hoverOff = r.Offset
	}
	d.State.GoTo(editor.Pos{Line: 1, Col: 6})
	wantOff := d.State.Cursor()
	if !a.runCommandByID("editor.action.showHover") {
		t.Fatal("editor.action.showHover not registered")
	}
	if hoverOff != wantOff {
		t.Fatalf("showHover offset = %d, want caret %d", hoverOff, wantOff)
	}
}
