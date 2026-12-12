package app

import (
	"testing"
	"time"
)

// T-0033: the Explorer header is the project row plus its hover
// icon bar (new file/folder, refresh, collapse all) — the old
// always-visible text row (New File / New Folder / Reveal /
// Refresh / Collapse) is gone, and the icons are wired: Collapse
// really collapses.
func TestExplorerHoverIconBar(t *testing.T) {
	a, tt := openTreeApp(t)
	tips := []string{
		"New File in the selected folder",
		"New Folder in the selected folder",
		"Refresh Explorer (re-read the tree and git status)",
		"Collapse All Folders",
	}
	for _, tip := range tips {
		if _, ok := tt.Find(tip); !ok {
			t.Errorf("explorer icon %q not found; texts=%q", tip, tt.Texts())
		}
	}
	for _, gone := range []string{"New File", "New Folder", "Reveal", "Refresh", "Collapse"} {
		if tt.HasExactText(gone) {
			t.Errorf("old Explorer text button %q still shown; texts=%q", gone, tt.Texts())
		}
	}
	// Wired, not decorative: collapse clears the expanded folders.
	// (Expand by clicking, as a user does: writing treeOpen from
	// the test goroutine re-renders folder icons outside a
	// window context.)
	if err := tt.Click("src"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(50 * time.Millisecond)
	if !a.treeOpen.Has("src") {
		t.Fatalf("precondition: src not expanded; texts=%q", tt.Texts())
	}
	if err := tt.Hover("Collapse All Folders"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Collapse All Folders"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if a.treeOpen.Has("src") {
		t.Error("Collapse All icon did not collapse the tree")
	}
	// Reveal left the header but stays on its command.
	if _, ok := a.commandByID("workbench.action.revealInExplorer"); !ok {
		t.Error("workbench.action.revealInExplorer command missing")
	}
}
