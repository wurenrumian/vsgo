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

func TestMinimapSliceBarsVisibleLinesOnly(t *testing.T) {
	var b strings.Builder
	for range 300 {
		b.WriteString("plain line of text here\n")
	}
	b.WriteString("func main() { return }\n")      // 300: code bar
	b.WriteString("\n")                            // 301: blank, skipped
	b.WriteString("  // a comment here\n")         // 302: comment bar
	b.WriteString(strings.Repeat(" ", 60) + "x\n") // 303: indent past budget, skipped
	b.WriteString(strings.Repeat("x", 500) + "\n") // 304: long, clamped
	buf := editor.NewBuffer(b.String())
	buf.SetLanguage(editor.LanguageFor("x.go"))
	bars := minimapSliceBars(buf, 300, 305)
	byLine := map[int]minimapBar{}
	for _, bar := range bars {
		if bar.Line < 300 || bar.Line >= 305 {
			t.Errorf("bar line = %d, want within slice [300,305)", bar.Line)
		}
		if bar.EndCol > minimapColBudget || bar.StartCol < 0 || bar.EndCol <= bar.StartCol {
			t.Errorf("bar %+v outside column budget", bar)
		}
		byLine[bar.Line] = bar
	}
	if bar, ok := byLine[300]; !ok || bar.Comment || bar.StartCol != 0 || bar.EndCol <= 10 {
		t.Errorf("func bar = %+v ok=%v, want whole-line code bar from col 0", bar, ok)
	}
	if _, ok := byLine[301]; ok {
		t.Errorf("blank line got a bar: %+v", byLine[301])
	}
	if bar, ok := byLine[302]; !ok || !bar.Comment || bar.StartCol != 2 {
		t.Errorf("comment bar = %+v ok=%v, want muted comment bar at indent 2", bar, ok)
	}
	if _, ok := byLine[303]; ok {
		t.Errorf("deep-indent line got a bar: %+v", byLine[303])
	}
	if bar, ok := byLine[304]; !ok || bar.EndCol != minimapColBudget {
		t.Errorf("long bar = %+v ok=%v, want EndCol clamped to budget %d", bar, ok, minimapColBudget)
	}
	if got := minimapSliceBars(buf, 500, 500); len(got) != 0 {
		t.Errorf("empty slice bars = %d, want 0", len(got))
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
		{"  abc de", 2, 8, false, true}, // first non-blank to trimmed line end
		{"\tx", 4, 5, false, true},      // tab to next multiple of 4
		{"\t x", 5, 6, false, true},
		{"// hello", 0, 8, true, true},
		{"  // hi", 2, 7, true, true},
		{"# comment", 0, 9, true, true},
		{"", 0, 0, false, false},
		{"   \t ", 0, 0, false, false},
		{"x = 1", 0, 5, false, true},
		{"abc  \t", 0, 3, false, true}, // trailing blanks trimmed
		{"x // y", 0, 6, false, true},  // trailing comment stays code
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

func TestMinimapClickMovesViewportAndWheelFollows(t *testing.T) {
	a, tt, cx, cy := openLongFileForScrollTest(t)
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
	st := doc.State
	sliderY0, sbY0 := c.sliderY, c.sbY
	// Click in the strip (main area, not the scrollbar column):
	// the editor jumps and the strip's own viewport box follows.
	tt.ClickAt(ui.Point{X: r.X + (r.W-minimapScrollbarW)/2, Y: r.Y + r.H*0.75})
	tt.Advance(50 * time.Millisecond)
	if got := st.ScrollY(); got <= 0 {
		t.Fatalf("ScrollY after click = %.1f, want > 0", got)
	}
	if c.sliderY == sliderY0 {
		t.Fatalf("sliderY unchanged after click (%v); viewport box did not repaint", sliderY0)
	}
	if c.sbY <= sbY0 {
		t.Fatalf("scrollbar thumb sbY = %v, want > %v after click", c.sbY, sbY0)
	}
	// Editor wheel scroll (outside the strip) drags the strip along.
	sliderY1, sbY1 := c.sliderY, c.sbY
	tt.Wheel(ui.Point{X: cx, Y: cy}, 0, 240, false, 0)
	tt.Advance(250 * time.Millisecond)
	if st.ScrollY() <= 0 {
		t.Fatal("wheel did not scroll editor")
	}
	if c.sbY <= sbY1 {
		t.Fatalf("scrollbar thumb sbY = %v, want > %v after editor wheel", c.sbY, sbY1)
	}
	if c.sliderY == sliderY1 && c.winStart == 0 {
		t.Fatal("minimap window did not follow editor wheel scroll")
	}
}

func TestMinimapScrollbarDragAndNativeRestore(t *testing.T) {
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
	st := doc.State
	if !st.NoScrollbars {
		t.Fatal("native editor scrollbars still on while minimap shows")
	}
	c := a.minimapStateFor(a.groupAt(0))
	if c.sbH <= 0 {
		t.Fatalf("scrollbar thumb sbH = %v, want > 0", c.sbH)
	}
	// Drag the thumb (rightmost column) down: ScrollY follows.
	before := st.ScrollY()
	x := r.X + r.W - minimapScrollbarW/2
	from := ui.Point{X: x, Y: r.Y + c.sbY + c.sbH/2}
	to := ui.Point{X: x, Y: from.Y + r.H*0.15}
	tt.Drag(from, to)
	tt.Advance(50 * time.Millisecond)
	if got := st.ScrollY(); got <= before {
		t.Fatalf("ScrollY after scrollbar drag = %.1f, want > %.1f", got, before)
	}
	if c.sbDrag {
		t.Fatal("sbDrag still set after drag release")
	}
	// Toggling the minimap off restores the native scrollbars.
	if err := a.setUserPref("editorMinimap", json.RawMessage(`false`)); err != nil {
		t.Fatal(err)
	}
	tt.Advance(150 * time.Millisecond)
	if _, ok := tt.Find("editor-minimap"); ok {
		t.Fatal("minimap still mounted after toggle off")
	}
	if st.NoScrollbars {
		t.Fatal("native scrollbars not restored after minimap toggle off")
	}
}
