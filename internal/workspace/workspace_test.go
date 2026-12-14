package workspace

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"

	"vsgo/internal/transport"
)

// fakeTransport is a thread-safe in-memory transport.Transport. List
// serves fixed listings per rel; failOnce rels fail their first List
// (a transient error) and succeed after, so tests can prove a failed
// Children does not poison the cache.
type fakeTransport struct {
	mu       sync.Mutex
	listings map[string][]transport.DirEntry
	failOnce map[string]bool
	failAll  map[string]bool
	calls    map[string]int
}

func newFakeTransport(listings map[string][]transport.DirEntry) *fakeTransport {
	return &fakeTransport{
		listings: listings,
		failOnce: map[string]bool{},
		failAll:  map[string]bool{},
		calls:    map[string]int{},
	}
}

func (f *fakeTransport) List(ctx context.Context, rel string) ([]transport.DirEntry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls[rel]++
	if f.failAll[rel] {
		return nil, errors.New("fake list failure")
	}
	if f.failOnce[rel] {
		delete(f.failOnce, rel)
		return nil, errors.New("transient fake list failure")
	}
	ents, ok := f.listings[rel]
	if !ok {
		return nil, errors.New("fake: no such dir " + rel)
	}
	out := make([]transport.DirEntry, len(ents))
	copy(out, ents)
	return out, nil
}

func (f *fakeTransport) listCalls(rel string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[rel]
}

func (f *fakeTransport) setEntries(rel string, ents []transport.DirEntry) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.listings[rel] = ents
}

func (f *fakeTransport) RootAbs() string                  { return "/proj" }
func (f *fakeTransport) RelURI(rel string) string         { return "file:///proj/" + rel }
func (f *fakeTransport) AbsURI(abs string) string         { return "file://" + abs }
func (f *fakeTransport) RelToAbs(rel string) string       { return "/proj/" + rel }
func (f *fakeTransport) URIToRel(string) (string, bool)   { return "", false }
func (f *fakeTransport) AbsFromURI(string) (string, bool) { return "", false }
func (f *fakeTransport) ReadAbs(string) ([]byte, error)   { return nil, errors.New("unused") }
func (f *fakeTransport) Stat(context.Context, string) (transport.Info, error) {
	return transport.Info{}, errors.New("unused")
}
func (f *fakeTransport) Read(context.Context, string) ([]byte, error) {
	return nil, errors.New("unused")
}
func (f *fakeTransport) ReadPrefix(string, int64) ([]byte, error)    { return nil, errors.New("unused") }
func (f *fakeTransport) Write(context.Context, string, []byte) error { return errors.New("unused") }
func (f *fakeTransport) MkdirAll(string) error                       { return errors.New("unused") }
func (f *fakeTransport) Remove(context.Context, string) error        { return errors.New("unused") }
func (f *fakeTransport) Rename(string, string) error                 { return errors.New("unused") }
func (f *fakeTransport) Run(context.Context, string, string, ...string) ([]byte, error) {
	return nil, errors.New("unused")
}
func (f *fakeTransport) Launch(context.Context, string, string, ...string) (io.WriteCloser, io.Reader, func() error, error) {
	return nil, nil, nil, errors.New("unused")
}
func (f *fakeTransport) LookPath(string) bool { return false }
func (f *fakeTransport) Close() error         { return nil }

func names(nodes []Node) []string {
	out := make([]string, len(nodes))
	for i, n := range nodes {
		out[i] = n.Name
	}
	return out
}

func TestChildrenSortingDirsFirstCaseInsensitive(t *testing.T) {
	ft := newFakeTransport(map[string][]transport.DirEntry{
		".": {
			{Name: "banana.txt"},
			{Name: "Zebra", IsDir: true},
			{Name: "Apple.txt"},
			{Name: "mango", IsDir: true},
			{Name: ".git", IsDir: true},
			{Name: "cherry.txt"},
		},
	})
	p := NewProject(ft)
	kids := p.Children(".")
	want := []string{"mango", "Zebra", "Apple.txt", "banana.txt", "cherry.txt"}
	if strings.Join(names(kids), ",") != strings.Join(want, ",") {
		t.Fatalf("Children order = %v, want %v (.git pruned)", names(kids), want)
	}
	// Child rels are joined under the parent for subdirectories.
	ft.setEntries("mango", []transport.DirEntry{{Name: "inner.txt"}})
	sub := p.Children("mango")
	if len(sub) != 1 || sub[0].Rel != "mango/inner.txt" {
		t.Fatalf("sub children = %+v, want mango/inner.txt", sub)
	}
}

