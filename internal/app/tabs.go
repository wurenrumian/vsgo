package app

import (
	"slices"

	"vsgo/internal/bg"
	"vsgo/internal/buffers"
	"vsgo/internal/transport"
)

func (a *App) bufsPathURI(rel string) string {
	if d, ok := a.bufs.Get(rel); ok {
		return d.URI()
	}
	return a.proj.T.RelURI(rel)
}

// closeAllDocs closes every open tab in every group.
func (a *App) closeAllDocs() {
	if a.bufs == nil {
		return
	}
	for _, doc := range a.bufs.Docs() {
		a.CloseDoc(doc.Rel)
	}
}

// CloseDoc closes a doc everywhere, confirming when the buffer is modified.
func (a *App) CloseDoc(rel string) {
	if a.bufs == nil {
		return
	}
	d, ok := a.bufs.Get(rel)
	if !ok {
		return
	}
	if d.Buffer.Modified() {
		switch confirmClose(a, d) {
		case closeSave:
			if !a.saveDocWithOptions(d, saveOptions{intent: saveIntentCloseTab}) {
				return
			}
			// SaveGone reload resolution already closed the doc.
			if _, open := a.bufs.Get(rel); !open {
				return
			}
			// An async save (remote or LSP chain) closes the tab in settlePendingSave.
			if d.Buffer.Modified() {
				return
			}
			a.clearPendingSave(d, false)
		case closeDiscard:
		default:
			return
		}
	}
	a.closeDocNow(rel)
	a.pushClosed(rel)
}

// closeDocNow closes a doc without asking, removing every group tab
// that shows it (D-11 last-reference close).
func (a *App) closeDocNow(rel string) { a.closeDocNoConfirm(rel) }

func (a *App) closeDocNoConfirm(rel string) {
	if a.bufs == nil {
		return
	}
	if _, ok := a.bufs.Get(rel); !ok {
		a.removeRelTabs(rel)
		a.removeEditorWindowTab(rel)
		a.syncFocusedTabState()
		return
	}
	a.cancelAutoSaveFor(rel)
	if d, ok := a.bufs.Get(rel); ok && d.State != nil {
		delete(a.wiredStates, d.State)
	}
	if d, ok := a.bufs.Get(rel); ok {
		a.forEachEditorState(d, a.forgetLSPState)
		a.deleteDocSaveRev(d)
	}
	if a.lspm != nil {
		a.lspm.Untrack(a.bufsPathURI(rel))
	}
	a.bufs.Close(rel)
	delete(a.wired, rel)
	if a.previewRel == rel {
		a.previewRel = ""
	}
	a.evictImageCacheRel(rel)
	a.evictDocSymbols(rel)
	a.removeEditorWindowTab(rel)
	a.removeRelTabs(rel)
	a.tabs.Set(a.bufs.Docs())
	a.recountDiagnostics()
	a.syncFocusedTabState()
	a.saveSessionSoon()
}

// closedStackCap caps the reopen stack; the oldest entries drop.
const closedStackCap = 20

// pushClosed records a user-closed tab for reopen:
// consecutive duplicates collapse. External docs never enter
func (a *App) pushClosed(rel string) {
	if rel == "" || buffers.IsExternalKey(rel) || buffers.IsUntitledKey(rel) {
		return
	}
	if n := len(a.closedStack); n > 0 && a.closedStack[n-1] == rel {
		return
	}
	a.closedStack = append(a.closedStack, rel)
	if len(a.closedStack) > closedStackCap {
		a.closedStack = a.closedStack[len(a.closedStack)-closedStackCap:]
	}
}

