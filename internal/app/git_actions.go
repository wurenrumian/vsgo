package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/bg"
	"vsgo/internal/buffers"
	"vsgo/internal/gitsvc"
	"vsgo/internal/transport"
)

// OpenDiff shows the HEAD diff of the active doc in a DiffView.
func (a *App) OpenDiff() {
	if d := a.activeDoc(); d != nil {
		a.openDiff(d.Rel)
	}
}

// openDiff shows the HEAD diff of rel (opening the file first if needed).
func (a *App) openDiff(rel string) {
	d := a.openRel(rel, nil, false)
	if d == nil {
		return
	}
	ctx := a.gitCtx()
	git := a.git
	bundle := a.activeBundle
	bg.Go(func() {
		base, ok := git.BaseText(ctx, d.Rel)
		if !ok {
			// No HEAD version (untracked/new file): diff against the
			// empty base so every line shows as added, as VS Code's
			// "Open Changes" does — instead of doing nothing.
			base = ""
		}
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			baseBuf := editor.NewBuffer(base)
			baseBuf.SetLanguage(editor.LanguageFor(d.Rel))
			ds := &editor.DiffState{Old: baseBuf, New: d.Buffer, Editable: true, Bindings: a.editorBindings()}
			a.applyEditorFontToDiffState(ds)
			a.diffState = ds
			a.gitState.commitDiff.Set("")
			a.gitState.diffRel.Set(d.Rel)
		})
	})
}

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