func TestChildrenCachesAndListsOnce(t *testing.T) {
	ft := newFakeTransport(map[string][]transport.DirEntry{
		".": {{Name: "a.txt"}},
	})
	p := NewProject(ft)
	first := p.Children(".")
	second := p.Children(".")
	if len(first) != 1 || len(second) != 1 {
		t.Fatalf("children = %v / %v, want one entry each", names(first), names(second))
	}
	if got := ft.listCalls("."); got != 1 {
		t.Fatalf("List calls = %d, want 1 (cached)", got)
	}
	if !p.Cached(".") {
		t.Fatal("Cached(.) = false after successful Children")
	}
	// Roots is Children(".") and hits the same cache.
	_ = p.Roots()
	if got := ft.listCalls("."); got != 1 {
		t.Fatalf("List calls after Roots = %d, want still 1", got)
	}
}

func TestChildrenTransientErrorNotCached(t *testing.T) {
	ft := newFakeTransport(map[string][]transport.DirEntry{
		".": {{Name: "a.txt"}},
	})
	ft.failOnce["."] = true
	p := NewProject(ft)
	kids := p.Children(".")
	if kids != nil {
		t.Fatalf("failed Children = %v, want nil", kids)
	}
	// Next call retries cleanly and now succeeds.
	kids = p.Children(".")
	if len(kids) != 1 || kids[0].Name != "a.txt" {
		t.Fatalf("retried Children = %v, want [a.txt]", names(kids))
	}
	if got := ft.listCalls("."); got != 2 {
		t.Fatalf("List calls = %d, want 2 (failure + retry)", got)
	}
	if !p.Cached(".") {
		t.Fatal("Cached(.) = false after successful retry")
	}
}

func TestChildrenPermanentErrorRetriesEveryTime(t *testing.T) {
	ft := newFakeTransport(map[string][]transport.DirEntry{})
	ft.failAll["."] = true
	p := NewProject(ft)
	for range 2 {
		if kids := p.Children("."); kids != nil {
			t.Fatalf("Children = %v, want nil", kids)
		}
	}
	if got := ft.listCalls("."); got != 2 {
		t.Fatalf("List calls = %d, want 2 (no negative caching)", got)
	}
}

func TestInvalidateDirAndInvalidate(t *testing.T) {
	ft := newFakeTransport(map[string][]transport.DirEntry{
		".":     {{Name: "sub", IsDir: true}, {Name: "a.txt"}},
		"sub":   {{Name: "b.txt"}},
		"other": {{Name: "c.txt"}},
	})
	p := NewProject(ft)
	_ = p.Children(".")
	_ = p.Children("sub")
	_ = p.Children("other")

	p.InvalidateDir("sub")
	if p.Cached("sub") {
		t.Fatal("InvalidateDir left sub cached")
	}
	if !p.Cached(".") || !p.Cached("other") {
		t.Fatal("InvalidateDir dropped unrelated cached listings")
	}
	// Re-list after invalidation sees fresh data exactly once more.
	ft.setEntries("sub", []transport.DirEntry{{Name: "fresh.txt"}})
	kids := p.Children("sub")
	if len(kids) != 1 || kids[0].Name != "fresh.txt" {
		t.Fatalf("Children(sub) after invalidate = %v, want [fresh.txt]", names(kids))
	}
	if got := ft.listCalls("sub"); got != 2 {
		t.Fatalf("List(sub) calls = %d, want 2", got)
	}

	p.Invalidate()
	if p.Cached(".") || p.Cached("sub") || p.Cached("other") {
		t.Fatal("Invalidate left listings cached")
	}
}

