package app

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// T-0073: one click enters. The framework list's press only chooses
// (Select); these tests pin the first-click (unselected or
// preselected row) and re-click (already-selected row) entry paths
// per surface, against the same end state Enter produces.

// Picker: the first row is preselected on open, yet a single click
// on it must run Enter's path (floating open, picker closed) —
// before T-0073 it only re-selected the row.
func TestPickerSingleClickFirstRowFloats(t *testing.T) {
	a, tt := openTreeApp(t)
	items := openFilesPickerPoll(t, a, tt)
	first := items[0]
	if got := a.pickerSel.Peek(); got != first.ID {
		t.Fatalf("pickerSel = %q, want preselected first row %q", got, first.ID)
	}
	anchor := pickerCardAnchorFor(t, a, tt)
	pt := ui.Point{X: anchor.X + 300, Y: anchor.Y + anchor.H + 6 + 12}
	tt.ClickAt(pt)
	tt.Advance(200 * time.Millisecond)
	if a.pickerOpen.Peek() {
		t.Fatal("single click on the preselected row did not close the picker")
	}
	if got := a.activeRel.Peek(); got != first.Rel {
		t.Fatalf("single click opened %q, want first row %q (pt=%+v)", got, first.Rel, pt)
	}
	d, ok := a.bufs.Get(first.Rel)
	if !ok || !d.Transient {
		t.Fatalf("single click should float like Enter: ok=%v doc=%+v", ok, d)
	}
	if a.previewRel != first.Rel {
		t.Errorf("previewRel = %q, want %q", a.previewRel, first.Rel)
	}
}

// Command palette: a single click on a command row runs it (the
// Enter outcome), closing the picker.
func TestPickerSingleClickCommandRuns(t *testing.T) {
	a, tt := openTreeApp(t)
	tt.Key(ui.Cmd|ui.Shift, ui.KeyP)
	tt.Advance(150 * time.Millisecond)
	tt.Type("show search")
	if !pollUntil(tt, func() bool {
		items := a.pickerItems.Peek()
		return len(items) > 0 && items[0].CmdID == "workbench.view.search"
	}) {
		t.Fatalf("palette never filtered to Show Search: %+v", a.pickerItems.Peek())
	}
	anchor := pickerCardAnchorFor(t, a, tt)
	tt.ClickAt(ui.Point{X: anchor.X + 300, Y: anchor.Y + anchor.H + 6 + 12})
	tt.Advance(200 * time.Millisecond)
	if a.pickerOpen.Peek() {
		t.Fatal("single click on a command row did not close the picker")
	}
	if got := a.activity.Peek(); got != "search" {
		t.Fatalf("activity = %q after single click, want search (Enter outcome)", got)
	}
}

