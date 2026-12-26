package app

import (
	"context"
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
	"vsgo/internal/locales"
	"vsgo/internal/lsp"
	"vsgo/internal/transport"
	"vsgo/internal/workspace"
)

const (
	watchDebounce = 300 * time.Millisecond

	largeFileToastBytes = 10 << 20 // 10 MiB
)

// localWatcher watches one local project's directory tree: the root
type localWatcher struct {
	app    *App
	w      *fsnotify.Watcher
	root   string // transport.RootAbs() of the local project
	proj   *workspace.Project
	bufs   *buffers.Manager
	bundle *projectBundle

	mu      sync.Mutex
	watched map[string]bool // project-relative dirs under watch
	failed  map[string]bool
	syncing bool
	done    chan struct{} // closed after the loop closes w
}

// startLocalWatcher starts an fsnotify watcher scoped to ctx.
func (a *App) startLocalWatcher(ctx context.Context, lt *transport.Local, proj *workspace.Project, bufs *buffers.Manager, bundle *projectBundle) *localWatcher {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		a.toastRateLimited(locales.ToastWatchError(err.Error()))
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
		done:    make(chan struct{}),
	}
	lw.addWatch(".")
	go lw.loop(ctx)
	return lw
}

// closeWatcher stops the current local watcher, if any. Called
func (a *App) closeWatcher() {
	if a.watcher != nil {
		closeLocalWatcher(a.watcher)
		a.watcher = nil
	}
}

// closeLocalWatcher closes lw's fsnotify watcher and waits (bounded)
// for its loop goroutine to exit, so no in-flight event handler can
// touch a fixture directory that is about to be removed.
func closeLocalWatcher(lw *localWatcher) {
	if lw == nil {
		return
	}
	if lw.w != nil {
		_ = lw.w.Close()
	}
	if lw.done != nil {
		select {
		case <-lw.done:
		case <-time.After(2 * time.Second):
		}
	}
}

// addWatch registers rel (project-relative, "." for root)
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
			if lw.bundle != nil && (!lw.bundle.active.Load() || lw.bundle.destroyed) {
				return
			}
			lw.app.toastRateLimited(locales.ToastWatchPathError(rel, err.Error()))
		})
		return
	}
	lw.mu.Lock()
	lw.watched[rel] = true
	lw.mu.Unlock()
}

// unwatchSubtree drops the OS watch on rel and every watched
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

// subtreeWatchSnapshot is the watched/failed set under one rel,
// captured before a rename unwatches it so a failed rename can
// put the exact set back.
type subtreeWatchSnapshot struct {
	watched []string
	failed  []string
}

func inWatchSubtree(root, dir string) bool {
	return root == "." || dir == root || strings.HasPrefix(dir, root+"/")
}

func (lw *localWatcher) snapshotSubtree(rel string) subtreeWatchSnapshot {
	if lw == nil {
		return subtreeWatchSnapshot{}
	}
	lw.mu.Lock()
	defer lw.mu.Unlock()
	var snap subtreeWatchSnapshot
	for dir := range lw.watched {
		if inWatchSubtree(rel, dir) {
			snap.watched = append(snap.watched, dir)
		}
	}
	for dir := range lw.failed {
		if inWatchSubtree(rel, dir) {
			snap.failed = append(snap.failed, dir)
		}
	}
	slices.Sort(snap.watched)
	slices.Sort(snap.failed)
	return snap
}

// restoreSubtree re-registers snap.watched dirs and puts
// snap.failed back without re-toasting. A closed watcher (project
// switched mid-rename) restores silently. No lock is held across
// addWatch, so its postRun toast cannot deadlock.
func (lw *localWatcher) restoreSubtree(snap subtreeWatchSnapshot) {
	if lw == nil || lw.w == nil || lw.proj == nil || lw.proj.T == nil {
		return
	}
	if lw.done != nil {
		select {
		case <-lw.done:
			return
		default:
		}
	}
	lw.mu.Lock()
	for _, rel := range snap.failed {
		if !lw.watched[rel] {
			lw.failed[rel] = true
		}
	}
	lw.mu.Unlock()
	for _, rel := range snap.watched {
		lw.mu.Lock()
		delete(lw.failed, rel)
		lw.mu.Unlock()
		lw.addWatch(rel)
	}
}

// syncWatchesSyncLimit bounds the expanded-set size probed inline:
// at most this many os.Stat calls run on the calling (UI) thread
const syncWatchesSyncLimit = 8

// syncWatches (UI thread) makes the watched set match the tree's
// expanded directories plus parent directories of currently open docs.
func (a *App) syncWatches() {
	a.syncWatchesMode(false)
}

// syncWatchesProbeAsync is syncWatches for periodic background polls: even
// a small expanded set is stat'ed off the UI thread, then applied on it.
func (a *App) syncWatchesProbeAsync() {
	a.syncWatchesMode(true)
}

