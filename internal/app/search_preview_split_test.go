package app

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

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

// Replacing the transient preview in the search group must keep the same
// pane node so the split does not collapse and replay its open animation.
func TestSearchPreviewReplacementKeepsPane(t *testing.T) {
	a, tt := openTreeApp(t)
	a.openRel("src/top.go", nil, false)
	pos := editor.Pos{}
	if d := a.openSearchPreview("src/sub/deep.go", &pos); d == nil {
		t.Fatal("deep.go preview nil")
	}
	tt.Advance(300 * time.Millisecond)
	root := a.layout
	g := findEditorGroup(a.layout, a.searchPreviewGroupID)
	if root == nil || root.Group != nil || g == nil || a.searchPreviewGroupID == 0 {
		t.Fatal("search preview pane was not created")
	}
	tt.Advance(100 * time.Millisecond)
	a.openSearchPreview("README.md", &pos)
	tt.Advance(300 * time.Millisecond)
	if a.groupCount() != 2 {
		t.Fatalf("groupCount = %d, want 2", a.groupCount())
	}
	if a.layout != root {
		t.Fatal("search preview replacement rebuilt the split tree")
	}
	if got := findEditorGroup(a.layout, a.searchPreviewGroupID); got != g {
		t.Fatal("search preview replacement replaced the pane")
	}
	if root.entering || g.enterPending {
		t.Fatalf("search preview replacement replayed open animation: entering=%v enterPending=%v", root.entering, g.enterPending)
	}
	if rel := g.activeRel(); rel != "README.md" {
		t.Fatalf("activeRel = %q, want README.md", rel)
	}
}

func TestSearchOpenModeSetting(t *testing.T) {
	tempSettingsFile(t)
	a, _ := openTreeApp(t)
	if got := a.effectiveSearchOpenMode(); got != "side" {
		t.Fatalf("default mode = %q, want side", got)
	}
	f, ok := fieldOf("searchOpenMode")
	if !ok || f.Kind != settingsKindEnum || f.Category != settingsCategoryGeneral || f.Folder {
		t.Fatalf("schema field = %+v ok=%v, want general enum, non-folder", f, ok)
	}
	if !slices.Equal(f.Options, []string{"side", "float"}) {
		t.Fatalf("options = %v, want [side float]", f.Options)
	}
	if err := a.setUserPref("searchOpenMode", json.RawMessage(`"float"`)); err != nil {
		t.Fatal(err)
	}
	if a.settings.SearchOpenMode != "float" || a.effectiveSearchOpenMode() != "float" {
		t.Fatalf("float choice not recorded: %q effective %q", a.settings.SearchOpenMode, a.effectiveSearchOpenMode())
	}
	if err := a.setUserPref("searchOpenMode", json.RawMessage(`"bogus"`)); err != nil {
		t.Fatal(err)
	}
	if got := a.effectiveSearchOpenMode(); got != "side" {
		t.Fatalf("bogus mode effective = %q, want side", got)
	}
}

func TestSearchPreviewSplitKeepsTransientMainTab(t *testing.T) {
	a, _ := openTreeApp(t)
	if d := a.openPreviewRel("src/top.go", nil); d == nil || !d.Transient {
		t.Fatalf("top.go not transient preview: %+v", d)
	}
	pos := editor.Pos{}
	a.openSearchPreview("README.md", &pos)
	if got := a.groupCount(); got != 2 {
		t.Fatalf("groupCount = %d, want 2 (main preview must not prune its pane)", got)
	}
	main := findEditorGroup(a.layout, a.primaryGroupFor("src/top.go"))
	if main == nil || main.activeRel() != "src/top.go" {
		t.Fatalf("main pane did not keep src/top.go: %+v", main)
	}
	d, ok := a.bufs.Get("src/top.go")
	if !ok || d.Transient {
		t.Fatalf("src/top.go should stay open and be pinned: ok=%v doc=%+v", ok, d)
	}
	if g := findEditorGroup(a.layout, a.searchPreviewGroupID); g == nil || g.activeRel() != "README.md" {
		t.Fatalf("search side pane missing README.md: %+v", g)
	}
	if a.previewRel != "README.md" {
		t.Fatalf("previewRel = %q, want README.md", a.previewRel)
	}
}

func TestSearchOpenModePanelSelectAndSideOpen(t *testing.T) {
	tempSettingsFile(t)
	a, tt := openTreeApp(t)
	a.openRel("src/top.go", nil, false)
	a.openSettings()
	tt.Advance(200 * time.Millisecond)
	a.settingsQuery.Set("Search Result Open Mode")
	tt.Advance(150 * time.Millisecond)
	panelClick(t, tt, "Search Result Open Mode select")
	panelClick(t, tt, "Floating Preview Tab")
	if got := a.effectiveSearchOpenMode(); got != "float" {
		t.Fatalf("panel floating select effective = %q, want float", got)
	}
	panelClick(t, tt, "Search Result Open Mode select")
	panelClick(t, tt, "Side Pane")
	if got := a.effectiveSearchOpenMode(); got != "side" {
		t.Fatalf("panel side select effective = %q, want side", got)
	}
	a.closeSettings()
	tt.Advance(150 * time.Millisecond)
	a.activateSearchRow(searchRow{Rel: "src/sub/deep.go", Line: 1})
	if got := a.groupCount(); got != 2 {
		t.Fatalf("side mode after panel select groupCount = %d, want 2", got)
	}
	if a.searchPreviewGroupID == 0 {
		t.Fatal("side mode after panel select did not record search preview group")
	}
}

func TestSearchOpenModeFloatUsesPreviewTab(t *testing.T) {
	tempSettingsFile(t)
	a, _ := openTreeApp(t)
	a.openRel("src/top.go", nil, false)
	if err := a.setUserPref("searchOpenMode", json.RawMessage(`"float"`)); err != nil {
		t.Fatal(err)
	}
	a.activateSearchRow(searchRow{Rel: "src/sub/deep.go", Line: 1})
	if got := a.groupCount(); got != 1 {
		t.Fatalf("float mode opened split: groupCount = %d, want 1", got)
	}
	if a.searchPreviewGroupID != 0 {
		t.Fatalf("float mode created side pane %d", a.searchPreviewGroupID)
	}
	if rel := a.focusedGroupPeek().activeRel(); rel != "src/sub/deep.go" {
		t.Fatalf("focused activeRel = %q, want src/sub/deep.go", rel)
	}
	d, ok := a.bufs.Get("src/sub/deep.go")
	if !ok || !d.Transient || a.previewRel != "src/sub/deep.go" {
		t.Fatalf("deep.go not floating preview: ok=%v doc=%+v previewRel=%q", ok, d, a.previewRel)
	}
	a.activateSearchRow(searchRow{Rel: "README.md", Line: 1})
	if got := a.groupCount(); got != 1 {
		t.Fatalf("second float hit changed groups: %d", got)
	}
	if _, open := a.bufs.Get("src/sub/deep.go"); open {
		t.Fatal("previous clean floating preview should be replaced")
	}
	rd, ok := a.bufs.Get("README.md")
	if !ok || !rd.Transient || a.previewRel != "README.md" {
		t.Fatalf("README.md not floating preview: ok=%v doc=%+v previewRel=%q", ok, rd, a.previewRel)
	}
}
