package app

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/bg"
	"vsgo/internal/buffers"
	"vsgo/internal/gitsvc"
	"vsgo/internal/locales"
)

const defaultCommitsLimit = 20
const commitsPageStep = 40

// refreshCommits reloads the Source Control COMMITS list (incremental pagination).
func (a *App) refreshCommits() {
	if a.git == nil {
		return
	}
	limit := a.gitState.commitsLimit
	if limit <= 0 {
		limit = defaultCommitsLimit
		a.gitState.commitsLimit = limit
	}
	git := a.git
	bundle := a.activeBundle
	ctx := a.gitCtx()
	allBranches := a.settings.ScmAllBranches
	ticket := a.gitState.commitsGen.Next()
	bg.Go(func() {
		cs, err := git.Log(ctx, limit+1, allBranches)
		if err != nil {
			return
		}
		hasMore := len(cs) > limit
		if hasMore {
			cs = cs[:limit]
		}
		a.postRun(func() {
			if ticket.Current() && a.bundleIsActive(bundle) {
				a.gitState.commits.Set(cs)
				if a.gitState.commitsHasMore != nil {
					a.gitState.commitsHasMore.Set(hasMore)
				}
			}
		})
	})
}

func (a *App) loadMoreCommits() {
	if a.gitState.commitsLimit <= 0 {
		a.gitState.commitsLimit = defaultCommitsLimit
	}
	a.gitState.commitsLimit += commitsPageStep
	a.refreshCommits()
}

// commitInfo is the parsed head of `git show --stat` output for
// the summary card. The per-file stat lines are dropped — the card
type commitInfo struct {
	Short   string
	Subject string
	Author  string
	Date    string
	Body    string
	Summary string // totals line verbatim ("N files changed, ..."), "" if absent
}

func parseCommitStat(text string) commitInfo {
	var info commitInfo
	if start := strings.IndexByte(text, 0x1e); start >= 0 {
		if end := strings.IndexByte(text[start+1:], 0x1e); end >= 0 {
			info.Body = strings.TrimSpace(text[start+1 : start+1+end])
			text = text[:start] + text[start+1+end+1:]
		}
	}
	var lines []string
	for ln := range strings.SplitSeq(text, "\n") {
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
			info.Summary = trimmed
		}
	}
	return info
}

// currentProjectID is the identity the commit card records at open
func (a *App) currentProjectID() string {
	if a.projectKey != "" {
		return a.projectKey
	}
	return a.projectName.Peek()
}

// commitStatVisible reports whether the commit stat card should render.
func (a *App) commitStatVisible() bool {
	stat := a.gitState.commitStat.Get()
	loading := a.gitState.commitStatLoading != nil && a.gitState.commitStatLoading.Get()
	if a.activity.Get() != "git" || a.gitState.commitStatHash == "" ||
		a.gitState.commitStatProject != a.currentProjectID() {
		return false
	}
	return loading || stat != ""
}

func (a *App) cancelCommitStatLoad() {
	if a.gitState != nil && a.gitState.commitStatCancel != nil {
		a.gitState.commitStatCancel()
		a.gitState.commitStatCancel = nil
	}
}

// closeCommitStat cancels pending stat loads and hides the commit card.
func (a *App) closeCommitStat() {
	a.cancelCommitStatLoad()
	a.gitState.commitStatGen.Bump()
	a.gitState.commitStatProject = ""
	a.gitState.commitStatHash = ""
	if a.gitState.commitStatLoading != nil {
		a.gitState.commitStatLoading.Set(false)
	}
	a.gitState.commitStat.Set("")
	a.gitState.commitSel.Set("")
	a.gitState.commitFiles.Set(nil)
	a.gitState.commitNumstat.Set(nil)
}

func commitNumstatTotals(m map[string]gitsvc.DiffStat) (add, del int) {
	for _, st := range m {
		add += st.Additions
		del += st.Deletions
	}
	return add, del
}

func (a *App) getCommitNumstat() map[string]gitsvc.DiffStat {
	if a.gitState.commitNumstat == nil {
		return nil
	}
	return a.gitState.commitNumstat.Get()
}

