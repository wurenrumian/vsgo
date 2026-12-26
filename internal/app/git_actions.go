package app

import (
	"context"
	"errors"
	"strings"
	"time"
	"vsgo/internal/bg"
	"vsgo/internal/gitsvc"
	"vsgo/internal/locales"
	"vsgo/internal/transport"
)

// gitStageActiveFile stages or unstages the active project document.
func (a *App) gitStageActiveFile(stage bool) {
	if a.gitWriteBlocked() {
		return
	}
	d := a.activeDoc()
	if d == nil || d.Rel == "" || d.Untitled() || d.External() {
		a.toastMsg(locales.ToastGitSelectFileFirst())
		return
	}
	a.gitStageRel(d.Rel, stage)
}

// gitFocusCommit reveals the Source Control sidebar and moves keyboard
// focus to the commit message field (next frame if the panel just mounted).
func (a *App) gitFocusCommit() {
	a.revealActivity("git")
	if a.gitState.msgEl.Valid() {
		a.gitState.msgEl.Focus()
		return
	}
	a.postRun(func() {
		if a.gitState.msgEl.Valid() {
			a.gitState.msgEl.Focus()
		}
	})
}

// gitStageRel stages (or unstages) one path (the per-row SCM actions).
func (a *App) gitStageRel(rel string, stage bool) {
	if a.gitWriteBlocked() {
		return
	}
	if rel == "" || a.git == nil {
		a.toastMsg(locales.ToastGitSelectFileFirst())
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
				a.toastError(locales.ToastGitError(err.Error()))
				return
			}
			a.refreshGitSoon()
		})
	})
}

// gitDiscardRel discards one path's worktree changes (the per-row
// SCM action); an untracked file is deleted instead, after
func (a *App) gitDiscardRel(rel string) {
	if a.gitWriteBlocked() {
		return
	}
	if rel == "" || a.git == nil {
		a.toastMsg(locales.ToastGitSelectFileFirst())
		return
	}
	st := a.gitState.status.Peek()
	fs, ok := st.Files[rel]
	if ok && fs.Untracked {
		if !confirmAction(a, locales.DialogDeleteUntrackedFile(rel), locales.DialogDelete()) {
			return
		}
		t := a.proj.T
		bundle := a.activeBundle
		ctx := a.gitCtx()
		bg.Go(func() {
			err := t.Remove(ctx, rel)
			a.postRun(func() {
				if !a.bundleIsActive(bundle) {
					return
				}
				if err != nil {
					a.toastError(locales.ToastDeleteError(err.Error()))
					return
				}
				if a.bufs != nil {
					if _, open := a.bufs.Get(rel); open {
						a.closeDocNoConfirm(rel)
					}
				}
				a.gitState.sel.Set("")
				a.pruneMRU(rel)
				a.invalidateTree()
				a.refreshGitSoon()
			})
		})
		return
	}
	if !confirmAction(a, locales.DialogDiscardChanges(rel), locales.DialogDiscard()) {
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
				a.toastError(locales.ToastGitError(err.Error()))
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
		a.toastMsg(locales.ToastGitEnterCommitMessage())
		return
	}
	if a.git == nil {
		return
	}
	amend := a.gitState.amend != nil && a.gitState.amend.Peek()
	stageAllFirst := false
	if !amend {
		if st := a.gitState.status.Peek(); st != nil && !st.NotRepo {
			staged, unstaged := 0, 0
			for _, f := range st.Files {
				if f.Staged != ' ' && f.Staged != '.' && f.Staged != 0 {
					staged++
				}
				if f.Untracked || (f.Worktree != ' ' && f.Worktree != '.' && f.Worktree != 0) {
					unstaged++
				}
			}
			if staged == 0 {
				if unstaged == 0 {
					a.toastMsg(locales.ToastGitNothingToCommit())
					return
				}
				if !confirmAction(a, locales.DialogStageAllAndCommit(), locales.DialogStageAndCommit()) {
					return
				}
				stageAllFirst = true
			}
		}
	}
	git := a.git
	bundle := a.activeBundle
	ctx := a.gitCtx()
	bg.Go(func() {
		var err error
		if stageAllFirst {
			err = git.StageAll(ctx)
		}
		if err == nil {
			if amend {
				err = git.CommitAmend(ctx, msg)
			} else {
				err = git.Commit(ctx, msg)
			}
		}
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			if err != nil {
				a.toastError(locales.ToastGitCommitError(err.Error()))
				return
			}
			if amend {
				a.gitState.amend.Set(false)
				a.gitState.msg.Set("")
				a.markGitGraphStale()
				a.refreshGit()
				a.refreshCommits()
				a.toastMsg(locales.ToastGitAmended())
				return
			}
			a.gitState.msg.Set("")
			a.markGitGraphStale()
			a.refreshGit()
			a.refreshCommits()
			a.toastMsg(locales.ToastGitCommitted())
		})
	})
}

