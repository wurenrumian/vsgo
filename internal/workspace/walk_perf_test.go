package workspace

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"vsgo/internal/transport"
)

type countingListTransport struct {
	*transport.Local
	listCalls atomic.Int32
	delay     time.Duration
	entries   map[string][]transport.DirEntry
}

func (c *countingListTransport) List(ctx context.Context, rel string) ([]transport.DirEntry, error) {
	c.listCalls.Add(1)
	if c.delay > 0 {
		select {
		case <-time.After(c.delay):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return c.entries[rel], nil
}

func TestChildrenCtxSingleflight(t *testing.T) {
	lt, err := transport.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tr := &countingListTransport{
		Local: lt,
		delay: 40 * time.Millisecond,
		entries: map[string][]transport.DirEntry{
			"src": {{Name: "a.go", IsDir: false}},
		},
	}
	p := NewProject(tr)
	var wg sync.WaitGroup
	results := make([][]Node, 6)
	for i := range results {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx] = p.ChildrenCtx(context.Background(), "src")
		}(i)
	}
	wg.Wait()
	if got := tr.listCalls.Load(); got != 1 {
		t.Fatalf("List calls = %d, want 1 (singleflight)", got)
	}
	for i, r := range results {
		if len(r) != 1 || r[0].Rel != "src/a.go" {
			t.Fatalf("results[%d] = %+v", i, r)
		}
	}
}

func TestWalkAllCtxPrunesCommonDirsAndGuardsSymlinkCycle(t *testing.T) {
	dir := t.TempDir()
	for _, rel := range []string{
		"src/main.go",
		".venv/lib/site.py",
		"dist/bundle.js",
		"__pycache__/mod.pyc",
		".next/trace",
	} {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.Symlink(dir, filepath.Join(dir, "src", "loop"))

	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	p := NewProject(lt)
	files := p.WalkAllCtx(context.Background(), 16, 1000)
	if !slices.Contains(files, "src/main.go") {
		t.Fatalf("files missing src/main.go: %v", files)
	}
	for _, f := range files {
		for _, bad := range []string{".venv/", "dist/", "__pycache__/", ".next/"} {
			if len(f) >= len(bad) && f[:len(bad)] == bad {
				t.Fatalf("pruned dir leaked into WalkAllCtx: %s", f)
			}
		}
	}
}
