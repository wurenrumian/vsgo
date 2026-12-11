package app

import (
	"os"
	"path/filepath"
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