// refreshCommits reloads the Source Control COMMITS list (Log 20).
func (a *App) refreshCommits() {
	if a.git == nil {
		return
	}
	git := a.git
	bundle := a.activeBundle
	ctx := a.gitCtx()
	allBranches := a.settings.ScmAllBranches
	bg.Go(func() {
		cs, err := git.Log(ctx, 20, allBranches)
		if err != nil {
			return
		}
		a.postRun(func() {
			if a.bundleIsActive(bundle) {
				a.gitState.commits.Set(cs)
			}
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

// commitInfo is the parsed head of `git show --stat` output for
// the summary card. The per-file stat lines are dropped — the card
// lists the same paths as clickable rows, so rendering the raw
// block only duplicated them (user screenshot 2026-12-10).
type commitInfo struct {
	Short   string
	Subject string
	Author  string
	Date    string
	Summary string // totals line verbatim ("N files changed, ..."), "" if absent
}

func parseCommitStat(text string) commitInfo {
	var info commitInfo
	var lines []string
	for _, ln := range strings.Split(text, "\n") {
		if strings.TrimSpace(ln) != "" {
			lines = append(lines, ln)
		}
	}
	if len(lines) == 0 {
		return info
	}
	head := strings.TrimSpace(lines[0])
	if i := strings.Index(head, " "); i > 0 {
		info.Short, info.Subject = head[:i], strings.TrimSpace(head[i+1:])
	} else {
		info.Subject = head
	}
	for _, ln := range lines[1:] {
		trimmed := strings.TrimSpace(ln)
		switch {
		case strings.HasPrefix(trimmed, "Author:"):
			info.Author = strings.TrimSpace(strings.TrimPrefix(trimmed, "Author:"))
		case strings.HasPrefix(trimmed, "Date:"):
			info.Date = strings.TrimSpace(strings.TrimPrefix(trimmed, "Date:"))
		case strings.Contains(trimmed, " changed"):
			// Totals line ("N files changed, ..."): the only
			// post-header line carrying " changed" (a subject
			// containing it sits in lines[0], handled above).
			info.Summary = trimmed
		}
	}
	return info
}

// currentProjectID is the identity the commit card records at open
// time: the session projectKey, falling back to the project root
// name before any key was assigned (both are "" with no project).
func (a *App) currentProjectID() string {
	if a.projectKey != "" {
		return a.projectKey
	}
	return a.projectName.Peek()
}

// commitStatVisible gates the card itself (defense in depth behind
// the clear-on-switch in setActivity/openProject, T-0042): only in
// the git view, and only for the project it was opened from.
func (a *App) commitStatVisible() bool {
	return a.gitState.commitStat.Get() != "" && a.activity.Get() == "git" &&
		a.gitState.commitStatProject == a.currentProjectID()
}

// closeCommitStat dismisses the commit summary card (× button, the
// card's global Esc, leaving the git view, and project switches
// alike) and invalidates any in-flight showCommitStat fetch.
func (a *App) closeCommitStat() {
	a.gitState.commitStatGen++
	a.gitState.commitStatProject = ""
	a.gitState.commitStat.Set("")
	a.gitState.commitSel.Set("")
	a.gitState.commitFiles.Set(nil)
}

// showCommitStat fetches `git show --stat` for a history row into the
// summary card.
func (a *App) showCommitStat(hash string) {
	if a.git == nil || hash == "" {
		return
	}
	a.gitState.commitStatGen++
	gen := a.gitState.commitStatGen
	project := a.currentProjectID()
	a.gitState.commitStatProject = project
	git := a.git
	bundle := a.activeBundle
	ctx := a.gitCtx()
	bg.Go(func() {
		text, err := git.ShowStat(ctx, hash)
		files, ferr := git.CommitFiles(ctx, hash)
		a.postRun(func() {
			// A close, view switch, project switch, or a newer
			// click superseded this fetch while it ran (T-0042).
			if !a.bundleIsActive(bundle) {
				return
			}
			if a.gitState.commitStatGen != gen || a.currentProjectID() != project {
				return
			}
			if err != nil {
				a.toastError("git show: " + err.Error())
				return
			}
			a.gitState.commitStat.Set(text)
			if a.gitState.commitSel.Peek() == hash {
				if ferr != nil {
					a.gitState.commitFiles.Set(nil)
				} else {
					a.gitState.commitFiles.Set(files)
				}
			}
		})
	})
}

// blameCurrentFile is the git.blame command: blame the active file.
// With no active file it toasts and the panel stays closed.
func (a *App) blameCurrentFile() {
	d := a.activeDoc()
	if d == nil {
		a.toastMsg("Git: Blame: no active file")
		return
	}
	a.blameFile(d.Rel)
}

// blameFile opens the Blame panel for rel and fetches its committed
// blame off the UI thread. A fetch failure shows in the panel as an
// error row (not also a toast: the panel stays open with the text,
// where a toast would vanish). blameDirty is the dirty state at
// fetch time: blame covers only the committed version, so a file
// with unsaved changes gets the panel's muted note.
func (a *App) blameFile(rel string) {
	if a.git == nil || rel == "" {
		return
	}
	dirty := false
	if a.bufs != nil {
		if d, ok := a.bufs.Get(rel); ok && d.Buffer.Modified() {
			dirty = true
		}
	}
	if !dirty {
		if st := a.gitState.status.Peek(); st != nil {
			if fs, ok := st.Files[rel]; ok && fs.Dirty() {
				dirty = true
			}
		}
	}
	a.clearBlameInlays() // a new target supersedes the old tail
	a.gitState.blameGen++
	gen := a.gitState.blameGen
	a.gitState.blameRel.Set(rel)
	a.gitState.blameLines.Set(nil)
	a.gitState.blameErr.Set("")
	a.gitState.blameDirty.Set(dirty)
	a.gitState.blameSel.Set("")
	a.gitState.blameOpen.Set(true)
	git := a.git
	bundle := a.activeBundle
	ctx := a.gitCtx()
	bg.Go(func() {
		lines, err := git.Blame(ctx, rel)
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			if a.gitState.blameGen != gen {
				return // superseded by a newer blame fetch
			}
			if a.gitState.blameRel.Peek() != rel {
				return // superseded by a newer blame target
			}
			if err != nil {
				a.gitState.blameErr.Set(err.Error())
				return
			}
			a.gitState.blameLines.Set(lines)
			a.applyBlameInlays()
		})
	})
}

// blameRowID is the Blame list's row key for one line.
func blameRowID(bl gitsvc.BlameLine) string {
	return fmt.Sprintf("blame-%d", bl.Line)
}

// jumpToBlame permanently opens the blamed file and lands the caret
// on the line — the same landing jumpToProblem uses (openRel plus
// pendingGoto, with an immediate GoTo).
func (a *App) jumpToBlame(bl gitsvc.BlameLine) {
	rel := a.gitState.blameRel.Peek()
	if rel == "" {
		return
	}
	d := a.openRel(rel, nil, true)
	if d == nil {
		return
	}
	pos := editor.Pos{Line: bl.Line - 1, Col: 0}
	a.pendingGoto[rel] = pos
	d.State.GoTo(pos)
	a.applyBlameInlays()
}

// openCommitDiff shows the parent-vs-commit diff of one file from
// the stat card in the existing DiffView (standalone: no doc is
// opened, both sides are the historical texts). Binary files get a
// named toast, never a fake diff.
func (a *App) openCommitDiff(hash, rel string) {
	if a.git == nil || hash == "" || rel == "" {
		return
	}
	git := a.git
	bundle := a.activeBundle
	ctx := a.gitCtx()
	bg.Go(func() {
		before, after, err := git.CommitTextPair(ctx, hash, rel)
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			if err != nil {
				if errors.Is(err, gitsvc.ErrBinaryFile) {
					a.toastMsg("Binary file - diff not supported: " + rel)
					return
				}
				a.toastMsg("commit diff: " + err.Error())
				return
			}
			oldBuf := editor.NewBuffer(before)
			oldBuf.SetLanguage(editor.LanguageFor(rel))
			newBuf := editor.NewBuffer(after)
			newBuf.SetLanguage(editor.LanguageFor(rel))
			ds := &editor.DiffState{Old: oldBuf, New: newBuf, Bindings: a.editorBindings()}
			a.applyEditorFontToDiffState(ds)
			a.diffState = ds
			a.gitState.diffRel.Set("")
			a.closeCommitStat()
			a.gitState.commitDiff.Set(rel)
		})
	})
}

// loadFileHunks refreshes the Hunks section for the SCM selection.
// Only tracked files with a worktree change have hunks: untracked
// files have no diff, and conflicted files are resolved in the
// editor, not by hunk apply.
func (a *App) loadFileHunks(rel string) {
	if a.git == nil || rel == "" {
		if a.gitState.hunks != nil {
			a.gitState.hunks.Set(nil)
		}
		return
	}
	if st := a.gitState.status.Peek(); st != nil && !st.NotRepo {
		fs, ok := st.Files[rel]
		if !ok || fs.Untracked || fs.Conflict || fs.Worktree == ' ' || fs.Worktree == '.' || fs.Worktree == 0 {
			a.gitState.hunks.Set(nil)
			return
		}
	}
	git := a.git
	bundle := a.activeBundle
	ctx := a.gitCtx()
	bg.Go(func() {
		hs, err := git.FileHunks(ctx, rel)
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			if a.gitState.sel.Peek() != rel {
				return
			}
			if err != nil {
				a.gitState.hunks.Set(nil)
				return
			}
			a.gitState.hunks.Set(hs)
		})
	})
}