func TestPrefetch(t *testing.T) {
	ft := newFakeTransport(map[string][]transport.DirEntry{
		".":   {{Name: "a.txt"}},
		"sub": {{Name: "b.txt"}},
	})
	p := NewProject(ft)
	p.Prefetch(".")
	if !p.Cached(".") {
		t.Fatal("Prefetch did not cache .")
	}
	if got := ft.listCalls("."); got != 1 {
		t.Fatalf("List(.) calls = %d, want 1", got)
	}
	_ = p.Children(".")
	if got := ft.listCalls("."); got != 1 {
		t.Fatalf("Children after Prefetch re-listed (calls=%d)", got)
	}

	// A failed Prefetch caches nothing; Children retries and succeeds.
	ft.failOnce["sub"] = true
	p.Prefetch("sub")
	if p.Cached("sub") {
		t.Fatal("failed Prefetch cached sub")
	}
	kids := p.Children("sub")
	if len(kids) != 1 || kids[0].Name != "b.txt" {
		t.Fatalf("Children(sub) after failed Prefetch = %v, want [b.txt]", names(kids))
	}
}

func TestWalkAllPrunesHeavyDirs(t *testing.T) {
	ft := newFakeTransport(map[string][]transport.DirEntry{
		".": {
			{Name: "src", IsDir: true},
			{Name: "node_modules", IsDir: true},
			{Name: "target", IsDir: true},
			{Name: "build", IsDir: true},
			{Name: "vendor", IsDir: true},
			{Name: ".mygo", IsDir: true},
			{Name: ".git", IsDir: true},
			{Name: "root.txt"},
		},
		"src":          {{Name: "main.go"}, {Name: "util", IsDir: true}},
		"src/util":     {{Name: "u.go"}},
		"node_modules": {{Name: "dep.js"}},
		"target":       {{Name: "out.bin"}},
		"build":        {{Name: "app.exe"}},
		"vendor":       {{Name: "lib.go"}},
		".mygo":        {{Name: "cache"}},
		".git":         {{Name: "config"}},
	})
	p := NewProject(ft)
	got := p.WalkAll()
	want := map[string]bool{"root.txt": true, "src/main.go": true, "src/util/u.go": true}
	if len(got) != len(want) {
		t.Fatalf("WalkAll = %v, want exactly %v", got, want)
	}
	for _, f := range got {
		if !want[f] {
			t.Errorf("WalkAll included pruned path %q", f)
		}
	}
}

func TestWalkAllSkipsFailingSubtree(t *testing.T) {
	ft := newFakeTransport(map[string][]transport.DirEntry{
		".":  {{Name: "ok", IsDir: true}, {Name: "bad", IsDir: true}, {Name: "top.txt"}},
		"ok": {{Name: "f.txt"}},
	})
	ft.failAll["bad"] = true
	p := NewProject(ft)
	got := p.WalkAll()
	if len(got) != 2 {
		t.Fatalf("WalkAll = %v, want top.txt and ok/f.txt only", got)
	}
}

// Concurrent Children + Prefetch + InvalidateDir must be race-free
// (meaningful under `go test -race`, and must not deadlock or lose
// the eventual successful listing).
func TestProjectConcurrentAccess(t *testing.T) {
	ft := newFakeTransport(map[string][]transport.DirEntry{
		".":   {{Name: "sub", IsDir: true}, {Name: "a.txt"}},
		"sub": {{Name: "b.txt"}},
	})
	p := NewProject(ft)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			for range 50 {
				switch n % 4 {
				case 0:
					_ = p.Children(".")
				case 1:
					p.Prefetch("sub")
				case 2:
					p.Children("sub")
				case 3:
					p.InvalidateDir("sub")
				}
			}
		}(i)
	}
	wg.Wait()
	// Final state is consistent: a fresh Children succeeds.
	kids := p.Children(".")
	if len(kids) != 2 {
		t.Fatalf("final Children(.) = %v, want 2 entries", names(kids))
	}
	kids = p.Children("sub")
	if len(kids) != 1 || kids[0].Name != "b.txt" {
		t.Fatalf("final Children(sub) = %v, want [b.txt]", names(kids))
	}
}

// walkCtxFixture builds root -> d1 -> d2 -> d3, one file per level.
func walkCtxFixture() *Project {
	ft := newFakeTransport(map[string][]transport.DirEntry{
		".":        {{Name: "d1", IsDir: true}, {Name: "root.txt"}},
		"d1":       {{Name: "d2", IsDir: true}, {Name: "f1.txt"}},
		"d1/d2":    {{Name: "d3", IsDir: true}, {Name: "f2.txt"}},
		"d1/d2/d3": {{Name: "f3.txt"}},
	})
	return NewProject(ft)
}

