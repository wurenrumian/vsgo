package app

import (
	"testing"

	"github.com/egoist/mygo/ui/editor"
)

func TestSearchPreviewOpensSideGroup(t *testing.T) {
	a, _ := openTreeApp(t)
	a.openRel("src/top.go", nil, false)
	if got := a.groupCount(); got != 1 {
		t.Fatalf("initial groupCount = %d, want 1", got)
	}
	pos := editor.Pos{Line: 0, Col: 0}
	d := a.openSearchPreview("src/sub/deep.go", &pos)
	if d == nil || !d.Transient {
		t.Fatalf("deep.go not transient preview: %+v", d)
	}
	if got := a.groupCount(); got != 2 {
		t.Fatalf("groupCount = %d, want 2", got)
	}
	if a.searchPreviewGroupID == 0 {
		t.Fatal("searchPreviewGroupID not recorded")
	}
	g := a.focusedGroupPeek()
	if g == nil || g.ID != a.searchPreviewGroupID {
		t.Fatalf("focused group = %v, want search preview group %d", g, a.searchPreviewGroupID)
	}
	if rel := g.activeRel(); rel != "src/sub/deep.go" {
		t.Fatalf("focused activeRel = %q, want src/sub/deep.go", rel)
	}
	if a.previewRel != "src/sub/deep.go" {
		t.Fatalf("previewRel = %q, want src/sub/deep.go", a.previewRel)
	}
}

func TestSearchPreviewReusesGroup(t *testing.T) {
	a, _ := openTreeApp(t)
	a.openRel("src/top.go", nil, false)
	pos := editor.Pos{Line: 0, Col: 0}
	a.openSearchPreview("src/sub/deep.go", &pos)
	gid := a.searchPreviewGroupID
	if gid == 0 {
		t.Fatal("searchPreviewGroupID not recorded")
	}
	a.openSearchPreview("README.md", &pos)
	if got := a.groupCount(); got != 2 {
		t.Fatalf("groupCount = %d, want 2", got)
	}
	if a.searchPreviewGroupID != gid {
		t.Fatalf("searchPreviewGroupID = %d, want reused %d", a.searchPreviewGroupID, gid)
	}
	if got := a.focusedGroupID.Peek(); got != gid {
		t.Fatalf("focusedGroupID = %d, want %d", got, gid)
	}
	if rel := a.focusedGroupPeek().activeRel(); rel != "README.md" {
		t.Fatalf("focused activeRel = %q, want README.md", rel)
	}
	if _, ok := a.bufs.Get("src/sub/deep.go"); ok {
		t.Fatal("clean preview deep.go should have been replaced")
	}
	d, ok := a.bufs.Get("README.md")
	if !ok || !d.Transient {
		t.Fatalf("README.md not transient preview: ok=%v doc=%+v", ok, d)
	}
	if a.previewRel != "README.md" {
		t.Fatalf("previewRel = %q, want README.md", a.previewRel)
	}
}

func TestSearchPreviewPinsDirtyPreview(t *testing.T) {
	a, _ := openTreeApp(t)
	a.openRel("src/top.go", nil, false)
	pos := editor.Pos{Line: 0, Col: 0}
	d := a.openSearchPreview("src/sub/deep.go", &pos)
	if d == nil {
		t.Fatal("deep.go preview nil")
	}
	gid := a.searchPreviewGroupID
	d.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "x"})
	a.openSearchPreview("README.md", &pos)
	old, ok := a.bufs.Get("src/sub/deep.go")
	if !ok {
		t.Fatal("edited preview deep.go was closed instead of pinned")
	}
	if old.Transient {
		t.Error("edited preview should be pinned (not transient)")
	}
	nd, ok := a.bufs.Get("README.md")
	if !ok || !nd.Transient {
		t.Fatalf("README.md not transient preview: ok=%v doc=%+v", ok, nd)
	}
	if got := a.groupCount(); got != 2 {
		t.Fatalf("groupCount = %d, want 2", got)
	}
	if a.searchPreviewGroupID != gid || a.focusedGroupID.Peek() != gid {
		t.Fatalf("preview group changed: id=%d focused=%d want=%d", a.searchPreviewGroupID, a.focusedGroupID.Peek(), gid)
	}
	if rel := a.focusedGroupPeek().activeRel(); rel != "README.md" {
		t.Fatalf("focused activeRel = %q, want README.md", rel)
	}
}

func TestSearchPreviewFallsBackAtGroupLimit(t *testing.T) {
	a, _ := openTreeApp(t)
	if a.openRel("README.md", nil, false) == nil {
		t.Fatal("openRel README.md nil")
	}
	for a.groupCount() < maxEditorGroups {
		a.splitFocusedGroup(splitAxisRow, false)
	}
	if got := a.groupCount(); got != maxEditorGroups {
		t.Fatalf("groupCount = %d, want %d", got, maxEditorGroups)
	}
	pos := editor.Pos{Line: 0, Col: 0}
	d := a.openSearchPreview("src/sub/deep.go", &pos)
	if d == nil || !d.Transient {
		t.Fatalf("deep.go not transient preview: %+v", d)
	}
	if got := a.groupCount(); got != maxEditorGroups {
		t.Fatalf("groupCount = %d, want %d at limit", got, maxEditorGroups)
	}
	if a.searchPreviewGroupID != 0 {
		t.Fatalf("searchPreviewGroupID = %d, want 0 at limit fallback", a.searchPreviewGroupID)
	}
	if rel := a.focusedGroupPeek().activeRel(); rel != "src/sub/deep.go" {
		t.Fatalf("focused activeRel = %q, want src/sub/deep.go", rel)
	}
}

func TestSearchPreviewRebuildsAfterGroupClose(t *testing.T) {
	a, _ := openTreeApp(t)
	a.openRel("src/top.go", nil, false)
	pos := editor.Pos{Line: 0, Col: 0}
	a.openSearchPreview("src/sub/deep.go", &pos)
	g := findEditorGroup(a.layout, a.searchPreviewGroupID)
	if g == nil {
		t.Fatal("search preview group missing")
	}
	a.closeGroup(g)
	if got := a.groupCount(); got != 1 {
		t.Fatalf("groupCount after close = %d, want 1", got)
	}
	a.openSearchPreview("README.md", &pos)
	if got := a.groupCount(); got != 2 {
		t.Fatalf("groupCount after rebuild = %d, want 2", got)
	}
	if rel := a.focusedGroupPeek().activeRel(); rel != "README.md" {
		t.Fatalf("focused activeRel = %q, want README.md", rel)
	}
	if a.focusedGroupID.Peek() != a.searchPreviewGroupID {
		t.Fatalf("focusedGroupID = %d, searchPreviewGroupID = %d", a.focusedGroupID.Peek(), a.searchPreviewGroupID)
	}
}

func TestSearchPreviewActivateRowOpensSideGroup(t *testing.T) {
	a, _ := openTreeApp(t)
	a.openRel("src/top.go", nil, false)
	a.activateSearchRow(searchRow{Rel: "src/sub/deep.go", Line: 1})
	if got := a.groupCount(); got != 2 {
		t.Fatalf("groupCount = %d, want 2", got)
	}
	if rel := a.focusedGroupPeek().activeRel(); rel != "src/sub/deep.go" {
		t.Fatalf("focused activeRel = %q, want src/sub/deep.go", rel)
	}
	if a.previewRel != "src/sub/deep.go" {
		t.Fatalf("previewRel = %q, want src/sub/deep.go", a.previewRel)
	}
}
