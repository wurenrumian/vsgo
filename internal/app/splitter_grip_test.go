package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// Splitter grip pills (sidebar vertical tab, bottom-panel
// horizontal tab): purely visual, shown while the pointer is
// over their group (the sidebar card / the panel pane — the
// framework delivers hover to the deepest element, so the
// group mechanism is what makes them appear reliably).
// Dragging from a pill's own rect still drives both drags:
// the sidebar via the framework grip, the bottom panel via
// the pill's own OnPointer drag.
func TestSplitterGripPillDrags(t *testing.T) {
	a, tt := openTreeApp(t)
	tt.Advance(100 * time.Millisecond)
	rect, ok := tt.Find("sidebar-grip")
	if !ok {
		t.Fatal("sidebar grip pill not found")
	}
	pill := ui.Point{X: rect.X + rect.W/2, Y: rect.Y + rect.H/2}
	before := a.sidebarW.Peek()
	tt.Drag(pill, ui.Point{X: pill.X + 120, Y: pill.Y})
	tt.Advance(100 * time.Millisecond)
	if got := a.sidebarW.Peek(); got <= before {
		t.Fatalf("drag from sidebar grip pill did not move sidebar: before=%v after=%v (pill=%+v)", before, got, pill)
	}

	a.showProblems.Set(true)
	tt.Advance(150 * time.Millisecond)
	rect, ok = tt.Find("bottom-panel-grip")
	if !ok {
		t.Fatal("bottom panel grip pill not found")
	}
	center := ui.Point{X: rect.X + rect.W/2, Y: rect.Y + rect.H/2}
	hBefore := a.bottomPanelH.Peek()
	tt.Drag(center, ui.Point{X: center.X, Y: center.Y - 80})
	tt.Advance(100 * time.Millisecond)
	if got := a.bottomPanelH.Peek(); got <= hBefore {
		t.Fatalf("drag from bottom grip pill did not grow panel: before=%v after=%v (pill=%+v)", hBefore, got, center)
	}
}
