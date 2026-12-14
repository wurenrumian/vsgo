package app

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func TestMinimapWindowSliceAndClamping(t *testing.T) {
	// rowH=4, panelH=600: 150 lines per window; short content whole.
	cases := []struct{ first, last, count, start, end int }{
		{0, 30, 4000, 0, 150},
		{0, 30, 100, 0, 100},
		{2000, 2030, 4000, 1936, 2086},
		{3970, 3999, 4000, 3850, 4000},
		{0, 0, 0, 0, 0},
	}
	for _, tc := range cases {
		s, e := minimapWindow(tc.first, tc.last, tc.count, 600, 4)
		if s != tc.start || e != tc.end {
			t.Errorf("window(%d,%d,%d) = %d..%d, want %d..%d", tc.first, tc.last, tc.count, s, e, tc.start, tc.end)
		}
	}
	// Mid-file window centers the viewport: first is inside, near middle.
	s, e := minimapWindow(2000, 2029, 4000, 600, 4)
	if !(s <= 2000 && 2029 < e) || (2000-s) < 40 || (2000-s) > 80 {
		t.Errorf("centered window = %d..%d for viewport 2000..2029, want viewport near center", s, e)
	}
	// Scrolling inside one align quantum keeps the same window.
	s1, _ := minimapWindow(2000, 2029, 4000, 600, 4)
	s2, _ := minimapWindow(2004, 2033, 4000, 600, 4)
	if s1 != s2 {
		t.Errorf("in-quantum scroll windows %d vs %d, want equal (cache reuse)", s1, s2)
	}
	// Window size is O(panelH/rowH), independent of file size.
	sBig, eBig := minimapWindow(50000, 50029, 100000, 600, 4)
	if eBig-sBig != 150 {
		t.Errorf("big-file window lines = %d, want 150", eBig-sBig)
	}
}

func TestMinimapWidthForEditorClamp(t *testing.T) {
	cases := []struct{ editorW, want float32 }{
		{0, 80}, {300, 60}, {600, 60}, {800, 80}, {1200, 120}, {4000, 120},
	}
	for _, tc := range cases {
		if got := minimapWidthForEditor(tc.editorW); got != tc.want {
			t.Errorf("widthForEditor(%v) = %v, want %v", tc.editorW, got, tc.want)
		}
	}
}

func TestMinimapRowHFromLineHeight(t *testing.T) {
	st := &editor.State{}
	st.Font.Size = 13
	st.LineHeight = 1.5
	if got := minimapRowH(st); got != 4 {
		t.Errorf("rowH(13*1.5) = %v, want ceil(19.5/6)=4", got)
	}
	st.Font.Size = 10
	st.LineHeight = 1.2
	if got := minimapRowH(st); got != 2 {
		t.Errorf("rowH(10*1.2) = %v, want max(2, ceil(12/6))=2", got)
	}
}

func TestMinimapSliceSegsVisibleLinesOnly(t *testing.T) {
	var b strings.Builder
	for range 300 {
		b.WriteString("plain line of text here\n")
	}
	b.WriteString("func main() { return }\n")
	buf := editor.NewBuffer(b.String())
	buf.SetLanguage(editor.LanguageFor("x.go"))
	segs := minimapSliceSegs(buf, 300, 301)
	if len(segs) == 0 {
		t.Fatal("no segments for func line")
	}
	foundKw := false
	for _, sg := range segs {
		if sg.Line != 300 {
			t.Errorf("seg line = %d, want 300 (slice only)", sg.Line)
		}
		if sg.EndCol > minimapColBudget || sg.StartCol < 0 {
			t.Errorf("seg %+v outside column budget", sg)
		}
		if sg.Kind == editor.TokenKeyword {
			foundKw = true
		}
	}
	if !foundKw {
		t.Errorf("segs = %+v, want a keyword token for func", segs)
	}
	if got := minimapSliceSegs(buf, 500, 500); len(got) != 0 {
		t.Errorf("empty slice segs = %d, want 0", len(got))
	}
}