// Tree: re-clicking the already-selected file row re-previews it
// after the user has moved to another doc (T-0071 semantics kept:
// still floating, never pinned by a single click).
func TestTreeReclickSelectedFileRePreviews(t *testing.T) {
	a, tt := openTreeApp(t)
	if err := tt.Click("src"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(50 * time.Millisecond)
	if err := tt.Click("top.go"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if got := a.activeRel.Peek(); got != "src/top.go" {
		t.Fatalf("setup: activeRel = %q after first click", got)
	}
	a.openRel("README.md", nil, false)
	tt.Advance(100 * time.Millisecond)
	if err := tt.Click("top.go"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(150 * time.Millisecond)
	if got := a.activeRel.Peek(); got != "src/top.go" {
		t.Fatalf("re-click on selected tree row: activeRel = %q, want src/top.go", got)
	}
	d, ok := a.bufs.Get("src/top.go")
	if !ok || !d.Transient {
		t.Fatalf("re-click should stay floating: ok=%v doc=%+v", ok, d)
	}
}

// Search: first click on a result previews it at its line (watch
// path); a re-click on the already-selected result lands there
// again after moving away.
func TestSearchReclickResultReopens(t *testing.T) {
	skipIfNoRg(t)
	a, tt := openTreeApp(t)
	a.activity.Set("search")
	tt.Advance(100 * time.Millisecond)
	a.search.query.Set("deep")
	if !pollUntil(tt, func() bool { return len(a.search.results.Peek()) > 0 }) {
		t.Fatal("search produced no results")
	}
	tt.Advance(150 * time.Millisecond)
	if err := tt.Click("Deep"); err != nil {
		t.Fatalf("first click on search result: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(150 * time.Millisecond)
	if got := a.activeRel.Peek(); got != "src/sub/deep.go" {
		t.Fatalf("first click: activeRel = %q, want src/sub/deep.go", got)
	}
	a.openRel("src/top.go", nil, false)
	tt.Advance(100 * time.Millisecond)
	if err := tt.Click("Deep"); err != nil {
		t.Fatalf("re-click on selected search result: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(150 * time.Millisecond)
	if got := a.activeRel.Peek(); got != "src/sub/deep.go" {
		t.Fatalf("re-click: activeRel = %q, want src/sub/deep.go", got)
	}
	d := a.activeDoc()
	if d == nil {
		t.Fatal("no active doc after search re-click")
	}
	if pos := d.State.CursorPos(); pos.Line != 2 {
		t.Errorf("cursor line = %d, want 2 (the Deep line)", pos.Line)
	}
}

// SCM: re-clicking the already-selected change row reopens its diff.
func TestSourceControlReclickReopensDiff(t *testing.T) {
	skipIfShort(t)
	a, tt := openGitFixture(t)
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		return st != nil && !st.NotRepo && len(st.Files) > 0
	}) {
		t.Fatalf("git status never arrived: %+v", a.gitState.status.Peek())
	}
	a.activity.Set("git")
	tt.Advance(150 * time.Millisecond)
	if err := tt.Click("untracked.go"); err != nil {
		t.Fatal(err)
	}
	if !pollUntil(tt, func() bool { return a.gitState.diffRel.Peek() == "untracked.go" }) {
		t.Fatalf("first click did not open diff (diffRel=%q)", a.gitState.diffRel.Peek())
	}
	a.gitState.diffRel.Set("")
	tt.Advance(100 * time.Millisecond)
	if err := tt.Click("untracked.go"); err != nil {
		t.Fatal(err)
	}
	if !pollUntil(tt, func() bool { return a.gitState.diffRel.Peek() == "untracked.go" }) {
		t.Fatalf("re-click on selected row did not reopen diff (diffRel=%q)", a.gitState.diffRel.Peek())
	}
}

// COMMITS: re-clicking the selected commit row re-shows its card
// (card body cleared without clearing the selection, which the
// normal close path would do).
func TestCommitRowReclickReshowsCard(t *testing.T) {
	skipIfShort(t)
	a, tt := openGitFixture(t)
	openCommitCard(t, a, tt)
	a.gitState.commitStat.Set("")
	tt.Advance(100 * time.Millisecond)
	if err := tt.Click("init"); err != nil {
		t.Fatal(err)
	}
	if !pollUntil(tt, func() bool { return strings.Contains(a.gitState.commitStat.Peek(), "init") }) {
		t.Fatalf("re-click on selected commit did not reshow stats: %q", a.gitState.commitStat.Peek())
	}
}

// Problems: re-clicking the selected diagnostic row jumps again
// after the caret/active doc moved away.
func TestProblemReclickJumpsAgain(t *testing.T) {
	a, tt := openTreeApp(t)
	deep := a.openRel("src/sub/deep.go", nil, false)
	a.openRel("src/top.go", nil, false)
	tt.Advance(150 * time.Millisecond)
	off := strings.Index(deep.Snapshot().String(), "Deep")
	injectDiag(t, a, "src/sub/deep.go", editor.Diagnostic{
		Start: off, End: off + 4,
		Severity: editor.SeverityError,
		Message:  "undefined: Deep",
		Source:   "testls",
	})
	a.showProblems.Set(true)
	tt.Advance(150 * time.Millisecond)
	// The fixture's real gopls can retract the injected diagnostic
	// at any moment (its publish replaces ours wholesale); under
	// full-suite load that lands between the two clicks and empties
	// the panel. Re-inject the same diagnostic if the row vanished
	// so the click target exists; asserted end state is unchanged.
	ensureDiagRow := func() {
		if pollUntil(tt, func() bool { return slices.Contains(tt.Texts(), "undefined: Deep") }) {
			return
		}
		injectDiag(t, a, "src/sub/deep.go", editor.Diagnostic{
			Start: off, End: off + 4,
			Severity: editor.SeverityError,
			Message:  "undefined: Deep",
			Source:   "testls",
		})
		if !pollUntil(tt, func() bool { return slices.Contains(tt.Texts(), "undefined: Deep") }) {
			t.Fatalf("problem row missing even after re-inject; texts=%q", tt.Texts())
		}
	}
	ensureDiagRow()
	if err := tt.Click("undefined: Deep"); err != nil {
		t.Fatalf("first click on problem row: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(150 * time.Millisecond)
	// Move the caret away inside the same doc (switching docs can
	// let the LSP retract the injected diagnostics): the re-click
	// must land it back on the diagnostic line.
	cur := a.activeDoc()
	if cur == nil {
		t.Fatal("no active doc after first problem click")
	}
	cur.State.GoTo(editor.Pos{Line: 0, Col: 0})
	tt.Advance(100 * time.Millisecond)
	ensureDiagRow()
	if err := tt.Click("undefined: Deep"); err != nil {
		t.Fatalf("re-click on problem row: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(150 * time.Millisecond)
	if got := a.activeRel.Peek(); got != "src/sub/deep.go" {
		t.Fatalf("re-click: activeRel = %q, want src/sub/deep.go", got)
	}
	d := a.activeDoc()
	if d == nil {
		t.Fatal("no active doc after problem re-click")
	}
	if pos := d.State.CursorPos(); pos.Line != 2 {
		t.Errorf("cursor line = %d, want 2", pos.Line)
	}
}

// Blame: re-clicking the selected blame row jumps again.
func TestBlameRowReclickJumpsAgain(t *testing.T) {
	a, tt, _ := openBlameApp(t)
	a.openRel("blame.go", nil, false)
	tt.Advance(200 * time.Millisecond)
	if !a.runCommandByID("git.blame") {
		t.Fatal("git.blame command missing")
	}
	if !pollUntil(tt, func() bool { return len(a.gitState.blameLines.Peek()) == 3 }) {
		t.Fatal("blame never loaded")
	}
	tt.Advance(150 * time.Millisecond)
	if err := tt.Click("second subject"); err != nil {
		t.Fatalf("first click on blame row: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(150 * time.Millisecond)
	a.openRel("go.mod", nil, false)
	tt.Advance(150 * time.Millisecond)
	if err := tt.Click("second subject"); err != nil {
		t.Fatalf("re-click on blame row: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(200 * time.Millisecond)
	if got := a.activeRel.Peek(); got != "blame.go" {
		t.Fatalf("re-click: activeRel = %q, want blame.go", got)
	}
	d := a.activeDoc()
	if d == nil {
		t.Fatal("no active doc after blame re-click")
	}
	if pos := d.State.CursorPos(); pos.Line != 2 {
		t.Errorf("cursor line = %d, want 2 (Ln 3)", pos.Line)
	}
}
