package app

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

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
	if d := r.W - minimapWidth; d < -1 || d > 1 {
		t.Fatalf("minimap width = %.1f, want %d", r.W, minimapWidth)
	}
	editorWOn := a.editorEl.Bounds().W
	if shrink := editorWOff - editorWOn; shrink < minimapWidth+3 || shrink > minimapWidth+5 {
		t.Fatalf("editor shrink = %.1f (off %.1f on %.1f), want width+gap %d", shrink, editorWOff, editorWOn, minimapWidth+4)
	}

	st := doc.State
	before := st.ScrollY()
	// Click at 75% height: line ~300 of 400, centered.
	p := ui.Point{X: r.X + r.W/2, Y: r.Y + r.H*0.75}
	tt.ClickAt(p)
	tt.Advance(50 * time.Millisecond)
	got := st.ScrollY()
	if got <= before {
		t.Fatalf("ScrollY after click = %.1f, want > %.1f", got, before)
	}
	if lo, hi := st.LineTop(200), st.LineTop(399); got < lo || got > hi {
		t.Fatalf("ScrollY after 75%% click = %.1f, want within (%.1f, %.1f)", got, lo, hi)
	}

	// Drag from 25% to 10% height moves back toward the top.
	from := ui.Point{X: r.X + r.W/2, Y: r.Y + r.H*0.25}
	to := ui.Point{X: r.X + r.W/2, Y: r.Y + r.H*0.10}
	tt.Drag(from, to)
	tt.Advance(50 * time.Millisecond)
	if after := st.ScrollY(); after >= got {
		t.Fatalf("ScrollY after drag up = %.1f, want < %.1f", after, got)
	}
}
