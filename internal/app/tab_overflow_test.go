package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// A tab strip that cannot show every tab scrolls sideways from the
// wheel and offers the all-tabs menu; a strip that fits offers neither.
func TestTabStripWheelScrollAndOverflowMenu(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("note.md", nil, false)
	tt.Advance(150 * time.Millisecond)

	if _, ok := tt.Find("Show Open Editors"); ok {
		t.Fatal("overflow button shown while one tab fits")
	}

	for range 12 {
		a.newUntitledFile()
		tt.Advance(20 * time.Millisecond)
	}
	g := a.groupAt(0)
	if n := len(g.Tabs); n != 13 {
		t.Fatalf("tabs = %d, want 13", n)
	}
	scroll := a.tabScrollFor(g)
	if !pollUntil(tt, func() bool { return scroll.MaxX() > 0.5 }) {
		t.Fatalf("tab strip does not overflow: X=%.1f MaxX=%.1f", scroll.X(), scroll.MaxX())
	}
	if _, ok := tt.Find("Show Open Editors"); !ok {
		t.Fatal("overflow button missing while tabs overflow")
	}

	// A vertical wheel over the strip scrolls it sideways, and back.
	bar := a.groupTabBars[g.ID].Bounds()
	at := ui.Point{X: bar.X + bar.W/2, Y: bar.Y + bar.H/2}
	before := scroll.X()
	tt.Wheel(at, 0, -120, false, 0)
	if !pollUntil(tt, func() bool { return scroll.X() < before-1 }) {
		t.Fatalf("wheel up did not scroll the strip back: X %.1f -> %.1f", before, scroll.X())
	}
	mid := scroll.X()
	tt.Wheel(at, 0, 120, false, 0)
	if !pollUntil(tt, func() bool { return scroll.X() > mid+1 }) {
		t.Fatalf("wheel down did not scroll the strip forward: X %.1f -> %.1f", mid, scroll.X())
	}

	// The menu lists every open tab, including the ones past the edge,
	// and choosing one activates it.
	if err := tt.Click("Show Open Editors"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	last := g.Tabs[len(g.Tabs)-1]
	name := tabDisplayName(last, a.docNameForTab)
	if !tt.HasText(name) {
		t.Fatalf("all-tabs menu missing %q; texts=%q", name, tt.Texts())
	}
	if err := tt.Click(name); err != nil {
		t.Fatal(err)
	}
	if !pollUntil(tt, func() bool { return g.Active.Peek() == last.ID }) {
		t.Fatalf("menu choice did not activate %q; active=%q", name, g.Active.Peek())
	}
}