func TestWalkAllCtxCancelledReturnsNothing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got := walkCtxFixture().WalkAllCtx(ctx, 0, 0)
	if len(got) != 0 {
		t.Fatalf("cancelled WalkAllCtx = %v, want empty", got)
	}
}

// Cancelling mid-walk stops the descent: a transport whose List
// cancels the context after the root listing yields no files from
// deeper levels (root files listed before the cancel may appear,
// deeper files must not).
type cancelAfterListTransport struct {
	*fakeTransport
	cancel context.CancelFunc
	calls  int
}

func (c *cancelAfterListTransport) List(ctx context.Context, rel string) ([]transport.DirEntry, error) {
	ents, err := c.fakeTransport.List(ctx, rel)
	c.calls++
	if c.calls >= 1 {
		c.cancel()
	}
	return ents, err
}

func TestWalkAllCtxMidWalkCancelStopsDescent(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ft := newFakeTransport(map[string][]transport.DirEntry{
		".":   {{Name: "sub", IsDir: true}},
		"sub": {{Name: "deep.txt"}},
	})
	p := NewProject(&cancelAfterListTransport{fakeTransport: ft, cancel: cancel})
	got := p.WalkAllCtx(ctx, 0, 0)
	for _, f := range got {
		if f == "sub/deep.txt" {
			t.Fatalf("walk continued past cancel: %v", got)
		}
	}
}

func TestWalkAllCtxMaxDepth(t *testing.T) {
	p := walkCtxFixture()
	cases := []struct {
		depth int
		want  map[string]bool
	}{
		{1, map[string]bool{"root.txt": true, "d1/f1.txt": true}},
		{2, map[string]bool{"root.txt": true, "d1/f1.txt": true, "d1/d2/f2.txt": true}},
		{0, map[string]bool{"root.txt": true, "d1/f1.txt": true, "d1/d2/f2.txt": true, "d1/d2/d3/f3.txt": true}},
	}
	for _, tc := range cases {
		got := p.WalkAllCtx(context.Background(), tc.depth, 0)
		if len(got) != len(tc.want) {
			t.Fatalf("depth %d: WalkAllCtx = %v, want %v", tc.depth, got, tc.want)
		}
		for _, f := range got {
			if !tc.want[f] {
				t.Errorf("depth %d: unexpected %q in %v", tc.depth, f, got)
			}
		}
	}
}

func TestWalkAllCtxMaxFiles(t *testing.T) {
	p := walkCtxFixture()
	full := p.WalkAllCtx(context.Background(), 0, 0)
	got := p.WalkAllCtx(context.Background(), 0, 2)
	if len(got) != 2 {
		t.Fatalf("maxFiles=2: got %v, want exactly 2 files", got)
	}
	set := map[string]bool{}
	for _, f := range full {
		set[f] = true
	}
	for _, f := range got {
		if !set[f] {
			t.Errorf("maxFiles result %q not in full walk %v", f, full)
		}
	}
	// Bounds off (0) is unlimited, and WalkAll applies its defaults.
	if all := p.WalkAll(); len(all) != len(full) {
		t.Fatalf("WalkAll = %v, want same as unbounded WalkAllCtx %v", all, full)
	}
}

func TestWalkAllDefaultDepthBound(t *testing.T) {
	listings := map[string][]transport.DirEntry{".": {{Name: "d01", IsDir: true}}}
	rel := "."
	for i := 1; i <= 20; i++ {
		name := fmt.Sprintf("d%02d", i)
		child := name
		if rel != "." {
			child = rel + "/" + name
		}
		ents := []transport.DirEntry{{Name: fmt.Sprintf("f%02d.txt", i)}}
		if i < 20 {
			ents = append(ents, transport.DirEntry{Name: fmt.Sprintf("d%02d", i+1), IsDir: true})
		}
		listings[child] = ents
		rel = child
	}
	p := NewProject(newFakeTransport(listings))
	got := p.WalkAll()
	for _, f := range got {
		depth := strings.Count(f, "/") // file in d01 is depth-of-dir 1
		if depth > 16 {
			t.Fatalf("WalkAll exceeded default depth 16: %v", got)
		}
	}
	if len(got) == 0 {
		t.Fatal("WalkAll returned nothing")
	}
}
