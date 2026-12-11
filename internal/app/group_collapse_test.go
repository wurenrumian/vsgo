package app

import (
	"testing"
	"time"

	"vsgo/internal/settings"
)

func TestCloseLastTabCollapsesGroup(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("main.go", nil, false)
	a.splitEditorRight() // right = main.go secondary view
	tt.Advance(100 * time.Millisecond)
	if a.groupCount() != 2 {
		t.Fatalf("precondition groups = %d, want 2", a.groupCount())
	}
	right := a.groupAt(1)
	a.closeTabInGroup(right, fileGroupTab("main.go").ID)
	tt.Advance(100 * time.Millisecond)
	if a.groupCount() != 1 {
		t.Fatalf("groups after closing the last tab = %d, want 1", a.groupCount())
	}
	if a.layout == nil || !a.layout.leaf() {
		t.Fatalf("layout did not collapse to one leaf: %+v", a.layout)
	}
	if got := a.groupAt(0).activeRel(); got != "main.go" {
		t.Fatalf("surviving group active = %q, want main.go", got)
	}
	if _, ok := a.bufs.Get("main.go"); !ok {
		t.Fatal("closing a duplicate view closed the doc")
	}
	if _, ok := a.editorEls[right.ID]; ok {
		t.Fatal("collapsed group left a cached editor element")
	}
}

func TestCloseLastTabKeepsOnlyGroup(t *testing.T) {
	a, tt := openTabDragApp(t, "main.go")
	g := a.groupAt(0)
	a.closeTabInGroup(g, fileGroupTab("main.go").ID)
	tt.Advance(100 * time.Millisecond)
	if a.groupCount() != 1 || a.layout == nil || !a.layout.leaf() {
		t.Fatalf("last group was removed: groups=%d layout=%+v", a.groupCount(), a.layout)
	}
	if len(g.Tabs) != 0 {
		t.Fatalf("last group tabs = %+v, want empty", g.Tabs)
	}
}

func TestCloseMiddleGroupFocusesNeighbor(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("main.go", nil, false)
	a.splitEditorRight() // two groups, both main.go
	a.splitEditorRight() // three groups, all main.go
	tt.Advance(150 * time.Millisecond)
	if a.groupCount() != 3 {
		t.Fatalf("precondition groups = %d, want 3", a.groupCount())
	}
	mid := a.groupAt(1)
	a.focusGroup(mid)
	a.closeTabInGroup(mid, fileGroupTab("main.go").ID)
	tt.Advance(100 * time.Millisecond)
	if a.groupCount() != 2 {
		t.Fatalf("groups after closing the middle tab = %d, want 2", a.groupCount())
	}
	if a.focusedGroupPeek() == mid {
		t.Fatal("focus stayed on the collapsed group")
	}
	if a.focusedGroupPeek() == nil {
		t.Fatal("focus was not reassigned")
	}
}

func TestGroupTabBarCloseButtonCollapsesGroup(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("main.go", nil, false)
	a.splitEditorRight()
	tt.Advance(150 * time.Millisecond)
	if a.groupCount() != 2 {
		t.Fatalf("precondition groups = %d, want 2", a.groupCount())
	}
	if err := tt.Click("Close Group"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if a.groupCount() != 1 {
		t.Fatalf("groups after the tab-bar close button = %d, want 1", a.groupCount())
	}
	if _, ok := a.bufs.Get("main.go"); !ok {
		t.Fatal("closing the duplicate group closed the doc")
	}
}

func TestSessionRestoreDropsEmptyGroups(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("main.go", nil, false)
	tt.Advance(100 * time.Millisecond)

	ses := settings.Session{Layout: &settings.LayoutSnapshot{
		Axis:  splitAxisRow,
		Ratio: 0.5,
		First: &settings.LayoutSnapshot{Group: &settings.GroupSnapshot{
			Tabs:    []settings.TabSnapshot{{ID: "file:main.go", Kind: "file", Rel: "main.go"}},
			Active:  "file:main.go",
			Focused: true,
		}},
		Second: &settings.LayoutSnapshot{Group: &settings.GroupSnapshot{}},
	}}
	a.applySessionLayoutKnown(ses, nil)
	tt.Advance(100 * time.Millisecond)
	if a.groupCount() != 1 {
		t.Fatalf("restored groups = %d, want 1 (empty leaf dropped)", a.groupCount())
	}
	if a.layout == nil || !a.layout.leaf() {
		t.Fatalf("restored layout = %+v, want one leaf", a.layout)
	}
	if got := a.groupAt(0).activeRel(); got != "main.go" {
		t.Fatalf("restored active = %q, want main.go", got)
	}
}