// showCommitStat fetches `git show --stat` for a history row into the
// summary card.
func (a *App) showCommitStat(hash string) {
	if a.git == nil || a.gitState == nil || hash == "" {
		return
	}
	project := a.currentProjectID()
	if a.gitState.commitStatProject == project && a.gitState.commitStatHash == hash &&
		((a.gitState.commitStatLoading != nil && a.gitState.commitStatLoading.Peek()) || a.gitState.commitStat.Peek() != "") {
		return
	}
	a.cancelCommitStatLoad()
	ticket := a.gitState.commitStatGen.Next()
	a.gitState.commitStatProject = project
	a.gitState.commitStatHash = hash
	if a.gitState.commitStatLoading != nil {
		a.gitState.commitStatLoading.Set(true)
	}
	a.gitState.commitStat.Set("")
	a.gitState.commitFiles.Set(nil)
	a.gitState.commitNumstat.Set(nil)
	git := a.git
	bundle := a.activeBundle
	start := time.Now()
	ctx, cancel := context.WithCancel(a.gitCtx())
	a.gitState.commitStatCancel = cancel
	bg.Go(func() {
		defer cancel()
		var (
			text    string
			err     error
			files   []gitsvc.CommitFile
			ferr    error
			numstat map[string]gitsvc.DiffStat
			nerr    error
		)
		var wg sync.WaitGroup
		wg.Add(3)
		bg.Go(func() {
			defer wg.Done()
			text, err = git.ShowStat(ctx, hash)
		})
		bg.Go(func() {
			defer wg.Done()
			files, ferr = git.CommitFiles(ctx, hash)
		})
		bg.Go(func() {
			defer wg.Done()
			numstat, nerr = git.CommitNumstat(ctx, hash)
		})
		wg.Wait()
		if nerr != nil {
			numstat = map[string]gitsvc.DiffStat{}
		}
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			if !ticket.Current() || a.currentProjectID() != project {
				return
			}
			a.gitState.commitStatCancel = nil
			if a.gitState.commitStatLoading != nil {
				a.gitState.commitStatLoading.Set(false)
			}
			if err != nil {
				a.recordOpErrorLimited("git show", "exec", start, err)
				a.gitState.commitStatProject = ""
				a.gitState.commitStatHash = ""
				a.toastError(locales.ToastGitShowError(err.Error()))
				return
			}
			a.gitState.commitStat.Set(text)
			if a.gitState.commitStatHash == hash {
				if ferr != nil {
					a.gitState.commitFiles.Set(nil)
				} else {
					a.gitState.commitFiles.Set(files)
				}
				a.gitState.commitNumstat.Set(numstat)
			}
		})
	})
}

// blameCurrentFile is the git.blame command: blame the active file.
func (a *App) blameCurrentFile() {
	d := a.activeDoc()
	if d == nil {
		a.toastMsg(locales.ToastGitBlameNoActiveFile())
		return
	}
	a.blameFile(d.Rel)
}

// blameFile opens the Blame panel for rel and fetches blame asynchronously.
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
	ticket := a.gitState.blameGen.Next()
	a.gitState.blameRel.Set(rel)
	a.gitState.blameLines.Set(nil)
	a.gitState.blameErr.Set("")
	a.gitState.blameDirty.Set(dirty)
	a.gitState.blameSel.Set("")
	a.gitState.blameOpen.Set(true)
	a.setBottomTab("blame")
	git := a.git
	bundle := a.activeBundle
	ctx := a.gitCtx()
	bg.Go(func() {
		lines, err := git.Blame(ctx, rel)
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			if !ticket.Current() {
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
func (a *App) jumpToBlame(bl gitsvc.BlameLine) {
	rel := a.gitState.blameRel.Peek()
	if rel == "" {
		return
	}
	pos := editor.Pos{Line: bl.Line - 1, Col: 0}
	a.openRelAsyncThen(rel, &pos, false, true, func(d *buffers.Doc) {
		if d == nil {
			return
		}
		a.applyBlameInlays()
	})
}

// openCommitDiff opens the parent-vs-commit diff for one file.
func (a *App) openCommitDiff(hash, rel string) {
	if a.git == nil || hash == "" || rel == "" {
		return
	}
	g := a.focusedGroupPeek()
	if g == nil {
		return
	}
	t := commitDiffGroupTab(hash, rel)
	a.closeCommitStat()
	a.openDiffTab(g, t, true)
}

// loadFileHunks refreshes the Hunks section for the SCM selection.
// Only tracked files with a worktree change have hunks: untracked
func (a *App) cancelFileHunks() {
	if a.gitState != nil && a.gitState.hunksCancel != nil {
		a.gitState.hunksCancel()
		a.gitState.hunksCancel = nil
	}
}

func (a *App) loadFileHunks(rel string) {
	a.cancelFileHunks()
	ticket := a.gitState.hunksGen.Next()
	if a.gitState.hunksRel != rel {
		a.gitState.hunksRel = rel
		if a.gitState.hunks != nil {
			a.gitState.hunks.Set(nil)
		}
	}
	if a.git == nil || rel == "" {
		a.gitState.hunksRel = ""
		a.gitState.hunks.Set(nil)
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
	ctx, cancel := context.WithCancel(a.gitCtx())
	a.gitState.hunksCancel = cancel
	bg.Go(func() {
		defer cancel()
		hs, err := git.FileHunks(ctx, rel)
		a.postRun(func() {
			if !ticket.Current() || !a.bundleIsActive(bundle) {
				return
			}
			a.gitState.hunksCancel = nil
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
		a.toastMsg(locales.ToastGitSelectFileFirst())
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
				a.toastMsg(locales.ToastGitError(err.Error()))
				return
			}
			a.refreshGitSoon()
			a.loadFileHunks(rel)
		})
	})
}
