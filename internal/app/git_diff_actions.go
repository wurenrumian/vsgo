package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"vsgo/internal/bg"
	"vsgo/internal/buffers"
	"vsgo/internal/gitsvc"
	"vsgo/internal/locales"
	"vsgo/internal/transport"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// OpenDiff shows the HEAD diff of the active doc in a DiffView.
func (a *App) OpenDiff() {
	if d := a.activeDoc(); d != nil {
		a.openDiff(d.Rel)
	}
}

// openDiff opens the HEAD diff of rel as a tab in the focused group.
func (a *App) openDiff(rel string) {
	if rel == "" {
		return
	}
	d := a.openRel(rel, nil, false)
	if d == nil {
		return
	}
	g := a.focusedGroupPeek()
	if g == nil {
		return
	}
	a.openDiffTab(g, diffGroupTab(rel), false)
}

// openDiffPreview opens rel's file preview and working-tree diff preview
// together, so a single Source Control click does not accumulate tabs.
func (a *App) openDiffPreview(rel string) {
	if rel == "" {
		return
	}
	if a.openPreviewRel(rel, nil) == nil {
		return
	}
	g := a.focusedGroupPeek()
	if g == nil {
		return
	}
	a.openDiffTab(g, diffGroupTab(rel), true)
}

func (a *App) isPreviewDiffTab(t groupTab) bool {
	return t.ID != "" && t.ID == a.previewDiffID && (t.Kind == tabDiff || t.Kind == tabCommitDiff)
}

func (a *App) findTabGroupByID(id string) (*editorGroup, groupTab, bool) {
	if id == "" {
		return nil, groupTab{}, false
	}
	var foundG *editorGroup
	var foundT groupTab
	found := false
	walkGroups(a.layout, func(g *editorGroup) {
		if found || g == nil {
			return
		}
		if t, ok := g.findTab(id); ok {
			foundG, foundT, found = g, t, true
		}
	})
	return foundG, foundT, found
}

func (a *App) bumpTabStripForID(id string) {
	if id == "" {
		return
	}
	walkGroups(a.layout, func(g *editorGroup) {
		if g != nil && g.hasTab(id) {
			g.bumpTabs()
		}
	})
}

func (a *App) dropStalePreviewDiff() {
	if a.previewDiffID == "" {
		return
	}
	if _, _, ok := a.findTabGroupByID(a.previewDiffID); !ok {
		a.previewDiffID = ""
	}
}

func (a *App) dropPreviewDiffTab() {
	if a.previewDiffID == "" {
		return
	}
	oldID := a.previewDiffID
	a.previewDiffID = ""
	g, _, ok := a.findTabGroupByID(oldID)
	if !ok {
		return
	}
	a.closeTabInGroup(g, oldID)
}

func (a *App) openDiffTab(g *editorGroup, t groupTab, preview bool) {
	if g == nil {
		return
	}
	if preview {
		if _, ok := g.findTab(t.ID); ok {
			if a.previewDiffID != t.ID {
				a.dropPreviewDiffTab()
				if g = findEditorGroup(a.layout, g.ID); g == nil {
					g = a.focusedGroupPeek()
				}
				if g == nil {
					return
				}
			}
			a.openTabInGroup(g, t)
			a.activateTabInGroup(g, t.ID)
			a.ensureGroupDiff(g, t)
			return
		}
		a.dropPreviewDiffTab()
		if g = findEditorGroup(a.layout, g.ID); g == nil {
			g = a.focusedGroupPeek()
		}
		if g == nil {
			return
		}
		a.openTabInGroup(g, t)
		a.previewDiffID = t.ID
		a.activateTabInGroup(g, t.ID)
		g.bumpTabs()
		a.ensureGroupDiff(g, t)
		a.saveSessionSoon()
		return
	}
	if a.previewDiffID == t.ID {
		a.previewDiffID = ""
		a.bumpTabStripForID(t.ID)
	}
	a.openTabInGroup(g, t)
	a.activateTabInGroup(g, t.ID)
	a.ensureGroupDiff(g, t)
}

func (a *App) pinDiffPreview(id string) {
	if id == "" || a.previewDiffID != id {
		return
	}
	a.previewDiffID = ""
	a.bumpTabStripForID(id)
	a.saveSessionSoon()
}

func (a *App) floatDiffPreview(g *editorGroup, id string) {
	if g == nil || id == "" {
		return
	}
	if _, ok := g.findTab(id); !ok {
		return
	}
	if a.previewDiffID == id {
		return
	}
	a.dropPreviewDiffTab()
	if findEditorGroup(a.layout, g.ID) == nil {
		return
	}
	a.previewDiffID = id
	g.bumpTabs()
	a.saveSessionSoon()
}

