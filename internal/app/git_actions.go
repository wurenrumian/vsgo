package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"vsgo/internal/bg"
	"vsgo/internal/gitsvc"
	"vsgo/internal/transport"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// gitStageRel stages (or unstages) one path (the per-row SCM actions).
func (a *App) gitStageRel(rel string, stage bool) {
	if a.gitWriteBlocked() {
		return
	}
	if rel == "" || a.git == nil {
		a.toastMsg("Select a file in Source Control first.")
		return
	}
	git := a.git
	bundle := a.activeBundle
	ctx := a.gitCtx()
	bg.Go(func() {
		var err error
		if stage {
			err = git.Stage(ctx, rel)
		} else {
			err = git.Unstage(ctx, rel)
		}
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			if err != nil {
				a.toastError("git: " + err.Error())
				return
			}
			a.refreshGitSoon()
		})
	})
}

// gitDiscardRel discards one path's worktree changes (the per-row
// SCM action); an untracked file is deleted instead, after
// confirmation.
func (a *App) gitDiscardRel(rel string) {
	if a.gitWriteBlocked() {
		return
	}
	if rel == "" || a.git == nil {
		a.toastMsg("Select a file in Source Control first.")
		return
	}
	st := a.gitState.status.Peek()
	fs, ok := st.Files[rel]
	if ok && fs.Untracked {
		if !confirmAction(a, fmt.Sprintf("Delete untracked file %s?", rel), "Delete") {
			return
		}
		t := a.proj.T
		bundle := a.activeBundle
		bg.Go(func() {
			err := t.Remove(rel)
			a.postRun(func() {
				if !a.bundleIsActive(bundle) {
					return
				}
				if err != nil {
					a.toastError("delete: " + err.Error())
					return
				}
				a.gitState.sel.Set("")
				a.refreshGitSoon()
			})
		})
		return
	}
	if !confirmAction(a, fmt.Sprintf("Discard changes to %s?", rel), "Discard") {
		return
	}
	git := a.git
	bundle := a.activeBundle
	ctx := a.gitCtx()
	bg.Go(func() {
		err := git.Discard(ctx, rel)
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			if err != nil {
				a.toastError("git: " + err.Error())
				return
			}
			a.refreshGitSoon()
		})
	})
}

// gitCommitMessage commits the index with the Source Control message.
func (a *App) gitCommitMessage() {
	if a.gitWriteBlocked() {
		return
	}
	msg := strings.TrimSpace(a.gitState.msg.Peek())
	if msg == "" {
		a.toastMsg("Enter a commit message first.")
		return
	}
	if a.git == nil {
		return
	}
	git := a.git
	bundle := a.activeBundle
	ctx := a.gitCtx()
	bg.Go(func() {
		err := git.Commit(ctx, msg)
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			if err != nil {
				a.toastError("commit: " + err.Error())
				return
			}
			a.gitState.msg.Set("")
			a.refreshGit()
			a.refreshCommits()
			a.toastMsg("Committed")
		})
	})
}

// gitErrorText turns an operation error into a status-bar hint, naming
// the two configuration states gitsvc reports as sentinels.
func gitErrorText(err error) string {
	switch {
	case errors.Is(err, gitsvc.ErrNoRemote):
		return "git: no remote configured"
	case errors.Is(err, gitsvc.ErrNoUpstream):
		return "git: the current branch has no upstream"
	}
	return "git: " + err.Error()
}

