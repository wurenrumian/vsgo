package app

import (
	"context"
	"errors"
	"io"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/buffers"
	"vsgo/internal/transport"
	"vsgo/internal/workspace"
)

func TestParseRgLineColonsPrefixesAndMalformed(t *testing.T) {
	tests := []struct {
		line string
		rel  string
		n    int
		text string
		ok   bool
	}{
		{line: "a.go:1:needle", rel: "a.go", n: 1, text: "needle", ok: true},
		{line: "./sub/b.go:12:hello: world", rel: "sub/b.go", n: 12, text: "hello: world", ok: true},
		{line: `C:\proj\a.go:3:needle`, rel: "C:/proj/a.go", n: 3, text: "needle", ok: true},
		{line: "a:b.go:7:text: more", rel: "a:b.go", n: 7, text: "text: more", ok: true},
		{line: `./sub\b.go:2:spaced`, rel: "sub/b.go", n: 2, text: "spaced", ok: true},
		{line: "", ok: false},
		{line: "no colon here", ok: false},
		{line: "a.go:x:text", ok: false},
		{line: "a.go:12", ok: false},
		{line: "a.go::text", ok: false},
	}
	for _, tc := range tests {
		hit, ok := parseRgLine(tc.line)
		if ok != tc.ok {
			t.Errorf("parseRgLine(%q) ok = %v, want %v", tc.line, ok, tc.ok)
			continue
		}
		if !tc.ok {
			continue
		}
		if hit.Rel != tc.rel || hit.Line != tc.n || hit.Text != tc.text {
			t.Errorf("parseRgLine(%q) = %+v, want rel=%q line=%d text=%q", tc.line, hit, tc.rel, tc.n, tc.text)
		}
		wantID := tc.rel + ":" + strconv.Itoa(tc.n) + ":" // ID keeps raw text; prefix check below
		if !strings.HasPrefix(hit.ID, wantID) {
			t.Errorf("parseRgLine(%q) ID = %q, want prefix %q", tc.line, hit.ID, wantID)
		}
	}
	got := parseRgOutput("./a.go:1:one\nbad\na.go:2:two: x\n", 10)
	if len(got) != 2 || got[0].Rel != "a.go" || got[1].Text != "two: x" {
		t.Fatalf("parseRgOutput = %+v", got)
	}
}

type streamResult struct {
	hits   []searchHit
	capped bool
}

func waitForStreamCond(t *testing.T, cond func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestStreamRgHitsPartialBeforeEOFAndFinal(t *testing.T) {
	pr, pw := io.Pipe()
	defer pr.Close()
	ctx := context.Background()
	var mu sync.Mutex
	var batches [][]searchHit
	emit := func(snapshot []searchHit) {
		mu.Lock()
		batches = append(batches, snapshot)
		mu.Unlock()
	}
	done := make(chan streamResult, 1)
	go func() {
		hits, capped := streamRgHits(ctx, pr, 100, 5*time.Millisecond, emit)
		done <- streamResult{hits, capped}
	}()

	if _, err := pw.Write([]byte("a.go:1:one\n")); err != nil {
		t.Fatal(err)
	}
	waitForStreamCond(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(batches) >= 1 && len(batches[0]) == 1
	}, "partial batch before EOF")

	if _, err := pw.Write([]byte("b.go:2:two\n")); err != nil {
		t.Fatal(err)
	}
	if err := pw.Close(); err != nil {
		t.Fatal(err)
	}
	res := <-done
	if res.capped {
		t.Fatal("capped = true, want false")
	}
	if len(res.hits) != 2 || res.hits[0].Rel != "a.go" || res.hits[1].Rel != "b.go" {
		t.Fatalf("hits = %+v", res.hits)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(batches) == 0 || len(batches[len(batches)-1]) != 2 {
		t.Fatalf("batches = %+v, want final batch of 2", batches)
	}
	if len(batches) >= 2 && len(batches[0]) != 1 {
		t.Fatalf("first batch mutated to %+v, want snapshot copy of 1", batches[0])
	}
}

func TestStreamRgHitsAnnotatedFields(t *testing.T) {
	m, err := newSearchMatcher(searchOptions{Query: "deep"})
	if err != nil {
		t.Fatal(err)
	}
	var batches [][]searchHit
	hits, capped := streamRgHitsAnnotated(context.Background(),
		strings.NewReader("a.go:1:prefix Deep tail\nb.go:2:no hit\n"), 10, time.Hour, m,
		func(s []searchHit) { batches = append(batches, s) })
	if capped || len(hits) != 2 {
		t.Fatalf("capped=%v hits=%+v, want 2 uncapped", capped, hits)
	}
	if hits[0].Col != 7 || hits[0].Len != 4 || hits[1].Col != 0 || hits[1].Len != 0 {
		t.Fatalf("annotated hits = %+v, want col 7 len 4 then none", hits)
	}
	if len(batches) == 0 || batches[len(batches)-1][0].Len != 4 {
		t.Fatalf("emit snapshot lost annotation: %+v", batches)
	}
}

func TestStreamRgHitsCap(t *testing.T) {
	var batches [][]searchHit
	hits, capped := streamRgHits(context.Background(), strings.NewReader("a.go:1:1\nb.go:2:2\nc.go:3:3\nd.go:4:4\n"), 3, time.Hour, func(s []searchHit) {
		batches = append(batches, s)
	})
	if !capped || len(hits) != 3 {
		t.Fatalf("hits=%d capped=%v, want 3/true", len(hits), capped)
	}
	if len(batches) != 1 || len(batches[0]) != 3 {
		t.Fatalf("batches = %+v, want one final batch of 3", batches)
	}
}

func TestStreamRgHitsCancellation(t *testing.T) {
	pr, pw := io.Pipe()
	defer pr.Close()
	defer pw.Close()
	ctx, cancel := context.WithCancel(context.Background())
	var mu sync.Mutex
	var batches [][]searchHit
	done := make(chan streamResult, 1)
	go func() {
		hits, capped := streamRgHits(ctx, pr, 100, 5*time.Millisecond, func(s []searchHit) {
			mu.Lock()
			batches = append(batches, s)
			mu.Unlock()
		})
		done <- streamResult{hits, capped}
	}()
	if _, err := pw.Write([]byte("a.go:1:one\n")); err != nil {
		t.Fatal(err)
	}
	waitForStreamCond(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(batches) >= 1
	}, "partial batch")
	cancel()
	// Wake the blocked read; the post-cancel line must be discarded.
	if _, err := pw.Write([]byte("b.go:2:two\n")); err != nil {
		t.Fatal(err)
	}
	res := <-done
	if res.capped || len(res.hits) != 1 || res.hits[0].Rel != "a.go" {
		t.Fatalf("hits=%+v capped=%v, want only a.go", res.hits, res.capped)
	}
}