func TestMinimapSliderMinHeightExpanding(t *testing.T) {
	y, h := minimapSlider(50, 52, 100)
	if h != minimapSliderMinH || y != 46 {
		t.Errorf("slider(50,52,100) = y=%v h=%v, want y=46 h=%v (centered, min height)", y, h, minimapSliderMinH)
	}
	y, h = minimapSlider(0, 1, 100)
	if y != 0 || h != minimapSliderMinH {
		t.Errorf("slider(0,1,100) = y=%v h=%v, want clamped to top edge", y, h)
	}
	y, h = minimapSlider(99, 100, 100)
	if y+h != 100 {
		t.Errorf("slider(99,100,100) = y=%v h=%v, want bottom clamped at 100", y, h)
	}
	y, h = minimapSlider(10, 60, 100)
	if h != 50 || y != 10 {
		t.Errorf("slider(10,60,100) = y=%v h=%v, want true range when above minimum", y, h)
	}
}

func TestMinimapSliderDragAndHover(t *testing.T) {
	a, tt, _, _ := openLongFileForScrollTest(t)
	doc := a.activeDoc()
	if doc == nil || doc.State == nil {
		t.Fatal("activeDoc/state nil")
	}
	if err := a.setUserPref("editorMinimap", json.RawMessage(`true`)); err != nil {
		t.Fatal(err)
	}
	tt.Advance(150 * time.Millisecond)
	r, ok := tt.Find("editor-minimap")
	if !ok {
		t.Fatal("minimap not mounted")
	}
	c := a.minimapStateFor(a.groupAt(0))
	if c.sliderH < minimapSliderMinH {
		t.Fatalf("sliderH = %v, want >= %v minimum", c.sliderH, minimapSliderMinH)
	}
	// Hover highlights the strip row without scrolling.
	before := doc.State.ScrollY()
	tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H*0.4})
	tt.Advance(50 * time.Millisecond)
	if !c.hover {
		t.Fatal("hover not recorded on minimap move")
	}
	if doc.State.ScrollY() != before {
		t.Fatalf("hover scrolled: %v -> %v", before, doc.State.ScrollY())
	}
	// Dragging the slider keeps the grab offset: no jump on press.
	from := ui.Point{X: r.X + r.W/2, Y: r.Y + c.sliderY + c.sliderH/2}
	to := ui.Point{X: from.X, Y: from.Y + r.H*0.1}
	tt.Drag(from, to)
	tt.Advance(50 * time.Millisecond)
	if got := doc.State.ScrollY(); got <= before {
		t.Fatalf("slider drag down ScrollY = %v, want > %v", got, before)
	}
	if c.sliderDrag {
		t.Fatal("sliderDrag still set after drag release")
	}
}

func TestMinimapLineBlockIndentationAndLength(t *testing.T) {
	cases := []struct {
		line    string
		start   int
		end     int
		comment bool
		ok      bool
	}{
		{"abc", 0, 3, false, true},
		{"  abc de", 2, 7, false, true}, // non-space count 5 after 2 indent
		{"\tx", 4, 5, false, true},      // tab to next multiple of 4
		{"\t x", 5, 6, false, true},
		{"// hello", 0, 7, true, true},
		{"  // hi", 2, 6, true, true},
		{"# comment", 0, 8, true, true},
		{"", 0, 0, false, false},
		{"   \t ", 0, 0, false, false},
		{"x = 1", 0, 3, false, true},
	}
	for _, tc := range cases {
		b, ok := minimapLineBlock(tc.line)
		if ok != tc.ok {
			t.Errorf("minimapLineBlock(%q) ok=%v, want %v", tc.line, ok, tc.ok)
			continue
		}
		if !ok {
			continue
		}
		if b.StartCol != tc.start || b.EndCol != tc.end || b.Comment != tc.comment {
			t.Errorf("minimapLineBlock(%q) = %+v, want start=%d end=%d comment=%v", tc.line, b, tc.start, tc.end, tc.comment)
		}
	}
}

