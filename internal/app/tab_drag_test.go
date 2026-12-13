package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/transport"
)

func openTabDragApp(t *testing.T, rels ...string) (*App, *ui.Tester) {
	t.Helper()
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	for _, rel := range rels {
		if a.openRel(rel, nil, false) == nil {
			t.Fatalf("openRel(%s) nil", rel)
		}
	}
	tt.Advance(150 * time.Millisecond)
	return a, tt
}

func tabChipCenter(t *testing.T, a *App, g *editorGroup, id string) ui.Point {
	t.Helper()
	el, ok := a.tabTitles[g.ID][id]
	if !ok || !el.Valid() {
		t.Fatalf("tab title %s not mounted in group %d", id, g.ID)
	}
	r := el.Bounds()
	return ui.Point{X: r.X + max(14, r.W/3), Y: r.Y + r.H/2}
}

func tabBarEnd(a *App, g *editorGroup) ui.Point {
	r := a.groupTabBars[g.ID].Bounds()
	return ui.Point{X: r.X + r.W - 6, Y: r.Y + r.H/2}
}

func TestTabDragReordersWithinGroup(t *testing.T) {
	a, tt := openTabDragApp(t, "main.go", "note.md", "src/sub/deep.go")
	g := a.groupAt(0)
	from := tabChipCenter(t, a, g, fileGroupTab("note.md").ID)
	tt.Drag(from, tabBarEnd(a, g))
	tt.Advance(100 * time.Millisecond)

	got := make([]string, 0, len(g.Tabs))
	for _, tab := range g.Tabs {
		got = append(got, tab.Rel)
	}
	want := []string{"main.go", "src/sub/deep.go", "note.md"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("tabs after reorder = %v, want %v", got, want)
	}
	if g.Active.Peek() != fileGroupTab("src/sub/deep.go").ID {
		t.Fatalf("active tab changed to %q, want deep.go", g.Active.Peek())
	}
	if a.tabDrag != nil {
		t.Fatal("drag state survived release")
	}
}

func TestTabDragMovesAcrossGroups(t *testing.T) {
	a, tt := openTabDragApp(t, "main.go")
	a.splitEditorRight() // right = main.go copy
	a.focusGroupIndex(0)
	a.openRel("note.md", nil, false)
	tt.Advance(150 * time.Millisecond)
	left, right := a.groupAt(0), a.groupAt(1)
	if _, ok := right.fileTab("main.go"); !ok {
		t.Fatal("precondition: right group should show main.go")
	}
	from := tabChipCenter(t, a, left, fileGroupTab("note.md").ID)
	tt.Drag(from, tabBarEnd(a, right))
	tt.Advance(150 * time.Millisecond)

	if _, ok := left.fileTab("note.md"); ok {
		t.Fatal("note.md stayed in the source group")
	}
	if _, ok := right.fileTab("note.md"); !ok {
		t.Fatalf("right tabs = %+v, want note.md", right.Tabs)
	}
	if right.activeRel() != "note.md" {
		t.Fatalf("right active = %q, want note.md", right.activeRel())
	}
	if a.primaryGroup["note.md"] != right.ID {
		t.Fatalf("primaryGroup(note) = %d, want moved group %d", a.primaryGroup["note.md"], right.ID)
	}
}

func TestTabDragToEdgeSplitsGroup(t *testing.T) {
	a, tt := openTabDragApp(t, "main.go", "note.md")
	g := a.groupAt(0)
	content := a.groupContents[g.ID].Bounds()
	from := tabChipCenter(t, a, g, fileGroupTab("note.md").ID)
	tt.Drag(from, ui.Point{X: content.X + 8, Y: content.Y + content.H/2})
	tt.Advance(150 * time.Millisecond)

	if a.groupCount() != 2 {
		t.Fatalf("groups after edge drop = %d, want 2", a.groupCount())
	}
	left, right := a.groupAt(0), a.groupAt(1)
	if _, ok := left.fileTab("note.md"); !ok {
		t.Fatalf("new left group tabs = %+v, want note.md", left.Tabs)
	}
	if _, ok := right.fileTab("main.go"); !ok {
		t.Fatalf("right group tabs = %+v, want main.go", right.Tabs)
	}
	if a.focusedGroupPeek().ID != left.ID {
		t.Fatalf("focus = %d, want the new left group %d", a.focusedGroupPeek().ID, left.ID)
	}
	if a.layout.Axis != splitAxisRow {
		t.Fatalf("root axis = %q, want row", a.layout.Axis)
	}
}