// reopenClosedEditor (workbench.action.reopenClosedEditor)
func (a *App) reopenClosedEditor() {
	if a.bufs == nil || a.proj == nil || a.proj.T == nil {
		return
	}
	ctx := a.gitCtx()
	if _, isLocal := a.proj.T.(*transport.Local); !isLocal {
		if len(a.closedStack) == 0 {
			return
		}
		top := a.closedStack[len(a.closedStack)-1]
		a.closedStack = a.closedStack[:len(a.closedStack)-1]
		if _, ok := a.bufs.Get(top); ok {
			a.openRel(top, nil, false)
			return
		}
		t := a.proj.T
		bundle := a.activeBundle
		bg.Go(func() {
			_, err := t.Stat(ctx, top)
			a.postRun(func() {
				if !a.bundleIsActive(bundle) || ctx.Err() != nil {
					return
				}
				if err != nil {
					a.reopenClosedEditor()
					return
				}
				a.openRelAsync(top, nil, false, false)
			})
		})
		return
	}
	for len(a.closedStack) > 0 {
		top := a.closedStack[len(a.closedStack)-1]
		a.closedStack = a.closedStack[:len(a.closedStack)-1]
		if _, ok := a.bufs.Get(top); ok {
			a.openRel(top, nil, false)
			return
		}
		if _, err := a.proj.T.Stat(ctx, top); err != nil {
			continue
		}
		if a.openRel(top, nil, false) != nil {
			return
		}
	}
}

// activateTab makes rel the shown file of the focused group.
func (a *App) activateTab(rel string) {
	g := a.focusedGroupPeek()
	if g == nil {
		return
	}
	if t, ok := g.fileTab(rel); ok {
		a.activateTabInGroup(g, t.ID)
		return
	}
	if _, ok := a.bufs.Get(rel); ok {
		a.openTabInGroup(g, fileGroupTab(rel))
		a.activateTabInGroup(g, fileGroupTab(rel).ID)
	}
}

// stepEditor moves activation by delta tabs in the focused group.
func (a *App) stepEditor(delta int) {
	g := a.focusedGroupPeek()
	if g == nil {
		return
	}
	tabs := slices.Clone(g.Tabs)
	if len(tabs) < 2 && a.bufs != nil {
		var docs []groupTab
		for _, d := range a.bufs.Docs() {
			docs = append(docs, fileGroupTab(d.Rel))
		}
		tabs = docs
	}
	if len(tabs) < 2 {
		return
	}
	idx := -1
	active := g.Active.Peek()
	for i, t := range tabs {
		if t.ID == active {
			idx = i
			break
		}
	}
	var next int
	switch {
	case idx < 0 && delta > 0:
		next = 0
	case idx < 0:
		next = len(tabs) - 1
	default:
		next = ((idx+delta)%len(tabs) + len(tabs)) % len(tabs)
	}
	t := tabs[next]
	if _, ok := g.findTab(t.ID); ok {
		a.activateTabInGroup(g, t.ID)
		return
	}
	a.openTabInGroup(g, t)
	a.activateTabInGroup(g, t.ID)
}

// stepEditorMRU switches to the previously active tab (delta>0, Ctrl+Tab)
// or oldest recently used tab (delta<0, Ctrl+Shift+Tab) in the focused group.
func (a *App) stepEditorMRU(delta int) {
	g := a.focusedGroupPeek()
	if g == nil {
		return
	}
	order := make([]string, 0, len(g.Tabs))
	seen := map[string]bool{}
	add := func(id string) {
		if id == "" || seen[id] || !g.hasTab(id) {
			return
		}
		seen[id] = true
		order = append(order, id)
	}
	add(g.Active.Peek())
	for _, id := range g.TabMRU {
		add(id)
	}
	for _, t := range g.Tabs {
		add(t.ID)
	}
	if len(order) < 2 {
		a.stepEditor(delta)
		return
	}
	target := order[1]
	if delta < 0 {
		target = order[len(order)-1]
	}
	a.activateTabInGroup(g, target)
}

// notifyTabs repaints after in-place mutation: Set with an equal slice is suppressed, so use Notify.
func (a *App) notifyTabs() {
	if a.tabs != nil {
		a.tabs.Notify()
	}
}

// closeEditorsToTheRight closes every tab after rel in the focused group.
func (a *App) closeEditorsToTheRight(rel string) {
	g := a.focusedGroupPeek()
	if g == nil {
		return
	}
	if t, ok := g.fileTab(rel); ok {
		a.closeTabsToRightInGroup(g, t.ID)
	}
}

// closeSavedEditors closes unmodified tabs in the focused group.
func (a *App) closeSavedEditors() {
	a.closeSavedInGroup(a.focusedGroupPeek())
}
