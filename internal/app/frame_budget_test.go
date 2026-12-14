package app

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/transport"
)

// Frame budgets: deterministic Stats() counts, never wall clock.
// Baseline commit c2f2439 (batch56 master). Budgets are anchored to
// measured deltas below; see docs/TESTING.md "Frame budgets".

func fbDiff(before, after ui.Stats) ui.Stats {
	return ui.Stats{
		Frames: after.Frames - before.Frames, Made: after.Made - before.Made,
		Measured: after.Measured - before.Measured, Arranged: after.Arranged - before.Arranged,
		Shaped: after.Shaped - before.Shaped, Painted: after.Painted - before.Painted,
		Reused: after.Reused - before.Reused, Moved: after.Moved - before.Moved,
		Bindings: after.Bindings - before.Bindings, Restyled: after.Restyled - before.Restyled,
	}
}

func fbAssertMade(t *testing.T, name string, before, after ui.Stats, budget int) ui.Stats {
	t.Helper()
	d := fbDiff(before, after)
	t.Logf("%s delta=%+v before=%+v after=%+v", name, d, before, after)
	if d.Made > budget {
		t.Errorf("%s: Made delta %d > budget %d (before=%+v after=%+v)", name, d.Made, budget, before, after)
	}
	return d
}

func fbAssertUntracked(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked signal reads in view bodies: %v", u)
	}
}

// Idle: 5 bare Frame() calls on a settled empty shell.
// commit c2f2439: measured Made 0 over 5 frames; budget 0.
func TestFrameBudgetIdleSteadyState(t *testing.T) {
	const budgetIdleMade = 0
	_, tt := newBundleTesterApp(t, 1200)
	tt.Advance(200 * time.Millisecond)

	before := tt.Stats()
	for range 5 {
		tt.Frame()
	}
	fbAssertMade(t, "idle x5 Frame()", before, tt.Stats(), budgetIdleMade)
	fbAssertUntracked(t, tt)
}

// Editor typing: one char into main.go.
// commit c2f2439: measured Made 1, Bindings 3; budget 50.
func TestFrameBudgetEditorTyping(t *testing.T) {
	const budgetEditorTypeMade = 50
	dir := writeFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)
	doc := a.openRel("main.go", nil, false)
	if doc == nil {
		t.Fatal("openRel returned nil")
	}
	tt.Advance(200 * time.Millisecond)

	before := tt.Stats()
	tt.Type("x")
	d := fbAssertMade(t, "editor Type(x)", before, tt.Stats(), budgetEditorTypeMade)
	if d.Bindings <= 0 {
		t.Errorf("editor typing ran %d bindings, want > 0 (text really updated); delta=%+v", d.Bindings, d)
	}
	if got := doc.Buffer.String(); !strings.HasPrefix(got, "xpackage main") {
		t.Errorf("buffer after typing = %q..., want x prefix", got[:min(20, len(got))])
	}
	fbAssertUntracked(t, tt)
}

