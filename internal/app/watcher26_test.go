package app

import (
	"testing"

	"vsgo/internal/transport"
)

// T-0078: a parked (or destroyed) bundle's watcher flush is
// dropped at the postRun entry — it must not run syncWatches
// against the active project (observable: a stale treeOpen entry
// survives) and must not bump rootsVersion. The active bundle's
// flush keeps its old behavior (syncWatches prunes the stale
// entry). Asserted through the treeOpen/rootsVersion seams, the
// same ones TestSyncWatchesPrunesMissingExpandedDirs uses.
func TestWatcherFlushSkipsParkedAndDestroyedBundles(t *testing.T) {
	dir := writeWatchFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.openProject(lt)
	if a.watcher == nil || a.activeBundle == nil {
		t.Fatal("no active watcher/bundle after openProject")
	}
	a.treeOpen.Add("ghost/deep") // nonexistent: syncWatches would prune it
	verBefore := a.rootsVersion.Peek()
	ctx := a.lspCtx
	if ctx == nil {
		ctx = t.Context()
	}
	// Parked bundle flush: dropped.
	parked := &localWatcher{
		app: a, proj: a.proj, bufs: a.bufs, bundle: &projectBundle{},
		watched: map[string]bool{}, failed: map[string]bool{},
	}
	parked.flush(ctx, map[string]bool{"sub": true}, nil)
	if !a.treeOpen.PeekHas("ghost/deep") {
		t.Error("parked flush ran syncWatches (stale entry pruned), want untouched")
	}
	if got := a.rootsVersion.Peek(); got != verBefore {
		t.Errorf("parked flush bumped rootsVersion %v -> %v, want unchanged", verBefore, got)
	}
	// Destroyed-but-still-active bundle flush: also dropped (the
	// pollExternal destroyed+active double check).
	a.activeBundle.destroyed = true
	a.watcher.flush(ctx, map[string]bool{"sub": true}, nil)
	if !a.treeOpen.PeekHas("ghost/deep") {
		t.Error("destroyed bundle flush ran syncWatches (stale entry pruned), want untouched")
	}
	a.activeBundle.destroyed = false
	// Active bundle flush: unchanged behavior — syncWatches runs.
	a.watcher.flush(ctx, map[string]bool{"sub": true}, nil)
	if a.treeOpen.PeekHas("ghost/deep") {
		t.Error("active flush did not run syncWatches (stale entry kept), want pruned")
	}
}
