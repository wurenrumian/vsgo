package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/workspace"
)

func mustTreeNode(t *testing.T, a *App, rel string) workspace.Node {
	t.Helper()
	n, ok := a.proj.Find(rel)
	if !ok {
		t.Fatalf("Find(%q) not found", rel)
	}
	return n
}

func TestTreeRenameStartSeedsInputAndSelection(t *testing.T) {
	a, tt, _ := openBatch20App(t, map[string]string{"sub/old.txt": "hi\n"})
	a.treeOpen.Add("sub")
	tt.Advance(100 * time.Millisecond)
	a.startTreeRename(mustTreeNode(t, a, "sub/old.txt"))
	tt.Advance(100 * time.Millisecond) // renders the inline input row
	if got := a.treeRenameRel.Peek(); got != "sub/old.txt" {
		t.Fatalf("treeRenameRel = %q, want sub/old.txt", got)
	}
	if got := a.treeRenameInput.Peek(); got != "old.txt" {
		t.Fatalf("treeRenameInput = %q, want old.txt", got)
	}
	if got := a.treeSel.Peek(); got != "sub/old.txt" {
		t.Fatalf("treeSel = %q, want sub/old.txt", got)
	}
	if a.promptOpen.Peek() {
		t.Fatal("inline rename must not open the generic prompt")
	}
}

func TestTreeRenameSelectionCoversStem(t *testing.T) {
	if lo, hi := treeRenameSelection(workspace.Node{Name: "old.txt"}); lo != 0 || hi != 3 {
		t.Fatalf("file selection = %d,%d, want 0,3", lo, hi)
	}
	if lo, hi := treeRenameSelection(workspace.Node{Name: "folder", IsDir: true}); lo != 0 || hi != 6 {
		t.Fatalf("dir selection = %d,%d, want 0,6", lo, hi)
	}
	if lo, hi := treeRenameSelection(workspace.Node{Name: ".gitignore"}); lo != 0 || hi != 10 {
		t.Fatalf("dotfile selection = %d,%d, want 0,10", lo, hi)
	}
}

func TestTreeRenameCommitRenamesCleanOpenDoc(t *testing.T) {
	a, _, dir := openBatch20App(t, map[string]string{"sub/old.txt": "hi\n"})
	a.openRel("sub/old.txt", nil, false)
	a.startTreeRename(mustTreeNode(t, a, "sub/old.txt"))
	a.treeRenameInput.Set("new.txt")
	a.commitTreeRename()

	if _, err := os.Stat(filepath.Join(dir, "sub", "new.txt")); err != nil {
		t.Fatalf("renamed file missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "sub", "old.txt")); !os.IsNotExist(err) {
		t.Fatalf("old file should be gone (stat err=%v)", err)
	}
	if _, ok := a.bufs.Get("sub/new.txt"); !ok {
		t.Fatal("clean doc should reopen under the new rel")
	}
	if _, ok := a.bufs.Get("sub/old.txt"); ok {
		t.Fatal("old rel should be closed after rename")
	}
	if got := a.activeRel.Peek(); got != "sub/new.txt" {
		t.Fatalf("activeRel = %q, want sub/new.txt", got)
	}
	if got := a.treeSel.Peek(); got != "sub/new.txt" {
		t.Fatalf("treeSel = %q, want sub/new.txt", got)
	}
	if a.treeRenameRel.Peek() != "" || a.treeRenameInput.Peek() != "" {
		t.Fatalf("rename signals not cleared: rel=%q input=%q", a.treeRenameRel.Peek(), a.treeRenameInput.Peek())
	}
}

func TestTreeRenameDirtyDocRefused(t *testing.T) {
	a, _, dir := openBatch20App(t, map[string]string{"old.txt": "hi\n"})
	a.openRel("old.txt", nil, false)
	d, ok := a.bufs.Get("old.txt")
	if !ok {
		t.Fatal("old.txt not open")
	}
	d.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "x"})

	a.startTreeRename(mustTreeNode(t, a, "old.txt"))
	a.treeRenameInput.Set("new.txt")
	a.commitTreeRename()

	if _, err := os.Stat(filepath.Join(dir, "old.txt")); err != nil {
		t.Fatalf("old file should remain after refused rename: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "new.txt")); !os.IsNotExist(err) {
		t.Fatalf("new file must not exist after refused rename (stat err=%v)", err)
	}
	if a.treeRenameRel.Peek() != "" || a.treeRenameInput.Peek() != "" {
		t.Fatalf("rename signals not cleared after refusal: rel=%q input=%q", a.treeRenameRel.Peek(), a.treeRenameInput.Peek())
	}
	if _, ok := a.bufs.Get("old.txt"); !ok {
		t.Fatal("dirty doc should stay open at the old rel")
	}
	if _, ok := a.bufs.Get("new.txt"); ok {
		t.Fatal("refused rename must not half-migrate the doc")
	}
}

