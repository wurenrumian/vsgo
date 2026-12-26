package app

import (
	"context"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/bg"
	"vsgo/internal/buffers"
	"vsgo/internal/gitsvc"
	"vsgo/internal/transport"
)

// remoteBaseEntry is one cached HEAD text. ok=false means HEAD has
// no such path (untracked/new file) at rev — a real cache hit, not a miss.
type remoteBaseEntry struct {
	rev  string
	text string
	ok   bool
}

// defaultRemoteBaseSyncBudget is 0 so remote opens never block the UI
// thread waiting for `git show` (cache misses go straight to async;
// tests may set remoteBaseBudget > 0 to exercise the bounded-sync path).
const defaultRemoteBaseSyncBudget = 0

func (a *App) remoteBaseSyncBudget() time.Duration {
	if a.remoteBaseBudget > 0 {
		return a.remoteBaseBudget
	}
	return defaultRemoteBaseSyncBudget
}

func (b *projectBundle) resetBaseCache() {
	b.baseMu.Lock()
	b.baseCache = nil
	b.baseHeadRev = ""
	b.baseRevKnown = false
	b.baseMu.Unlock()
	b.baseSyncSlow.Store(false)
}

// setBaseHeadRev records the HEAD rev the cache is keyed by.
func (b *projectBundle) setBaseHeadRev(rev string, known bool) {
	b.baseMu.Lock()
	defer b.baseMu.Unlock()
	if known {
		if b.baseRevKnown && b.baseHeadRev == rev {
			return
		}
		b.baseHeadRev = rev
		b.baseRevKnown = true
		b.baseCache = nil
	} else {
		if !b.baseRevKnown {
			return
		}
		b.baseHeadRev = ""
		b.baseRevKnown = false
		b.baseCache = nil
	}
	b.baseSyncSlow.Store(false)
}

// cachedBase returns a HEAD-versioned cache hit.
func (b *projectBundle) cachedBase(rel string) (string, bool, bool) {
	b.baseMu.Lock()
	defer b.baseMu.Unlock()
	if !b.baseRevKnown {
		return "", false, false
	}
	e, ok := b.baseCache[rel]
	if !ok || e.rev != b.baseHeadRev {
		return "", false, false
	}
	return e.text, e.ok, true
}

// baseRev snapshots the rev a fetch is about to read, so a landing
// after HEAD moved is not stored under the new rev.
func (b *projectBundle) baseRev() (string, bool) {
	b.baseMu.Lock()
	defer b.baseMu.Unlock()
	return b.baseHeadRev, b.baseRevKnown
}

// maxBaseCacheEntries/maxBaseCacheBytes bound the per-bundle HEAD-text
// cache: big repos opening many files must not pin every old file body.
const (
	maxBaseCacheEntries = 64
	maxBaseCacheBytes   = 16 << 20
)

func (b *projectBundle) storeBaseAt(rel, text string, ok bool, rev string, known bool) {
	if len(text) > maxBaseCacheBytes {
		return // one entry over budget: never cache it
	}
	b.baseMu.Lock()
	defer b.baseMu.Unlock()
	if !known || !b.baseRevKnown || b.baseHeadRev != rev {
		return
	}
	if b.baseCache == nil {
		b.baseCache = map[string]remoteBaseEntry{}
	}
	b.baseCache[rel] = remoteBaseEntry{rev: rev, text: text, ok: ok}
	if len(b.baseCache) > maxBaseCacheEntries || baseCacheBytes(b.baseCache) > maxBaseCacheBytes {
		for k := range b.baseCache {
			if k == rel {
				continue
			}
			delete(b.baseCache, k)
			if len(b.baseCache) <= maxBaseCacheEntries && baseCacheBytes(b.baseCache) <= maxBaseCacheBytes {
				break
			}
		}
	}
}