func TestTabDragEdgeRespectsGroupLimit(t *testing.T) {
	a, tt := openTabDragApp(t, "main.go")
	tt.Resize(1800, 800)
	tt.Advance(100 * time.Millisecond)
	a.splitEditorRight()
	a.splitEditorRight()
	a.splitEditorRight()
	tt.Advance(150 * time.Millisecond)
	if a.groupCount() != 4 {
		t.Fatalf("precondition groups = %d, want 4", a.groupCount())
	}
	g := a.focusedGroupPeek()
	content := a.groupContents[g.ID].Bounds()
	from := tabChipCenter(t, a, g, fileGroupTab("main.go").ID)
	to := ui.Point{X: content.X + content.W - 8, Y: content.Y + content.H/2}
	tt.PressButton(from, 0, 1)
	if a.tabDrag == nil {
		t.Fatal("press did not start a tab drag")
	}
	tt.MoveTo(to)
	tt.Advance(80 * time.Millisecond)
	if a.tabDrag == nil || a.tabDrag.Target.Kind != tabDropEdge {
		t.Fatalf("edge target = %+v, want edge (to=%+v content=%+v active=%v)", a.tabDrag, to, content, a.tabDrag != nil && a.tabDrag.Active)
	}
	tt.ReleaseButton(to, 0)
	tt.Advance(150 * time.Millisecond)
	if a.groupCount() != 4 {
		t.Fatalf("groups after capped edge drop = %d, want 4", a.groupCount())
	}
	if !tt.HasText("Editor groups are limited to 4.") {
		t.Fatalf("limit toast missing; texts=%q", tt.Texts())
	}
}

func TestTabDragIllegalCenterDropChangesNothing(t *testing.T) {
	a, tt := openTabDragApp(t, "main.go", "note.md")
	g := a.groupAt(0)
	before := append([]groupTab(nil), g.Tabs...)
	content := a.groupContents[g.ID].Bounds()
	from := tabChipCenter(t, a, g, fileGroupTab("main.go").ID)
	tt.Drag(from, ui.Point{X: content.X + content.W/2, Y: content.Y + content.H/2})
	tt.Advance(150 * time.Millisecond)
	if a.groupCount() != 1 || len(g.Tabs) != len(before) {
		t.Fatalf("illegal drop changed the layout: groups=%d tabs=%+v", a.groupCount(), g.Tabs)
	}
	for i, tab := range g.Tabs {
		if tab.ID != before[i].ID {
			t.Fatalf("illegal drop reordered tabs: %+v", g.Tabs)
		}
	}
}

func TestTabDragWorksInNarrowWindow(t *testing.T) {
	a, tt := openTabDragApp(t, "main.go", "note.md")
	a.splitEditorRight() // right = note.md copy
	a.focusGroupIndex(1)
	a.openRel("src/sub/deep.go", nil, false)
	tt.Resize(780, 800)
	tt.Advance(150 * time.Millisecond)
	if a.groupCount() != 2 {
		t.Fatalf("precondition groups = %d, want 2", a.groupCount())
	}
	g := a.focusedGroupPeek()
	from := tabChipCenter(t, a, g, fileGroupTab("note.md").ID)
	tt.Drag(from, tabBarEnd(a, g))
	tt.Advance(150 * time.Millisecond)
	if a.groupCount() != 2 {
		t.Fatalf("narrow drag changed group count: %d", a.groupCount())
	}
	if g.Tabs[len(g.Tabs)-1].Rel != "note.md" {
		t.Fatalf("narrow reorder = %+v, want note.md last", g.Tabs)
	}
	if !tt.HasText("2/2") || !tt.HasText("crumb:src/sub/deep.go") {
		t.Fatalf("narrow focused group/pill missing; texts=%q", tt.Texts())
	}
}

func TestTabDragCancelLeavesLayout(t *testing.T) {
	a, tt := openTabDragApp(t, "main.go", "note.md")
	g := a.groupAt(0)
	from := tabChipCenter(t, a, g, fileGroupTab("note.md").ID)
	tt.PressButton(from, 0, 1)
	tt.MoveTo(ui.Point{X: from.X + 80, Y: from.Y + 60})
	tt.Advance(50 * time.Millisecond)
	if a.tabDrag == nil || !a.tabDrag.Active {
		t.Fatal("precondition: drag did not activate")
	}
	a.cancelTabDrag()
	tt.ReleaseButton(ui.Point{X: from.X + 80, Y: from.Y + 60}, 0)
	tt.Advance(100 * time.Millisecond)
	if a.tabDrag != nil {
		t.Fatal("cancelled drag state survived")
	}
	if len(g.Tabs) != 2 || g.Tabs[0].Rel != "main.go" {
		t.Fatalf("cancel changed tabs: %+v", g.Tabs)
	}
}

func TestTabDragLastTabOutCollapsesGroup(t *testing.T) {
	a, tt := openTabDragApp(t, "main.go", "note.md")
	a.splitEditorRight() // right = note.md copy
	tt.Advance(100 * time.Millisecond)
	left, right := a.groupAt(0), a.groupAt(1)
	from := tabChipCenter(t, a, right, fileGroupTab("note.md").ID)
	tt.Drag(from, tabBarEnd(a, left))
	tt.Advance(150 * time.Millisecond)
	if a.groupCount() != 1 {
		t.Fatalf("groups after dragging the last tab out = %d, want 1", a.groupCount())
	}
	if _, ok := left.fileTab("note.md"); !ok {
		t.Fatalf("left tabs = %+v, want note.md", left.Tabs)
	}
	if a.groupAt(1) != nil {
		t.Fatal("collapsed source group is still mounted")
	}
	if _, ok := a.editorEls[right.ID]; ok {
		t.Fatal("collapsed source group left a cached editor element")
	}
}