// gitOp runs one mutating git operation off the UI thread: busy names
// it (the SCM branch buttons disable and show it), then git status and
// the commit list refresh. Errors surface as toasts; nothing panics
// when the repository is gone.
func (a *App) gitOp(busy string, fn func(context.Context, *gitsvc.Service) error, done func()) {
	if a.gitWriteBlocked() {
		return
	}
	if a.git == nil {
		return
	}
	if a.gitState.busy.Peek() != "" {
		return
	}
	a.gitState.busy.Set(busy)
	git := a.git
	bundle := a.activeBundle
	ctx := a.gitCtx()
	var cancel context.CancelFunc
	switch busy {
	case "Fetching", "Pulling", "Pushing":
		ctx, cancel = a.gitNetworkCtx()
	}
	bg.Go(func() {
		err := fn(ctx, git)
		if cancel != nil {
			cancel()
		}
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			a.gitState.busy.Set("")
			if err != nil {
				a.toastError(gitErrorText(err))
				return
			}
			a.refreshGit()
			a.refreshCommits()
			if a.gitState.branchPanel.Peek() {
				a.loadBranches()
			}
			if done != nil {
				done()
			}
		})
	})
}

func (a *App) gitFetch() {
	a.gitOp("Fetching", func(ctx context.Context, git *gitsvc.Service) error {
		return git.Fetch(ctx)
	}, nil)
}

func (a *App) gitPull() {
	a.gitOp("Pulling", func(ctx context.Context, git *gitsvc.Service) error {
		return git.Pull(ctx)
	}, func() {
		// Pull moves the worktree: cached listings and open diffs are stale.
		a.invalidateTree()
	})
}

func (a *App) gitPush() {
	a.gitOp("Pushing", func(ctx context.Context, git *gitsvc.Service) error {
		return git.Push(ctx)
	}, nil)
}

func (a *App) gitCheckout(branch string) {
	if branch == "" {
		return
	}
	a.gitOp("Switching", func(ctx context.Context, git *gitsvc.Service) error {
		return git.Checkout(ctx, branch)
	}, func() {
		a.gitState.branchPanel.Set(false)
		a.invalidateTree()
		a.toastMsg("Switched to " + branch)
	})
}

// gitStageAll stages every change under the project root (the SCM
// Changes header "+" action). Trust-gated and busy-guarded by gitOp,
// which also supplies the cancellable project ctx.
func (a *App) gitStageAll() {
	a.gitOp("Staging all", func(ctx context.Context, git *gitsvc.Service) error {
		return git.StageAll(ctx)
	}, nil)
}

// gitUnstageAll unstages every staged change (the SCM Staged header
// "−" action), with the same gating/ctx as gitStageAll.
func (a *App) gitUnstageAll() {
	a.gitOp("Unstaging all", func(ctx context.Context, git *gitsvc.Service) error {
		return git.UnstageAll(ctx)
	}, nil)
}

// gitStash stashes tracked changes (git.stash). Untracked files are
// deliberately left alone (the gitsvc ruling): there is no
// --include-untracked option and no message prompt.
func (a *App) gitStash() {
	a.gitStashOp("Stashing", func(ctx context.Context, git *gitsvc.Service) error {
		return git.StashPush(ctx)
	})
}

// gitStashApply/Pop/Drop run the picked stash entry's action.
func (a *App) gitStashApply(e gitsvc.StashEntry) {
	a.gitStashOp("Applying stash", func(ctx context.Context, git *gitsvc.Service) error {
		return git.StashApply(ctx, e.Ref)
	})
}

func (a *App) gitStashPop(e gitsvc.StashEntry) {
	a.gitStashOp("Popping stash", func(ctx context.Context, git *gitsvc.Service) error {
		return git.StashPop(ctx, e.Ref)
	})
}

func (a *App) gitStashDrop(e gitsvc.StashEntry) {
	a.gitStashOp("Dropping stash", func(ctx context.Context, git *gitsvc.Service) error {
		return git.StashDrop(ctx, e.Ref)
	})
}

