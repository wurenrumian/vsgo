package app

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"

	"vsgo/internal/bg"
	"vsgo/internal/buffers"
	"vsgo/internal/lsp"
	"vsgo/internal/transport"
	"vsgo/internal/workspace"
)

// Local filesystem watching (T-0027) + tree prefetch triggers.
//
// Scope, deliberately: local projects only (*transport.Local). A
// remote watcher would need a Transport-level primitive (SFTP has
// none) and the Transport interface is frozen for this batch —
// remote projects keep the background pollExternal round, and a
// remote watcher stays deferred to T-0021/T-0027. pollExternal
// therefore still runs for every project; for local ones it is the
// backstop behind the watcher's 2s→event latency, not the primary
// signal.
//
// Threading follows the existing diagnostics/poller precedent:
// fsnotify events and FetchExternal (Stat+Read) run on this
// goroutine; everything that touches signals or editor buffers goes
// through a.postRun (the c.Post queue) to the UI thread. No signal
// is written from here.
//
// Framework note (checked in mygo@v1.0.0-beta.9 ui/tree.go): Tree's
// children callback is a plain synchronous `func(T) []T` invoked
// during row flattening — there is no async-load or placeholder/
// loading variant for children (only the roots value accepts an
// Async). So expansion always calls workspace.Children
// synchronously on the UI thread; prefetchTree's whole win is
// making that call a cache hit. Likewise Transport.Read is a
// whole-file read with no streaming/progress primitive anywhere in
// the stack, hence the large-file toast instead of a progress bar.

const (
	// watchDebounce coalesces bursts of fsnotify events (editors
	// saving via temp+rename emit several per save) into one flush.
	watchDebounce = 300 * time.Millisecond

	// largeFileToastBytes: opening a file larger than this warns
	// once per project. It sits below buffers.MaxOpenSize so the
	// warned files still open (the toast is advisory, not a gate).
	largeFileToastBytes = 10 << 20 // 10 MiB
)

// localWatcher watches one local project's directory tree: the root
// plus whatever the file tree has expanded, added lazily as
// expansion happens. proj/bufs are captured at construction so a
// stale watcher from a previous project can never touch the new
// project's state (the project ctx cancellation is the second
// guard).
type localWatcher struct {
	app  *App
	w    *fsnotify.Watcher
	root string // transport.RootAbs() of the local project
	proj *workspace.Project
	bufs *buffers.Manager
	// bundle is the owning project bundle (T-0061): a parked
	// bundle's watcher stays alive on its ctx but its flush may
	// only invalidate its own proj cache — no App signals.
	bundle *projectBundle

	mu      sync.Mutex
	watched map[string]bool // project-relative dirs under watch
	// failed negative-caches dirs whose fsnotify Add already
	// failed once: without it syncWatches (every poll round)
	// retries the Add and re-toasts forever (the stale-treeOpen
	// spam after a project switch). Entries are dropped when the
	// dir leaves the expanded set, so re-expanding retries.
	failed map[string]bool
}

// startLocalWatcher builds the watcher for a local project and
// starts its event loop on ctx (the openProject lifecycle ctx, so
// switching projects or closing the window ends it). A construction
// failure is rate-limited toast noise, never fatal: pollExternal
// still covers external changes.
func (a *App) startLocalWatcher(ctx context.Context, lt *transport.Local, proj *workspace.Project, bufs *buffers.Manager, bundle *projectBundle) *localWatcher {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		a.toastRateLimited("watch: " + err.Error())
		return nil
	}
	lw := &localWatcher{
		app:     a,
		w:       w,
		root:    lt.RootAbs(),
		proj:    proj,
		bufs:    bufs,
		bundle:  bundle,
		watched: map[string]bool{},
		failed:  map[string]bool{},
	}
	lw.addWatch(".")
	go lw.loop(ctx)
	return lw
}

// closeWatcher stops the current local watcher, if any. Called on
// project switch/clear (UI thread); the loop also exits on ctx.Done
// — Close is what releases the OS handles promptly.
func (a *App) closeWatcher() {
	if a.watcher != nil {
		_ = a.watcher.w.Close()
		a.watcher = nil
	}
}

// addWatch registers rel (project-relative, "." for root) if not
// already watched. Failures are rate-limited toasts, not errors:
// a directory that cannot be watched degrades to poll refresh.
func (lw *localWatcher) addWatch(rel string) {
	lw.mu.Lock()
	if lw.watched[rel] || lw.failed[rel] {
		lw.mu.Unlock()
		return
	}
	lw.mu.Unlock()
	abs := lw.proj.T.RelToAbs(rel)
	if err := lw.w.Add(abs); err != nil {
		lw.mu.Lock()
		lw.failed[rel] = true
		lw.mu.Unlock()
		lw.app.postRun(func() {
			lw.app.toastRateLimited(fmt.Sprintf("watch %s: %v", rel, err))
		})
		return
	}
	lw.mu.Lock()
	lw.watched[rel] = true
	lw.mu.Unlock()
}

