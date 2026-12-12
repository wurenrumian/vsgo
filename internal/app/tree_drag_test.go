package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/transport"
	"vsgo/internal/workspace"
)

func treeDragFixture(t *testing.T, files map[string]string) (*App, *ui.Tester, string) {
	t.Helper()
	a, tt, dir := openBatch20App(t, files)
	if a.activeBundle != nil {
		a.activeBundle.trusted = true
	}
	tt.Advance(120 * time.Millisecond)
	return a, tt, dir
}

func treeRowCenter(t *testing.T, a *App, rel string) ui.Point {
	t.Helper()
	el, ok := a.treeRowEls[rel]
	if !ok || !el.Valid() {
		t.Fatalf("tree row %q not mounted (rows=%v)", rel, a.treeRowEls)
	}
	r := el.Bounds()
	return ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
}

func dragRowToRow(t *testing.T, tt *ui.Tester, a *App, from, to string) {
	t.Helper()
	tt.Drag(treeRowCenter(t, a, from), treeRowCenter(t, a, to))
	tt.Advance(150 * time.Millisecond)
}

func TestTreeDragFileToDirMovesAndRekeys(t *testing.T) {
	a, tt, dir := treeDragFixture(t, map[string]string{
		"a.txt":     "a\n",
		"dir/x.txt": "x\n",
	})
	if a.openRel("a.txt", nil, false) == nil {
		t.Fatal("openRel(a.txt) nil")
	}
	tt.Advance(120 * time.Millisecond)

	dragRowToRow(t, tt, a, "a.txt", "dir")

	if _, err := os.Stat(filepath.Join(dir, "a.txt")); !os.IsNotExist(err) {
		t.Fatalf("a.txt should be gone from root, stat err=%v", err)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "dir", "a.txt")); err != nil || string(got) != "a\n" {
		t.Fatalf("dir/a.txt = %q err=%v", got, err)
	}
	if _, ok := a.bufs.Get("a.txt"); ok {
		t.Fatal("doc still keyed at old rel")
	}
	if _, ok := a.bufs.Get("dir/a.txt"); !ok {
		t.Fatal("doc not rekeyed to dir/a.txt")
	}
	if got := a.treeSel.Peek(); got != "dir/a.txt" {
		t.Fatalf("treeSel = %q, want dir/a.txt", got)
	}
	if a.treeDrag != nil && a.treeDrag.Active {
		t.Fatal("drag still active after release")
	}
}

func TestTreeDragDirToDirMigratesSubtree(t *testing.T) {
	a, tt, dir := treeDragFixture(t, map[string]string{
		"src/inner/f.txt": "f\n",
		"src/other.txt":   "o\n",
		"dst/g.txt":       "g\n",
	})
	a.treeOpen.Add("src")
	a.treeOpen.Add("src/inner")
	tt.Advance(150 * time.Millisecond)

	dragRowToRow(t, tt, a, "src", "dst")

	if got, err := os.ReadFile(filepath.Join(dir, "dst", "src", "inner", "f.txt")); err != nil || string(got) != "f\n" {
		t.Fatalf("dst/src/inner/f.txt = %q err=%v", got, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "src")); !os.IsNotExist(err) {
		t.Fatalf("src should be gone, stat err=%v", err)
	}
	if got := a.treeSel.Peek(); got != "dst/src" {
		t.Fatalf("treeSel = %q, want dst/src", got)
	}
	if a.treeOpen.PeekHas("src") || !a.treeOpen.PeekHas("dst/src") || !a.treeOpen.PeekHas("dst/src/inner") {
		t.Fatalf("treeOpen not migrated: src=%v dst/src=%v dst/src/inner=%v",
			a.treeOpen.PeekHas("src"), a.treeOpen.PeekHas("dst/src"), a.treeOpen.PeekHas("dst/src/inner"))
	}
	if a.visibleTreeIndex("dst/src/inner/f.txt") < 0 {
		t.Fatal("moved file not visible under expanded dst/src/inner")
	}
}