func TestTreeRenameCancelClearsWithoutTouchingDisk(t *testing.T) {
	a, _, dir := openBatch20App(t, map[string]string{"old.txt": "hi\n"})
	a.startTreeRename(mustTreeNode(t, a, "old.txt"))
	a.treeRenameInput.Set("changed.txt")
	a.cancelTreeRename()

	if a.treeRenameRel.Peek() != "" || a.treeRenameInput.Peek() != "" {
		t.Fatalf("rename signals not cleared on cancel: rel=%q input=%q", a.treeRenameRel.Peek(), a.treeRenameInput.Peek())
	}
	if _, err := os.Stat(filepath.Join(dir, "old.txt")); err != nil {
		t.Fatalf("old file should remain after cancel: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "changed.txt")); !os.IsNotExist(err) {
		t.Fatalf("cancel must not create the new name (stat err=%v)", err)
	}

	// Same-name commit is also a no-op that clears the signals.
	a.startTreeRename(mustTreeNode(t, a, "old.txt"))
	a.commitTreeRename()
	if a.treeRenameRel.Peek() != "" || a.treeRenameInput.Peek() != "" {
		t.Fatal("same-name commit should clear the rename signals")
	}
	if _, err := os.Stat(filepath.Join(dir, "old.txt")); err != nil {
		t.Fatalf("old file should remain after same-name commit: %v", err)
	}
}

func TestTreeRenameRekeyPreservesDocCursorScrollAndSavesToNewPath(t *testing.T) {
	var sb strings.Builder
	for range 60 {
		sb.WriteString("line\n")
	}
	a, tt, dir := openBatch20App(t, map[string]string{"sub/old.txt": sb.String()})
	a.openRel("sub/old.txt", nil, false)
	d, ok := a.bufs.Get("sub/old.txt")
	if !ok {
		t.Fatal("old.txt not open")
	}
	buf, st := d.Buffer, d.State
	d.State.GoTo(editor.Pos{Line: 7, Col: 2})
	d.State.ScrollTo(5)
	firstLine, _ := d.State.VisibleLines()
	cursor := d.State.CursorPos()
	d.SetDiagnostics([]editor.Diagnostic{{Start: 0, End: 1, Severity: editor.SeverityError, Message: "boom"}})

	a.startTreeRename(mustTreeNode(t, a, "sub/old.txt"))
	a.treeRenameInput.Set("new.txt")
	a.commitTreeRename()

	got, ok := a.bufs.Get("sub/new.txt")
	if !ok || got != d {
		t.Fatal("renamed doc must be the same Doc under the new rel")
	}
	if d.Buffer != buf || d.State != st {
		t.Fatal("Buffer/State pointers must survive the rename")
	}
	if d.State.CursorPos() != cursor {
		t.Fatalf("cursor moved: %v, want %v", d.State.CursorPos(), cursor)
	}
	if first, _ := d.State.VisibleLines(); first != firstLine {
		t.Fatalf("scroll moved: first=%d, want %d", first, firstLine)
	}
	if len(d.Diagnostics()) != 1 {
		t.Fatalf("diagnostics lost: %v", d.Diagnostics())
	}
	if want := a.proj.T.RelURI("sub/new.txt"); d.URI() != want {
		t.Fatalf("URI = %q, want %q", d.URI(), want)
	}
	// Saving after the rename writes the new path, never the old one.
	end := d.Buffer.Snapshot().Len()
	d.Buffer.Edit(editor.Edit{Start: end, End: end, Text: "edited\n"})
	a.saveDoc(d)
	newPath := filepath.Join(dir, "sub", "new.txt")
	if !pollUntil(tt, func() bool {
		b, err := os.ReadFile(newPath)
		return err == nil && strings.Contains(string(b), "edited\n")
	}) {
		t.Fatal("save after rename did not land at the new path")
	}
	if _, err := os.Stat(filepath.Join(dir, "sub", "old.txt")); !os.IsNotExist(err) {
		t.Fatalf("old path must stay gone (stat err=%v)", err)
	}
}

func TestTreeRenameDirRekeysAllOpenDocs(t *testing.T) {
	a, _, _ := openBatch20App(t, map[string]string{
		"dir/a.txt": "a\n", "dir/sub/c.txt": "c\n", "other.txt": "o\n",
	})
	a.openRel("dir/a.txt", nil, false)
	a.openRel("dir/sub/c.txt", nil, false)
	a.openRel("other.txt", nil, false)
	da, _ := a.bufs.Get("dir/a.txt")
	dc, _ := a.bufs.Get("dir/sub/c.txt")
	a.treeOpen.Add("dir/sub")
	g := a.focusedGroupPeek()
	activeBefore := g.Active.Peek()

	a.startTreeRename(mustTreeNode(t, a, "dir"))
	a.treeRenameInput.Set("moved")
	a.commitTreeRename()

	if got, ok := a.bufs.Get("moved/a.txt"); !ok || got != da {
		t.Fatal("dir/a.txt doc not rekeyed in place")
	}
	if got, ok := a.bufs.Get("moved/sub/c.txt"); !ok || got != dc {
		t.Fatal("dir/sub/c.txt doc not rekeyed in place")
	}
	wantTabs := []string{"moved/a.txt", "moved/sub/c.txt", "other.txt"}
	if len(g.Tabs) != len(wantTabs) {
		t.Fatalf("tabs = %+v, want rels %v", g.Tabs, wantTabs)
	}
	for i, want := range wantTabs {
		if g.Tabs[i].Rel != want {
			t.Fatalf("tab[%d].Rel = %q, want %q (order must be preserved)", i, g.Tabs[i].Rel, want)
		}
	}
	if g.Active.Peek() != activeBefore {
		t.Fatalf("active tab changed: %q, want %q", g.Active.Peek(), activeBefore)
	}
	if !a.treeOpen.Has("moved/sub") || a.treeOpen.Has("dir/sub") {
		t.Fatal("treeOpen subtree was not rekeyed")
	}
	if got := a.treeSel.Peek(); got != "moved" {
		t.Fatalf("treeSel = %q, want moved", got)
	}
}

func TestTreeRenameRekeysPreviewTabs(t *testing.T) {
	a, _, _ := openBatch20App(t, map[string]string{"note.md": "# hi\n"})
	a.openRel("note.md", nil, false)
	d, _ := a.bufs.Get("note.md")
	a.previewRel = "note.md"
	g := a.focusedGroupPeek()
	ds := &editor.DiffState{}
	a.openTabInGroup(g, diffGroupTab("note.md"))
	g.Diffs[diffGroupTab("note.md").ID] = ds
	a.openTabInGroup(g, commitDiffGroupTab("abc1234", "note.md"))
	a.openTabInGroup(g, markdownPreviewGroupTab("note.md"))
	a.activateTabInGroup(g, markdownPreviewGroupTab("note.md").ID)
	if g.Preview.Peek() != "note.md" {
		t.Fatalf("precondition: group preview = %q", g.Preview.Peek())
	}

	a.startTreeRename(mustTreeNode(t, a, "note.md"))
	a.treeRenameInput.Set("renamed.md")
	a.commitTreeRename()

	if got, ok := a.bufs.Get("renamed.md"); !ok || got != d {
		t.Fatal("md doc not rekeyed in place")
	}
	if a.previewRel != "renamed.md" {
		t.Fatalf("previewRel = %q, want renamed.md", a.previewRel)
	}
	if _, ok := g.fileTab("renamed.md"); !ok {
		t.Fatalf("file tab did not follow: %+v", g.Tabs)
	}
	if _, ok := g.findTab(markdownPreviewGroupTab("renamed.md").ID); !ok {
		t.Fatalf("md preview tab did not follow: %+v", g.Tabs)
	}
	if g.Preview.Peek() != "renamed.md" {
		t.Fatalf("group preview = %q, want renamed.md", g.Preview.Peek())
	}
	if _, ok := g.findTab(diffGroupTab("renamed.md").ID); !ok {
		t.Fatalf("diff tab did not follow: %+v", g.Tabs)
	}
	if g.Diffs[diffGroupTab("renamed.md").ID] != ds {
		t.Fatal("DiffState did not follow the diff tab rekey")
	}
	if _, ok := g.findTab(commitDiffGroupTab("abc1234", "note.md").ID); !ok {
		t.Fatalf("commit diff tab must stay historical: %+v", g.Tabs)
	}
	for _, rel := range a.markdownPreviewRels() {
		if rel == "note.md" {
			t.Fatal("markdownPreviewRels still holds the old rel")
		}
	}
}

func TestTreeRenameRekeysSecondaryGroupState(t *testing.T) {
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

	a.startTreeRename(mustTreeNode(t, a, "main.go"))
	a.treeRenameInput.Set("renamed.go")
	a.commitTreeRename()

	if got, ok := a.bufs.Get("renamed.go"); !ok || got != doc {
		t.Fatal("doc not rekeyed in place")
	}
	if _, ok := left.fileTab("renamed.go"); !ok {
		t.Fatalf("left tabs = %+v, want renamed.go", left.Tabs)
	}
	if _, ok := right.fileTab("renamed.go"); !ok {
		t.Fatalf("right tabs = %+v, want renamed.go", right.Tabs)
	}
	if right.States["renamed.go"] != sec {
		t.Fatal("secondary State was not rekeyed")
	}
	if _, ok := right.States["main.go"]; ok {
		t.Fatal("old secondary State key survived")
	}
	if sec.Label != "renamed.go" {
		t.Fatalf("secondary label = %q, want renamed.go", sec.Label)
	}
	if a.primaryGroup["renamed.go"] != left.ID {
		t.Fatalf("primaryGroup(renamed) = %d, want %d", a.primaryGroup["renamed.go"], left.ID)
	}
}
