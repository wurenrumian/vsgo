package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func TestGroupCommandsSplitCopyAndFocus(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	doc := a.openRel("main.go", nil, false)
	if !a.runCommandByID("workbench.action.splitEditorRight") {
		t.Fatal("splitEditorRight not registered")
	}
	tt.Advance(150 * time.Millisecond)
	if a.groupCount() != 2 {
		t.Fatalf("groups = %d, want 2", a.groupCount())
	}
	left, right := a.groupAt(0), a.groupAt(1)
	if left.activeRel() != "main.go" || right.activeRel() != "main.go" {
		t.Fatalf("split copy = %q/%q, want main.go twice", left.activeRel(), right.activeRel())
	}
	if right.States["main.go"] == nil || doc.State == right.States["main.go"] {
		t.Fatal("split did not create a secondary State")
	}

	if !a.runCommandByID("workbench.action.focusGroup1") {
		t.Fatal("focusGroup1 not registered")
	}
	if a.focusedGroupPeek().ID != left.ID {
		t.Fatalf("focusGroup1 focused %d, want %d", a.focusedGroupPeek().ID, left.ID)
	}
	if !a.runCommandByID("workbench.action.focusGroup2") {
		t.Fatal("focusGroup2 not registered")
	}
	if a.focusedGroupPeek().ID != right.ID {
		t.Fatalf("focusGroup2 focused %d, want %d", a.focusedGroupPeek().ID, right.ID)
	}
	if !a.runCommandByID("workbench.action.focusNextGroup") {
		t.Fatal("focusNextGroup not registered")
	}
	if a.focusedGroupPeek().ID != left.ID {
		t.Fatalf("focusNextGroup did not cycle to the first group")
	}
}

func TestGroupMoveTabCommandsCarryState(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("main.go", nil, false)
	a.openRel("note.md", nil, false)
	a.splitEditorRight()
	tt.Advance(100 * time.Millisecond)
	left, right := a.groupAt(0), a.groupAt(1)

	a.focusGroup(left)
	a.activateTab("note.md")
	tt.Advance(50 * time.Millisecond)
	if !a.runCommandByID("workbench.action.moveEditorToNextGroup") {
		t.Fatal("moveEditorToNextGroup not registered")
	}
	tt.Advance(100 * time.Millisecond)
	if _, ok := left.fileTab("note.md"); ok {
		t.Fatal("note.md stayed in the source group")
	}
	if _, ok := right.fileTab("note.md"); !ok {
		t.Fatalf("right tabs = %+v, want note.md", right.Tabs)
	}
	if a.primaryGroup["note.md"] != right.ID {
		t.Fatalf("primaryGroup(note) = %d, want moved group %d", a.primaryGroup["note.md"], right.ID)
	}
	if got := right.activeRel(); got != "note.md" {
		t.Fatalf("right active = %q, want note.md", got)
	}

	if !a.runCommandByID("workbench.action.moveEditorToLeftGroup") {
		t.Fatal("moveEditorToLeftGroup not registered")
	}
	tt.Advance(100 * time.Millisecond)
	if _, ok := left.fileTab("note.md"); !ok {
		t.Fatal("move back did not return note.md")
	}
	if a.primaryGroup["note.md"] != left.ID {
		t.Fatalf("primaryGroup(note) after move back = %d, want %d", a.primaryGroup["note.md"], left.ID)
	}
}

