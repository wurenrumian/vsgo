package app

import (
	"errors"
	"vsgo/internal/bg"
	"vsgo/internal/buffers"
	"vsgo/internal/gitsvc"
	"vsgo/internal/locales"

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
func (a *App) openDiff(rel string) { a.openDiffThen(rel, nil) }

// openDiffThen preloads a remote doc off the UI thread before landing
// the diff tab, then runs after on that landing.
func (a *App) openDiffThen(rel string, after func()) {
	if rel == "" {
		return
	}
	a.preloadDocThen(rel, func() {
		d := a.openRel(rel, nil, false)
		if d == nil {
			return
		}
		g := a.focusedGroupPeek()
		if g == nil {
			return
		}
		a.openDiffTab(g, diffGroupTab(rel), false)
		if after != nil {
			after()
		}
	})
}

// openDiffPreview opens rel's file preview and working-tree diff preview
// together, so a single Source Control click does not accumulate tabs.
func (a *App) openDiffPreview(rel string) {
	if rel == "" {
		return
	}
	a.preloadDocThen(rel, func() {
		if a.openPreviewRel(rel, nil) == nil {
			return
		}
		g := a.focusedGroupPeek()
		if g == nil {
			return
		}
		a.openDiffTab(g, diffGroupTab(rel), true)
	})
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
	a.openDiffThen(rel, func() {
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
	})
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