func TestTreeDragRejectsFileTarget(t *testing.T) {
	a, tt, dir := treeDragFixture(t, map[string]string{
		"a.txt": "a\n",
		"b.txt": "b\n",
	})
	dragRowToRow(t, tt, a, "a.txt", "b.txt")
	if !fileThere(dir, "a.txt") || !fileThere(dir, "b.txt") {
		t.Fatal("file-target drop changed disk")
	}
	if !tt.HasText("Drop targets must be folders.") {
		t.Fatalf("refusal toast missing; texts=%q", tt.Texts())
	}
}

func TestTreeDragRejectsOwnSubdirAndSelf(t *testing.T) {
	t.Run("subdir", func(t *testing.T) {
		a, tt, dir := treeDragFixture(t, map[string]string{
			"src/sub/f.txt": "f\n",
			"src/other.txt": "o\n",
		})
		a.treeOpen.Add("src")
		tt.Advance(150 * time.Millisecond)
		dragRowToRow(t, tt, a, "src", "src/sub")
		if !fileThere(dir, "src/sub/f.txt") {
			t.Fatal("subdir drop moved the folder")
		}
		if !tt.HasText("Cannot move a folder into its own subfolder.") {
			t.Fatalf("refusal toast missing; texts=%q", tt.Texts())
		}
	})
	t.Run("self", func(t *testing.T) {
		a, tt, dir := treeDragFixture(t, map[string]string{
			"src/f.txt": "f\n",
			"src/g.txt": "g\n",
		})
		center := treeRowCenter(t, a, "src")
		tt.PressButton(center, 0, 1)
		tt.MoveTo(ui.Point{X: center.X, Y: center.Y + 60})
		tt.Advance(60 * time.Millisecond)
		tt.MoveTo(center)
		tt.ReleaseButton(center, 0)
		tt.Advance(150 * time.Millisecond)
		if !fileThere(dir, "src/f.txt") {
			t.Fatal("self drop moved the folder")
		}
		if !tt.HasText("Cannot drop an item onto itself.") {
			t.Fatalf("refusal toast missing; texts=%q", tt.Texts())
		}
	})
}

func TestTreeDragSameDirNoop(t *testing.T) {
	a, tt, dir := treeDragFixture(t, map[string]string{
		"sub/a.txt": "a\n",
		"sub/b.txt": "b\n",
	})
	a.treeOpen.Add("sub")
	tt.Advance(150 * time.Millisecond)
	dragRowToRow(t, tt, a, "sub/a.txt", "sub")
	if !fileThere(dir, "sub/a.txt") {
		t.Fatal("same-dir drop moved the file")
	}
	if fileThere(dir, "a.txt") {
		t.Fatal("same-dir drop moved the file to root")
	}
}

func TestTreeDragOccupiedRefused(t *testing.T) {
	a, tt, dir := treeDragFixture(t, map[string]string{
		"a.txt":     "root\n",
		"dir/a.txt": "dir\n",
	})
	dragRowToRow(t, tt, a, "a.txt", "dir")
	if got, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(got) != "root\n" {
		t.Fatalf("root a.txt = %q, want untouched", got)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "dir", "a.txt")); string(got) != "dir\n" {
		t.Fatalf("dir/a.txt = %q, want untouched", got)
	}
	if !tt.HasText("already exists in that folder") {
		t.Fatalf("occupied toast missing; texts=%q", tt.Texts())
	}
}

func TestTreeDragRootAreaMovesToRoot(t *testing.T) {
	a, tt, dir := treeDragFixture(t, map[string]string{
		"sub/a.txt": "a\n",
	})
	a.treeOpen.Add("sub")
	tt.Advance(150 * time.Millisecond)
	if a.treeEl == nil || !a.treeEl.Valid() {
		t.Fatal("tree not mounted")
	}
	r := a.treeEl.Bounds()
	to := ui.Point{X: r.X + 8, Y: r.Y + r.H - 4}
	tt.Drag(treeRowCenter(t, a, "sub/a.txt"), to)
	tt.Advance(150 * time.Millisecond)
	if !fileThere(dir, "a.txt") || fileThere(dir, "sub/a.txt") {
		t.Fatal("root-area drop did not move the file to the project root")
	}
}