func TestGroupMoveDuplicateCollapsesToOneView(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	doc := a.openRel("main.go", nil, false)
	a.splitEditorRight() // both groups show main.go
	tt.Advance(100 * time.Millisecond)
	left, right := a.groupAt(0), a.groupAt(1)
	if right.States["main.go"] == nil {
		t.Fatal("precondition: right is a secondary view")
	}
	sec := right.States["main.go"]
	a.focusGroup(left)
	if !a.runCommandByID("workbench.action.moveEditorToRightGroup") {
		t.Fatal("moveEditorToRightGroup not registered")
	}
	tt.Advance(100 * time.Millisecond)
	if a.wiredStates[sec] {
		t.Fatal("collapsed secondary State stayed in wiredStates")
	}
	if a.groupCount() != 1 {
		t.Fatalf("groups after merging the duplicate view = %d, want 1", a.groupCount())
	}
	if len(left.Tabs) != 0 {
		t.Fatalf("left tabs = %+v, want empty", left.Tabs)
	}
	count := 0
	for _, tab := range right.Tabs {
		if tab.Rel == "main.go" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("right has %d main.go tabs, want 1", count)
	}
	if _, ok := right.States["main.go"]; ok {
		t.Fatal("moved primary view left a stale secondary State")
	}
	if a.primaryGroup["main.go"] != right.ID || doc.State == nil {
		t.Fatal("primary view was not reassigned to the merged group")
	}
}

func TestGroupMoveSecondaryIntoPrimaryCollapses(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	doc := a.openRel("main.go", nil, false)
	a.splitEditorRight()
	tt.Advance(100 * time.Millisecond)
	left, right := a.groupAt(0), a.groupAt(1)
	sec := right.States["main.go"]
	if sec == nil {
		t.Fatal("precondition: right is a secondary view")
	}
	a.focusGroup(right)
	if !a.runCommandByID("workbench.action.moveEditorToLeftGroup") {
		t.Fatal("moveEditorToLeftGroup not registered")
	}
	tt.Advance(100 * time.Millisecond)
	if _, ok := right.fileTab("main.go"); ok {
		t.Fatal("secondary view stayed in the source group")
	}
	if _, ok := right.States["main.go"]; ok {
		t.Fatal("secondary State survived the collapse")
	}
	if a.wiredStates[sec] {
		t.Fatal("collapsed secondary State stayed in wiredStates")
	}
	if a.groupCount() != 1 {
		t.Fatalf("groups after moving the secondary view = %d, want 1", a.groupCount())
	}
	if a.primaryGroup["main.go"] != left.ID || doc.State == sec {
		t.Fatal("primary view changed during a secondary-into-primary move")
	}
}

func TestRekeyKeepsPerGroupSecondaryState(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("main.go", nil, false)
	a.splitEditorRight()
	tt.Advance(100 * time.Millisecond)
	left, right := a.groupAt(0), a.groupAt(1)
	sec := right.States["main.go"]
	if sec == nil {
		t.Fatal("precondition: right secondary State missing")
	}
	a.rekeyGroupTabs("main.go", "renamed.go")
	if _, ok := right.fileTab("renamed.go"); !ok {
		t.Fatalf("right tabs = %+v, want renamed.go", right.Tabs)
	}
	if right.States["renamed.go"] != sec {
		t.Fatal("secondary State was not rekeyed")
	}
	if _, ok := right.States["main.go"]; ok {
		t.Fatal("old secondary State key survived")
	}
	if a.primaryGroup["renamed.go"] != left.ID {
		t.Fatalf("primaryGroup(renamed) = %d, want %d", a.primaryGroup["renamed.go"], left.ID)
	}
}

func TestCloseEditorGroupCommandAndLastGroupGuard(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("main.go", nil, false)
	a.splitEditorRight()
	tt.Advance(100 * time.Millisecond)
	right := a.groupAt(1)
	doc := a.activeDoc()
	doc.State.Run(editor.Newline) // promotion must not lose the edit
	if !a.runCommandByID("workbench.action.closeEditorGroup") {
		t.Fatal("closeEditorGroup not registered")
	}
	tt.Advance(100 * time.Millisecond)
	if a.groupCount() != 1 {
		t.Fatalf("groups after close = %d, want 1", a.groupCount())
	}
	if _, ok := a.bufs.Get("main.go"); !ok {
		t.Fatal("closing a duplicate group closed the doc")
	}
	if a.focusedGroupPeek().ID == right.ID {
		t.Fatal("focus stayed on the closed group")
	}
	if !a.runCommandByID("workbench.action.closeEditorGroup") {
		t.Fatal("closeEditorGroup not registered on the last group")
	}
	if a.groupCount() != 1 {
		t.Fatalf("last group closed: groups=%d", a.groupCount())
	}
	if !tt.HasText("The last editor group cannot be closed.") {
		t.Fatalf("last-group toast missing; texts=%q", tt.Texts())
	}
}

