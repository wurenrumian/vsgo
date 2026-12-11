package app

import (
	"path"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// Batch30 W1: double-click pin must land on the SECOND press's row,
// synchronously at that press, even when the framework's click count
// for the second press is 1 (row element rebuilt after the first
// click's preview open, system count expired during the editor
// switch, …). Each test drives press1 -> release1 -> a large Advance
// (the first click's editor-switch cost) -> press2 with Clicks=1 and
// asserts the pin BEFORE release2, then that release2 does not undo it.

// centerOf finds the center of the element labeled/showing s.
func centerOf(t *testing.T, tt *ui.Tester, s string) ui.Point {
	t.Helper()
	rect, ok := tt.Find(s)
	if !ok {
		t.Fatalf("%q not found; texts=%q", s, tt.Texts())
	}
	return ui.Point{X: rect.X + rect.W/2, Y: rect.Y + rect.H/2}
}

func expandTreeToDeep(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if err := tt.Click("src"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(50 * time.Millisecond)
	if err := tt.Click("sub"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(50 * time.Millisecond)
}

// Tree: press1 previews deep.go; a 600ms editor-switch gap; press2
// with framework Clicks=1 still pins deep.go at the press.
func TestTreeSecondPressPinsDespiteClickCountReset(t *testing.T) {
	a, tt := openTreeApp(t)
	expandTreeToDeep(t, tt)
	c := centerOf(t, tt, "deep.go")

	tt.PressButton(c, 0, 1)
	tt.ReleaseButton(c, 0)
	tt.Advance(600 * time.Millisecond) // first-click preview/editor cost
	d, ok := a.bufs.Get("src/sub/deep.go")
	if !ok || !d.Transient {
		t.Fatalf("press1 should preview deep.go transient: ok=%v doc=%+v", ok, d)
	}
	if a.previewRel != "src/sub/deep.go" {
		t.Fatalf("previewRel = %q after press1, want src/sub/deep.go", a.previewRel)
	}

	c = centerOf(t, tt, "deep.go")
	tt.PressButton(c, 0, 1) // framework count reset to 1, as after a row rebuild
	if d.Transient {
		t.Fatal("press2 did not pin deep.go before release (Transient still true)")
	}
	if a.previewRel != "" {
		t.Errorf("previewRel = %q after press2 pin, want empty", a.previewRel)
	}
	tt.ReleaseButton(c, 0)
	tt.Advance(150 * time.Millisecond)
	if d.Transient {
		t.Error("release2 (reclick path) demoted the press2 pin")
	}
}

// Wrong-row guard: press1 on README.md, press2 lands on top.go within
// the window — the pin must land on top.go (the pressed row), and
// README.md must not be pinned.
func TestTreeSecondPressWrongRowPinsPressedRow(t *testing.T) {
	a, tt := openTreeApp(t)
	if err := tt.Click("src"); err != nil { // expand so top.go is visible; folder press arms no gesture
		t.Fatal(err)
	}
	tt.Advance(50 * time.Millisecond)

	c := centerOf(t, tt, "README.md")
	tt.PressButton(c, 0, 1)
	tt.ReleaseButton(c, 0)
	tt.Advance(600 * time.Millisecond)
	rd, ok := a.bufs.Get("README.md")
	if !ok || !rd.Transient {
		t.Fatalf("press1 should preview README.md transient: ok=%v doc=%+v", ok, rd)
	}

	c = centerOf(t, tt, "top.go")
	tt.PressButton(c, 0, 1)
	td, ok := a.bufs.Get("src/top.go")
	if !ok {
		t.Fatal("press2 on top.go row did not open top.go")
	}
	if td.Transient {
		t.Fatal("press2 on top.go did not pin top.go before release")
	}
	if rd.Transient != true {
		if _, still := a.bufs.Get("README.md"); still {
			t.Error("README.md was pinned by a press2 that landed on top.go")
		}
	}
	tt.ReleaseButton(c, 0)
	tt.Advance(150 * time.Millisecond)
	if td.Transient {
		t.Error("release2 demoted top.go pin")
	}
	if rd2, ok := a.bufs.Get("README.md"); ok && !rd2.Transient {
		t.Error("README.md pinned after release2 (wrong-row pin)")
	}
}

// Search: same press1/gap/press2 sequence on a result row pins that
// result's file at press2.
func TestSearchSecondPressPinsDespiteClickCountReset(t *testing.T) {
	skipIfNoRg(t)
	a, tt := openTreeApp(t)
	a.activity.Set("search")
	tt.Advance(100 * time.Millisecond)
	a.search.query.Set("deep")
	if !pollUntil(tt, func() bool { return len(a.search.results.Peek()) > 0 }) {
		t.Fatal("search produced no results")
	}
	tt.Advance(150 * time.Millisecond)

	c := centerOf(t, tt, "Deep")
	tt.PressButton(c, 0, 1)
	tt.ReleaseButton(c, 0)
	tt.Advance(600 * time.Millisecond)
	d, ok := a.bufs.Get("src/sub/deep.go")
	if !ok || !d.Transient {
		t.Fatalf("press1 should preview deep.go transient: ok=%v doc=%+v", ok, d)
	}

	c = centerOf(t, tt, "Deep")
	tt.PressButton(c, 0, 1)
	if d.Transient {
		t.Fatal("press2 did not pin deep.go before release")
	}
	if a.previewRel != "" {
		t.Errorf("previewRel = %q after press2 pin, want empty", a.previewRel)
	}
	tt.ReleaseButton(c, 0)
	tt.Advance(150 * time.Millisecond)
	if d.Transient {
		t.Error("release2 (reclick path) demoted the press2 pin")
	}
}

// Problems: single-click already pins (openRel landing, pre-existing
// semantics); the press1/gap/press2 sequence must keep the pin on the
// pressed diagnostic's file.
func TestProblemSecondPressKeepsPinOnPressedFile(t *testing.T) {
	a, tt := openTreeApp(t)
	deep := a.openRel("src/sub/deep.go", nil, false)
	a.openRel("src/top.go", nil, false)
	tt.Advance(150 * time.Millisecond)
	offBytes := strings.Index(deep.Snapshot().String(), "Deep")
	if offBytes < 0 {
		t.Fatal("fixture deep.go has no Deep")
	}
	inject := func() {
		injectDiag(t, a, "src/sub/deep.go", editor.Diagnostic{
			Start: offBytes, End: offBytes + 4,
			Severity: editor.SeverityError, Message: "undefined: Deep", Source: "testls",
		})
	}
	inject()
	a.showProblems.Set(true)
	tt.Advance(150 * time.Millisecond)
	ensure := func() {
		if pollUntil(tt, func() bool { return slices.Contains(tt.Texts(), "undefined: Deep") }) {
			return
		}
		inject()
		if !pollUntil(tt, func() bool { return slices.Contains(tt.Texts(), "undefined: Deep") }) {
			t.Fatalf("problem row missing; texts=%q", tt.Texts())
		}
	}
	ensure()
	c := centerOf(t, tt, "undefined: Deep")
	tt.PressButton(c, 0, 1)
	tt.ReleaseButton(c, 0)
	tt.Advance(600 * time.Millisecond)
	ensure()
	c = centerOf(t, tt, "undefined: Deep")
	tt.PressButton(c, 0, 1)
	// Problems pin on the first landing already; assert the pinned
	// state is the pressed row's file at press2, before release2.
	if got := a.activeRel.Peek(); got != "src/sub/deep.go" {
		t.Fatalf("activeRel at press2 = %q, want src/sub/deep.go", got)
	}
	d, ok := a.bufs.Get("src/sub/deep.go")
	if !ok || d.Transient {
		t.Fatalf("press2: deep.go should be pinned: ok=%v transient=%v", ok, ok && d.Transient)
	}
	tt.ReleaseButton(c, 0)
	tt.Advance(150 * time.Millisecond)
	if d.Transient {
		t.Error("release2 demoted the problems pin")
	}
}

// Blame: same sequence; the pin target is the blamed file of the
// pressed row.
func TestBlameSecondPressKeepsPinOnPressedFile(t *testing.T) {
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

	c := centerOf(t, tt, "second subject")
	tt.PressButton(c, 0, 1)
	tt.ReleaseButton(c, 0)
	tt.Advance(600 * time.Millisecond)
	if got := a.activeRel.Peek(); got != "blame.go" {
		t.Fatalf("press1: activeRel = %q, want blame.go", got)
	}
	c = centerOf(t, tt, "second subject")
	tt.PressButton(c, 0, 1)
	d, ok := a.bufs.Get("blame.go")
	if !ok || d.Transient {
		t.Fatalf("press2: blame.go should be pinned: ok=%v transient=%v", ok, ok && d.Transient)
	}
	tt.ReleaseButton(c, 0)
	tt.Advance(150 * time.Millisecond)
	if d.Transient {
		t.Error("release2 demoted the blame pin")
	}
}

// SCM: same sequence; the pin target is the pressed change row's file.
func TestScmSecondPressKeepsPinOnPressedFile(t *testing.T) {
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

	c := centerOf(t, tt, "untracked.go")
	tt.PressButton(c, 0, 1)
	tt.ReleaseButton(c, 0)
	if !pollUntil(tt, func() bool { return a.gitState.diffRel.Peek() == "untracked.go" }) {
		t.Fatalf("press1 did not open diff (diffRel=%q)", a.gitState.diffRel.Peek())
	}
	tt.Advance(600 * time.Millisecond)
	c = centerOf(t, tt, "untracked.go")
	tt.PressButton(c, 0, 1)
	d, ok := a.bufs.Get("untracked.go")
	if !ok || d.Transient {
		t.Fatalf("press2: untracked.go should be pinned: ok=%v transient=%v", ok, ok && d.Transient)
	}
	tt.ReleaseButton(c, 0)
	tt.Advance(150 * time.Millisecond)
	if d.Transient {
		t.Error("release2 demoted the SCM pin")
	}
}

// Picker tradeoff (batch30 W1 (a)): a single click on a picker row
// executes immediately and floats the file (batch26 semantics kept);
// the deterministic pin path afterwards is the double-press on the
// file's TAB, which pins at the second press.
func TestPickerSingleClickFloatsThenTabDoublePressPins(t *testing.T) {
	a, tt := openTreeApp(t)
	// Land src/top.go floating via a picker single click: the tree
	// stays collapsed, so the "top.go" label exists only on its tab
	// (the breadcrumb carries the full rel), keeping the tab presses
	// below unambiguous.
	a.openFilesPicker()
	if !pollUntil(tt, func() bool { return a.fileCandsVer.Peek() > 0 }) {
		t.Fatal("picker candidates never arrived")
	}
	tt.Advance(100 * time.Millisecond)
	tt.Type("top.go")
	tt.Advance(100 * time.Millisecond)
	anchor := pickerCardAnchorFor(t, a, tt)
	pt := ui.Point{X: anchor.X + 300, Y: anchor.Y + anchor.H + 6 + 12}
	tt.ClickAt(pt)
	tt.Advance(200 * time.Millisecond)
	if a.pickerOpen.Peek() {
		t.Fatal("single picker click did not close the picker")
	}
	d, ok := a.bufs.Get("src/top.go")
	if !ok || !d.Transient {
		t.Fatalf("picker single click should float src/top.go: ok=%v doc=%+v", ok, d)
	}

	// Double-press the tab itself (re-find between presses: the bar
	// may rebuild after press1's activation).
	tabLabel := path.Base("src/top.go")
	c := centerOf(t, tt, tabLabel)
	tt.PressButton(c, 0, 1)
	tt.ReleaseButton(c, 0)
	tt.Advance(600 * time.Millisecond)
	if !d.Transient {
		t.Fatal("first tab press should keep the tab floating")
	}
	c = centerOf(t, tt, tabLabel)
	tt.PressButton(c, 0, 1)
	if d.Transient {
		t.Fatal("second tab press did not pin before release")
	}
	if a.previewRel != "" {
		t.Errorf("previewRel = %q after tab pin, want empty", a.previewRel)
	}
	tt.ReleaseButton(c, 0)
	tt.Advance(150 * time.Millisecond)
	if d.Transient {
		t.Error("tab release2 demoted the pin (tab click must keep pin state)")
	}
}