func TestMinimapAggregateGroupsLines(t *testing.T) {
	lines := make([]string, 1000)
	for i := range lines {
		lines[i] = "code line here"
	}
	rows := minimapAggregateLines(lines, 10)
	if len(rows) != 10 {
		t.Fatalf("rows = %d, want 10", len(rows))
	}
	for i, r := range rows {
		if r.EndCol <= r.StartCol {
			t.Errorf("row %d empty, want a block", i)
		}
		if r.Comment {
			t.Errorf("row %d marked comment, want code", i)
		}
	}

	// A row mixing comment and code lines is code; all-comment is comment.
	mixed := []string{"// one", "// two", "real code", "// three"}
	mr := minimapAggregateLines(mixed, 1)
	if len(mr) != 1 || mr[0].Comment {
		t.Errorf("mixed row = %+v, want single code block", mr)
	}
	only := minimapAggregateLines([]string{"// a", "# b", "   "}, 1)
	if !only[0].Comment {
		t.Errorf("comment-only row = %+v, want comment block", only[0])
	}

	// Length clamps to the column budget; indent beyond it drops the block.
	long := minimapAggregateLines([]string{strings.Repeat("x", 500)}, 1)
	if long[0].EndCol != minimapColBudget {
		t.Errorf("long line EndCol = %d, want budget %d", long[0].EndCol, minimapColBudget)
	}
	deep := minimapAggregateLines([]string{strings.Repeat(" ", 60) + "x"}, 1)
	if deep[0].EndCol > deep[0].StartCol {
		t.Errorf("deep-indent row = %+v, want empty", deep[0])
	}
	blank := minimapAggregateLines([]string{"", "  ", "\t"}, 1)
	if blank[0].EndCol > blank[0].StartCol {
		t.Errorf("blank row = %+v, want empty", blank[0])
	}
}

func TestMinimapLineAtTopMiddleBottomClamping(t *testing.T) {
	cases := []struct {
		y    float32
		h    float32
		n    int
		want int
	}{
		{0, 200, 400, 0},
		{100, 200, 400, 200},
		{200, 200, 400, 399},
		{-5, 200, 400, 0},
		{9999, 200, 400, 399},
		{50, 0, 400, 0},
		{50, 200, 0, 0},
	}
	for _, tc := range cases {
		if got := minimapLineAt(tc.y, tc.h, tc.n); got != tc.want {
			t.Errorf("minimapLineAt(%v,%v,%d) = %d, want %d", tc.y, tc.h, tc.n, got, tc.want)
		}
	}
}

func TestMinimapVisibleThresholds(t *testing.T) {
	if minimapVisible(199, 500) {
		t.Error("199 lines visible, want hidden")
	}
	if !minimapVisible(200, 500) {
		t.Error("200 lines hidden, want visible")
	}
	if minimapVisible(200, 99) {
		t.Error("99px tall visible, want hidden")
	}
	if !minimapVisible(200, 100) {
		t.Error("100px tall hidden, want visible")
	}
	if minimapBuildVisible(199, 0) {
		t.Error("build: 199 lines visible, want hidden")
	}
	if !minimapBuildVisible(200, 0) {
		t.Error("build: 200 lines with unknown height hidden, want visible")
	}
	if minimapBuildVisible(200, 50) {
		t.Error("build: 50px last height visible, want hidden")
	}
}

func TestMinimapViewportRange(t *testing.T) {
	top, bottom := minimapViewportRange(0, 100, 1000, 100)
	if top != 0 || bottom != 10 {
		t.Errorf("range at top = %v..%v, want 0..10", top, bottom)
	}
	top, bottom = minimapViewportRange(500, 100, 1000, 100)
	if top != 50 || bottom != 60 {
		t.Errorf("range mid = %v..%v, want 50..60", top, bottom)
	}
	top, bottom = minimapViewportRange(950, 100, 1000, 100)
	if top != 95 || bottom != 100 {
		t.Errorf("range clamped = %v..%v, want 95..100", top, bottom)
	}
}