func (a *App) toggleDiffPreview(g *editorGroup, id string) {
	if g == nil || id == "" {
		return
	}
	t, ok := g.findTab(id)
	if !ok {
		return
	}
	if a.isPreviewDiffTab(t) {
		a.pinDiffPreview(id)
		return
	}
	a.floatDiffPreview(g, id)
}

func (a *App) pinPreviewDiffForRel(rel string) {
	if rel == "" || a.previewDiffID == "" {
		return
	}
	g, t, ok := a.findTabGroupByID(a.previewDiffID)
	if !ok || t.Rel != rel {
		return
	}
	a.previewDiffID = ""
	if g != nil {
		g.bumpTabs()
	}
	a.saveSessionSoon()
}

// openStagedDiff opens a read-only HEAD-vs-Index diff of rel in the focused group.
func (a *App) openStagedDiff(rel string) {
	if rel == "" {
		return
	}
	g := a.focusedGroupPeek()
	if g == nil {
		return
	}
	a.openDiffTab(g, stagedDiffGroupTab(rel), false)
}

// openDiffAtLine opens the working diff of rel and jumps to the hunk covering 1-based line.
func (a *App) openDiffAtLine(rel string, newLine1 int) {
	if rel == "" {
		return
	}
	a.openDiff(rel)
	g := a.focusedGroupPeek()
	if g == nil {
		return
	}
	t := diffGroupTab(rel)
	if ds := g.Diffs[t.ID]; ds != nil {
		a.jumpDiffToLine(g, t.ID, ds, newLine1)
		return
	}
	if g.PendingHunkLine == nil {
		g.PendingHunkLine = map[string]int{}
	}
	g.PendingHunkLine[t.ID] = newLine1
}

func (a *App) jumpDiffToLine(g *editorGroup, tabID string, ds *editor.DiffState, newLine1 int) {
	hunks := ds.Hunks()
	if len(hunks) == 0 {
		return
	}
	target := max(newLine1-1, 0)
	best := 0
	for i, h := range hunks {
		if target >= h.NewStart && (target < h.NewEnd || target == h.NewStart) {
			best = i
			break
		}
		if h.NewStart <= target {
			best = i
		}
	}
	if g.DiffHunkIdx == nil {
		g.DiffHunkIdx = map[string]int{}
	}
	g.DiffHunkIdx[tabID] = best
	ds.GoToHunk(best)
	ds.Focus()
	g.bump()
}

func (a *App) stepDiffHunk(g *editorGroup, tabID string, ds *editor.DiffState, delta int) {
	hunks := ds.Hunks()
	if len(hunks) == 0 {
		return
	}
	if g.DiffHunkIdx == nil {
		g.DiffHunkIdx = map[string]int{}
	}
	cur, has := g.DiffHunkIdx[tabID]
	var next int
	if !has {
		if delta >= 0 {
			next = 0
		} else {
			next = len(hunks) - 1
		}
	} else {
		next = (cur + delta) % len(hunks)
		if next < 0 {
			next += len(hunks)
		}
	}
	g.DiffHunkIdx[tabID] = next
	ds.GoToHunk(next)
	ds.Focus()
	g.bump()
}

// toggleActiveDiffLayout switches the focused diff tab between Split and Unified layout.
func (a *App) toggleActiveDiffLayout() {
	g := a.focusedGroupPeek()
	if g == nil {
		return
	}
	t, ok := g.activeTab()
	if !ok {
		return
	}
	ds := g.Diffs[t.ID]
	if ds == nil {
		return
	}
	if ds.Layout == editor.DiffUnified {
		ds.Layout = editor.DiffSplit
	} else {
		ds.Layout = editor.DiffUnified
	}
	g.bump()
}