// syncWatches (UI thread) makes the watched set match the tree's
// expanded set: root always, plus every key in treeOpen. Expansion
// arrives through several paths (mouse toggle in view.go, keyboard
// Right inside the framework tree, session restore, reveal), so
// this runs from each cheap hook plus once per poll round as the
// backstop; addWatch dedupes. Watches for collapsed dirs are kept —
// removing/re-adding on every collapse costs more than it saves at
// this scale, and a still-watched collapsed dir only ever triggers
// an invalidate+version bump.
func (a *App) syncWatches() {
	lw := a.watcher
	if lw == nil {
		return
	}
	lw.addWatch(".")
	// Expanded dirs that no longer exist on disk (deleted
	// externally, or left over from a previous project before the
	// switch-clear in openProject) are pruned from the set:
	// watching them would fail every round and toast forever.
	var stale []string
	for _, rel := range a.treeOpen.PeekKeys() {
		if _, err := os.Stat(lw.proj.T.RelToAbs(rel)); err != nil {
			stale = append(stale, rel)
			continue
		}
		lw.addWatch(rel)
	}
	for _, rel := range stale {
		a.treeOpen.Delete(rel)
	}
	// Failed adds stay negative-cached only while the dir remains
	// expanded; collapsing (or the prune above) re-arms the retry.
	lw.mu.Lock()
	for rel := range lw.failed {
		if !a.treeOpen.PeekHas(rel) {
			delete(lw.failed, rel)
		}
	}
	lw.mu.Unlock()
	// Drop watches whose directory vanished (fsnotify usually
	// removes them itself; the map must not believe otherwise, or
	// a recreated dir would never be re-watched).
	lw.mu.Lock()
	var gone []string
	for rel := range lw.watched {
		if rel == "." {
			continue
		}
		if _, err := os.Stat(lw.proj.T.RelToAbs(rel)); err != nil {
			gone = append(gone, rel)
		}
	}
	lw.mu.Unlock()
	for _, rel := range gone {
		_ = lw.w.Remove(lw.proj.T.RelToAbs(rel))
		lw.mu.Lock()
		delete(lw.watched, rel)
		lw.mu.Unlock()
	}
}

// watchedRel reports whether rel is under watch (tests).
func (lw *localWatcher) watchedRel(rel string) bool {
	lw.mu.Lock()
	defer lw.mu.Unlock()
	return lw.watched[rel]
}

// relOf maps an fsnotify event's absolute OS path back to a
// project-relative slash path. ok is false for the root itself and
// anything outside the project.
func (lw *localWatcher) relOf(abs string) (string, bool) {
	rel, err := filepath.Rel(lw.root, abs)
	if err != nil || rel == "." {
		return "", false
	}
	rel = filepath.ToSlash(rel)
	if rel == ".." || strings.HasPrefix(rel, "../") {
		return "", false
	}
	return rel, true
}

// loop is the watcher goroutine: collect events, debounce 300ms,
// then flush. It exits on ctx.Done or when the fsnotify watcher is
// closed underneath it (Events channel closes).
func (lw *localWatcher) loop(ctx context.Context) {
	dirs := map[string]bool{}  // dirty dirs: invalidate + tree version
	files := map[string]bool{} // exact rels touched (open-doc check)
	var timer *time.Timer
	var timerC <-chan time.Time
	resetTimer := func() {
		if timer == nil {
			timer = time.NewTimer(watchDebounce)
		} else {
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(watchDebounce)
		}
		timerC = timer.C
	}
	for {
		select {
		case <-ctx.Done():
			if timer != nil {
				timer.Stop()
			}
			return
		case ev, ok := <-lw.w.Events:
			if !ok {
				return
			}
			rel, ok := lw.relOf(ev.Name)
			if !ok {
				continue
			}
			// The listing that changes is the parent's; the
			// touched path's own cache entry goes too (it may
			// be a dir replaced wholesale). Editor saves land
			// here as ordinary writes — no special-casing:
			// buffers.Save already recorded the new
			// size/mtime, so the flush's FetchExternal sees
			// "unchanged" and nothing happens.
			dirs[path.Dir(rel)] = true
			dirs[rel] = true
			files[rel] = true
			resetTimer()
		case err, ok := <-lw.w.Errors:
			if !ok {
				return
			}
			if err != nil {
				msg := err.Error()
				lw.app.postRun(func() { lw.app.toastRateLimited("watch: " + msg) })
			}
		case <-timerC:
			lw.flush(ctx, dirs, files)
			dirs = map[string]bool{}
			files = map[string]bool{}
			timerC = nil
		}
	}
}