func TestOpenFileToSideAndLayoutToggle(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("main.go", nil, false)
	a.openFileToSide("note.md")
	tt.Advance(100 * time.Millisecond)
	if a.groupCount() != 2 {
		t.Fatalf("groups = %d, want 2", a.groupCount())
	}
	left, right := a.groupAt(0), a.groupAt(1)
	if left.activeRel() != "main.go" || right.activeRel() != "note.md" {
		t.Fatalf("open to side = %q/%q", left.activeRel(), right.activeRel())
	}
	if a.layout.Axis != splitAxisRow {
		t.Fatalf("root axis = %q, want row", a.layout.Axis)
	}
	if !a.runCommandByID("workbench.action.toggleEditorGroupLayout") {
		t.Fatal("toggleEditorGroupLayout not registered")
	}
	if a.layout.Axis != splitAxisColumn {
		t.Fatalf("toggled axis = %q, want column", a.layout.Axis)
	}
	a.runCommandByID("workbench.action.toggleEditorGroupLayout")
	if a.layout.Axis != splitAxisRow {
		t.Fatalf("second toggle axis = %q, want row", a.layout.Axis)
	}

	a.focusGroup(left)
	if !a.runCommandByID("workbench.action.openToSide") {
		t.Fatal("openToSide not registered")
	}
	tt.Advance(100 * time.Millisecond)
	if a.groupCount() != 3 {
		t.Fatalf("openToSide groups = %d, want 3", a.groupCount())
	}
	if got := a.focusedGroupPeek().activeRel(); got != "main.go" {
		t.Fatalf("openToSide active = %q, want main.go", got)
	}
}

func TestNarrowGroupCommandsSwitchFocusedGroup(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("main.go", nil, false)
	a.openRel("note.md", nil, false)
	a.openRel("main.go", nil, false)
	a.splitEditorRight()
	a.openRel("note.md", nil, false) // right: main copy + note view
	tt.Advance(150 * time.Millisecond)
	tt.Resize(780, 800)
	tt.Advance(100 * time.Millisecond)
	if !tt.HasText("crumb:note.md") || !tt.HasText("2/2") {
		t.Fatalf("narrow right group missing; texts=%q", tt.Texts())
	}
	if tt.HasText("crumb:main.go") {
		t.Fatalf("narrow window rendered the unfocused group; texts=%q", tt.Texts())
	}
	if !a.runCommandByID("workbench.action.focusGroup1") {
		t.Fatal("focusGroup1 not registered")
	}
	tt.Advance(100 * time.Millisecond)
	if !tt.HasText("crumb:main.go") || !tt.HasText("1/2") {
		t.Fatalf("narrow focusGroup1 did not show the left group; texts=%q", tt.Texts())
	}
	if got := a.focusedGroupPeek().ID; got != a.groupAt(0).ID {
		t.Fatalf("focused = %d, want left", got)
	}
}

func TestGroupMoveDiffTabKeepsState(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("main.go", nil, false)
	a.splitEditorRight()
	tt.Advance(100 * time.Millisecond)
	left, right := a.groupAt(0), a.groupAt(1)
	tab := diffGroupTab("main.go")
	ds := &editor.DiffState{}
	left.addTab(tab)
	left.Diffs[tab.ID] = ds
	a.focusGroup(left)
	if !a.moveActiveTabByGroup(1) {
		t.Fatal("moving a diff tab failed")
	}
	if _, ok := left.findTab(tab.ID); ok {
		t.Fatal("diff tab stayed in the source group")
	}
	if _, ok := right.findTab(tab.ID); !ok {
		t.Fatalf("right tabs = %+v, want the moved diff tab", right.Tabs)
	}
	if right.Diffs[tab.ID] != ds {
		t.Fatal("moving a diff tab dropped its DiffState")
	}
}