func TestStreamingLocalSearchPublishesResults(t *testing.T) {
	skipIfNoRg(t)
	dir := writeTreeFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1200, 800)
	a.proj = workspace.NewProject(lt)
	a.bufs = buffers.NewManager(lt)
	a.search.query.Set("deep")
	a.runSearch(a.beginSearch())
	if !pollUntil(tt, func() bool { return len(a.search.results.Peek()) > 0 }) {
		t.Fatal("streaming local search produced no results")
	}
	if !pollUntil(tt, func() bool { return !a.search.running.Peek() }) {
		t.Fatal("streaming local search never settled (running stuck)")
	}
	if !a.search.ran.Peek() {
		t.Fatal("ran = false after streaming search")
	}
	found := false
	for _, h := range a.search.results.Peek() {
		if h.Rel == "src/sub/deep.go" {
			found = true
		}
	}
	if !found {
		t.Fatalf("results = %+v, want src/sub/deep.go", a.search.results.Peek())
	}
}

type nopWriteCloser struct{}

func (nopWriteCloser) Write(p []byte) (int, error) { return len(p), nil }
func (nopWriteCloser) Close() error                { return nil }

// gatedSearchTransport is a non-local transport whose Launch streams
// one hit and then holds the pipe open until release. Run fails the
// test: a remote search that falls back to the one-shot path never
// shows anything before the process exits.
type gatedSearchTransport struct {
	transport.Transport
	release chan struct{}
	started chan struct{}
	once    sync.Once
}

func (g *gatedSearchTransport) Run(context.Context, string, string, ...string) ([]byte, error) {
	return nil, errors.New("search used the one-shot Run path")
}

func (g *gatedSearchTransport) Launch(ctx context.Context, dirRel, name string, args ...string) (io.WriteCloser, io.Reader, func() error, error) {
	pr, pw := io.Pipe()
	g.once.Do(func() { close(g.started) })
	go func() {
		_, _ = io.WriteString(pw, "src/sub/deep.go:3:deep hit\n")
		select {
		case <-g.release:
		case <-ctx.Done():
		}
		_ = pw.Close()
	}()
	return nopWriteCloser{}, pr, func() error { return nil }, nil
}