func TestMinimapSettingDefaultsOff(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	if a.effectiveEditorMinimap() {
		t.Fatal("minimap on by default, want off")
	}
	if !a.isPrefDefault("editorMinimap") {
		t.Fatal("editorMinimap nil not recorded as default")
	}
	if err := a.setUserPref("editorMinimap", json.RawMessage(`true`)); err != nil {
		t.Fatal(err)
	}
	if !a.effectiveEditorMinimap() || a.settings.EditorMinimap == nil || !*a.settings.EditorMinimap {
		t.Fatalf("after true: effective=%v field=%v", a.effectiveEditorMinimap(), a.settings.EditorMinimap)
	}
	if a.isPrefDefault("editorMinimap") {
		t.Fatal("editorMinimap true recorded as default")
	}
	if err := a.setUserPref("editorMinimap", json.RawMessage(`null`)); err != nil {
		t.Fatal(err)
	}
	if a.effectiveEditorMinimap() || a.settings.EditorMinimap != nil {
		t.Fatalf("after null: effective=%v field=%v, want off/nil", a.effectiveEditorMinimap(), a.settings.EditorMinimap)
	}
}

func TestMinimapHeadlessOffOnAndClick(t *testing.T) {
	a, tt, _, _ := openLongFileForScrollTest(t)
	doc := a.activeDoc()
	if doc == nil || doc.State == nil {
		t.Fatal("activeDoc/state nil")
	}
	if _, ok := tt.Find("editor-minimap"); ok {
		t.Fatal("minimap mounted with setting off")
	}
	editorWOff := a.editorEl.Bounds().W
	if editorWOff <= 0 {
		t.Fatalf("editor bounds empty: %+v", a.editorEl.Bounds())
	}

	if err := a.setUserPref("editorMinimap", json.RawMessage(`true`)); err != nil {
		t.Fatal(err)
	}
	tt.Advance(150 * time.Millisecond)
	r, ok := tt.Find("editor-minimap")
	if !ok {
		t.Fatal("minimap not mounted with setting on")
	}
	if r.W < minimapWidthMin || r.W > minimapWidthMax {
		t.Fatalf("minimap width = %.1f, want within [%d,%d]", r.W, minimapWidthMin, minimapWidthMax)
	}
	editorWOn := a.editorEl.Bounds().W
	if shrink := editorWOff - editorWOn; shrink < r.W+3 || shrink > r.W+5 {
		t.Fatalf("editor shrink = %.1f (off %.1f on %.1f), want width+gap %.1f", shrink, editorWOff, editorWOn, r.W+4)
	}

	st := doc.State
	before := st.ScrollY()
	// Click at 75% of the strip: the slice window starts at the top
	// here, so the target is windowStart + 75% of the window lines.
	c := a.minimapStateFor(a.groupAt(0))
	wantLine := c.winStart + int(r.H*0.75/minimapRowH(st))
	p := ui.Point{X: r.X + r.W/2, Y: r.Y + r.H*0.75}
	tt.ClickAt(p)
	tt.Advance(50 * time.Millisecond)
	got := st.ScrollY()
	if got <= before {
		t.Fatalf("ScrollY after click = %.1f, want > %.1f", got, before)
	}
	center := got + st.ViewportHeight()/2
	if lo, hi := st.LineTop(max(0, wantLine-2)), st.LineTop(min(399, wantLine+2)); center < lo || center > hi {
		t.Fatalf("click center = %.1f, want within lines %d±2 (%.1f..%.1f)", center, wantLine, lo, hi)
	}

	// Drag outside the slider from 25% up to 10% moves back up.
	from := ui.Point{X: r.X + r.W/2, Y: r.Y + r.H*0.25}
	to := ui.Point{X: r.X + r.W/2, Y: r.Y + r.H*0.10}
	tt.PressButton(from, 0, 1)
	tt.Advance(50 * time.Millisecond)
	mid := st.ScrollY()
	tt.MoveTo(to)
	tt.Advance(50 * time.Millisecond)
	if after := st.ScrollY(); after >= mid {
		t.Fatalf("ScrollY after drag up = %.1f, want < press value %.1f", after, mid)
	}
	tt.ReleaseButton(to, 0)
}