func baseCacheBytes(cache map[string]remoteBaseEntry) int {
	n := 0
	for _, e := range cache {
		n += len(e.text)
	}
	return n
}

type gitState struct {
	status             *ui.Signal[*gitsvc.Status]
	loading            *ui.Signal[bool]
	sel                *ui.Signal[string]
	busy               *ui.Signal[string]
	branches           *ui.Signal[[]gitsvc.Branch]
	branchPanel        *ui.Signal[bool]
	branchSel          *ui.Signal[string]
	commits            *ui.Signal[[]gitsvc.LogCommit]
	commitMemo         *ui.Memo[commitListModel]
	commitsLimit       int
	commitsHasMore     *ui.Signal[bool]
	commitSel          *ui.Signal[string]
	commitStat         *ui.Signal[string]
	commitStatLoading  *ui.Signal[bool]
	commitStatProject  string
	commitStatHash     string
	commitStatCancel   context.CancelFunc
	commitStatGen      bg.Gen
	refreshGen         bg.Gen
	refreshCancel      context.CancelFunc
	branchesGen        bg.Gen
	commitsGen         bg.Gen
	hunksGen           bg.Gen
	hunksCancel        context.CancelFunc
	hunksRel           string
	commitFiles        *ui.Signal[[]gitsvc.CommitFile]
	commitNumstat      *ui.Signal[map[string]gitsvc.DiffStat]
	stagedNumstat      *ui.Signal[map[string]gitsvc.DiffStat]
	unstagedNumstat    *ui.Signal[map[string]gitsvc.DiffStat]
	submodules         *ui.Signal[[]gitsvc.Submodule]
	submoduleSel       *ui.Signal[string]
	submodulesBundle   *projectBundle
	submodulesGen      bg.Gen
	worktrees          *ui.Signal[[]gitsvc.Worktree]
	worktreeSel        *ui.Signal[string]
	worktreesBundle    *projectBundle
	worktreesGen       bg.Gen
	commitDiff         *ui.Signal[string]
	hunks              *ui.Signal[[]gitsvc.Hunk]
	msg                *ui.Signal[string]
	msgEl              ui.Element
	amend              *ui.Signal[bool]
	timer              *bg.Timer
	diffRel            *ui.Signal[string]
	blameOpen          *ui.Signal[bool]
	blameRel           *ui.Signal[string]
	blameLines         *ui.Signal[[]gitsvc.BlameLine]
	blameErr           *ui.Signal[string]
	blameDirty         *ui.Signal[bool]
	blameSel           *ui.Signal[string]
	blameInlayRel      string
	blameInlays        []editor.Inlay
	blameGen           bg.Gen
	dirtySt            *gitsvc.Status
	dirtyDirs          map[string]byte
	stashItems         []pickItem
	stashEntries       []gitsvc.StashEntry
	stashPick          func(gitsvc.StashEntry)
	graphCommits       *ui.Signal[[]gitsvc.LogCommit]
	graphHasMore       *ui.Signal[bool]
	graphLoading       *ui.Signal[bool]
	graphAllBranches   *ui.Signal[bool]
	graphQuery         *ui.Signal[string]
	graphSel           *ui.Signal[string]
	graphDetail        *ui.Signal[string]
	graphDetailFiles   *ui.Signal[[]gitsvc.CommitFile]
	graphDetailNumstat *ui.Signal[map[string]gitsvc.DiffStat]
	graphDetailLoading *ui.Signal[bool]
	graphDetailCancel  context.CancelFunc
	graphDetailErr     *ui.Signal[string]
	graphErr           *ui.Signal[string]
	graphSourceMemo    *ui.Memo[commitListModel]
	graphMemo          *ui.Memo[commitListModel]
	graphLimit         int
	graphLoaded        bool
	graphStale         bool
	graphHead          string
	graphBranch        string
	graphAhead         int
	graphBehind        int
	graphStatusKnown   bool
	graphGen           bg.Gen
	graphDetailGen     bg.Gen
}

