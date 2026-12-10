package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// T-0054: clicking a folder row anywhere toggles it, VS Code style —
// the name text expands, a second click on the same (already
// selected) row collapses, and the chevron toggles exactly once per
// click (the framework arrow toggles by itself; the row handler must
// not double-toggle it). File single-click preview is unchanged.
func TestTreeFolderRowClickToggles(t *testing.T) {
	a, tt := openTreeApp(t)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %q: %v; texts=%q", label, err, tt.Texts())
		}
		tt.Advance(80 * time.Millisecond)
	}

	// 1. Clicking the folder name expands it and selects the row.
	click("src")
	if !a.treeOpen.Has("src") {
		t.Fatalf("clicking folder name did not expand src; texts=%q", tt.Texts())
	}
	if !tt.HasExactText("top.go") || !tt.HasExactText("sub") {
		t.Fatalf("expanded children missing; texts=%q", tt.Texts())
	}
	if got := a.treeSel.Peek(); got != "src" {
		t.Fatalf("treeSel = %q after folder click, want src", got)
	}

	// 2. Clicking the same row again (already selected) collapses.
	click("src")
	if a.treeOpen.Has("src") {
		t.Fatalf("re-clicking folder row did not collapse src; texts=%q", tt.Texts())
	}
	if tt.HasExactText("top.go") {
		t.Fatalf("children still shown after collapse; texts=%q", tt.Texts())
	}

	// 3. The chevron toggles exactly once per click. Its box has no
	// text: Find returns the labeled row rect, and the framework's
	// 16px arrow box sits at the row's left padding (8px in, so its
	// center is 16px from the row's left edge).
	rect, ok := tt.Find("src")
	if !ok {
		t.Fatalf("src row not found; texts=%q", tt.Texts())
	}
	chevron := ui.Point{X: rect.X + 16, Y: rect.Y + rect.H/2}
	tt.ClickAt(chevron)
	tt.Advance(80 * time.Millisecond)
	if !a.treeOpen.Has("src") {
		t.Fatalf("chevron click did not expand src (point=%+v rect=%+v); texts=%q", chevron, rect, tt.Texts())
	}
	tt.ClickAt(chevron)
	tt.Advance(80 * time.Millisecond)
	if a.treeOpen.Has("src") {
		t.Fatalf("second chevron click did not collapse src (double toggle?); texts=%q", tt.Texts())
	}

	// 4. File single-click still previews (transient tab).
	click("src")
	click("top.go")
	d, ok := a.bufs.Get("src/top.go")
	if !ok || !d.Transient {
		t.Fatalf("single file click should open a preview tab: ok=%v doc=%+v", ok, d)
	}
}