// ensureGroupDiff fetches a diff tab's DiffState once and stores it on
// the owning group (D-12: no App-level singleton).
func (a *App) ensureGroupDiff(g *editorGroup, t groupTab) {
	if g == nil || a.git == nil || a.bufs == nil {
		return
	}
	if g.Diffs[t.ID] != nil || g.Loading[t.ID] {
		return
	}
	if t.Kind != tabDiff && t.Kind != tabCommitDiff {
		return
	}
	var newBuf *editor.Buffer
	isStaged := t.Kind == tabDiff && t.Commit == "staged"
	if t.Kind == tabDiff && !isStaged {
		d, ok := a.bufs.Get(t.Rel)
		if !ok {
			return
		}
		newBuf = d.Buffer
	}
	g.DiffGen[t.ID]++
	gen := g.DiffGen[t.ID]
	g.Loading[t.ID] = true
	git := a.git
	bundle := a.activeBundle
	ctx := a.gitCtx()
	bg.Go(func() {
		var before, after string
		var err error
		switch {
		case isStaged:
			before, _ = git.BaseText(ctx, t.Rel)
			after, _ = git.IndexText(ctx, t.Rel)
		case t.Kind == tabDiff:
			before, _ = git.BaseText(ctx, t.Rel) // untracked: empty base
		case t.Kind == tabCommitDiff:
			before, after, err = git.CommitTextPair(ctx, t.Commit, t.Rel)
		}
		a.postRun(func() {
			if g.DiffGen[t.ID] != gen || !g.hasTab(t.ID) {
				return
			}
			delete(g.Loading, t.ID)
			if !a.bundleIsActive(bundle) {
				return
			}
			if err != nil {
				if g.Diffs[t.ID] != nil {
					return // a restored DiffState won the race
				}
				if errors.Is(err, gitsvc.ErrBinaryFile) {
					a.toastMsg(locales.ToastGitBinaryDiff(t.Rel))
				} else {
					a.toastMsg(locales.ToastGitDiffError(err.Error()))
				}
				g.removeTab(t.ID)
				a.groupTabsChanged()
				return
			}
			oldBuf := editor.NewBuffer(before)
			oldBuf.SetLanguage(buffers.SyntaxLanguageForText(t.Rel, before))
			if newBuf == nil {
				newBuf = editor.NewBuffer(after)
				newBuf.SetLanguage(buffers.SyntaxLanguageForText(t.Rel, after))
			}
			ds := &editor.DiffState{Old: oldBuf, New: newBuf, Bindings: a.editorBindings(), ScrollPastEnd: true}
			if t.Kind == tabDiff && !isStaged {
				ds.Editable = true
				ds.HunkActions = true
				ds.RenderHunkActions = renderDiffHunkActions
			}
			a.applyEditorFontToDiffState(ds)
			g.Diffs[t.ID] = ds
			if line := g.PendingHunkLine[t.ID]; line > 0 {
				delete(g.PendingHunkLine, t.ID)
				a.jumpDiffToLine(g, t.ID, ds, line)
				a.syncFocusedTabState()
				return
			}
			g.bump()
			a.syncFocusedTabState()
		})
	})
}

// renderDiffHunkActions offers the one action that maps cleanly to a
// HEAD-vs-buffer diff: restore this change's HEAD lines in the editor.
// Staging stays in the Source Control hunk list, which diffs the index.
func renderDiffHunkActions(bar ui.Element, act *editor.DiffHunkActions) {
	bar.Style(s.Direction(s.Horizontal), s.Gap(4))
	ui.Button("Revert Change").Style(
		s.Height(22), s.Padding(0, 8), s.Radius(radiusControl), s.BorderWidth(0),
		s.Cursor(s.CursorPointer), s.Background(colButtonBG), s.FontSize(11),
		s.TextColor(colChromeText), s.Hover(s.Background(colButtonHover)), ui.Animate(motionMicro),
	).FocusRing(false).Tooltip("Restore the HEAD lines for this change in the editor (undoable, not saved)").OnClick(act.Revert)
}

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

// commitStatVisible gates the card itself (defense in depth behind
// clear-on-switch in setActivity/openProject): only in
func (a *App) commitStatVisible() bool {
	return a.gitState.commitStat.Get() != "" && a.activity.Get() == "git" &&
		a.gitState.commitStatProject == a.currentProjectID()
}

// closeCommitStat dismisses the commit summary card (× button, the
// card's global Esc, leaving the git view, and project switches
func (a *App) closeCommitStat() {
	a.gitState.commitStatGen.Bump()
	a.gitState.commitStatProject = ""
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
	if a.git == nil || hash == "" {
		return
	}
	ticket := a.gitState.commitStatGen.Next()
	project := a.currentProjectID()
	a.gitState.commitStatProject = project
	git := a.git
	bundle := a.activeBundle
	ctx := a.gitCtx()
	bg.Go(func() {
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
			if err != nil {
				a.toastError(locales.ToastGitShowError(err.Error()))
				return
			}
			a.gitState.commitStat.Set(text)
			if a.gitState.commitSel.Peek() == hash {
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

// blameFile opens the Blame panel for rel and fetches its committed
// blame off the UI thread. A fetch failure shows in the panel as an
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

// openCommitDiff shows the parent-vs-commit diff of one file from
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
func (a *App) loadFileHunks(rel string) {
	ticket := a.gitState.hunksGen.Next()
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
			if !ticket.Current() || !a.bundleIsActive(bundle) {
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