// flush runs one debounced round. FetchExternal for affected open
// docs runs here on the watcher goroutine (Stat+Read off the UI
// thread, exactly one Stat per affected file); the UI-thread post
// invalidates the dirty listings, bumps rootsVersion, applies the
// snapshots through the same reload/conflict judgment the poller
// uses, and re-syncs watches (newly expanded/recreated dirs).
func (lw *localWatcher) flush(ctx context.Context, dirs, files map[string]bool) {
	if ctx.Err() != nil {
		return
	}
	type pending struct {
		doc  *buffers.Doc
		snap buffers.ExternalSnapshot
	}
	var pend []pending
	for _, d := range lw.bufs.Docs() {
		if d.External() {
			continue // read-only outside-project docs are never watched/polled (T-0032③)
		}
		if files[d.Rel] || dirs[path.Dir(d.Rel)] {
			if snap, ok := lw.bufs.FetchExternal(d); ok {
				pend = append(pend, pending{d, snap})
			}
		}
	}
	// T-0036 watchedFiles: build the LSP change set here, on the
	// watcher goroutine (the Stat is IO, off the UI thread, like
	// FetchExternal above). Type simplification, deliberate: the
	// debounced files set has lost the fsnotify op, so a path that
	// exists now can be Created(1) or Changed(2) — both ride as
	// Changed; a missing path is Deleted(3). URIs come from the
	// transport (RelURI is RelToAbs + AbsURI). The notify itself
	// fires inside postRun, after the active-bundle guard below,
	// matching flush's UI-thread discipline for app-facing effects;
	// NotifyWatchedFiles only writes to the RPC client.
	var watched []lsp.WatchedFile
	if len(files) > 0 {
		rels := make([]string, 0, len(files))
		for rel := range files {
			rels = append(rels, rel)
		}
		slices.Sort(rels)
		for _, rel := range rels {
			typ := lsp.WatchedDeleted
			if _, err := lw.proj.T.Stat(rel); err == nil {
				typ = lsp.WatchedChanged
			}
			watched = append(watched, lsp.WatchedFile{URI: lw.proj.T.RelURI(rel), Type: typ})
		}
	}
	a := lw.app
	proj, bufs := lw.proj, lw.bufs
	a.postRun(func() {
		// Entry guard (T-0078), the same destroyed+active double
		// check pollExternalOnce uses: a parked bundle's flush is
		// dropped whole here — no cache invalidation, no signal
		// writes, and crucially no syncWatches against the active
		// project's watch set. Activation re-lists/polls catch up.
		if lw.bundle != nil && lw.bundle.destroyed {
			return
		}
		if !a.bundleIsActive(lw.bundle) {
			return
		}
		if ctx.Err() != nil {
			return
		}
		for dir := range dirs {
			proj.InvalidateDir(dir)
		}
		if lw.bundle != nil && lw.bundle.lspm != nil {
			lw.bundle.lspm.NotifyWatchedFiles(watched)
		}
		a.rootsVersion.Update(func(v int) int { return v + 1 })
		for _, p := range pend {
			switch bufs.ApplyExternal(p.doc, p.snap) {
			case buffers.Reloaded, buffers.ReloadConflict:
				a.rootsVersion.Update(func(v int) int { return v + 1 })
				if p.doc.IsImage {
					a.imageVer.Update(func(v int) int { return v + 1 })
				}
				a.refreshGitSoon()
			}
		}
		a.syncWatches()
	})
}

// prefetchTree fills the workspace cache with the root listing and
// every session-expanded directory in the background, so the first
// paints/expansions are cache hits instead of synchronous List
// calls on the UI thread (over SSH that is a network round trip).
// Failures are silent — Prefetch caches nothing on error, so real
// expansion still takes the existing synchronous Children path.
func (a *App) prefetchTree(ctx context.Context, proj *workspace.Project) {
	if proj == nil {
		return
	}
	dirs := make([]string, 0, 8)
	dirs = append(dirs, ".")
	dirs = append(dirs, a.treeOpen.PeekKeys()...)
	bg.Go(func() {
		for _, rel := range dirs {
			if ctx.Err() != nil {
				return
			}
			proj.Prefetch(rel)
		}
	})
}