// gitStageHunk stages one unstaged hunk of the selected file; the
// hunk then leaves the list and the file gains a staged part.
func (a *App) gitStageHunk(h gitsvc.Hunk) {
	a.gitHunkOp(func(ctx context.Context, git *gitsvc.Service, rel string) error {
		return git.StageHunk(ctx, rel, h)
	})
}

// gitRevertHunk discards one unstaged hunk from the worktree.
func (a *App) gitRevertHunk(h gitsvc.Hunk) {
	a.gitHunkOp(func(ctx context.Context, git *gitsvc.Service, rel string) error {
		return git.RevertHunk(ctx, rel, h)
	})
}

func (a *App) gitHunkOp(op func(context.Context, *gitsvc.Service, string) error) {
	if a.gitWriteBlocked() {
		return
	}
	rel := a.gitState.sel.Peek()
	if rel == "" || a.git == nil {
		a.toastMsg("Select a file in Source Control first.")
		return
	}
	git := a.git
	bundle := a.activeBundle
	ctx := a.gitCtx()
	bg.Go(func() {
		err := op(ctx, git, rel)
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			if err != nil {
				a.toastMsg("git: " + err.Error())
				return
			}
			a.refreshGitSoon()
			a.loadFileHunks(rel)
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
// that exist by landing time. Generation-guarded: a landing for
// superseded services (baseGen moved) or a destroyed bundle is
// dropped; a landing for a merely parked bundle installs into
// that bundle's own docs only — it never touches the active
// project's screen.
func (a *App) prewarmBundleBase(b *projectBundle, rels []string) {
	if b == nil || b.destroyed || b.git == nil || b.ctx == nil || len(rels) == 0 {
		return
	}
	seen := map[string]bool{}
	uniq := rels[:0]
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
				b.storeBase(rel, text, ok)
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
				if f.ok {
					if d.State.DiffBase != nil && d.State.DiffBase.String() == f.text {
						continue
					}
					baseBuf := editor.NewBuffer(f.text)
					baseBuf.SetLanguage(editor.LanguageFor(d.Rel))
					d.State.DiffBase = baseBuf
				} else {
					d.State.DiffBase = nil
				}
				d.State.Refresh()
			}
		})
	})
}

