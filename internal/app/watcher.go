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
	// syncing coalesces background syncWatches probes (large
	// expanded sets): at most one probe goroutine at a time.
	syncing bool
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

// unwatchSubtree drops the OS watch on rel and every watched
// descendant dir (rel+"/..."), releasing the Windows directory
// handles fsnotify holds — required before renaming/deleting an
// expanded dir (Access is denied otherwise) and when a folder
// collapses. Safe on a nil watcher or nil fsnotify watcher
// (test literals); the root "." is only dropped when rel == ".".
func (lw *localWatcher) unwatchSubtree(rel string) {
	if lw == nil {
		return
	}
	lw.mu.Lock()
	var drop []string
	for dir := range lw.watched {
		if rel == "." || dir == rel || strings.HasPrefix(dir, rel+"/") {
			drop = append(drop, dir)
			delete(lw.watched, dir)
		}
	}
	for dir := range lw.failed {
		if rel == "." || dir == rel || strings.HasPrefix(dir, rel+"/") {
			delete(lw.failed, dir)
		}
	}
	lw.mu.Unlock()
	if lw.w == nil || lw.proj == nil || lw.proj.T == nil {
		return
	}
	for _, dir := range drop {
		_ = lw.w.Remove(lw.proj.T.RelToAbs(dir))
	}
}

// syncWatchesSyncLimit bounds the expanded-set size probed inline:
// at most this many os.Stat calls run on the calling (UI) thread;
// larger sets probe in bg.Go and apply back via postRun, so a huge
// restored session can never freeze the UI with 2*N disk stats.
const syncWatchesSyncLimit = 8

// syncWatches (UI thread) makes the watched set match the tree's
// expanded set: root always, plus every key in treeOpen. Expansion
// arrives through several paths (mouse toggle in view.go, keyboard
// Right inside the framework tree, session restore, reveal), so
// this runs from each cheap hook plus once per poll round as the
// backstop; addWatch dedupes. Watches for collapsed dirs are
// REMOVED (unwatchSubtree): on Windows fsnotify holds an open
// ReadDirectoryChangesW handle per watched dir forever, which
// blocks git checkout, rm -rf and VSGO's own rename/delete.
// os.Stat probes never run under lw.mu.
func (a *App) syncWatches() {
	lw := a.watcher
	if lw == nil || lw.proj == nil || lw.proj.T == nil {
		return
	}
	want := a.treeOpen.PeekKeys()
	if len(want) > syncWatchesSyncLimit {
		lw.mu.Lock()
		if lw.syncing {
			lw.mu.Unlock()
			return
		}
		lw.syncing = true
		lw.mu.Unlock()
		bg.Go(func() {
			exists := probeWatchDirs(lw, want)
			a.postRun(func() {
				lw.mu.Lock()
				lw.syncing = false
				lw.mu.Unlock()
				if a.watcher != lw {
					return // project switched mid-probe
				}
				a.applySyncWatches(lw, want, exists)
			})
		})
		return
	}
	a.applySyncWatches(lw, want, probeWatchDirs(lw, want))
}

// probeWatchDirs stats every wanted dir (no lock held). Missing
// dirs come back false so applySyncWatches prunes them from
// treeOpen instead of failing addWatch (and toasting) every round.
func probeWatchDirs(lw *localWatcher, want []string) map[string]bool {
	exists := make(map[string]bool, len(want))
	for _, rel := range want {
		_, err := os.Stat(lw.proj.T.RelToAbs(rel))
		exists[rel] = err == nil
	}
	return exists
}