// gitUndoLastCommit soft-resets the last commit after confirmation;
// its changes stay staged.
func (a *App) gitUndoLastCommit() {
	if a.gitWriteBlocked() {
		return
	}
	if a.git == nil || a.gitState.busy.Peek() != "" {
		return
	}
	if !confirmAction(a, locales.DialogUndoLastCommit(), locales.DialogUndoCommit()) {
		return
	}
	a.gitOp("Undoing commit", func(ctx context.Context, svc *gitsvc.Service) error {
		return svc.UndoLastCommit(ctx)
	}, func() {
		a.toastMsg(locales.ToastGitLastCommitUndone())
	})
}

// gitErrorText turns an operation error into a status-bar hint, naming
func gitErrorText(err error) string {
	switch {
	case errors.Is(err, gitsvc.ErrNoRemote):
		return locales.ToastGitNoRemote()
	case errors.Is(err, gitsvc.ErrNoUpstream):
		return locales.ToastGitNoUpstream()
	}
	return locales.ToastGitError(err.Error())
}

// gitOpName maps a busy label to the diag operation name.
func gitOpName(busy string) string {
	switch busy {
	case "Fetching":
		return "git fetch"
	case "Pulling":
		return "git pull"
	case "Pushing":
		return "git push"
	case "Committing":
		return "git commit"
	case "Undoing commit":
		return "git undo commit"
	default:
		return "git " + strings.ToLower(busy)
	}
}

// gitBusyLabel localizes the SCM busy label; gitOp's internal op names
// stay stable English so diag names and network policy keep matching.
func gitBusyLabel(busy string) string {
	switch busy {
	case "Fetching":
		return locales.GitBusyFetching()
	case "Pulling":
		return locales.GitBusyPulling()
	case "Pushing":
		return locales.GitBusyPushing()
	case "Committing":
		return locales.GitBusyCommitting()
	case "Undoing commit":
		return locales.GitBusyUndoingCommit()
	case "Updating submodule":
		return locales.GitBusyUpdatingSubmodule()
	case "Updating submodules":
		return locales.GitBusyUpdatingSubmodules()
	case "Adding worktree":
		return locales.GitBusyAddingWorktree()
	case "Removing worktree":
		return locales.GitBusyRemovingWorktree()
	case "Switching":
		return locales.GitBusySwitching()
	case "Creating branch":
		return locales.GitBusyCreatingBranch()
	case "Deleting branch":
		return locales.GitBusyDeletingBranch()
	case "Deleting remote branch":
		return locales.GitBusyDeletingRemoteBranch()
	case "Staging all":
		return locales.GitBusyStagingAll()
	case "Unstaging all":
		return locales.GitBusyUnstagingAll()
	case "Stashing":
		return locales.GitBusyStashing()
	case "Applying stash":
		return locales.GitBusyApplyingStash()
	case "Popping stash":
		return locales.GitBusyPoppingStash()
	case "Dropping stash":
		return locales.GitBusyDroppingStash()
	}
	return busy
}

