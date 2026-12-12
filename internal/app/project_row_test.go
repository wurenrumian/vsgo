package app

import (
	"path/filepath"
	"testing"
	"time"
)

// Project row: the toggle button carries the name (and the app
// icon), so activating it by its label — the whole row's hit area
// — folds/unfolds the subtree.
func TestProjectRowToggle(t *testing.T) {
	a, tt := openTreeApp(t)
	base := filepath.Base(a.proj.T.RootAbs())
	if !tt.HasText(base) {
		t.Fatalf("project name %q not rendered; texts=%q", base, tt.Texts())
	}
	was := a.treeRootOpen.Peek()
	if err := tt.Click("Toggle Project Folders"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(50 * time.Millisecond)
	if a.treeRootOpen.Peek() == was {
		t.Fatal("toggle button did not flip treeRootOpen")
	}
	if err := tt.Click("Toggle Project Folders"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(50 * time.Millisecond)
	if a.treeRootOpen.Peek() != was {
		t.Fatal("second toggle did not restore treeRootOpen")
	}
}