func TestTabDragReorderPersistsSession(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	for _, rel := range []string{"main.go", "note.md", "src/sub/deep.go"} {
		a.openRel(rel, nil, false)
	}
	tt.Advance(150 * time.Millisecond)
	g := a.groupAt(0)
	from := tabChipCenter(t, a, g, fileGroupTab("note.md").ID)
	tt.Drag(from, tabBarEnd(a, g))
	tt.Advance(100 * time.Millisecond)
	a.saveSessionSoon()

	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a2 := New()
	closeAppOnCleanup(t, a2)
	a2.settings.Sessions = a.settings.Sessions
	a2.OpenProjectSoon(lt)
	tt2 := ui.NewTester(a2.View, 1200, 800)
	tt2.Advance(300 * time.Millisecond)
	tabs := a2.groupAt(0).Tabs
	if len(tabs) != 3 || tabs[0].Rel != "main.go" || tabs[1].Rel != "src/sub/deep.go" || tabs[2].Rel != "note.md" {
		t.Fatalf("restored tab order = %+v, want main/deep/note", tabs)
	}
}

func TestTabDragOverlayUsesWindowCoordinates(t *testing.T) {
	a, tt := openTabDragApp(t, "main.go", "note.md")
	g := a.groupAt(0)
	from := tabChipCenter(t, a, g, fileGroupTab("note.md").ID)
	to := tabBarEnd(a, g)
	tt.PressButton(from, 0, 1)
	tt.MoveTo(to)
	tt.Advance(80 * time.Millisecond)
	if a.tabDrag == nil || !a.tabDrag.Active {
		t.Fatal("precondition: drag not active")
	}
	if !a.tabDragLayer.Valid() || !a.tabDragGhost.Valid() {
		t.Fatal("drag overlay not mounted")
	}
	lr := a.tabDragLayer.Bounds()
	if absf(lr.X) > 1 || absf(lr.Y) > 1 {
		t.Fatalf("overlay origin = %v, want window origin", lr)
	}
	gr := a.tabDragGhost.Bounds()
	if absf(gr.X-(to.X+12-lr.X)) > 2 || absf(gr.Y-(to.Y+10-lr.Y)) > 2 {
		t.Fatalf("ghost at %v, want near pointer %v", gr, to)
	}
	tt.ReleaseButton(to, 0)
}

func absf(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func TestTabDragAutoScrollsLongStrip(t *testing.T) {
	dir := writeViewsFixture(t)
	for i := 0; i < 10; i++ {
		rel := filepath.Join("tabfile" + string(rune('a'+i)) + ".txt")
		if err := os.WriteFile(filepath.Join(dir, rel), []byte("line\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a, tt := openViewsApp(t, dir)
	for i := 0; i < 10; i++ {
		rel := "tabfile" + string(rune('a'+i)) + ".txt"
		if a.openRel(rel, nil, false) == nil {
			t.Fatalf("openRel(%s) nil", rel)
		}
	}
	tt.Resize(700, 800)
	tt.Advance(200 * time.Millisecond)
	g := a.groupAt(0)
	first := g.Tabs[0].ID
	// Opening 10 tabs auto-scrolled the active tail into view; bring the
	// first tab back to the left edge before testing right-edge drag scroll.
	a.activateTab(g.Tabs[0].Rel)
	tt.Advance(150 * time.Millisecond)
	before := a.tabChips[g.ID][first].Bounds().X
	from := tabChipCenter(t, a, g, first)
	tt.PressButton(from, 0, 1)
	tt.MoveTo(tabBarEnd(a, g))
	tt.Advance(300 * time.Millisecond)
	if got := a.tabChips[g.ID][first].Bounds().X; got >= before-1 {
		t.Fatalf("long strip did not auto-scroll: first chip X %.1f -> %.1f", before, got)
	}
	tt.ReleaseButton(tabBarEnd(a, g), 0)
}

func TestTabDragReorderKeepsActiveTab(t *testing.T) {
	a, tt := openTabDragApp(t, "main.go", "note.md")
	g := a.groupAt(0)
	if g.Active.Peek() != fileGroupTab("note.md").ID {
		t.Fatalf("precondition active = %q, want note.md", g.Active.Peek())
	}
	from := tabChipCenter(t, a, g, fileGroupTab("note.md").ID)
	bar := a.groupTabBars[g.ID].Bounds()
	tt.Drag(from, ui.Point{X: bar.X + 6, Y: bar.Y + bar.H/2})
	tt.Advance(100 * time.Millisecond)
	if g.Tabs[0].Rel != "note.md" {
		t.Fatalf("tabs = %+v, want dragged note.md first", g.Tabs)
	}
	if g.Active.Peek() != fileGroupTab("note.md").ID {
		t.Fatalf("active = %q, reorder changed it", g.Active.Peek())
	}
}