// gitOp runs one mutating git operation off the UI thread: busy names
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
	case "Fetching", "Pulling", "Pushing", "Deleting remote branch":
		ctx, cancel = a.gitNetworkCtx()
	}
	start := time.Now()
	bg.Go(func() {
		err := fn(ctx, git)
		cancelled := err != nil && (isOpCancelled(err) || ctx.Err() != nil)
		cancelErr := ctx.Err()
		if cancel != nil {
			cancel()
		}
		a.postRun(func() {
			op := gitOpName(busy)
			diagErr := err
			if diagErr == nil {
				diagErr = cancelErr
			}
			if !a.bundleIsActive(bundle) {
				if cancelled {
					a.recordOpError(op, "exec", start, diagErr)
				}
				return
			}
			a.gitState.busy.Set("")
			if err != nil {
				a.recordOpError(op, "exec", start, err)
				if !cancelled {
					a.toastMsg(firstLine(gitErrorText(err)))
				}
				return
			}
			a.recordOpSuccess(op, start)
			if busy != "Staging all" && busy != "Unstaging all" {
				a.markGitGraphStale()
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
		a.invalidateTree()
	})
}

func (a *App) gitPush() {
	a.gitOp("Pushing", func(ctx context.Context, git *gitsvc.Service) error {
		return git.Push(ctx)
	}, nil)
}

func (a *App) gitUpdateSubmodule(rel string) {
	a.gitOp("Updating submodule", func(ctx context.Context, git *gitsvc.Service) error {
		return git.UpdateSubmodule(ctx, rel)
	}, nil)
}

func (a *App) gitUpdateAllSubmodules() {
	a.gitOp("Updating submodules", func(ctx context.Context, git *gitsvc.Service) error {
		return git.UpdateSubmodule(ctx, "")
	}, nil)
}

// gitAddWorktree prompts for a path and adds a worktree there.
func (a *App) gitAddWorktree() {
	if a.gitWriteBlocked() {
		return
	}
	a.openPrompt(locales.DialogAddWorktreePath(), "", func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		a.gitOp("Adding worktree", func(ctx context.Context, git *gitsvc.Service) error {
			return git.AddWorktree(ctx, p, "")
		}, nil)
	})
}

// gitRemoveWorktree confirms then removes a linked worktree; the
// main worktree is never offered for removal.
func (a *App) gitRemoveWorktree(wt gitsvc.Worktree) {
	if wt.Main || wt.Path == "" || a.gitWriteBlocked() {
		return
	}
	if !confirmAction(a, locales.DialogRemoveWorktreeConfirm(wt.Path), locales.DialogRemoveWorktree()) {
		return
	}
	a.gitOp("Removing worktree", func(ctx context.Context, git *gitsvc.Service) error {
		return git.RemoveWorktree(ctx, wt.Path, false)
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
		a.toastMsg(locales.ToastGitSwitchedTo(branch))
	})
}

// newBranch prompts for a branch name and creates it from start
// ("" = HEAD), switching to it. Service validation surfaces via toast.
func (a *App) newBranch(start string) {
	if a.gitWriteBlocked() {
		return
	}
	title := locales.DialogNewBranch()
	if start != "" {
		title = locales.DialogNewBranchFrom(start)
	}
	a.openPrompt(title, "", func(name string) {
		if name = strings.TrimSpace(name); name != "" {
			a.createBranch(name, start)
		}
	})
}

func (a *App) createBranch(name, start string) {
	a.gitOp("Creating branch", func(ctx context.Context, svc *gitsvc.Service) error {
		return svc.CreateBranch(ctx, name, start, true)
	}, func() {
		a.gitState.branchPanel.Set(false)
		a.invalidateTree()
		a.toastMsg(locales.ToastGitBranchCreated(name))
	})
}

// deleteBranch confirms then deletes b; an unmerged local branch
// needs a second explicit force confirmation, never a silent -D.
func (a *App) deleteBranch(b gitsvc.Branch) {
	if b.Remote {
		a.deleteRemoteBranch(b)
		return
	}
	if b.Current || b.Name == "" || a.git == nil || a.gitWriteBlocked() {
		return
	}
	if !confirmAction(a, locales.DialogDeleteBranchConfirm(b.Name), locales.DialogDeleteBranch()) {
		return
	}
	git := a.git
	bundle := a.activeBundle
	ctx := a.gitCtx()
	bg.Go(func() {
		merged, err := git.BranchMerged(ctx, b.Name)
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			if err != nil {
				a.toastError(firstLine(gitErrorText(err)))
				return
			}
			force := false
			if !merged {
				if !confirmAction(a, locales.DialogForceDeleteBranchConfirm(b.Name), locales.DialogForceDeleteBranch()) {
					return
				}
				force = true
			}
			a.gitOp("Deleting branch", func(ctx context.Context, svc *gitsvc.Service) error {
				return svc.DeleteBranch(ctx, b.Name, force)
			}, func() {
				a.toastMsg(locales.ToastGitBranchDeleted(b.Name))
			})
		})
	})
}