// applySyncWatches (UI thread) installs the probed watch set:
// root + existing expanded dirs watched, missing expanded dirs
// pruned from treeOpen, failed-add negative cache dropped for
// dirs no longer expanded, and watches for collapsed/vanished
// dirs removed from the OS watcher and the watched map.
func (a *App) applySyncWatches(lw *localWatcher, want []string, exists map[string]bool) {
	lw.addWatch(".")
	wantSet := map[string]bool{".": true}
	for _, rel := range want {
		wantSet[rel] = true
		if !exists[rel] {
			a.treeOpen.Delete(rel)
			continue
		}
		lw.addWatch(rel)
	}
	lw.mu.Lock()
	for rel := range lw.failed {
		if !wantSet[rel] {
			delete(lw.failed, rel)
		}
	}
	var drop []string
	for rel := range lw.watched {
		if rel != "." && !wantSet[rel] {
			drop = append(drop, rel)
			delete(lw.watched, rel)
		}
	}
	lw.mu.Unlock()
	if lw.w != nil {
		for _, rel := range drop {
			_ = lw.w.Remove(lw.proj.T.RelToAbs(rel))
		}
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
	defer func() { _ = lw.w.Close() }()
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
				a.notifyTabs()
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

// pollExternal watches open files for changes made outside the
// editor. The 2s ticker and this goroutine run off the UI thread
// (started from openProject on the project ctx, so a project switch
// cancels it); bufs is captured so a dying poller can never touch
// the next project's manager.
func (a *App) pollExternal(ctx context.Context, bufs *buffers.Manager, bundle *projectBundle) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.pollExternalRound(ctx, bufs, bundle)
		}
	}
}

// pollExternalOnce is one background round: for each open doc,
// FetchExternal does the round's single Stat (plus the Read when
// changed) on this goroutine — the old code Stat-ed here to detect
// and then Stat-ed again inside CheckExternal on the UI thread.
// Only the reload/conflict application is posted to the UI thread,
// via the same postRun mechanism the LSP diagnostics callback uses.
// It also re-syncs watcher coverage once per round (UI thread,
// where treeOpen reads are safe) so expansion paths that never
// touch a watcher hook still get watched within one tick.
func (a *App) pollExternalOnce(bufs *buffers.Manager, bundle *projectBundle) {
	a.pollExternalRound(context.Background(), bufs, bundle)
}

// pollExternalRound is pollExternalOnce with the project ctx: the
// active-bundle check below waits on the UI thread, so a cancelled
// ctx (teardown) or a wedged UI queue abandons the round instead of
// blocking the poller forever. Parked bundles return before any
// Stat/Read, so a parked remote bundle never touches its paused SSH
// connection every 2s.
func (a *App) pollExternalRound(ctx context.Context, bufs *buffers.Manager, bundle *projectBundle) {
	if bufs == nil {
		return
	}
	active := false
	if a.post != nil {
		activeCh := make(chan bool, 1)
		a.postRun(func() {
			isActive := a.bundleIsActive(bundle)
			if isActive {
				a.syncWatches()
			}
			activeCh <- isActive
		})
		select {
		case active = <-activeCh:
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
			return // UI thread not draining: skip this round, next tick retries
		}
	} else {
		active = a.bundleIsActive(bundle)
		if active {
			a.syncWatches()
		}
	}
	if !active {
		return // parked bundle: zero SFTP/disk traffic this round
	}
	for _, d := range bufs.Docs() {
		if d.External() {
			continue // read-only outside-project docs are never polled (T-0032③)
		}
		snap, changed := bufs.FetchExternal(d)
		if !changed {
			continue
		}
		doc := d
		a.postRun(func() {
			if bundle != nil && bundle.destroyed {
				return
			}
			if !a.bundleIsActive(bundle) {
				return // parked: the next poll round after activation catches up
			}
			switch bufs.ApplyExternal(doc, snap) {
			case buffers.Reloaded, buffers.ReloadConflict:
				a.rootsVersion.Update(func(v int) int { return v + 1 })
				a.notifyTabs()
				if doc.IsImage {
					a.imageVer.Update(func(v int) int { return v + 1 })
				}
				a.refreshGitSoon()
			}
		})
	}
}
