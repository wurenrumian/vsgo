package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/lsp"
	"vsgo/internal/transport"
)

func TestMarkdownPreviewDebouncesLiveEdits(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)

	d := a.openRel("note.md", nil, false)
	if d == nil {
		t.Fatal("openRel note.md nil")
	}
	a.openMarkdownPreviewToSide()
	tt.Advance(50 * time.Millisecond)
	if !tt.HasText("HelloTitle") {
		t.Fatalf("initial preview missing heading; texts=%q", tt.Texts())
	}

	// Use Markdown formatting so the rendered string ("DebouncedMarker") is not
	// a substring of the raw editor buffer ("**Debounced**Marker").
	d.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "**Debounced**Marker\n"})
	// Immediately after edit (< 150ms), preview has not rebuilt yet.
	tt.Frame()
	if tt.HasText("DebouncedMarker") {
		t.Fatal("preview rebuilt synchronously without debounce")
	}
	// After debounce window elapses, preview reflects the edit.
	if !pollUntil(tt, func() bool { return tt.HasText("DebouncedMarker") }) {
		t.Fatalf("preview never reflected debounced edit; texts=%q", tt.Texts())
	}
}

func TestTruncatedDocRendersPersistentBanner(t *testing.T) {
	_ = tempSettingsFile(t)
	dir := writeTreeFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(150 * time.Millisecond)

	d := a.openRel("src/top.go", nil, false)
	if d == nil {
		t.Fatal("openRel nil")
	}
	d.Truncated = true
	d.DiskSize = 16 << 20
	a.bumpLayoutVersion()
	tt.Frame()
	if !tt.HasText("Read-only preview") {
		t.Fatalf("truncated banner missing; texts=%q", tt.Texts())
	}
}

func TestParseCommitStatBodyAndLoadMore(t *testing.T) {
	raw := "abc1234 feat: add feature\nAuthor: Alice\nDate:   2026-12-15\n\x1eLine one of body.\nLine two of body.\x1e\n\n 1 file changed, 2 insertions(+)\n"
	info := parseCommitStat(raw)
	if info.Short != "abc1234" || info.Subject != "feat: add feature" {
		t.Fatalf("head = %+v", info)
	}
	if info.Author != "Alice" || info.Date != "2026-12-15" {
		t.Fatalf("meta = %+v", info)
	}
	if info.Body != "Line one of body.\nLine two of body." {
		t.Fatalf("body = %q", info.Body)
	}
	if !strings.Contains(info.Summary, "1 file changed") {
		t.Fatalf("summary = %q", info.Summary)
	}
}

func TestLocalWatcherEmitsWatchedCreatedAndWatchesOpenDocParent(t *testing.T) {
	_ = tempSettingsFile(t)
	dir := t.TempDir()
	sub := filepath.Join(dir, "deep", "nested")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "a.go"), []byte("package nested\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(150 * time.Millisecond)

	// Without expanding deep/nested in the tree, opening deep/nested/a.go
	// must watch its parent dir.
	if a.openRel("deep/nested/a.go", nil, false) == nil {
		t.Fatal("openRel deep/nested/a.go failed")
	}
	if a.watcher == nil || !a.watcher.watchedRel("deep/nested") {
		t.Fatalf("unexpanded parent dir deep/nested not watched after openRel")
	}

	// Verify flushWithCreated emits lsp.WatchedCreated (Type 1) for newly created files.
	createdPath := filepath.Join(dir, "fresh.go")
	if err := os.WriteFile(createdPath, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var got []lsp.WatchedFile
	a.lspm.OnWatchedFiles = func(changes []lsp.WatchedFile) {
		got = append(got, changes...)
	}
	a.watcher.flushWithCreated(context.Background(),
		map[string]bool{".": true},
		map[string]bool{"fresh.go": true},
		map[string]bool{"fresh.go": true},
	)
	tt.Advance(100 * time.Millisecond)
	foundCreated := false
	for _, ev := range got {
		if strings.HasSuffix(ev.URI, "/fresh.go") && ev.Type == lsp.WatchedCreated {
			foundCreated = true
		}
	}
	if !foundCreated {
		t.Fatalf("watched events = %+v, want fresh.go with WatchedCreated (type %d)", got, lsp.WatchedCreated)
	}
}
