package app

import (
	"testing"

	"vsgo/internal/settings"
)

func TestSplitTreeInsertRemoveAndWalk(t *testing.T) {
	a := newEditorGroup(1, nil, nil)
	b := newEditorGroup(2, nil, nil)
	c := newEditorGroup(3, nil, nil)
	root := freshNode(a)
	root, ok := insertGroup(root, 1, b, splitAxisRow, false)
	if !ok || root.leaf() || root.Axis != splitAxisRow || root.First.Group != a || root.Second.Group != b {
		t.Fatalf("row split = %+v", root)
	}
	root, ok = insertGroup(root, 2, c, splitAxisColumn, true)
	if !ok || countGroups(root) != 3 {
		t.Fatalf("nested split count = %d", countGroups(root))
	}
	if got := firstGroup(root); got != a {
		t.Fatalf("first = %d, want 1", got.ID)
	}
	if got := lastGroup(root); got != b {
		t.Fatalf("last = %d, want 2", got.ID)
	}
	if findEditorGroup(root, 2) != b || findEditorGroup(root, 9) != nil {
		t.Fatal("findGroup mismatch")
	}
	if groupIndex(root, 3) != 1 {
		t.Fatalf("index(c) = %d, want 1", groupIndex(root, 3))
	}
	root = removeGroupNode(root, 2)
	if countGroups(root) != 2 || findEditorGroup(root, 2) != nil {
		t.Fatalf("remove b: count=%d", countGroups(root))
	}
	root = removeGroupNode(root, 1)
	if countGroups(root) != 1 || root.Group != c {
		t.Fatalf("remove a should collapse to c: %+v", root)
	}
	if root := removeGroupNode(root, 3); root != nil {
		t.Fatalf("remove last = %+v, want nil", root)
	}
}

func TestGroupTabsLifecycle(t *testing.T) {
	g := newEditorGroup(1, nil, nil)
	g.addTab(fileGroupTab("a.go"))
	g.addTab(fileGroupTab("b.go"))
	if got := g.Active.Peek(); got != "file:b.go" {
		t.Fatalf("active = %q", got)
	}
	// Re-adding only activates, never duplicates.
	g.addTab(fileGroupTab("a.go"))
	if len(g.Tabs) != 2 || g.Active.Peek() != "file:a.go" {
		t.Fatalf("tabs=%v active=%q", g.Tabs, g.Active.Peek())
	}
	if !g.removeTab("file:a.go") {
		t.Fatal("removeTab missed")
	}
	if got := g.Active.Peek(); got != "file:b.go" {
		t.Fatalf("fallback active = %q, want b", got)
	}
	g.removeTab("file:b.go")
	if g.Active.Peek() != "" || len(g.Tabs) != 0 {
		t.Fatalf("empty group: tabs=%v active=%q", g.Tabs, g.Active.Peek())
	}

	g.addTab(markdownPreviewGroupTab("note.md"))
	if g.Preview.Peek() != "note.md" {
		t.Fatalf("preview mirror = %q", g.Preview.Peek())
	}
	g.removeTab("md:note.md")
	if g.Preview.Peek() != "" {
		t.Fatalf("preview mirror after close = %q", g.Preview.Peek())
	}
}

func TestMoveTabBetweenGroups(t *testing.T) {
	a := newEditorGroup(1, nil, nil)
	b := newEditorGroup(2, nil, nil)
	a.addTab(fileGroupTab("x.go"))
	a.addTab(fileGroupTab("y.go"))
	b.addTab(fileGroupTab("z.go"))
	if !moveTab(a, b, "file:x.go") {
		t.Fatal("move failed")
	}
	if len(a.Tabs) != 1 || len(b.Tabs) != 2 || b.Active.Peek() != "file:x.go" {
		t.Fatalf("a=%v b=%v active=%q", a.Tabs, b.Tabs, b.Active.Peek())
	}
	if _, ok := a.findTab("file:x.go"); ok {
		t.Fatal("x still in a")
	}
	if moveTab(a, b, "file:missing.go") {
		t.Fatal("moving a missing tab should fail")
	}
}