func TestTreeDragMultiSelectRefused(t *testing.T) {
	a, tt, dir := treeDragFixture(t, map[string]string{
		"a.txt":     "a\n",
		"b.txt":     "b\n",
		"dir/x.txt": "x\n",
	})
	clickRow(t, tt, "a.txt")
	clickRowMods(t, tt, "b.txt", ui.Cmd)
	wantTreeMulti(t, a, "a.txt", "b.txt")

	tt.PressButton(treeRowCenter(t, a, "a.txt"), 0, 1)
	tt.MoveTo(treeRowCenter(t, a, "dir"))
	tt.Advance(80 * time.Millisecond)
	tt.ReleaseButton(treeRowCenter(t, a, "dir"), 0)
	tt.Advance(150 * time.Millisecond)

	if !fileThere(dir, "a.txt") || fileThere(dir, "dir/a.txt") {
		t.Fatal("multi-select drag moved a file")
	}
	if !tt.HasText("Move one item at a time.") {
		t.Fatalf("multi refusal toast missing; texts=%q", tt.Texts())
	}
}

func TestTreeDragEscapeCancels(t *testing.T) {
	a, tt, dir := treeDragFixture(t, map[string]string{
		"a.txt":     "a\n",
		"dir/x.txt": "x\n",
	})
	from := treeRowCenter(t, a, "a.txt")
	to := treeRowCenter(t, a, "dir")
	tt.PressButton(from, 0, 1)
	tt.MoveTo(to)
	tt.Advance(80 * time.Millisecond)
	if a.treeDrag == nil || !a.treeDrag.Active {
		t.Fatal("precondition: drag did not activate")
	}
	a.cancelTreeDrag()
	tt.ReleaseButton(to, 0)
	tt.Advance(120 * time.Millisecond)
	if !fileThere(dir, "a.txt") || fileThere(dir, "dir/a.txt") {
		t.Fatal("cancelled drag moved the file")
	}
	if a.treeDrag != nil && a.treeDrag.Active {
		t.Fatal("cancelled drag still active after release")
	}
}

func TestTreeDragReleaseOutsideCancels(t *testing.T) {
	a, tt, dir := treeDragFixture(t, map[string]string{
		"a.txt":     "a\n",
		"dir/x.txt": "x\n",
	})
	from := treeRowCenter(t, a, "a.txt")
	outside := ui.Point{X: from.X + 420, Y: from.Y + 160}
	tt.PressButton(from, 0, 1)
	tt.MoveTo(outside)
	tt.Advance(80 * time.Millisecond)
	if a.treeDrag == nil || !a.treeDrag.Active {
		t.Fatal("precondition: drag did not activate")
	}
	tt.ReleaseButton(outside, 0)
	tt.Advance(120 * time.Millisecond)
	if !fileThere(dir, "a.txt") || fileThere(dir, "dir/a.txt") {
		t.Fatal("outside release moved the file")
	}
	if a.treeDrag != nil && a.treeDrag.Active {
		t.Fatal("drag still active after outside release")
	}
}

type treeDragStubTransport struct{ transport.Transport }

func TestTreeDragUncachedRemoteDirRefused(t *testing.T) {
	dir := tempDirRetry(t)
	for rel, content := range map[string]string{"top.txt": "t\n", "sub/f.txt": "f\n"} {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.proj = workspace.NewProject(&treeDragStubTransport{lt})
	a.remoteHost.Set("user@host")

	src := mustTreeNode(t, a, "top.txt")
	if reason, ok := a.validateTreeMove(src, "sub"); ok || reason != "That folder is not loaded yet." {
		t.Fatalf("uncached remote target = (%q,%v), want unloaded refusal", reason, ok)
	}
	a.proj.Children("sub") // now cached
	if reason, ok := a.validateTreeMove(src, "sub"); !ok {
		t.Fatalf("cached remote target refused: %q", reason)
	}
}

func TestTreeDragUntrustedRefused(t *testing.T) {
	a, _, _ := treeDragFixture(t, map[string]string{"a.txt": "a\n", "dir/x.txt": "x\n"})
	a.activeBundle = &projectBundle{trusted: false}
	src := mustTreeNode(t, a, "a.txt")
	if reason, ok := a.validateTreeMove(src, "dir"); ok || reason != "Project not trusted." {
		t.Fatalf("untrusted move = (%q,%v), want trust refusal", reason, ok)
	}
	if a.moveNodeToDir(src, "dir") {
		t.Fatal("untrusted moveNodeToDir reported success")
	}
}