func (a *App) syncWatchesMode(forceAsync bool) {
	lw := a.watcher
	if lw == nil || lw.proj == nil || lw.proj.T == nil {
		return
	}
	treeWant := a.treeOpen.PeekKeys()
	seen := make(map[string]bool, len(treeWant)+8)
	want := make([]string, 0, len(treeWant)+8)
	for _, rel := range treeWant {
		if !seen[rel] {
			seen[rel] = true
			want = append(want, rel)
		}
	}
	if a.bufs != nil {
		for _, d := range a.bufs.Docs() {
			if d.External() || d.Untitled() {
				continue
			}
			dir := path.Dir(d.Rel)
			if dir != "" && dir != "." && !seen[dir] {
				seen[dir] = true
				want = append(want, dir)
			}
		}
	}
	if forceAsync || len(want) > syncWatchesSyncLimit {
		if len(want) == 0 {
			if forceAsync {
				a.applySyncWatches(lw, want, map[string]bool{})
			}
			return
		}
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

// relOf maps an fsnotify event's absolute OS path back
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

// loop is the watcher goroutine: collect events, debounce 300ms
func (lw *localWatcher) loop(ctx context.Context) {
	defer func() {
		_ = lw.w.Close()
		if lw.done != nil {
			close(lw.done)
		}
	}()
	dirs := map[string]bool{}    // dirty dirs: invalidate + tree version
	files := map[string]bool{}   // exact rels touched (open-doc check)
	created := map[string]bool{} // exact rels observed with fsnotify.Create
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
			dirs[path.Dir(rel)] = true
			dirs[rel] = true
			files[rel] = true
			if ev.Has(fsnotify.Create) {
				created[rel] = true
			}
			resetTimer()
		case err, ok := <-lw.w.Errors:
			if !ok {
				return
			}
			if err != nil {
				msg := err.Error()
				lw.app.postRun(func() {
					if lw.bundle != nil && (!lw.bundle.active.Load() || lw.bundle.destroyed) {
						return
					}
					lw.app.toastRateLimited(locales.ToastWatchError(msg))
				})
			}
		case <-timerC:
			lw.flushWithCreated(ctx, dirs, files, created)
			dirs = map[string]bool{}
			files = map[string]bool{}
			created = map[string]bool{}
			timerC = nil
		}
	}
}

// flush runs one debounced round without Create event tracking.
func (lw *localWatcher) flush(ctx context.Context, dirs, files map[string]bool) {
	lw.flushWithCreated(ctx, dirs, files, nil)
}

func (lw *localWatcher) flushWithCreated(ctx context.Context, dirs, files, created map[string]bool) {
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
			continue // read-only outside-project docs are never watched/polled
		}
		if files[d.Rel] || dirs[path.Dir(d.Rel)] {
			if snap, ok := lw.bufs.FetchExternalCtx(ctx, d); ok {
				pend = append(pend, pending{d, snap})
			}
		}
	}
	// Build LSP watched-file changes on the watcher goroutine (Stat is IO).
	var watched []lsp.WatchedFile
	if len(files) > 0 {
		rels := make([]string, 0, len(files))
		for rel := range files {
			rels = append(rels, rel)
		}
		slices.Sort(rels)
		for _, rel := range rels {
			typ := lsp.WatchedDeleted
			if _, err := lw.proj.T.Stat(ctx, rel); err == nil {
				if created[rel] {
					typ = lsp.WatchedCreated
				} else {
					typ = lsp.WatchedChanged
				}
			}
			watched = append(watched, lsp.WatchedFile{URI: lw.proj.T.RelURI(rel), Type: typ})
		}
	}
	a := lw.app
	proj, bufs := lw.proj, lw.bufs
	a.postRun(func() {
		if lw.bundle != nil && !lw.bundle.active.Load() {
			return
		}
		if lw.bundle != nil && lw.bundle.destroyed {
			return
		}
		if ctx.Err() != nil {
			return
		}
		for dir := range dirs {
			proj.InvalidateDir(dir)
		}
		if len(dirs) > 0 && lw.bundle != nil {
			lw.bundle.invalidateFileList()
		}
		if lw.bundle != nil && lw.bundle.lspm != nil {
			lw.bundle.lspm.NotifyWatchedFiles(watched)
		}
		a.rootsVersion.Update(func(v int) int { return v + 1 })
		for _, p := range pend {
			switch bufs.ApplyExternal(p.doc, p.snap) {
			case buffers.Reloaded, buffers.ReloadConflict:
				a.bumpDocSaveRev(p.doc)
				a.rootsVersion.Update(func(v int) int { return v + 1 })
				a.notifyTabs()
				if p.doc.IsImage {
					a.imageVer.Update(func(v int) int { return v + 1 })
				}
				if isMarkdownPath(p.doc.Rel) && a.previewVer != nil {
					a.previewVer.Update(func(v int) int { return v + 1 })
				}
				a.refreshGitSoon()
			}
		}
		a.syncWatches()
	})
}

