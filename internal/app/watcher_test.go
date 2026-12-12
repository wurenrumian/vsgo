package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/bg"
	"vsgo/internal/buffers"
	"vsgo/internal/transport"
	"vsgo/internal/workspace"
)

// waitFor polls cond until it holds, counted background work
// (internal/bg) is back at this test's baseline (see bgBaseline), or
// the 3s budget runs out. Background goroutines (prefetch, git
// refresh, debounces) are counted and so gate the return; the
// fsnotify watcher loop and its 300ms debounce settle window are NOT
// counted (long-lived loops stay off the bg counter), so cond itself
// remains the fsnotify path's only signal and this stays a poll, not a settle. There is no Tester here to
// pump: posted applies land through postRun inline when post is nil,
// or wait for the caller's next Advance.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	base := bgBaseline(t)
	// Ten seconds tolerates sharded/concurrent load; most waits return
	// as soon as the prefetch goroutine publishes its listings.
	deadline := time.Now().Add(10 * time.Second)
	for {
		if cond() && bg.Running() <= base {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s (bg.Running()=%d, baseline %d)", what, bg.Running(), base)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// statCountingTransport counts Stat calls around a real Local.
type statCountingTransport struct {
	transport.Transport
	stats atomic.Int64
}

func (c *statCountingTransport) Stat(rel string) (transport.Info, error) {
	c.stats.Add(1)
	return c.Transport.Stat(rel)
}

func writeWatchFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"top.go":        "package top\n",
		"sub/keep.go":   "package sub\n\nfunc Keep() {}\n",
		"sub/other.txt": "other\n",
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
	return dir
}

// One poll round: exactly one Stat for the changed file (the old
// poller Stat-ed to detect, then CheckExternal Stat-ed again on
// the UI thread), a clean buffer reloads, and a dirty buffer takes
// the existing conflict path instead of being overwritten.
func TestPollExternalOnceSingleStatAndReload(t *testing.T) {
	dir := writeWatchFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	ct := &statCountingTransport{Transport: lt}
	a := New()
	a.proj = workspace.NewProject(ct)
	a.bufs = buffers.NewManager(ct)
	// post stays nil: postRun runs posted work inline, standing in
	// for the UI thread the real c.Post would deliver to.

	doc, err := a.bufs.Open("sub/keep.go")
	if err != nil {
		t.Fatal(err)
	}
	dirty, err := a.bufs.Open("sub/other.txt")
	if err != nil {
		t.Fatal(err)
	}

	// External edit to both files; dirty's buffer diverges too.
	if err := os.WriteFile(filepath.Join(dir, "sub", "keep.go"), []byte("package sub\n\nfunc Changed() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", "other.txt"), []byte("other edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dirty.Buffer.Edit(editor.Edit{Start: 0, End: len("other\n"), Text: "local edits\n"})

	ct.stats.Store(0)
	a.pollExternalOnce(a.bufs, a.activeBundle)
	if n := ct.stats.Load(); n != 2 {
		t.Fatalf("one round Stat count = %d, want 2 (one per open file)", n)
	}
	if got := doc.Buffer.String(); !strings.Contains(got, "Changed") {
		t.Errorf("clean doc not reloaded from disk; buffer = %q", got)
	}
	if doc.Buffer.Modified() {
		t.Error("reloaded doc should be clean")
	}
	if !dirty.Conflict {
		t.Error("dirty doc + external change should flag Conflict (existing path)")
	}
	if got := dirty.Buffer.String(); got != "local edits\n" {
		t.Errorf("dirty buffer must not be overwritten; got %q", got)
	}

	// A second round with nothing changed externally: still one
	// Stat per file, and no reload churn.
	ct.stats.Store(0)
	a.pollExternalOnce(a.bufs, a.activeBundle)
	if n := ct.stats.Load(); n != 2 {
		t.Fatalf("quiet round Stat count = %d, want 2", n)
	}
}

// The local watcher: expanding a directory puts it under watch;
// creating a file there externally surfaces in the tree after the
// debounce; saving an open file through the editor triggers no
// false conflict (Save refreshed DiskSize/DiskMod, so the flush's
// FetchExternal sees "unchanged").
func TestLocalWatcherTreeRefreshAndOwnSave(t *testing.T) {
	skipIfShort(t)
	dir := writeWatchFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1100, 750)
	tt.Advance(200 * time.Millisecond)
	if !tt.HasText("sub") {
		t.Fatalf("tree missing sub/; texts=%q", tt.Texts())
	}

	if err := tt.Click("sub"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if !tt.HasText("keep.go") {
		t.Fatalf("sub did not expand; texts=%q", tt.Texts())
	}
	waitFor(t, "watch on sub/", func() bool {
		return a.watcher != nil && a.watcher.watchedRel("sub")
	})

	// External create inside the watched, expanded directory.
	if err := os.WriteFile(filepath.Join(dir, "sub", "fresh.go"), []byte("package sub\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "fresh.go in tree", func() bool {
		tt.Advance(100 * time.Millisecond)
		return tt.HasText("fresh.go")
	})

	// Own save must not be misread as an external change.
	doc := a.openRel("sub/keep.go", nil, false)
	if doc == nil {
		t.Fatal("openRel(sub/keep.go) returned nil")
	}
	orig := doc.Buffer.String()
	doc.Buffer.Edit(editor.Edit{Start: len(orig), End: len(orig), Text: "// saved by editor\n"})
	a.SaveActive()
	if doc.Buffer.Modified() {
		t.Fatal("doc still modified after SaveActive")
	}
	errsBefore := len(a.errorEntries.Peek())
	// Outlive the 300ms debounce plus margin, pumping the tester.
	time.Sleep(700 * time.Millisecond)
	tt.Advance(200 * time.Millisecond)
	if doc.Conflict {
		t.Error("own save flagged a conflict")
	}
	if got := doc.Buffer.String(); got != orig+"// saved by editor\n" {
		t.Errorf("buffer changed after own-save flush; got %q", got)
	}
	if n := len(a.errorEntries.Peek()); n != errsBefore {
		t.Errorf("error history grew after own save: %d -> %d", errsBefore, n)
	}
}

// Prefetch: a session that had sub/ expanded reopens with the root
// and sub/ listings already in the workspace cache (filled by the
// background goroutine; assert by polling the cache, no sleeps).
func TestPrefetchFillsExpandedCache(t *testing.T) {
	dir := writeWatchFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.settings.Sessions = map[string]Session{
		projectKeyFor(lt): {Expanded: []string{"sub"}},
	}
	a.openProject(lt)
	if a.proj == nil {
		t.Fatal("openProject left no project")
	}
	waitFor(t, "prefetched root+sub listings", func() bool {
		return a.proj.Cached(".") && a.proj.Cached("sub")
	})
}

// Regression (stale-watch toast spam after a remote/local switch):
// a session-expanded dir that does not exist on disk must be
// pruned from treeOpen by syncWatches instead of failing addWatch
// (and toasting) on every poll round.
func TestSyncWatchesPrunesMissingExpandedDirs(t *testing.T) {
	dir := writeWatchFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.settings.Sessions = map[string]Session{
		projectKeyFor(lt): {Expanded: []string{"sub", "ghost/deep"}},
	}
	a.openProject(lt)
	if a.treeOpen.PeekHas("ghost/deep") {
		t.Error("ghost/deep still in treeOpen after syncWatches prune")
	}
	if !a.treeOpen.PeekHas("sub") {
		t.Error("sub pruned from treeOpen, want kept")
	}
	if a.watcher == nil || !a.watcher.watchedRel("sub") {
		t.Error("sub not under watch")
	}
	if a.watcher != nil && a.watcher.watchedRel("ghost/deep") {
		t.Error("ghost/deep under watch, want never added")
	}
}

// Regression: switching projects must not carry the previous
// project's expanded set into the new one (that fed nonexistent
// rels to the new watcher's addWatch endlessly). Restore comes
// solely from the new project's own session.
func TestProjectSwitchClearsStaleTreeOpen(t *testing.T) {
	dirA := writeWatchFixture(t)
	dirB := writeWatchFixture(t)
	ltA, err := transport.NewLocal(dirA)
	if err != nil {
		t.Fatal(err)
	}
	ltB, err := transport.NewLocal(dirB)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.settings.Sessions = map[string]Session{
		projectKeyFor(ltA): {Expanded: []string{"sub"}},
	}

	a.openProject(ltA)
	if !a.treeOpen.PeekHas("sub") {
		t.Fatalf("A open: treeOpen = %v, want [sub]", a.treeOpen.PeekKeys())
	}
	a.openProject(ltB)
	if n := a.treeOpen.PeekLen(); n != 0 {
		t.Errorf("B open (no session): treeOpen = %v, want empty", a.treeOpen.PeekKeys())
	}
	a.openProject(ltA)
	if !a.treeOpen.PeekHas("sub") {
		t.Errorf("A reopen: treeOpen = %v, want [sub] restored", a.treeOpen.PeekKeys())
	}
}

// T-0084B regression tests: UI-thread blocking I/O elimination,
// watcher handle lifecycle, file-op watch locks, mermaid/image
// caches, save-chain races, first-open symbol race, tab reactivity.

// --- Fix 2: watcher collapsed-dir unwatch + handle lifecycle ---
func s1WatchApp(t *testing.T, dir string) *App {
	t.Helper()
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.openProject(lt)
	if a.watcher == nil {
		t.Fatal("no watcher after openProject")
	}
	return a
}

func TestSyncWatchesUnwatchesCollapsedDirs(t *testing.T) {
	dir := writeWatchFixture(t)
	if err := os.MkdirAll(filepath.Join(dir, "sub", "inner"), 0o755); err != nil {
		t.Fatal(err)
	}
	a := s1WatchApp(t, dir)
	a.treeOpen.Add("sub")
	a.treeOpen.Add("sub/inner")
	a.syncWatches()
	if !a.watcher.watchedRel("sub") || !a.watcher.watchedRel("sub/inner") {
		t.Fatalf("expanded dirs not watched: sub=%v inner=%v",
			a.watcher.watchedRel("sub"), a.watcher.watchedRel("sub/inner"))
	}
	// Collapse both: syncWatches must REMOVE the OS watches (on
	// Windows the held ReadDirectoryChangesW handles block rename/
	// delete/checkout), while root stays watched forever.
	a.treeOpen.Delete("sub/inner")
	a.treeOpen.Delete("sub")
	a.syncWatches()
	if a.watcher.watchedRel("sub") || a.watcher.watchedRel("sub/inner") {
		t.Error("collapsed dirs still watched, want unwatched")
	}
	if !a.watcher.watchedRel(".") {
		t.Error("project root must always stay watched")
	}
}

func TestUnwatchSubtreeBeforeRenameAndDelete(t *testing.T) {
	dir := writeWatchFixture(t)
	if err := os.MkdirAll(filepath.Join(dir, "sub", "inner"), 0o755); err != nil {
		t.Fatal(err)
	}
	a := s1WatchApp(t, dir)
	a.treeOpen.Add("sub")
	a.treeOpen.Add("sub/inner")
	a.syncWatches()
	if !a.watcher.watchedRel("sub/inner") {
		t.Fatal("precondition: sub/inner watched")
	}
	// unwatchSubtree drops rel + descendants, keeps root.
	a.watcher.unwatchSubtree("sub")
	if a.watcher.watchedRel("sub") || a.watcher.watchedRel("sub/inner") {
		t.Error("unwatchSubtree kept sub watches")
	}
	if !a.watcher.watchedRel(".") {
		t.Error("unwatchSubtree must not drop root for a sub rel")
	}

	// Rename through the inline tree path (unwatches first): on
	// Windows this rename failed with Access is denied while the
	// watch handle was held.
	a.treeOpen.Add("sub")
	a.syncWatches()
	a.startTreeRename(workspace.Node{Rel: "sub", Name: "sub", IsDir: true})
	a.treeRenameInput.Set("renamed")
	a.commitTreeRename()
	if _, err := os.Stat(filepath.Join(dir, "renamed")); err != nil {
		t.Fatalf("rename via inline tree rename failed: %v", err)
	}
	if a.watcher.watchedRel("sub") {
		t.Error("rename left sub watched")
	}

	// Delete an expanded dir through performDelete (unwatches on
	// the UI thread before Remove; isLocal=false skips Recycle Bin):
	// dir gone, watch gone.
	if err := os.MkdirAll(filepath.Join(dir, "gone"), 0o755); err != nil {
		t.Fatal(err)
	}
	a.treeOpen.Add("gone")
	a.syncWatches()
	if !a.watcher.watchedRel("gone") {
		t.Fatal("precondition: gone watched")
	}
	a.performDelete("gone", true, false)
	if _, err := os.Stat(filepath.Join(dir, "gone")); !os.IsNotExist(err) {
		t.Fatalf("delete left dir behind (stat err=%v)", err)
	}
	if a.watcher.watchedRel("gone") {
		t.Error("delete left gone watched")
	}
}

func TestLocalWatcherLoopClosesHandleOnCtxDone(t *testing.T) {
	dir := writeWatchFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	proj := workspace.NewProject(lt)
	ctx, cancel := context.WithCancel(context.Background())
	lw := a.startLocalWatcher(ctx, lt, proj, buffers.NewManager(lt), nil)
	if lw == nil {
		t.Fatal("startLocalWatcher nil")
	}
	// startLocalWatcher already runs the one loop on ctx; cancel it and
	// wait for that loop's defer to close the fsnotify handle. Probing
	// w.Add while a live loop is running can block on Windows.
	cancel()
	select {
	case <-lw.done:
	case <-time.After(3 * time.Second):
		t.Fatal("watcher handle still open after ctx cancel (loop leak)")
	}
}