func TestTabSnapshotsRoundTrip(t *testing.T) {
	cases := []groupTab{
		fileGroupTab("src/a.go"),
		diffGroupTab("a.go"),
		commitDiffGroupTab("abcdef123456", "a.go"),
		markdownPreviewGroupTab("note.md"),
	}
	for _, want := range cases {
		ts := settings.TabSnapshot{Kind: want.Kind.snapshotKind(), Rel: want.Rel, Commit: want.Commit}
		if got := tabIDFromSnapshot(ts); got != want.ID {
			t.Errorf("id(%+v) = %q, want %q", ts, got, want.ID)
		}
		if got := tabFromSnapshot(ts); got != want {
			t.Errorf("tab(%+v) = %+v, want %+v", ts, got, want)
		}
	}
	if got := tabDisplayName(commitDiffGroupTab("abcdef123456", "a.go"), func(string) string { return "a.go" }); got != "a.go (abcdef1)" {
		t.Fatalf("commit label = %q", got)
	}
	if got := tabDisplayName(markdownPreviewGroupTab("note.md"), func(string) string { return "note.md" }); got != "note.md (Preview)" {
		t.Fatalf("preview label = %q", got)
	}
}

func TestParseGroupTabID(t *testing.T) {
	for _, want := range []groupTab{
		fileGroupTab("a:b.go"),
		diffGroupTab("a:b.go"),
		commitDiffGroupTab("deadbeef", "a:b.go"),
		markdownPreviewGroupTab("a:b.go"),
	} {
		got, ok := parseGroupTabID(want.ID)
		if !ok || got != want {
			t.Errorf("parse(%q) = %+v/%v, want %+v", want.ID, got, ok, want)
		}
	}
	if _, ok := parseGroupTabID("nope"); ok {
		t.Fatal("bad id parsed")
	}
}

func TestRemoveTabDerivesPreviewFromFallback(t *testing.T) {
	g := newEditorGroup(1, nil, nil)
	g.addTab(markdownPreviewGroupTab("a.md"))
	g.addTab(markdownPreviewGroupTab("b.md"))
	if g.Preview.Peek() != "b.md" {
		t.Fatalf("preview = %q, want b.md", g.Preview.Peek())
	}
	g.removeTab(markdownPreviewGroupTab("b.md").ID)
	if got := g.activeRel(); got != "a.md" {
		t.Fatalf("active = %q, want a.md", got)
	}
	if g.Preview.Peek() != "a.md" {
		t.Fatalf("preview after fallback = %q, want a.md", g.Preview.Peek())
	}
}

func TestGroupLayoutSnapshot(t *testing.T) {
	g := newEditorGroup(1, nil, nil)
	g.addTab(fileGroupTab("a.go"))
	g.addTab(markdownPreviewGroupTab("note.md"))
	g.Active.Set("file:a.go")
	cur := settings.FileCursor{Line: 3, Col: 2}
	gs := groupLayoutSnapshot(g, true, func(_ *editorGroup, rel string) *settings.FileCursor {
		if rel == "a.go" {
			return &cur
		}
		return nil
	}, func(_ *editorGroup, rel string) int { return 7 }, func(rel string) bool { return rel == "a.go" }, "")
	if gs == nil || !gs.Focused || gs.Active != "file:a.go" || len(gs.Tabs) != 2 {
		t.Fatalf("snapshot = %+v", gs)
	}
	if gs.Tabs[0].Cursor == nil || gs.Tabs[0].Cursor.Line != 3 || gs.Tabs[0].Scroll != 7 || !gs.Tabs[0].Transient {
		t.Fatalf("file tab snapshot = %+v", gs.Tabs[0])
	}
	if gs.Tabs[1].Kind != "mdPreview" || gs.Tabs[1].Cursor != nil {
		t.Fatalf("preview tab snapshot = %+v", gs.Tabs[1])
	}
}