// sessionOpenFiles returns the persisted open-file list for a
// session key (the files restoreSession is about to open).
func (a *App) sessionOpenFiles(key string) []string {
	ses, ok := a.settings.Sessions[key]
	if !ok {
		return nil
	}
	return append([]string(nil), ses.OpenFiles...)
}

// prewarmBundleBase fetches HEAD (rev + per-file BaseText) for rels
// into b's cache off the UI thread, then installs into the docs
func (a *App) prewarmBundleBase(b *projectBundle, rels []string) {
	if b == nil || b.destroyed || b.git == nil || b.ctx == nil || len(rels) == 0 {
		return
	}
	seen := map[string]bool{}
	uniq := make([]string, 0, len(rels))
	for _, rel := range rels {
		if rel == "" || seen[rel] {
			continue
		}
		seen[rel] = true
		uniq = append(uniq, rel)
	}
	if len(uniq) == 0 {
		return
	}
	gen := b.baseGen.Load()
	git, ctx := b.git, b.ctx
	bg.Go(func() {
		rev, revOk := git.HeadRev(ctx)
		if ctx.Err() != nil {
			return
		}
		if b.baseGen.Load() == gen {
			b.setBaseHeadRev(rev, revOk)
		}
		type fetched struct {
			rel, text string
			ok        bool
		}
		var out []fetched
		for _, rel := range uniq {
			if ctx.Err() != nil {
				return
			}
			text, ok := git.BaseText(ctx, rel)
			if revOk && b.baseGen.Load() == gen {
				b.storeBaseAt(rel, text, ok, rev, true)
			}
			out = append(out, fetched{rel, text, ok})
		}
		if revOk && b.baseGen.Load() == gen {
			b.baseSyncSlow.Store(false)
		}
		a.postRun(func() {
			if b.destroyed || b.baseGen.Load() != gen || b.bufs == nil {
				return
			}
			for _, f := range out {
				d, ok := b.bufs.Get(f.rel)
				if !ok || d.State == nil {
					continue
				}
				a.applyDiffBase(d, f.text, f.ok)
			}
		})
	})
}

// baseFlightKey identifies one in-flight async DiffBase fetch:
// bundle + rel + generation, so a superseded generation never
type baseFlightKey struct {
	bundle *projectBundle
	rel    string
	gen    int32
}

func (a *App) claimBaseFlight(k baseFlightKey) bool {
	a.baseFlightMu.Lock()
	defer a.baseFlightMu.Unlock()
	if a.baseInFlight == nil {
		a.baseInFlight = map[baseFlightKey]bool{}
	}
	if a.baseInFlight[k] {
		return false
	}
	a.baseInFlight[k] = true
	return true
}

func (a *App) releaseBaseFlight(k baseFlightKey) {
	a.baseFlightMu.Lock()
	delete(a.baseInFlight, k)
	a.baseFlightMu.Unlock()
}

// applyDiffBase installs (or clears) d's git base on every view.
func (a *App) applyDiffBase(d *buffers.Doc, base string, ok bool) {
	if d == nil || d.State == nil {
		return
	}
	var baseBuf *editor.Buffer
	a.forEachEditorState(d, func(st *editor.State) {
		if !ok {
			if st.DiffBase != nil {
				st.DiffBase = nil
				st.Refresh()
			}
			return
		}
		if st.DiffBase != nil && st.DiffBase.String() == base {
			return
		}
		if baseBuf == nil {
			baseBuf = editor.NewBuffer(base)
			baseBuf.SetLanguage(buffers.SyntaxLanguageFor(d.Rel))
		}
		st.DiffBase = baseBuf
		st.Refresh()
	})
}