func TestMoveDirectionStopsAtEdges(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("main.go", nil, false)
	a.splitEditorRight()
	tt.Advance(100 * time.Millisecond)
	left, right := a.groupAt(0), a.groupAt(1)
	a.focusGroup(left)
	if a.moveActiveTabDirection(-1) {
		t.Fatal("moving left from the first group should be a no-op")
	}
	if _, ok := left.fileTab("main.go"); !ok {
		t.Fatal("edge-left move removed the tab")
	}
	a.focusGroup(right)
	if a.moveActiveTabDirection(1) {
		t.Fatal("moving right from the last group should be a no-op")
	}
	if _, ok := right.fileTab("main.go"); !ok {
		t.Fatal("edge-right move removed the tab")
	}
	if !a.runCommandByID("workbench.action.moveEditorToRightGroup") {
		t.Fatal("moveEditorToRightGroup not registered")
	}
	tt.Advance(100 * time.Millisecond)
	if _, ok := right.fileTab("main.go"); !ok {
		t.Fatal("Move Editor to Right Group wrapped the tab off the right edge")
	}
	if got := a.focusedGroupPeek().ID; got != right.ID {
		t.Fatalf("edge-right command focused %d, want rightmost %d", got, right.ID)
	}
}

func TestSplitCopiesActivePreviewAndDiffTabs(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("note.md", nil, false)
	a.openMarkdownPreviewTab()
	tt.Advance(100 * time.Millisecond)
	a.splitEditorRight()
	tt.Advance(150 * time.Millisecond)
	right := a.groupAt(1)
	if at, ok := right.activeTab(); !ok || at.Kind != tabMDPreview || at.Rel != "note.md" {
		t.Fatalf("split preview active = %+v, want md:note.md", at)
	}
	if right.Preview.Peek() != "note.md" {
		t.Fatalf("right preview rel = %q", right.Preview.Peek())
	}

	a.focusGroupIndex(0)
	left := a.groupAt(0)
	oldRight := a.groupAt(1)
	tab := diffGroupTab("note.md")
	ds := &editor.DiffState{}
	left.addTab(tab)
	left.Diffs[tab.ID] = ds
	a.focusGroup(left)
	a.splitEditorRight()
	tt.Advance(150 * time.Millisecond)
	var diffGroup *editorGroup
	for _, og := range a.leafGroups() {
		if og.ID != left.ID && og.ID != oldRight.ID {
			diffGroup = og
		}
	}
	if diffGroup == nil {
		t.Fatal("split group missing")
	}
	if at, ok := diffGroup.activeTab(); !ok || at.Kind != tabDiff || at.Rel != "note.md" {
		t.Fatalf("split diff active = %+v, want diff:note.md", at)
	}
}

func TestMoveDirectionUsesSpatialNeighbour(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("main.go", nil, false)
	a.splitEditorDown() // top A, bottom B
	tt.Advance(100 * time.Millisecond)
	a.splitEditorRight() // bottom becomes row(B, right C)
	tt.Advance(100 * time.Millisecond)
	if a.groupCount() != 3 {
		t.Fatalf("groups = %d, want 3", a.groupCount())
	}
	groups := a.leafGroups()
	top, bottom, right := groups[0], groups[1], groups[2]
	a.focusGroup(top)
	if a.moveActiveTabDirection(1) {
		t.Fatalf("top group moved right into %s; there is no group to its right", a.focusedGroupPeek().activeRel())
	}
	a.focusGroup(bottom)
	if !a.moveActiveTabDirection(1) {
		t.Fatal("bottom group did not move to the right group")
	}
	if got := a.focusedGroupPeek(); got.ID != right.ID {
		t.Fatalf("moved to group %d, want spatial right %d", got.ID, right.ID)
	}

	// The palette command must use the same spatial rule, not preorder.
	a.focusGroup(top)
	if !a.runCommandByID("workbench.action.moveEditorToRightGroup") {
		t.Fatal("moveEditorToRightGroup not registered")
	}
	tt.Advance(100 * time.Millisecond)
	if _, ok := top.fileTab("main.go"); !ok {
		t.Fatal("palette Right moved the top group down into the bottom group")
	}
	if got := a.focusedGroupPeek().ID; got != top.ID {
		t.Fatalf("palette Right focused %d from the top group, want no-op %d", got, top.ID)
	}
	a.focusGroup(right)
	a.runCommandByID("workbench.action.moveEditorToRightGroup")
	tt.Advance(100 * time.Millisecond)
	if _, ok := right.fileTab("main.go"); !ok {
		t.Fatal("palette Right wrapped the rightmost tab into another group")
	}
	if got := a.focusedGroupPeek().ID; got != right.ID {
		t.Fatalf("palette Right focused %d at the right edge, want %d", got, right.ID)
	}
}