// remote search now streams through Transport.Launch like the
// local path; results appear while rg is still running, not only after
// exit.
func TestStreamingRemoteSearchPublishesBeforeExit(t *testing.T) {
	dir := writeTreeFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	tr := &gatedSearchTransport{
		Transport: lt,
		release:   make(chan struct{}),
		started:   make(chan struct{}),
	}
	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1200, 800)
	a.proj = workspace.NewProject(tr)
	a.bufs = buffers.NewManager(tr)
	a.search.query.Set("deep")
	a.runSearch(a.beginSearch())
	select {
	case <-tr.started:
	case <-time.After(2 * time.Second):
		t.Fatal("search never launched")
	}
	if !pollUntil(tt, func() bool { return len(a.search.results.Peek()) > 0 }) {
		t.Fatal("no results while the stream was still open")
	}
	if !a.search.running.Peek() {
		t.Fatal("search settled before the stream ended (one-shot path?)")
	}
	close(tr.release)
	if !pollUntil(tt, func() bool { return !a.search.running.Peek() }) {
		t.Fatal("search never settled after the stream ended")
	}
	if got := a.search.results.Peek(); len(got) != 1 || got[0].Rel != "src/sub/deep.go" {
		t.Fatalf("results = %+v, want the streamed hit", got)
	}
	if a.errorCount() != 0 {
		t.Fatalf("successful search recorded errors: %+v", a.errorEntries.Peek())
	}
	foundDone := false
	for _, r := range a.opDiagRecent() {
		if r.Op == "search" && r.Stage == "done" {
			foundDone = true
		}
	}
	if !foundDone {
		t.Fatalf("recent = %+v, want search done success", a.opDiagRecent())
	}
}

type failLaunchTransport struct{ transport.Transport }

func (f *failLaunchTransport) Launch(ctx context.Context, dirRel, name string, args ...string) (io.WriteCloser, io.Reader, func() error, error) {
	return nil, nil, nil, errors.New("exit status 1\nrg: no such file or directory")
}

func TestSearchLaunchFailureRecordsStartDiag(t *testing.T) {
	dir := writeTreeFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	tr := &failLaunchTransport{Transport: lt}
	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1200, 800)
	a.proj = workspace.NewProject(tr)
	a.bufs = buffers.NewManager(tr)
	a.search.query.Set("deep")
	a.runSearch(a.beginSearch())
	if !pollUntil(tt, func() bool { return a.errorCount() == 1 }) {
		t.Fatalf("no start diag entry; entries=%+v", a.errorEntries.Peek())
	}
	e := a.errorEntries.Peek()[0]
	if !strings.HasPrefix(e.Msg, "search: start: exit status 1 (") {
		t.Fatalf("summary = %q", e.Msg)
	}
	if cp := formatErrorEntry(e); !strings.Contains(cp, "rg: no such file or directory") {
		t.Fatalf("copy missing detail: %q", cp)
	}
	a.runSearch(a.beginSearch())
	if !pollUntil(tt, func() bool { return !a.search.running.Peek() }) {
		t.Fatal("retry search never settled")
	}
	if a.errorCount() != 1 {
		t.Fatalf("retry recorded entries = %+v, want still one", a.errorEntries.Peek())
	}
}

func TestSearchStreamCancelRecordsStreamDiag(t *testing.T) {
	dir := writeTreeFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	tr := &gatedSearchTransport{
		Transport: lt,
		release:   make(chan struct{}),
		started:   make(chan struct{}),
	}
	defer close(tr.release)
	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1200, 800)
	a.proj = workspace.NewProject(tr)
	a.bufs = buffers.NewManager(tr)
	a.search.query.Set("deep")
	a.runSearch(a.beginSearch())
	select {
	case <-tr.started:
	case <-time.After(2 * time.Second):
		t.Fatal("search never launched")
	}
	if !pollUntil(tt, func() bool { return len(a.search.results.Peek()) > 0 }) {
		t.Fatal("no streamed hit to cancel")
	}
	if a.search.cancel == nil {
		t.Fatal("search cancel func not stored")
	}
	a.search.cancel()
	if !pollUntil(tt, func() bool { return !a.search.running.Peek() }) {
		t.Fatal("cancelled search never settled")
	}
	if !pollUntil(tt, func() bool { return a.errorCount() >= 1 }) {
		t.Fatal("no cancelled diag entry")
	}
	e := a.errorEntries.Peek()[0]
	if !strings.HasPrefix(e.Msg, "search: stream: cancelled:") || !strings.Contains(e.Msg, "context canceled") {
		t.Fatalf("cancelled summary = %q", e.Msg)
	}
	rec := a.opDiagRecent()
	last := rec[len(rec)-1]
	if last.Op != "search" || last.Stage != "stream" || last.Category != "cancelled" || !last.Cancelled {
		t.Fatalf("recent last = %+v", last)
	}
}
