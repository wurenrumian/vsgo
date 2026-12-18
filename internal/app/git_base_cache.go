package app

import (
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/bg"
	"vsgo/internal/gitsvc"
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
	commitStatProject  string
	commitStatGen      bg.Gen
	refreshGen         bg.Gen
	branchesGen        bg.Gen
	commitsGen         bg.Gen
	hunksGen           bg.Gen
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
	graphMemo          *ui.Memo[commitListModel]
	graphLimit         int
	graphGen           bg.Gen
	graphDetailGen     bg.Gen
}
