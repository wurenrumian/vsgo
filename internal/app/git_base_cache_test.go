package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/bg"
	"vsgo/internal/transport"
)

// T-0067: refreshGit used to run one git show per open doc on every
// save. The base cache is now keyed by the HEAD oid that rides along
// with status --branch, so a refresh without a commit is a pure cache
// hit — including the negative entry for an untracked file.
func TestRefreshGitCachesLocalBaseByHead(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("head one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	blameGit(t, dir, "Alice", "2024-01-02T03:04:05Z", "init", "-q", "-b", "main")
	blameGit(t, dir, "Alice", "2024-01-02T03:04:05Z", "config", "core.autocrlf", "false")
	blameGit(t, dir, "Alice", "2024-01-02T03:04:05Z", "add", ".")
	blameGit(t, dir, "Alice", "2024-01-02T03:04:05Z", "commit", "-qm", "one")
	if err := os.WriteFile(filepath.Join(dir, "new.txt"), []byte("untracked\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Jobs leaked by earlier tests are already counted process-wide, so
	// pin the level before this test starts any git work: unlike settle's
	// lazy baseline (which can count this test's own first refresh job),
	// this lets the pre-commit wait below see every job this test starts.
	base := bg.Running()
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.openProject(lt)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)

	b := a.activeBundle
	if b == nil {
		t.Fatal("no active bundle")
	}
	d := a.openRel("a.txt", nil, false)
	if d == nil {
		t.Fatal("openRel a.txt nil")
	}
	a.openRel("new.txt", nil, false)

	a.refreshGit()
	if !pollUntil(tt, func() bool {
		_, _, hitA := b.cachedBase("a.txt")
		_, _, hitNew := b.cachedBase("new.txt")
		return hitA && hitNew
	}) {
		t.Fatal("base cache never filled for tracked+untracked docs")
	}
	if text, ok, hit := b.cachedBase("a.txt"); !hit || !ok || text != "head one\n" {
		t.Fatalf("cached a.txt = %q ok=%v hit=%v, want HEAD text", text, ok, hit)
	}
	if _, ok, hit := b.cachedBase("new.txt"); !hit || ok {
		t.Fatalf("cached new.txt ok=%v hit=%v, want a negative cache entry", ok, hit)
	}

	// A commit moves HEAD: the rev change invalidates the cache and
	// the refresh refetches the new base. Stop the debounced refresh and
	// watcher, then drain background git: a pending refresh or watcher
	// status would hold index.lock against the commit on slow CI runners.
	if a.gitState.timer != nil {
		a.gitState.timer.Stop()
		a.gitState.timer = nil
	}
	a.closeWatcher()
	// settle's lazy baseline can count this test's own first refresh job,
	// which blinds it to a later debounced refresh still running here.
	// Wait against the level seen before the test started any work.
	if !pollUntil(tt, func() bool { return bg.Running() <= base }) {
		t.Fatalf("background git still running before commit: %d > %d\n%s", bg.Running(), base, bgStacks())
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("head two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	blameGit(t, dir, "Alice", "2024-01-03T03:04:05Z", "commit", "-aqm", "two")
	a.refreshGit()
	if !pollUntil(tt, func() bool {
		return d.State.DiffBase != nil && d.State.DiffBase.String() == "head two\n"
	}) {
		t.Fatalf("DiffBase after HEAD move = %v, want new HEAD text", d.State.DiffBase)
	}
	if text, ok, hit := b.cachedBase("a.txt"); !hit || !ok || text != "head two\n" {
		t.Fatalf("cached a.txt after move = %q ok=%v hit=%v, want new HEAD text", text, ok, hit)
	}
	if !pollUntil(tt, func() bool {
		_, ok, hit := b.cachedBase("new.txt")
		return hit && !ok
	}) {
		t.Fatal("negative entry not re-warmed after HEAD move")
	}
}

// Same contract over the non-local path: two refreshes with an
// unchanged HEAD must issue zero git show calls. The wrapped transport
// counts them; a HEAD move then refetches exactly once per open doc.
func TestRefreshGitReusesHeadBaseWithoutGitShow(t *testing.T) {
	dir := remoteBaseRepo(t, map[string]string{"a.txt": "one\n", "b.txt": "two\n"})
	a, tt, wrapped := openDelayedRemoteApp(t, dir, 0)
	d1 := a.openRel("a.txt", nil, false)
	d2 := a.openRel("b.txt", nil, false)
	if d1 == nil || d2 == nil {
		t.Fatal("openRel returned nil")
	}
	if !pollUntil(tt, func() bool {
		return d1.State.DiffBase != nil && d2.State.DiffBase != nil
	}) {
		t.Fatal("initial bases never installed")
	}
	b := a.activeBundle
	if b == nil {
		t.Fatal("no active bundle")
	}

	// Warm the rev-keyed cache, then prove an unchanged-HEAD refresh
	// adds no subprocess.
	prev := a.gitState.status.Peek()
	a.refreshGit()
	if !pollUntil(tt, func() bool { return a.gitState.status.Peek() != prev }) {
		t.Fatal("warm-up refresh never published status")
	}
	if !pollUntil(tt, func() bool {
		_, _, hitA := b.cachedBase("a.txt")
		_, _, hitB := b.cachedBase("b.txt")
		return hitA && hitB
	}) {
		t.Fatal("cache not warmed for both docs")
	}
	before := wrapped.showRuns.Load()
	prev = a.gitState.status.Peek()
	a.refreshGit()
	if !pollUntil(tt, func() bool { return a.gitState.status.Peek() != prev }) {
		t.Fatal("second refresh never published status")
	}
	if got := wrapped.showRuns.Load(); got != before {
		t.Fatalf("unchanged-HEAD refresh ran %d git show calls, want 0", got-before)
	}

	// HEAD moves: the invalidated cache refetches each open doc once.
	// Stop the watcher and drain background git first (index.lock).
	a.closeWatcher()
	settle(t, tt)
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("three\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	blameGit(t, dir, "Alice", "2024-01-03T03:04:05Z", "commit", "-aqm", "three")
	prev = a.gitState.status.Peek()
	a.refreshGit()
	if !pollUntilFor(tt, 10*time.Second, func() bool {
		return d1.State.DiffBase != nil && d1.State.DiffBase.String() == "three\n"
	}) {
		t.Fatalf("DiffBase after HEAD move = %v, want three", d1.State.DiffBase)
	}
	if got := wrapped.showRuns.Load(); got != before+2 {
		t.Fatalf("HEAD move ran %d git show calls, want 2 (one per doc)", got-before)
	}
}

func TestBaseCacheEvictsBeyondEntryAndByteCaps(t *testing.T) {
	b := &projectBundle{}
	b.setBaseHeadRev("rev1", true)
	for i := range maxBaseCacheEntries + 10 {
		b.storeBaseAt(fmt.Sprintf("f%03d.txt", i), "x", true, "rev1", true)
	}
	b.baseMu.Lock()
	entries := len(b.baseCache)
	b.baseMu.Unlock()
	if entries > maxBaseCacheEntries {
		t.Fatalf("cache entries = %d, want <= %d", entries, maxBaseCacheEntries)
	}
	b.storeBaseAt("big.txt", strings.Repeat("a", maxBaseCacheBytes+1), true, "rev1", true)
	if _, _, hit := b.cachedBase("big.txt"); hit {
		t.Fatal("oversized base entry was cached")
	}

	b2 := &projectBundle{}
	b2.setBaseHeadRev("r", true)
	chunk := strings.Repeat("z", 2<<20) // 2 MiB
	for i := range 12 {
		b2.storeBaseAt(fmt.Sprintf("m%d", i), chunk, true, "r", true)
	}
	b2.baseMu.Lock()
	bytesOn := baseCacheBytes(b2.baseCache)
	n := len(b2.baseCache)
	b2.baseMu.Unlock()
	if bytesOn > maxBaseCacheBytes || n > maxBaseCacheEntries {
		t.Fatalf("byte cap exceeded: %d bytes across %d entries", bytesOn, n)
	}
	if n == 0 {
		t.Fatal("byte-cap eviction removed every entry, want recent ones retained")
	}
}
