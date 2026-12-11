package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
)

func TestEditorGroupSplitDownAndLimit(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("main.go", nil, false)
	a.openRel("note.md", nil, false)
	a.openRel("main.go", nil, false)
	tt.Advance(100 * time.Millisecond)

	a.splitEditorDown()
	tt.Advance(100 * time.Millisecond)
	if got := a.groupCount(); got != 2 {
		t.Fatalf("group count = %d, want 2", got)
	}
	if a.layout.leaf() || a.layout.Axis != splitAxisColumn {
		t.Fatalf("root = %+v, want column branch", a.layout)
	}
	if got := a.pane2Rel.Peek(); got != "note.md" {
		t.Fatalf("bottom group doc = %q, want note.md", got)
	}

	a.splitEditorRight()
	a.splitEditorRight()
	tt.Advance(100 * time.Millisecond)
	if got := a.groupCount(); got != 4 {
		t.Fatalf("group count after three splits = %d, want 4", got)
	}
	a.splitEditorRight()
	tt.Advance(50 * time.Millisecond)
	if got := a.groupCount(); got != 4 {
		t.Fatalf("group count after the 5th split = %d, want 4 (cap)", got)
	}
	if !tt.HasText("Editor groups are limited to 4.") {
		t.Fatalf("limit toast missing; texts=%q", tt.Texts())
	}
}

func TestEditorGroupTabScopedClose(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	for _, rel := range []string{"main.go", "note.md", "src/sub/deep.go", "main.go"} {
		a.openRel(rel, nil, false)
	}
	a.splitEditorRight() // right = deep.go (most recent other)
	tt.Advance(100 * time.Millisecond)
	left := a.groupAt(0)
	right := a.groupAt(1)
	if left == nil || right == nil {
		t.Fatal("expected two groups")
	}
	if got := right.activeRel(); got != "src/sub/deep.go" {
		t.Fatalf("right active = %q, want src/sub/deep.go", got)
	}
	a.focusGroupIndex(0)
	a.activateTab("main.go")
	a.closeTabsToRightInGroup(left, fileGroupTab("main.go").ID)
	tt.Advance(50 * time.Millisecond)
	if _, ok := a.bufs.Get("note.md"); ok {
		t.Fatal("note.md should be closed from the left group")
	}
	if _, ok := a.bufs.Get("src/sub/deep.go"); !ok {
		t.Fatal("deep.go lives in the right group and must stay open")
	}
	if len(left.Tabs) != 1 || left.Tabs[0].Rel != "main.go" {
		t.Fatalf("left tabs = %+v, want only main.go", left.Tabs)
	}

	a.closeOthersInGroup(left, fileGroupTab("main.go").ID)
	if len(left.Tabs) != 1 {
		t.Fatalf("Close Others changed left tabs: %+v", left.Tabs)
	}
	a.closeAllInGroup(left)
	tt.Advance(50 * time.Millisecond)
	if len(left.Tabs) != 0 || left.Active.Peek() != "" {
		t.Fatalf("Close All in Group left tabs=%+v active=%q", left.Tabs, left.Active.Peek())
	}
	if _, ok := a.bufs.Get("src/sub/deep.go"); !ok {
		t.Fatal("right group's doc must survive left group Close All")
	}
}

func TestEditorGroupCloseIsAtomic(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("main.go", nil, false)
	a.splitEditorRight()
	tt.Advance(100 * time.Millisecond)
	right := a.groupAt(1)
	a.openRel("note.md", nil, false) // right: note.md is now active/moved
	tt.Advance(50 * time.Millisecond)
	d, ok := a.bufs.Get("note.md")
	if !ok {
		t.Fatal("note.md not open")
	}
	d.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "dirty "})
	if !d.Buffer.Modified() {
		t.Fatal("note.md should be dirty")
	}

	a.closeDialog = func(*buffers.Doc) closeChoice { return closeCancel }
	a.closeGroup(right)
	if a.groupCount() != 2 {
		t.Fatal("cancel must keep the group")
	}
	if _, ok := a.bufs.Get("note.md"); !ok {
		t.Fatal("cancel must keep the dirty doc")
	}

	a.closeDialog = func(*buffers.Doc) closeChoice { return closeDiscard }
	a.closeGroup(right)
	tt.Advance(50 * time.Millisecond)
	if a.groupCount() != 1 {
		t.Fatalf("group count after discard = %d, want 1", a.groupCount())
	}
	if _, ok := a.bufs.Get("note.md"); ok {
		t.Fatal("discarded doc should be closed with its group")
	}
	if got := a.focusedGroupPeek().activeRel(); got != "main.go" {
		t.Fatalf("focus after close = %q, want main.go", got)
	}
}

func TestEditorGroupDiffAndPreviewCoexist(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("main.go", nil, false)
	a.openRel("note.md", nil, false)
	a.openRel("main.go", nil, false)
	a.splitEditorRight() // left main.go, right note.md
	a.focusGroupIndex(0)
	a.openDiff("main.go")
	tt.Advance(100 * time.Millisecond)
	a.focusGroupIndex(1)
	a.openMarkdownPreviewTab()
	tt.Advance(200 * time.Millisecond)

	left, right := a.groupAt(0), a.groupAt(1)
	if _, ok := left.findTab(diffGroupTab("main.go").ID); !ok {
		t.Fatalf("left tabs = %+v, want diff:main.go", left.Tabs)
	}
	if _, ok := right.findTab(markdownPreviewGroupTab("note.md").ID); !ok {
		t.Fatalf("right tabs = %+v, want md:note.md", right.Tabs)
	}
	if !pollUntil(tt, func() bool { return left.Diffs[diffGroupTab("main.go").ID] != nil }) {
		t.Fatalf("left diff state never loaded; loading=%v", left.Loading)
	}
	if !tt.HasText("HelloTitle") {
		t.Fatalf("right preview missing; texts=%q", tt.Texts())
	}
	if _, ok := a.bufs.Get("main.go"); !ok {
		t.Fatal("diff tab must keep the source doc open")
	}
}

func TestNarrowWindowShowsFocusedGroupOnly(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("main.go", nil, false)
	a.openRel("note.md", nil, false)
	a.openRel("main.go", nil, false)
	a.splitEditorRight() // focus right, note.md
	tt.Advance(100 * time.Millisecond)
	if !tt.HasText("crumb:main.go") || !tt.HasText("crumb:note.md") {
		t.Fatalf("wide window should render both groups; texts=%q", tt.Texts())
	}
	tt.Resize(780, 800)
	tt.Advance(100 * time.Millisecond)
	if tt.HasText("crumb:main.go") {
		t.Fatalf("narrow window rendered the unfocused group; texts=%q", tt.Texts())
	}
	if !tt.HasText("crumb:note.md") || !tt.HasText("2/2") {
		t.Fatalf("narrow window missing focused group or pill; texts=%q", tt.Texts())
	}
	tt.Resize(1200, 800)
	tt.Advance(100 * time.Millisecond)
	if !tt.HasText("crumb:main.go") || !tt.HasText("crumb:note.md") {
		t.Fatalf("wide restore lost a group; texts=%q", tt.Texts())
	}
}