// Explorer hover/press: hover is engine state (no bindings, no nodes);
// a header-icon press/release away likewise only repaints.
// commit c2f2439: measured hover Made 0, icon press/release Made 0; budget 0.
// A file-row press is different by design: it previews at press, mounting
// the editor (measured Made 37); that mount is budgeted separately below.
func TestFrameBudgetExplorerHoverPress(t *testing.T) {
	const budgetHoverMade = 0
	const budgetIconPressMade = 0
	// commit c2f2439: measured file-row press Made 37 (preview mount).
	// The Markdown breadcrumb preview controls (eye, mode menu, split)
	// raise a Markdown mount to 53; budget 70 leaves a little headroom.
	const budgetFilePressMade = 70
	_, tt := openTreeApp(t)
	tt.Advance(100 * time.Millisecond)

	before := tt.Stats()
	if err := tt.Hover("src"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Hover("README.md"); err != nil {
		t.Fatal(err)
	}
	d := fbAssertMade(t, "hover src+README.md", before, tt.Stats(), budgetHoverMade)
	if d.Painted <= 0 {
		t.Errorf("hover painted %d nodes, want > 0 (hover really restyled)", d.Painted)
	}

	mid := tt.Stats()
	p := centerOf(t, tt, "Collapse All Folders")
	tt.Press(p, 0)
	tt.MoveTo(ui.Point{X: 4, Y: 4})
	tt.Release(ui.Point{X: 4, Y: 4})
	d = fbAssertMade(t, "press/release Collapse icon (away)", mid, tt.Stats(), budgetIconPressMade)
	if d.Restyled <= 0 {
		t.Errorf("icon press restyled %d, want > 0 (press state really applied)", d.Restyled)
	}

	beforeFile := tt.Stats()
	fp := centerOf(t, tt, "README.md")
	tt.Press(fp, 0)
	fbAssertMade(t, "press README.md row (preview mount)", beforeFile, tt.Stats(), budgetFilePressMade)
	fbAssertUntracked(t, tt)
}

// Picker typing: 200 synthetic files (pure data, no project walk),
// 5 keystrokes that keep the filtered set shrinking. The list is
// virtualized, so typing must reuse visible rows, not remount them.
// commit c2f2439: measured open Made 80; per-key Made 2,0,0,0,0; total 2.
func TestFrameBudgetPickerTyping(t *testing.T) {
	// commit c2f2439: measured per-key max 2; budget 50 per key.
	const budgetPickerKeyMade = 50
	a, tt := newBundleTesterApp(t, 1200)
	files := make([]string, 0, 200)
	for i := range 200 {
		files = append(files, fmt.Sprintf("src/pkg%03d/file%03d.go", i, i))
	}
	a.fileCands = files
	a.fileCandsVer.Update(func(v int) int { return v + 1 })
	a.pickerMode.Set("files")
	a.pickerQuery.Set("")

	beforeOpen := tt.Stats()
	a.showPicker()
	a.resetPickerSelection()
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	open := fbDiff(beforeOpen, tt.Stats())
	t.Logf("picker open delta=%+v", open)
	if n := len(a.pickerItems.Peek()); n != 200 {
		t.Fatalf("picker items after open = %d, want 200 (fixture not loaded)", n)
	}
	if active, _ := tt.TextInputActive(); !active {
		t.Fatal("picker search field not text-active after open")
	}

	beforeType := tt.Stats()
	for _, r := range "file0" {
		b := tt.Stats()
		tt.Type(string(r))
		fbAssertMade(t, "picker key "+string(r), b, tt.Stats(), budgetPickerKeyMade)
	}
	total := fbDiff(beforeType, tt.Stats())
	t.Logf("picker typing total delta=%+v (open Made=%d)", total, open.Made)
	if total.Made >= 2*open.Made {
		t.Errorf("5 picker keys made %d nodes, want < 2x open (%d); rows are being remounted, not reused", total.Made, 2*open.Made)
	}
	if got := a.pickerQuery.Peek(); got != "file0" {
		t.Errorf("picker query = %q, want file0", got)
	}
	if n := len(a.pickerItems.Peek()); n == 0 || n >= 200 {
		t.Errorf("picker items after typing = %d, want a filtered subset of 200", n)
	}
	fbAssertUntracked(t, tt)
}

// Resize: nodes are reused (Made 0), though the whole scene repaints
// (measured Painted 92 = every node; Reused/Moved 0 at this size step).
// commit c2f2439: measured Made 0 in both directions; budget 0.
func TestFrameBudgetResizeReuse(t *testing.T) {
	const budgetResizeMade = 0
	_, tt := newBundleTesterApp(t, 1200)
	tt.Advance(200 * time.Millisecond)

	before := tt.Stats()
	tt.Resize(900, 700)
	fbAssertMade(t, "resize 1200x800 -> 900x700", before, tt.Stats(), budgetResizeMade)

	before = tt.Stats()
	tt.Resize(1200, 800)
	fbAssertMade(t, "resize 900x700 -> 1200x800", before, tt.Stats(), budgetResizeMade)
	fbAssertUntracked(t, tt)
}

// Status/diag update: diagCount drives a status-bar text binding in place.
// commit c2f2439: measured Made 0, Bindings 3; budget 0.
func TestFrameBudgetDiagStatusUpdate(t *testing.T) {
	const budgetDiagMade = 0
	a, tt := newBundleTesterApp(t, 1200)
	tt.Advance(100 * time.Millisecond)
	textsBefore := map[string]bool{}
	for _, s := range tt.Texts() {
		textsBefore[s] = true
	}

	before := tt.Stats()
	a.diagCount.Set(3)
	tt.Frame()
	d := fbAssertMade(t, "diagCount=3 + Frame()", before, tt.Stats(), budgetDiagMade)
	if d.Bindings <= 0 {
		t.Errorf("diagCount update ran %d bindings, want > 0", d.Bindings)
	}
	changed := false
	for _, s := range tt.Texts() {
		if !textsBefore[s] && strings.Contains(s, "3") {
			changed = true
		}
	}
	if !changed {
		t.Errorf("no new status text containing 3 after diagCount=3; texts=%q", tt.Texts())
	}
	fbAssertUntracked(t, tt)
}

// Untracked reads must stay empty across representative interactions.
func TestFrameBudgetUntrackedAfterInteractions(t *testing.T) {
	a, tt := openTreeApp(t)
	tt.Advance(100 * time.Millisecond)
	if err := tt.Hover("src"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Hover("README.md"); err != nil {
		t.Fatal(err)
	}
	a.openRel("src/top.go", nil, false)
	tt.Advance(200 * time.Millisecond)
	tt.Type("x")
	a.diagCount.Set(2)
	tt.Frame()
	tt.Resize(900, 700)
	t.Logf("OwnedWrites=%d StaticEffects=%d", len(tt.OwnedWrites()), len(tt.StaticEffects()))
	fbAssertUntracked(t, tt)
}

// Minimap on a long file: settled frames must not remount nodes, and
// idle frames must reuse the slice cache (no slice rebuild).
// Measured: repaint delta Made 0, Painted 14; budget 0.
func TestFrameBudgetMinimapVisibleSlice(t *testing.T) {
	const budgetMinimapMade = 0
	a, tt, _, _ := openLongFileForScrollTest(t)
	if err := a.setUserPref("editorMinimap", json.RawMessage(`true`)); err != nil {
		t.Fatal(err)
	}
	tt.Advance(200 * time.Millisecond)
	r, ok := tt.Find("editor-minimap")
	if !ok {
		t.Fatal("minimap not mounted")
	}
	c := a.minimapStateFor(a.groupAt(0))
	maxSlice := int(r.H/2) + 2
	if c.sliceLines <= 0 || c.sliceLines > maxSlice {
		t.Fatalf("sliceLines = %d, want within panelH/minRowH+2 (%d) at any file size", c.sliceLines, maxSlice)
	}
	sliceBuilds := c.sliceBuilds
	before := tt.Stats()
	c.el.Repaint()
	tt.Frame()
	d := fbAssertMade(t, "minimap repaint Frame()", before, tt.Stats(), budgetMinimapMade)
	if d.Painted <= 0 {
		t.Errorf("minimap idle painted %d, want > 0 (strip really draws); delta=%+v", d.Painted, d)
	}
	if c.sliceBuilds != sliceBuilds {
		t.Errorf("idle frames rebuilt slice: %d->%d, want reuse", sliceBuilds, c.sliceBuilds)
	}
	fbAssertUntracked(t, tt)
}