func (a *App) deleteRemoteBranch(b gitsvc.Branch) {
	remote, branch, ok := gitsvc.SplitRemoteBranch(b.Name)
	if !ok || a.git == nil || a.gitWriteBlocked() {
		return
	}
	if !confirmAction(a, locales.DialogDeleteRemoteBranchConfirm(remote, branch), locales.DialogDeleteRemoteBranch()) {
		return
	}
	a.gitOp("Deleting remote branch", func(ctx context.Context, svc *gitsvc.Service) error {
		return svc.DeleteRemoteBranch(ctx, remote, branch)
	}, func() {
		a.toastMsg(locales.ToastGitRemoteBranchDeleted(remote, branch))
	})
}

// gitStageAll stages every change under the project root.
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
	start := time.Now()
	bg.Go(func() {
		err := fn(ctx, git)
		cancelled := err != nil && (isOpCancelled(err) || ctx.Err() != nil)
		a.postRun(func() {
			op := gitOpName(busy)
			if !a.bundleIsActive(bundle) {
				if cancelled {
					a.recordOpError(op, "exec", start, err)
				}
				return
			}
			a.gitState.busy.Set("")
			if err != nil {
				a.recordOpErrorLimited(op, "exec", start, err)
				if !cancelled {
					a.toastRateLimitedMsg(firstLine(gitErrorText(err)))
				}
				return
			}
			a.recordOpSuccess(op, start)
			a.refreshGitSoon()
		})
	})
}

// gitStashPick loads stashes in the background and opens the stash picker.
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
				a.toastMsg(locales.ToastGitNoStashes())
				return
			}
			a.openStashPicker(entries, act)
		})
	})
}

// toggleBranchPanel opens (loading the list) or closes the inline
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
	ticket := a.gitState.branchesGen.Next()
	bg.Go(func() {
		bs, err := git.Branches(ctx)
		a.postRun(func() {
			if !ticket.Current() || !a.bundleIsActive(bundle) {
				return
			}
			if err != nil {
				a.toastError(locales.ToastGitBranchesError(err.Error()))
				a.gitState.branchPanel.Set(false)
				return
			}
			a.gitState.branches.Set(bs)
		})
	})
}

// gitCtx returns the project lifecycle context for git subprocesses.
func (a *App) gitCtx() context.Context {
	if a.lspCtx != nil {
		return a.lspCtx
	}
	return a.rootContext()
}

// gitNetworkCtx bounds one fetch/pull/push to 60s on top of the
// project ctx: a hung network git otherwise holds gitsvc's cmd lock
func (a *App) gitNetworkCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(a.gitCtx(), 60*time.Second)
}

// statusHasTrackedChanges reports whether st holds any file worth a
// numstat pass: tracked (staged/worktree) and not conflicted.
// Untracked files never appear in a diff --numstat.
func statusHasTrackedChanges(st *gitsvc.Status) bool {
	for _, f := range st.Files {
		if !f.Untracked && !f.Conflict {
			return true
		}
	}
	return false
}

