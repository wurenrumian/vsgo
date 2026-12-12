package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// Gutter drag strips (sidebar vertical, bottom-panel horizontal):
// transparent editorAreaInset-wide bands straddling the frame gap /
// panel top edge, styled like the split-pane gutters — no pill, no
// hover/pressed background. Dragging from a strip's center drives
// the sidebar width and the bottom-panel height respectively.
func TestSplitterGripDragsFromGutter(t *testing.T) {
	a, tt := openTreeApp(t)
	tt.Advance(100 * time.Millisecond)
	rect, ok := tt.Find("sidebar-grip")
	if !ok {
		t.Fatal("sidebar grip strip not found")
	}
	if absf(rect.W-editorAreaInset) > 1 {
		t.Fatalf("sidebar strip width = %v, want ~%d (gutter, not pill)", rect.W, editorAreaInset)
	}
	if rect.H < 100 {
		t.Fatalf("sidebar strip height = %v, want full-height gutter", rect.H)
	}
	center := ui.Point{X: rect.X + rect.W/2, Y: rect.Y + rect.H/2}
	before := a.sidebarW.Peek()
	tt.Drag(center, ui.Point{X: center.X + 120, Y: center.Y})
	tt.Advance(100 * time.Millisecond)
	if got := a.sidebarW.Peek(); got <= before {
		t.Fatalf("drag from sidebar strip center did not move sidebar: before=%v after=%v (strip=%+v)", before, got, center)
	}

	// The bottom strip must drag from every panel kind: Problems,
	// Errors and Blame all share anyBottomPanelOpen.
	dragBottom := func(panel string) {
		t.Helper()
		tt.Advance(150 * time.Millisecond)
		r, ok := tt.Find("bottom-panel-grip")
		if !ok {
			t.Fatalf("%s: bottom panel grip strip not found", panel)
		}
		if absf(r.H-editorAreaInset) > 1 {
			t.Fatalf("%s: bottom strip height = %v, want ~%d (gutter, not pill)", panel, r.H, editorAreaInset)
		}
		if r.W <= 32 {
			t.Fatalf("%s: bottom strip width = %v, want full-width gutter (not 32px pill)", panel, r.W)
		}
		c := ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
		hBefore := a.bottomPanelH.Peek()
		tt.Drag(c, ui.Point{X: c.X, Y: c.Y - 80})
		tt.Advance(100 * time.Millisecond)
		if got := a.bottomPanelH.Peek(); got <= hBefore {
			t.Fatalf("%s: drag from bottom strip center did not grow panel: before=%v after=%v (strip=%+v)", panel, hBefore, got, c)
		}
	}

	a.setBottomPanelHeight(bottomPanelDefaultHeight)
	a.showProblems.Set(true)
	dragBottom("problems")
	// Double-click the bottom strip resets to the default height.
	r, _ := tt.Find("bottom-panel-grip")
	c := ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
	tt.PressButton(c, 0, 2)
	tt.ReleaseButton(c, 0)
	tt.Advance(100 * time.Millisecond)
	if got := a.bottomPanelH.Peek(); got != bottomPanelDefaultHeight {
		t.Fatalf("after bottom strip double-click height = %v, want default %v", got, bottomPanelDefaultHeight)
	}

	a.showProblems.Set(false)
	a.showErrors.Set(true)
	dragBottom("errors")
	a.setBottomPanelHeight(bottomPanelDefaultHeight)
	tt.Advance(100 * time.Millisecond)

	a.showErrors.Set(false)
	a.gitState.blameOpen.Set(true)
	dragBottom("blame")
}
