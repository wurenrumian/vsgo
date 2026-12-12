package app

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/transport"
	"vsgo/internal/workspace"
)

func TestCompactTreeNodesChain(t *testing.T) {
	kids := map[string][]workspace.Node{
		"a":     {{Rel: "a/b", Name: "b", IsDir: true}},
		"a/b":   {{Rel: "a/b/c", Name: "c", IsDir: true}},
		"a/b/c": {{Rel: "a/b/c/file.go", Name: "file.go"}},
		"x":     {{Rel: "x/y", Name: "y", IsDir: true}, {Rel: "x/f.txt", Name: "f.txt"}},
		"x/y":   {{Rel: "x/y/z.go", Name: "z.go"}},
		"solo":  {{Rel: "solo/only.txt", Name: "only.txt"}},
	}
	children := func(rel string) []workspace.Node { return kids[rel] }
	roots := []workspace.Node{
		{Rel: "a", Name: "a", IsDir: true},
		{Rel: "x", Name: "x", IsDir: true},
		{Rel: "solo", Name: "solo", IsDir: true},
		{Rel: "README.md", Name: "README.md"},
	}
	got := compactTreeNodes(roots, children)
	want := []workspace.Node{
		{Rel: "a/b/c", Name: "a/b/c", IsDir: true},
		{Rel: "x", Name: "x", IsDir: true},
		{Rel: "solo", Name: "solo", IsDir: true},
		{Rel: "README.md", Name: "README.md"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("compact roots = %+v, want %+v", got, want)
	}
	// A nested list compacts the same way once it is shown.
	gotKids := compactTreeNodes(kids["x"], children)
	// x/y's only child is a file, so y stays as-is; the point is the
	// list itself is not folded into x (x was already handled above).
	if wantKids := []workspace.Node{
		{Rel: "x/y", Name: "y", IsDir: true},
		{Rel: "x/f.txt", Name: "f.txt"},
	}; !reflect.DeepEqual(gotKids, wantKids) {
		t.Fatalf("compact x kids = %+v, want %+v", gotKids, wantKids)
	}
	// Under a/b/c the single file child is shown unchanged.
	if got := compactTreeNodes(kids["a/b/c"], children); !reflect.DeepEqual(got, kids["a/b/c"]) {
		t.Fatalf("compact a/b/c kids = %+v, want %+v", got, kids["a/b/c"])
	}
}

func TestCompactTreeNodesStopsOnNilOrUncached(t *testing.T) {
	roots := []workspace.Node{
		{Rel: "a", Name: "a", IsDir: true},
		{Rel: "f.go", Name: "f.go"},
	}
	if got := compactTreeNodes(roots, nil); !reflect.DeepEqual(got, roots) {
		t.Fatalf("nil children func = %+v, want %+v", got, roots)
	}
	// Remote uncached: children reports nil, chain stops in place.
	uncached := func(rel string) []workspace.Node { return nil }
	if got := compactTreeNodes(roots, uncached); !reflect.DeepEqual(got, roots) {
		t.Fatalf("uncached children = %+v, want %+v", got, roots)
	}
	// Chain breaks midway: a -> a/b merges, a/b uncached stops.
	partial := func(rel string) []workspace.Node {
		if rel == "a" {
			return []workspace.Node{{Rel: "a/b", Name: "b", IsDir: true}}
		}
		return nil
	}
	want := []workspace.Node{
		{Rel: "a/b", Name: "a/b", IsDir: true},
		{Rel: "f.go", Name: "f.go"},
	}
	if got := compactTreeNodes(roots, partial); !reflect.DeepEqual(got, want) {
		t.Fatalf("partial chain = %+v, want %+v", got, want)
	}
	if got := compactTreeNodes(nil, uncached); got != nil {
		t.Fatalf("nil nodes = %+v, want nil", got)
	}
}

func TestExplorerCompactChainApp(t *testing.T) {
	dir := tempDirRetry(t)
	files := map[string]string{
		"README.md":         "# hello\n",
		"solo/only/deep.go": "package only\n",
		"src/sub/deep2.go":  "package sub\n",
		"src/top.go":        "package src\n",
	}
	for rel, content := range files {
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
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1100, 750)
	tt.Advance(200 * time.Millisecond)

	// solo has the single directory child only, so it folds; src
	// also holds top.go, so it (and sub) stay separate rows.
	if !tt.HasExactText("solo/only") {
		t.Fatalf("compact row solo/only not shown; texts=%q", tt.Texts())
	}
	if tt.HasExactText("solo") || tt.HasExactText("only") {
		t.Fatalf("chain halves shown as separate rows; texts=%q", tt.Texts())
	}
	if !tt.HasExactText("src") || !tt.HasExactText("README.md") {
		t.Fatalf("uncompacted rows missing; texts=%q", tt.Texts())
	}
	if idx := a.visibleTreeIndex("solo/only/deep.go"); idx >= 0 {
		t.Fatalf("collapsed chain tail file visible at row %d, want -1", idx)
	}
	// One click on the compact row expands straight to the tail.
	if err := tt.Click("solo/only"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(50 * time.Millisecond)
	if !a.treeOpen.Has("solo/only") {
		t.Fatalf("treeOpen lacks chain tail solo/only; texts=%q", tt.Texts())
	}
	if !tt.HasText("deep.go") {
		t.Fatalf("deep.go not shown after one expand; texts=%q", tt.Texts())
	}
	if idx := a.visibleTreeIndex("solo/only/deep.go"); idx < 0 {
		t.Fatalf("visibleTreeIndex(solo/only/deep.go) = %d after expand, want >=0", idx)
	}
	// Reveal scrolls to the file row through the compacted tree.
	collapsed := func() {
		a.collapseTree()
	}
	a.postRun(collapsed)
	tt.Advance(50 * time.Millisecond)
	a.postRun(func() { a.revealRel("solo/only/deep.go") })
	tt.Advance(50 * time.Millisecond)
	if idx := a.visibleTreeIndex("solo/only/deep.go"); idx < 0 {
		t.Fatalf("visibleTreeIndex after reveal = %d, want >=0; texts=%q", idx, tt.Texts())
	}
	// The file under the chain tail opens by its real rel.
	if err := tt.Click("deep.go"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if got := a.activeRel.Peek(); got != "solo/only/deep.go" {
		t.Fatalf("activeRel = %q, want solo/only/deep.go", got)
	}
}