// gitStashOp runs one mutating stash operation off the UI thread,
// in gitOp's shape but on the project-lifecycle ctx (gitCtx):
// busy names it, success refreshes git status soon, failure is a
// rate-limited toast carrying gitErrorText's first line.
func (a *App) gitStashOp(busy string, fn func(context.Context, *gitsvc.Service) error) {
	if a.gitWriteBlocked() {
		return
	}
	if a.git == nil || a.gitState.busy.Peek() != "" {
		return
	}
	a.gitState.busy.Set(busy)
	git := a.git
	bundle := a.activeBundle
	ctx := a.gitCtx()
	bg.Go(func() {
		err := fn(ctx, git)
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			a.gitState.busy.Set("")
			if err != nil {
				msg := gitErrorText(err)
				if i := strings.IndexByte(msg, '\n'); i >= 0 {
					msg = msg[:i]
				}
				a.toastRateLimited(msg)
				return
			}
			a.refreshGitSoon()
		})
	})
}

// gitStashPick lists the stashes in the background and opens the
// entry picker for act; an empty stash toasts "No stashes" (the
// chosen presentation for apply/pop/drop with nothing to pick).
// The picker callback re-checks that its bundle is still active,
// like every other git completion.
func (a *App) gitStashPick(act func(gitsvc.StashEntry)) {
	if a.git == nil {
		return
	}
	git := a.git
	bundle := a.activeBundle
	ctx := a.gitCtx()
	bg.Go(func() {
		entries, err := git.StashList(ctx)
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			if err != nil {
				a.toastError(gitErrorText(err))
				return
			}
			if len(entries) == 0 {
				a.toastMsg("No stashes")
				return
			}
			a.openStashPicker(entries, act)
		})
	})
}

// toggleBranchPanel opens (loading the list) or closes the inline
// branch picker under the SCM branch row.
func (a *App) toggleBranchPanel() {
	if a.gitState.branchPanel.Peek() {
		a.gitState.branchPanel.Set(false)
		return
	}
	a.gitState.branchPanel.Set(true)
	a.gitState.branchSel.Set("")
	a.loadBranches()
}

// loadBranches reloads the branch list for the inline branch panel.
func (a *App) loadBranches() {
	if a.git == nil {
		return
	}
	git := a.git
	bundle := a.activeBundle
	ctx := a.gitCtx()
	bg.Go(func() {
		bs, err := git.Branches(ctx)
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			if err != nil {
				a.toastError("branches: " + err.Error())
				a.gitState.branchPanel.Set(false)
				return
			}
			a.gitState.branches.Set(bs)
		})
	})
}

// gitCtx is the context for background git subprocesses: the
// project lifecycle ctx (cancelled on project switch/teardown),
// so a status refresh in flight at teardown is killed instead of
// outliving its project — with Background it kept writing .git
// (index refresh) after the app had moved on, which also raced
// test TempDir cleanup on macOS CI. Falls back to Background
// when no project ctx exists yet (pre-open calls).
func (a *App) gitCtx() context.Context {
	if a.lspCtx != nil {
		return a.lspCtx
	}
	return context.Background()
}

// gitNetworkCtx bounds one fetch/pull/push to 60s on top of the
// project ctx: a hung network git otherwise holds gitsvc's cmd lock
// forever, deadlocking every later git op. Project close cancels
// it sooner via gitCtx.
func (a *App) gitNetworkCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(a.gitCtx(), 60*time.Second)
}