// baseInstaller builds the generation-guarded DiffBase install for d.
func (a *App) baseInstaller(bundle *projectBundle, gen int32, d *buffers.Doc) func(string, bool) {
	return func(base string, ok bool) {
		if bundle != nil && (bundle.destroyed || bundle.baseGen.Load() != gen) {
			return
		}
		if d == nil || d.State == nil {
			return
		}
		a.applyDiffBase(d, base, ok)
	}
}

// attachBase fetches the HEAD text for a doc and installs it as DiffBase.
// Batch refreshes (refreshGit after every save, N open tabs) must NOT
func (a *App) attachBase(d *buffers.Doc) {
	if d == nil || d.State == nil || d.External() || d.Untitled() || d.Truncated {
		return // no git base outside the project
	}
	bundle := a.activeBundle
	git := a.git
	if git == nil {
		return
	}
	ctx := a.gitCtx()
	var gen int32
	if bundle != nil {
		gen = bundle.baseGen.Load()
	}
	install := a.baseInstaller(bundle, gen, d)
	if bundle != nil {
		if text, ok, hit := bundle.cachedBase(d.Rel); hit {
			install(text, ok)
			return
		}
	}
	var t transport.Transport
	if bundle != nil {
		t = bundle.t
	}
	if t == nil && a.proj != nil {
		t = a.proj.T
	}
	if _, isLocal := t.(*transport.Local); isLocal {
		rev, revKnown := "", false
		if bundle != nil {
			rev, revKnown = bundle.baseRev()
		}
		text, ok := git.BaseText(ctx, d.Rel)
		if bundle != nil {
			bundle.storeBaseAt(d.Rel, text, ok, rev, revKnown)
		}
		install(text, ok)
		return
	}
	if budget := a.remoteBaseSyncBudget(); budget > 0 && bundle != nil && !bundle.baseSyncSlow.Load() {
		rev, revKnown := bundle.baseRev()
		cctx, cancel := context.WithTimeout(ctx, budget)
		text, ok := git.BaseText(cctx, d.Rel)
		timedOut := cctx.Err() != nil
		cancel()
		if !timedOut {
			bundle.storeBaseAt(d.Rel, text, ok, rev, revKnown)
			install(text, ok)
			return
		}
		bundle.baseSyncSlow.Store(true)
	}
	a.attachBaseAsync(d)
}

// attachBaseAsync is the refreshGit batch path: a cache hit installs
func (a *App) attachBaseAsync(d *buffers.Doc) {
	if d == nil || d.State == nil || d.External() || d.Untitled() || d.Truncated {
		return
	}
	bundle := a.activeBundle
	git := a.git
	if git == nil {
		return
	}
	ctx := a.gitCtx()
	var gen int32
	if bundle != nil {
		gen = bundle.baseGen.Load()
		if text, ok, hit := bundle.cachedBase(d.Rel); hit {
			a.baseInstaller(bundle, gen, d)(text, ok)
			return
		}
	}
	flight := baseFlightKey{bundle: bundle, rel: d.Rel, gen: gen}
	if !a.claimBaseFlight(flight) {
		return
	}
	install := a.baseInstaller(bundle, gen, d)
	rel := d.Rel
	rev, revKnown := "", false
	if bundle != nil {
		rev, revKnown = bundle.baseRev()
	}
	bg.Go(func() {
		defer a.releaseBaseFlight(flight)
		base, ok := git.BaseText(ctx, rel)
		if bundle != nil && bundle.baseGen.Load() == gen {
			bundle.storeBaseAt(rel, base, ok, rev, revKnown)
		}
		a.postRun(func() {
			if bundle != nil && (bundle.destroyed || bundle.baseGen.Load() != gen) {
				return
			}
			if !a.bundleIsActive(bundle) {
				return
			}
			mgr := a.bufs
			if bundle != nil && bundle.bufs != nil {
				mgr = bundle.bufs
			}
			if mgr != nil {
				if cur, open := mgr.Get(rel); !open || cur != d {
					return
				}
			}
			install(base, ok)
		})
	})
}