// baseFlightKey identifies one in-flight async DiffBase fetch:
// bundle + rel + generation, so a superseded generation never
// suppresses a fresh fetch and repeated refreshGit rounds coalesce.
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

// baseInstaller builds the generation-guarded DiffBase install for d.
func (a *App) baseInstaller(bundle *projectBundle, gen int32, d *buffers.Doc) func(string, bool) {
	return func(base string, ok bool) {
		if bundle != nil && (bundle.destroyed || bundle.baseGen.Load() != gen) {
			return
		}
		if d == nil || d.State == nil {
			return
		}
		if !ok {
			d.State.DiffBase = nil
		} else {
			if d.State.DiffBase != nil && d.State.DiffBase.String() == base {
				return // already installed (cache-hit refresh loop)
			}
			baseBuf := editor.NewBuffer(base)
			baseBuf.SetLanguage(editor.LanguageFor(d.Rel))
			d.State.DiffBase = baseBuf
		}
		d.State.Refresh()
	}
}

// attachBase fetches the HEAD text for a doc and installs it as DiffBase.
// First-open fast path (openRel/saveAsToDoc): cache hit installs
// instantly; a local miss installs synchronously ONCE for the newly
// opened doc only — installing before the first frame paints keeps
// the framework editor's gutter slot constant (its gutterWidth grows
// 6px once DiffBase lands, so a late install visibly shifted text).
// Batch refreshes (refreshGit after every save, N open tabs) must NOT
// use this path: they go through attachBaseAsync, which never runs
// git show on the UI thread.
//
// Remote (SSH) projects (T-0074): the per-bundle cache is checked
// first — prewarm at materialize/activate fills it for the files
// session restore is about to open, so the common remote open
// installs synchronously at first frame with zero added latency.
// A miss makes one bounded synchronous attempt
// (defaultRemoteBaseSyncBudget); on timeout it falls back to the
// old background fetch, and the bundle stops attempting sync
// until a prewarm succeeds (one bounded stall per slow episode,
// not one per file). Every install is generation-guarded
// (bundle.baseGen): a landing for superseded services or a
// destroyed bundle is dropped; a parked bundle's own docs may
// still receive their base (invisible, and warm for reactivation).
func (a *App) attachBase(d *buffers.Doc) {
	if d == nil || d.State == nil || d.External() {
		return // no git base outside the project (T-0032③)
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
	// Local predicate along the existing convention
	// (project_bundle.go, fileops.go): bundle.t, falling back to
	// a.proj.T — after a remote disconnect bundle.t is nil while
	// proj.T still points at the closed SSH transport, which is not
	// Local and correctly stays on the async path.
	var t transport.Transport
	if bundle != nil {
		t = bundle.t
	}
	if t == nil && a.proj != nil {
		t = a.proj.T
	}
	if _, isLocal := t.(*transport.Local); isLocal {
		install(git.BaseText(ctx, d.Rel))
		return
	}
	if bundle != nil && !bundle.baseSyncSlow.Load() {
		cctx, cancel := context.WithTimeout(ctx, a.remoteBaseSyncBudget())
		text, ok := git.BaseText(cctx, d.Rel)
		timedOut := cctx.Err() != nil
		cancel()
		if !timedOut {
			if bundle.baseRevIsKnown() {
				bundle.storeBase(d.Rel, text, ok)
			}
			install(text, ok)
			return
		}
		bundle.baseSyncSlow.Store(true)
	}
	bg.Go(func() {
		base, ok := git.BaseText(ctx, d.Rel)
		if bundle != nil && bundle.baseGen.Load() == gen {
			bundle.storeBase(d.Rel, base, ok)
		}
		a.postRun(func() { install(base, ok) })
	})
}

// attachBaseAsync is the refreshGit batch path: a cache hit installs
// instantly on the UI thread; a miss spawns ONE background git show
// per (bundle, rel, generation) — repeated refreshGit rounds while
// it is in flight coalesce instead of stacking subprocesses — and
// installs in postRun only if the bundle is still active, the
// generation still matches, and the doc is still the open one.
func (a *App) attachBaseAsync(d *buffers.Doc) {
	if d == nil || d.State == nil || d.External() {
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
	bg.Go(func() {
		defer a.releaseBaseFlight(flight)
		base, ok := git.BaseText(ctx, rel)
		if bundle != nil && bundle.baseGen.Load() == gen {
			bundle.storeBase(rel, base, ok)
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