// prefetchTree fills the workspace cache with the root listing and
// every session-expanded directory in the background, refreshing the
// tree view as listings land so remote roots never block the UI thread.
func (a *App) prefetchTree(ctx context.Context, proj *workspace.Project) {
	if proj == nil {
		return
	}
	if _, isLocal := proj.T.(*transport.Local); isLocal {
		if ctx.Err() != nil {
			return
		}
		dirs := append([]string{"."}, a.treeOpen.PeekKeys()...)
		for _, rel := range dirs {
			if ctx.Err() != nil {
				return
			}
			if !proj.Cached(rel) {
				proj.PrefetchCtx(ctx, rel)
			}
		}
		if a.treeLoading != nil {
			a.treeLoading.Set(false)
		}
		a.rootsVersion.Update(func(v int) int { return v + 1 })
		return
	}
	bundle := a.activeBundle
	if a.treeLoading != nil {
		a.treeLoading.Set(true)
	}
	dirs := make([]string, 0, 8)
	dirs = append(dirs, ".")
	dirs = append(dirs, a.treeOpen.PeekKeys()...)
	run := func() {
		rootDone := false
		finishRoot := func() {
			if rootDone {
				return
			}
			rootDone = true
			a.postRun(func() {
				if bundle != nil && bundle.destroyed {
					return
				}
				if !a.bundleIsActive(bundle) || a.proj != proj {
					return
				}
				if a.treeLoading != nil {
					a.treeLoading.Set(false)
				}
				a.rootsVersion.Update(func(v int) int { return v + 1 })
			})
		}
		defer finishRoot()
		if ctx.Err() != nil {
			return
		}
		proj.PrefetchCtx(ctx, dirs[0])
		if ctx.Err() != nil {
			return
		}
		finishRoot()
		loadedSub := false
		for _, rel := range dirs[1:] {
			if ctx.Err() != nil {
				return
			}
			if !proj.Cached(rel) {
				proj.PrefetchCtx(ctx, rel)
				loadedSub = true
			}
		}
		if loadedSub && ctx.Err() == nil {
			a.postRun(func() {
				if bundle != nil && bundle.destroyed {
					return
				}
				if !a.bundleIsActive(bundle) || a.proj != proj {
					return
				}
				a.rootsVersion.Update(func(v int) int { return v + 1 })
			})
		}
	}
	// Headless tests have no UI loop; postRun runs inline on the caller.
	// Keep the whole prefetch on that goroutine so its signal writes do
	// not race a test's direct UI actions.
	if runningUnderTest() && a.uiPost() == nil {
		run()
		return
	}
	bg.Go(run)
}

// prefetchDirAsync loads one uncached remote directory off the UI thread
// and bumps rootsVersion when its children arrive.
func (a *App) prefetchDirAsync(rel string) {
	if rel == "" || a.proj == nil {
		return
	}
	if a.dirPrefetching == nil {
		a.dirPrefetching = map[string]bool{}
	}
	if a.dirPrefetching[rel] {
		return
	}
	a.dirPrefetching[rel] = true
	proj := a.proj
	bundle := a.activeBundle
	ctx := a.gitCtx()
	bg.Go(func() {
		if ctx.Err() == nil {
			proj.PrefetchCtx(ctx, rel)
		}
		a.postRun(func() {
			delete(a.dirPrefetching, rel)
			if bundle != nil && bundle.destroyed {
				return
			}
			if ctx.Err() != nil || !a.bundleIsActive(bundle) || a.proj != proj {
				return
			}
			a.rootsVersion.Update(func(v int) int { return v + 1 })
		})
	})
}

// pollExternal watches open files for changes made outside the
// editor. Remote SSH uses a gentler 5s cadence to reduce SFTP channel contention.
func (a *App) pollExternal(ctx context.Context, bufs *buffers.Manager, bundle *projectBundle, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.pollExternalRound(ctx, bufs, bundle, false)
		}
	}
}

// pollExternalOnce is one synchronous round (used directly by tests).
func (a *App) pollExternalOnce(bufs *buffers.Manager, bundle *projectBundle) {
	a.pollExternalRound(context.Background(), bufs, bundle, true)
}

// Parked bundles return before any Stat/Read, so a paused SSH connection is not touched every 2s.
func (a *App) pollExternalRound(ctx context.Context, bufs *buffers.Manager, bundle *projectBundle, onUI bool) {
	if bufs == nil || ctx.Err() != nil {
		return
	}
	if bundle != nil && !onUI && !bundle.active.Load() {
		return // parked bundle: avoid waking the UI thread every poll tick
	}
	active := false
	if post := a.uiPost(); post != nil {
		activeCh := make(chan bool, 1)
		a.postRun(func() {
			isActive := a.bundleIsActive(bundle)
			if isActive {
				a.syncWatchesProbeAsync()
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
	} else if onUI {
		active = a.bundleIsActive(bundle)
		if active {
			a.syncWatches()
		}
	} else {
		// Background poller before a window posts its UI callback: skip
		// mutating signals off the UI thread and retry next tick.
		return
	}
	if !active {
		return // parked bundle: zero SFTP/disk traffic this round
	}
	for _, d := range bufs.Docs() {
		if ctx.Err() != nil {
			return
		}
		if d.External() {
			continue // read-only outside-project docs are never polled
		}
		snap, changed := bufs.FetchExternalCtx(ctx, d)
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
				a.bumpDocSaveRev(doc)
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
