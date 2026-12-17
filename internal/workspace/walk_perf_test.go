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

func TestChildrenCtxLeaderCancelDoesNotPoisonWaiters(t *testing.T) {
	lt, err := transport.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tr := &cancelFirstListTransport{Local: lt, firstStarted: make(chan struct{})}
	p := NewProject(tr)
	leaderCtx, cancelLeader := context.WithCancel(context.Background())
	leaderDone := make(chan struct{})
	go func() {
		_ = p.ChildrenCtx(leaderCtx, "src")
		close(leaderDone)
	}()
	select {
	case <-tr.firstStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("leader List never started")
	}
	waiter := make(chan []Node, 1)
	go func() { waiter <- p.ChildrenCtx(context.Background(), "src") }()
	time.Sleep(20 * time.Millisecond) // let the waiter attach to the in-flight call
	cancelLeader()
	<-leaderDone
	select {
	case kids := <-waiter:
		if len(kids) != 1 || kids[0].Name != "ok.go" {
			t.Fatalf("waiter after leader cancel = %v, want [ok.go]", names(kids))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("waiter blocked/returned nil after leader ctx cancelled")
	}
}

type cancelFirstListTransport struct {
	*transport.Local
	calls        atomic.Int32
	firstStarted chan struct{}
}

func (c *cancelFirstListTransport) List(ctx context.Context, rel string) ([]transport.DirEntry, error) {
	if c.calls.Add(1) == 1 {
		close(c.firstStarted)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return []transport.DirEntry{{Name: "ok.go"}}, nil
}

func TestPrefetchReusesInflightAndCache(t *testing.T) {
	lt, err := transport.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tr := &countingListTransport{Local: lt, delay: 40 * time.Millisecond, entries: map[string][]transport.DirEntry{
		"src": {{Name: "a.go"}},
	}}
	p := NewProject(tr)
	done := make(chan struct{})
	go func() {
		_ = p.ChildrenCtx(context.Background(), "src")
		close(done)
	}()
	time.Sleep(10 * time.Millisecond) // leader in flight
	p.PrefetchCtx(context.Background(), "src")
	<-done
	p.PrefetchCtx(context.Background(), "src") // cached now
	if got := tr.listCalls.Load(); got != 1 {
		t.Fatalf("List calls = %d, want 1 (Prefetch joined inflight then cache)", got)
	}
	if !p.Cached("src") {
		t.Fatal("src not cached after prefetch")
	}
}

func TestWalkAllCtxDoesNotGrowTreeCache(t *testing.T) {
	ft := newFakeTransport(map[string][]transport.DirEntry{
		".":   {{Name: "src", IsDir: true}},
		"src": {{Name: "main.go"}},
	})
	p := NewProject(ft)
	got := p.WalkAllCtx(context.Background(), 0, 0)
	if !slices.Contains(got, "src/main.go") {
		t.Fatalf("WalkAllCtx = %v, want src/main.go", got)
	}
	if p.Cached(".") || p.Cached("src") {
		t.Fatal("WalkAllCtx populated the tree cache; want walks to stay uncached")
	}
}

func TestWalkAllCtxRemoteBoundsSymlinkLoop(t *testing.T) {
	ft := newFakeTransport(map[string][]transport.DirEntry{
		".":    {{Name: "loop", IsDir: true}},
		"loop": {{Name: "loop", IsDir: true}, {Name: "f.txt"}},
	})
	p := NewProject(ft) // fakeTransport is non-Local: remote path
	done := make(chan []string, 1)
	go func() { done <- p.WalkAllCtx(context.Background(), 0, 4) }()
	select {
	case files := <-done:
		if len(files) > 32 {
			t.Fatalf("remote loop produced %d files, want bounded walk", len(files))
		}
	case <-time.After(3 * time.Second):
		t.Fatal("WalkAllCtx did not terminate on a remote symlink loop")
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
