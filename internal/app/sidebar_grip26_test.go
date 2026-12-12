package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// The sidebar gutter drag strip rides inside sidebarPane beside
// every activity view. Dragging it in Explorer, Search and Source
// Control alike moves sidebarW by exactly the drag delta (one
// mount, no double-speed), and the width persists.
func TestSidebarGripCentersInFrameGap(t *testing.T) {
	a, tt := openTabDragApp(t, "main.go")
	a.setSidebarWidth(376)
	tt.Advance(100 * time.Millisecond)
	grip, ok := tt.Find("sidebar-grip")
	if !ok {
		t.Fatal("sidebar grip strip not found")
	}
	bar := a.groupTabBars[a.groupAt(0).ID].Bounds()
	want := bar.X - editorAreaInset/2
	got := grip.X + grip.W/2
	if absf(got-want) > 1 {
		t.Fatalf("grip center = %.1f, want %.1f (editor left %.1f, gap %d)", got, want, bar.X, editorAreaInset)
	}
}

func TestSidebarGripDragsInEveryActivityView(t *testing.T) {
	a, tt := openTreeApp(t)
	tt.Advance(100 * time.Millisecond)
	for _, view := range []string{"explorer", "search", "git"} {
		a.setActivity(view)
		tt.Advance(150 * time.Millisecond)
		rect, ok := tt.Find("sidebar-grip")
		if !ok {
			t.Fatalf("%s: sidebar grip strip not found", view)
		}
		center := ui.Point{X: rect.X + rect.W/2, Y: rect.Y + rect.H/2}
		before := a.sidebarW.Peek()
		tt.Drag(center, ui.Point{X: center.X + 60, Y: center.Y})
		tt.Advance(100 * time.Millisecond)
		if got := a.sidebarW.Peek(); got != before+60 {
			t.Errorf("%s: strip drag sidebarW %v -> %v, want exactly %v (single mount)", view, before, got, before+60)
		}
		// The same strip's left edge (just inside the frame gap)
		// works in this view too, also single-speed.
		rect, _ = tt.Find("sidebar-grip")
		before = a.sidebarW.Peek()
		tt.Drag(ui.Point{X: rect.X + 1, Y: 120}, ui.Point{X: rect.X + 61, Y: 120})
		tt.Advance(100 * time.Millisecond)
		if got := a.sidebarW.Peek(); got != before+60 {
			t.Errorf("%s: divider drag sidebarW %v -> %v, want exactly %v", view, before, got, before+60)
		}
		tt.Advance(600 * time.Millisecond) // saveSettingsSoon debounce
		if got := a.settings.SidebarWidth; got != a.sidebarW.Peek() {
			t.Errorf("%s: persisted SidebarWidth = %v, want %v", view, got, a.sidebarW.Peek())
		}
		a.sidebarW.Set(sidebarDefaultWidth)
		tt.Advance(100 * time.Millisecond)
	}
	// Double-click the strip resets to the default width.
	a.setActivity("git")
	tt.Advance(150 * time.Millisecond)
	rect, ok := tt.Find("sidebar-grip")
	if !ok {
		t.Fatal("sidebar grip strip not found for double-click")
	}
	center := ui.Point{X: rect.X + rect.W/2, Y: rect.Y + rect.H/2}
	tt.Drag(center, ui.Point{X: center.X + 80, Y: center.Y})
	tt.Advance(100 * time.Millisecond)
	rect, _ = tt.Find("sidebar-grip")
	center = ui.Point{X: rect.X + rect.W/2, Y: rect.Y + rect.H/2}
	tt.PressButton(center, 0, 2)
	tt.ReleaseButton(center, 0)
	tt.Advance(100 * time.Millisecond)
	if got := a.sidebarW.Peek(); got != sidebarDefaultWidth {
		t.Errorf("after strip double-click sidebarW = %v, want default %v", got, sidebarDefaultWidth)
	}
	// Folded sidebar (<900 auto-hide path shares sidebarVisible):
	// no grip strip is mounted while the sidebar is hidden.
	a.sidebarVisible.Set(false)
	tt.Advance(150 * time.Millisecond)
	if _, ok := tt.Find("sidebar-grip"); ok {
		t.Error("sidebar grip strip mounted while sidebar hidden")
	}
}