// refreshGit re-reads git status in the background and publishes it.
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
	if a.gitState.refreshCancel != nil {
		a.gitState.refreshCancel()
		a.gitState.refreshCancel = nil
	}
	parentCtx := a.gitCtx()
	ctx, cancel := context.WithCancel(parentCtx)
	a.gitState.refreshCancel = cancel
	ticket := a.gitState.refreshGen.Next()
	var t transport.Transport
	if a.proj != nil {
		t = a.proj.T
	}
	run := func() {
		defer cancel()
		start := time.Now()
		st := git.Refresh(ctx)
		lost := false
		if (st.NotRepo || st.Err != nil) && t != nil {
			if _, err := t.Stat(ctx, "."); err != nil {
				lost = true
			}
		}
		// Per-file numstat rides along with this refresh: two
		// read-only diff processes, fetched here off the UI thread
		// and published together with st below, so rows never pair
		// a fresh status with stale counts. Skipped when nothing
		// tracked changed; failures degrade to empty maps (no
		// numbers), never failing the refresh itself.
		var stagedNS, unstagedNS map[string]gitsvc.DiffStat
		if st.Err == nil && !st.NotRepo && statusHasTrackedChanges(st) {
			stagedNS, unstagedNS, _ = git.WorktreeNumstat(ctx)
			if stagedNS == nil {
				stagedNS = map[string]gitsvc.DiffStat{}
			}
			if unstagedNS == nil {
				unstagedNS = map[string]gitsvc.DiffStat{}
			}
		}
		if ctx.Err() != nil {
			if parentCtx.Err() != nil {
				cancelErr := parentCtx.Err()
				a.postRun(func() { a.recordOpErrorLimited("git status", "exec", start, cancelErr) })
			}
			return // superseded by newer refresh or project switched/torn down
		}
		a.postRun(func() {
			if !ticket.Current() {
				return
			}
			if bundle != nil && bundle.destroyed {
				return
			}
			if !a.bundleIsActive(bundle) {
				return
			}
			if parentCtx.Err() != nil {
				return // transport was rebuilt/reconnected while this refresh ran
			}
			if a.gitState != nil && a.gitState.loading != nil {
				a.gitState.loading.Set(false)
			}
			if lost && a.remoteHost.Peek() != "" && a.remoteState.Peek() == remoteStateConnected {
				a.noteRemoteConnectionLost(bundle)
			}
			if st.Err != nil {
				a.recordOpErrorLimited("git status", "exec", start, st.Err)
				return // transient refresh failure: keep previous status intact
			}
			a.gitState.status.Set(st)
			a.noteGitGraphStatus(st)
			if a.gitState.stagedNumstat != nil {
				a.gitState.stagedNumstat.Set(stagedNS)
				a.gitState.unstagedNumstat.Set(unstagedNS)
			}
			if a.activity.Peek() == "git" {
				a.loadSubmodules(bundle, git, parentCtx)
				a.loadWorktrees(bundle, git, parentCtx)
			}
			if sel := a.gitState.sel.Peek(); sel != "" {
				a.loadFileHunks(sel)
			}
			if bundle != nil {
				// HEAD rides along with status --branch: same command,
				// no extra process. A rev change invalidates the base
				// cache, so the loop below refetches only after a
				// commit/checkout, never on plain saves.
				bundle.setBaseHeadRev(st.Head, st.Head != "")
			}
			if a.bufs != nil {
				for _, d := range a.bufs.Docs() {
					if missingOnly && d.State != nil && d.State.DiffBase != nil {
						continue
					}
					a.attachBaseAsync(d)
				}
			}
		})
	}
	if runningUnderTest() && a.uiPost() == nil {
		// No View yet: run inline so the test's later mount cannot race
		// the background status/base publish.
		run()
		return
	}
	bg.Go(run)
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

// loadSubmodules re-reads submodule status off the UI thread; failures
// stay silent (most repos have no submodules). Gen guards reordering.
func (a *App) loadSubmodules(bundle *projectBundle, git *gitsvc.Service, ctx context.Context) {
	if a.gitState == nil || a.gitState.submodules == nil {
		return
	}
	ticket := a.gitState.submodulesGen.Next()
	bg.Go(func() {
		subs, err := git.Submodules(ctx)
		if err != nil || ctx.Err() != nil {
			return
		}
		a.postRun(func() {
			if bundle != nil && bundle.destroyed {
				return
			}
			if !a.bundleIsActive(bundle) {
				return
			}
			if a.gitState == nil || !ticket.Current() {
				return
			}
			a.gitState.submodules.Set(subs)
			a.gitState.submodulesBundle = bundle
		})
	})
}

// loadWorktrees re-reads the worktree list off the UI thread; failures
// stay silent and clear the list (non-repo). Gen guards reordering.
func (a *App) loadWorktrees(bundle *projectBundle, git *gitsvc.Service, ctx context.Context) {
	if a.gitState == nil || a.gitState.worktrees == nil {
		return
	}
	ticket := a.gitState.worktreesGen.Next()
	bg.Go(func() {
		wts, err := git.Worktrees(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			wts = nil
		}
		a.postRun(func() {
			if bundle != nil && bundle.destroyed {
				return
			}
			if !a.bundleIsActive(bundle) {
				return
			}
			if a.gitState == nil || !ticket.Current() {
				return
			}
			a.gitState.worktrees.Set(wts)
			a.gitState.worktreesBundle = bundle
		})
	})
}