func TestGroupChordsDispatchFromEditor(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("main.go", nil, false)
	a.splitEditorRight()
	a.splitEditorRight()
	tt.Advance(150 * time.Millisecond)
	if a.groupCount() != 3 {
		t.Fatalf("groups = %d, want 3", a.groupCount())
	}
	a.focusActiveEditor()
	tt.KeyPress(ui.Ctrl, ui.Key3)
	tt.Advance(100 * time.Millisecond)
	if a.focusedGroupPeek().ID != a.groupAt(2).ID {
		t.Fatalf("Ctrl+3 focused %d, want third group %d", a.focusedGroupPeek().ID, a.groupAt(2).ID)
	}
	tt.KeyPress(ui.Ctrl, ui.Key1)
	tt.Advance(100 * time.Millisecond)
	if a.focusedGroupPeek().ID != a.groupAt(0).ID {
		t.Fatalf("Ctrl+1 focused %d, want first group %d", a.focusedGroupPeek().ID, a.groupAt(0).ID)
	}
	tt.KeyPress(ui.Shift|ui.Alt, ui.Key0)
	tt.Advance(100 * time.Millisecond)
	if a.layout.Axis != splitAxisColumn {
		t.Fatalf("Shift+Alt+0 axis = %q, want column", a.layout.Axis)
	}
}

func TestCtrlEnterInTreeOpensToSide(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.treeSel.Set("note.md")
	if a.treeEl == nil {
		t.Fatal("tree not mounted")
	}
	a.treeEl.Focus()
	tt.Advance(100 * time.Millisecond)
	tt.KeyPress(ui.Ctrl, ui.KeyEnter)
	tt.Advance(150 * time.Millisecond)
	if a.groupCount() != 2 {
		t.Fatalf("groups = %d, want 2", a.groupCount())
	}
	right := a.groupAt(1)
	if right == nil || right.activeRel() != "note.md" {
		t.Fatalf("right group = %+v, want note.md", right)
	}
}

func TestCtrlEnterInEditorKeepsInsertLineBelow(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	doc := a.openRel("main.go", nil, false)
	a.focusActiveEditor()
	lines := doc.Snapshot().LineCount()
	tt.KeyPress(ui.Ctrl, ui.KeyEnter)
	tt.Advance(100 * time.Millisecond)
	if a.groupCount() != 1 {
		t.Fatalf("editor Ctrl+Enter split the editor: groups=%d", a.groupCount())
	}
	if got := doc.Snapshot().LineCount(); got != lines+1 {
		t.Fatalf("editor Ctrl+Enter lines = %d, want %d (Insert Line Below)", got, lines+1)
	}
}

func TestMoveActiveTabIgnoresSingleGroup(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("main.go", nil, false)
	tt.Advance(50 * time.Millisecond)
	if a.moveActiveTabByGroup(1) {
		t.Fatal("moving a tab in one group should be a no-op")
	}
	if a.groupCount() != 1 || a.groupAt(0).activeRel() != "main.go" {
		t.Fatal("single-group move changed the layout")
	}
}