// refreshGit re-reads git status in the background and publishes it.
// On a remote project a failed status whose transport probe also fails
// is treated as a lost connection (the gitState.timer path is the periodic
// heartbeat the state machine listens to); the previous state must have
// been connected so a not-a-repo folder is not mistaken for a drop.
// refreshGit re-reads git status in the background and publishes it.
// On a remote project a failed status whose transport probe also fails
// is treated as a lost connection (the gitState.timer path is the periodic
// heartbeat the state machine listens to); the previous state must have
// been connected so a not-a-repo folder is not mistaken for a drop.
func (a *App) refreshGit() {
	if a.git == nil {
		return
	}
	bundle := a.activeBundle
	missingOnly := false
	if bundle != nil && bundle.attachMissingOnly {
		missingOnly = true
		bundle.attachMissingOnly = false
	}
	git := a.git
	ctx := a.gitCtx()
	var t transport.Transport
	if a.proj != nil {
		t = a.proj.T
	}
	bg.Go(func() {
		st := git.Refresh(ctx)
		lost := false
		if (st.NotRepo || st.Err != nil) && t != nil {
			if _, err := t.Stat("."); err != nil {
				lost = true
			}
		}
		// HEAD version for the DiffBase cache (remote only): one
		// rev-parse per refresh. The completion below invalidates
		// cached bases when HEAD moved — this is the invalidation
		// point for commits (ours reach refreshGit via
		// refreshGitSoon after stage/commit ops) and external moves.
		rev, revOk, checkRev := "", false, false
		if bundle != nil && t != nil {
			if _, isLocal := t.(*transport.Local); !isLocal {
				checkRev = true
				rev, revOk = git.HeadRev(ctx)
			}
		}
		if ctx.Err() != nil {
			return // project switched/torn down mid-refresh: publish nothing
		}
		a.postRun(func() {
			if bundle != nil && bundle.destroyed {
				return
			}
			if !a.bundleIsActive(bundle) {
				return
			}
			if lost && a.remoteHost.Peek() != "" && a.remoteState.Peek() == remoteStateConnected {
				// Detected loss only: this entry (not the manual
				// remoteDisconnect) starts the automatic reconnect
				// chain for passwordless profiles.
				a.noteRemoteConnectionLost(bundle)
			}
			if st.Err != nil {
				return // transient refresh failure: keep previous status intact
			}
			a.gitState.status.Set(st)
			if sel := a.gitState.sel.Peek(); sel != "" {
				a.loadFileHunks(sel)
			}
			if checkRev && bundle != nil {
				bundle.setBaseHeadRev(rev, revOk)
			}
			// bufs is nil after Close Remote / project teardown;
			// this completion may land after that (found by the
			// macOS CI run of TestCloseRemoteReturnsToWelcome).
			if a.bufs != nil {
				for _, d := range a.bufs.Docs() {
					if missingOnly && d.State != nil && d.State.DiffBase != nil {
						continue
					}
					a.attachBaseAsync(d)
				}
			}
		})
	})
}

func (a *App) refreshGitSoon() {
	if a.gitState.timer != nil {
		a.gitState.timer.Stop()
	}
	bundle := a.activeBundle
	a.gitState.timer = bg.AfterFunc(300*time.Millisecond, func() {
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			a.refreshGit()
		})
	})
}

// remoteBaseEntry is one cached HEAD text. ok=false means HEAD has
// no such path (untracked/new file) at rev — a real cache hit, not
// a fabricated empty base.
type remoteBaseEntry struct {
	rev  string
	text string
	ok   bool
}

// defaultRemoteBaseSyncBudget bounds the synchronous remote
// BaseText attempt on a cache miss (T-0074). Measurement basis
// (report, batch25 W2): local `git show` measured 38ms avg and
// `git rev-parse` 36.6ms on this workstation; a remote BaseText is
// one exec session + the remote git show, i.e. one network RTT
// plus the same git cost. 250ms covers LAN/VPN RTTs with margin
// while capping the worst UI stall per episode (after one
// timeout the bundle stops attempting sync until a prewarm
// succeeds — see baseSyncSlow).
const defaultRemoteBaseSyncBudget = 250 * time.Millisecond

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

// setBaseHeadRev records the HEAD rev the cache is keyed by. A rev
// change (commit, checkout, external move seen by refreshGit)
// invalidates every entry and re-arms bounded sync. known=false
// (no repo HEAD / dead transport) clears trust in existing entries.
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

// cachedBase returns a HEAD-versioned cache hit. Entries are only
// trusted when the bundle's HEAD rev is known and the entry was
// stored under that same rev.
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

