package app

import "vsgo/internal/buffers"

func (a *App) bufsPathURI(rel string) string {
	if d, ok := a.bufs.Get(rel); ok {
		return d.URI()
	}
	return a.proj.T.RelURI(rel)
}

// closeOthers closes every tab except keep (tab context menu).
func (a *App) closeOthers(keep string) {
	if a.bufs == nil {
		return
	}
	for _, doc := range a.bufs.Docs() {
		if doc.Rel != keep {
			a.CloseDoc(doc.Rel)
		}
	}
}

// closeAllDocs closes every open tab (tab context menu).
func (a *App) closeAllDocs() {
	if a.bufs == nil {
		return
	}
	for _, doc := range a.bufs.Docs() {
		a.CloseDoc(doc.Rel)
	}
}

// CloseDoc closes a tab, confirming when the buffer is modified.
func (a *App) CloseDoc(rel string) {
	d, ok := a.bufs.Get(rel)
	if !ok {
		return
	}
	if d.Buffer.Modified() {
		res, err := confirmClose(a, d)
		if err != nil || res != 1 {
			return
		}
	}
	a.closeDocNow(rel)
	a.pushClosed(rel)
}

func (a *App) closeDocNow(rel string) {
	a.lspm.Untrack(a.bufsPathURI(rel))
	a.bufs.Close(rel)
	delete(a.wired, rel)
	a.evictImageCacheRel(rel)
	// Closing-path audit (T-0071): closing the preview tab frees
	// the slot here, so no dangling previewRel survives
	// CloseDoc/closeOthers/closeAll (all funnel through here).
	if a.previewRel == rel {
		a.previewRel = ""
	}
	// Markdown preview tabs keyed by this source rel die with it
	// (batch25 W1): no dangling preview entry or pane surface.
	a.closeMarkdownPreviewTab(rel)
	docs := a.bufs.Docs()
	a.tabs.Set(docs)
	// Per-pane fallback (existing last-doc rule, minus the other
	// pane's doc so the one-State invariant holds): a pane whose
	// doc closed falls back to the most recent remaining doc that
	// the other pane does not show, else "" (empty pane).
	fallback := func(other string) string {
		for i := len(docs) - 1; i >= 0; i-- {
			if docs[i].Rel != other {
				return docs[i].Rel
			}
		}
		return ""
	}
	right := a.pane2Rel.Peek()
	left := a.activeRel.Peek()
	if left == rel {
		left = fallback(right)
		a.activeRel.Set(left)
		a.leftPreviewRel.Set("")
	}
	if right == rel {
		a.pane2Rel.Set(fallback(left))
		a.rightPreviewRel.Set("")
	}
	if a.gitState.diffRel.Peek() == rel {
		a.gitState.diffRel.Set("")
	}
	a.recountDiagnostics()
	a.saveSessionSoon()
}

// closedStackCap caps the reopen stack; the oldest entries drop.
const closedStackCap = 20

// pushClosed records a user-closed tab for reopen (T-0040):
// consecutive duplicates collapse. External docs never enter
// (their keys are not project rels and cannot reopen this way).
func (a *App) pushClosed(rel string) {
	if rel == "" || buffers.IsExternalKey(rel) {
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

// reopenClosedEditor (workbench.action.reopenClosedEditor, T-0040)
// pops the closed stack until a rel opens again: a file that
// vanished is discarded silently and the next entry tried; an
// empty or exhausted stack is a silent no-op (VS Code parity, no
// toast).
func (a *App) reopenClosedEditor() {
	if a.bufs == nil || a.proj == nil || a.proj.T == nil {
		return
	}
	for len(a.closedStack) > 0 {
		top := a.closedStack[len(a.closedStack)-1]
		a.closedStack = a.closedStack[:len(a.closedStack)-1]
		if _, ok := a.bufs.Get(top); ok {
			a.openRel(top, nil, false)
			return
		}
		if _, err := a.proj.T.Stat(top); err != nil {
			continue
		}
		if a.openRel(top, nil, false) != nil {
			return
		}
	}
}

// activateTab makes rel the shown doc of the FOCUSED pane: the one
// activation path the tab click, Ctrl+Tab cycling and the saveAs
// redirect share. Side effects are the tab click's (pane assignment
// plus clearing the diff/markdown-preview surfaces); editor focus
// and LSP attachment are view-level consequences — LSP tracking
// already happened at open — so nothing else is needed.
func (a *App) activateTab(rel string) {
	a.setFocusedPaneDoc(rel)
	a.gitState.diffRel.Set("")
	a.mdPreview.Set(false)
	a.applyBlameInlays()
}

// stepEditor moves activation by delta tabs in tab-bar order
// (the a.tabs sequence the tab bar renders), wrapping at both
// ends; fewer than two tabs is a no-op. Deliberately not VS
// Code's MRU order (T-0040 ruling): the visible order is the
// predictable one.
func (a *App) stepEditor(delta int) {
	tabs := a.tabs.Peek()
	if len(tabs) < 2 && a.bufs != nil {
		tabs = a.bufs.Docs()
	}
	if len(tabs) < 2 {
		return
	}
	idx := -1
	for i, d := range tabs {
		if d.Rel == a.paneDocRelPeek(a.focusedPanePeek()) {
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
	a.activateTab(tabs[next].Rel)
}

// notifyTabs repaints tab chips after an in-place doc mutation
// (Transient pin, Conflict flip). tabs.Set with an equal slice is
// suppressed by the signal equality, so in-place changes go through
// Notify, which wakes exactly the readers of the same value.
func (a *App) notifyTabs() {
	if a.tabs != nil {
		a.tabs.Notify()
	}
}

// closeEditorsToTheRight closes every tab after rel in tab order;
// dirty docs prompt via CloseDoc, exactly like closeOthers.
func (a *App) closeEditorsToTheRight(rel string) {
	if a.bufs == nil {
		return
	}
	docs := a.bufs.Docs()
	idx := -1
	for i, doc := range docs {
		if doc.Rel == rel {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	for _, doc := range docs[idx+1:] {
		a.CloseDoc(doc.Rel)
	}
}

// closeSavedEditors closes only unmodified tabs; dirty tabs stay.
func (a *App) closeSavedEditors() {
	if a.bufs == nil {
		return
	}
	for _, doc := range a.bufs.Docs() {
		if !doc.Buffer.Modified() {
			a.CloseDoc(doc.Rel)
		}
	}
}