func (b *projectBundle) storeBase(rel, text string, ok bool) {
	b.baseMu.Lock()
	defer b.baseMu.Unlock()
	if !b.baseRevKnown {
		return
	}
	if b.baseCache == nil {
		b.baseCache = map[string]remoteBaseEntry{}
	}
	b.baseCache[rel] = remoteBaseEntry{rev: b.baseHeadRev, text: text, ok: ok}
}

func (b *projectBundle) baseRevIsKnown() bool {
	b.baseMu.Lock()
	defer b.baseMu.Unlock()
	return b.baseRevKnown
}

// gitState is the Source Control (git view) state (T-0064①): repo
// status, change/branch/commit selections, the commit summary card
// and standalone commit diff, per-file hunks, the commit-message
// input, the HEAD-diff view rel, the Blame panel (including its
// trailing-inlay mirror), and the stash picker's rows/action. The
// gitsvc.Service itself stays App.git; this holds only UI state.
// Conflict groups are not stored: gitview.go derives them from
// status on every render.
type gitState struct {
	status      *ui.Signal[*gitsvc.Status]
	sel         *ui.Signal[string]
	busy        *ui.Signal[string]
	branches    *ui.Signal[[]gitsvc.Branch]
	branchPanel *ui.Signal[bool]
	branchSel   *ui.Signal[string]
	commits     *ui.Signal[[]gitsvc.LogCommit]
	commitSel   *ui.Signal[string]
	commitStat  *ui.Signal[string]
	// commitStatProject is the projectKey the open commitStat card
	// belongs to ("" = none); commitStatGen invalidates an in-flight
	// showCommitStat fetch when the card is closed, the activity
	// view leaves git, or the project switches. UI-thread only.
	commitStatProject string
	commitStatGen     int
	commitFiles       *ui.Signal[[]gitsvc.CommitFile]
	commitDiff        *ui.Signal[string]
	// hunks is the selected SCM file's unstaged hunks (nil/empty
	// hides the Hunks section).
	hunks *ui.Signal[[]gitsvc.Hunk]
	// msg is the Source Control commit-message input.
	msg *ui.Signal[string]
	// timer is the periodic git-status refresh heartbeat.
	timer *bg.Timer
	// diffRel is the rel shown in the HEAD DiffView ("" = closed).
	diffRel *ui.Signal[string]
	// Blame panel: visibility, the file whose committed lines are
	// shown, its blame rows (nil while loading or on error), the
	// fetch error text ("" = none), whether the file had unsaved
	// changes when blame ran, and the list selection.
	blameOpen  *ui.Signal[bool]
	blameRel   *ui.Signal[string]
	blameLines *ui.Signal[[]gitsvc.BlameLine]
	blameErr   *ui.Signal[string]
	blameDirty *ui.Signal[bool]
	blameSel   *ui.Signal[string]
	// Blame trailing inlays (T-0063): the rel they were set on and a
	// mirror of the last SetInlays argument. The framework's State
	// exposes no inlay getter, so lifecycle decisions (edit-clear,
	// panel-close clear) and tests read this mirror; the State copy
	// itself rides the Doc, so it survives a bundle park.
	blameInlayRel string
	blameInlays   []editor.Inlay
	// blameGen invalidates an in-flight blame fetch when a newer
	// blameFile supersedes it (UI-thread only), so a slower older
	// response can never overwrite the newer target's rows.
	blameGen int
	// dirtyDirs cache (dirty-dir index): dir -> highest-priority
	// badge byte for the status snapshot dirtySt, built once per
	// snapshot so Explorer rows are O(1) lookups instead of a scan
	// of every dirty file per row.
	dirtySt   *gitsvc.Status
	dirtyDirs map[string]byte
	// Stash picker ("stash" mode): rows and entries in
	// `git stash list` order, plus the action the chosen entry runs.
	stashItems   []pickItem
	stashEntries []gitsvc.StashEntry
	stashPick    func(gitsvc.StashEntry)
}
