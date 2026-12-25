package app

import (
	"path"
	"slices"
	"strconv"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
	"vsgo/internal/locales"
)

// resetLayout starts a fresh single-group layout (project open/reset).
func (a *App) resetLayout() {
	a.cancelTabDrag()
	walkGroups(a.layout, a.stopGroupMotion)
	a.previewDiffID = ""
	a.groupSeq = 0
	a.primaryGroup = map[string]int{}
	a.editorEls = map[int]ui.Element{}
	a.groupTabBars = map[int]ui.Element{}
	a.groupContents = map[int]ui.Element{}
	a.tabChips = map[int]map[string]ui.Element{}
	a.tabTitles = map[int]map[string]ui.Element{}
	a.wiredStates = map[*editor.State]bool{}
	a.stickyControllers = map[int]*stickyController{}
	a.tabScrolls = map[int]*ui.ScrollState{}
	a.resetLSPRequests()
	switching := a.layout != nil && a.activeBundle != nil
	g := a.newGroup()
	if switching {
		g.enterPending = true
		g.enterDY = 4
	}
	a.layout = freshNode(g)
	a.focusedGroupID.Set(g.ID)
	a.bumpLayoutVersion()
	a.syncFocusedTabState()
}

func (a *App) newGroup() *editorGroup {
	a.groupSeq++
	return newEditorGroup(a.groupSeq, nil, nil)
}

func (a *App) ensureLayout() {
	if a.layout == nil && a.activeRel != nil && a.focusedGroupID != nil && a.layoutVer != nil {
		a.resetLayout()
	}
}

func (a *App) groupCount() int { return countGroups(a.layout) }

// focusedGroupPeek resolves the focused leaf; a stale ID falls back to
// the first leaf without mutating focus (safe during render).
func (a *App) focusedGroupPeek() *editorGroup {
	a.ensureLayout()
	if a.layout == nil || a.focusedGroupID == nil {
		return nil
	}
	if g := findEditorGroup(a.layout, a.focusedGroupID.Peek()); g != nil {
		return g
	}
	return firstGroup(a.layout)
}

func (a *App) groupAt(index int) *editorGroup { return groupAt(a.layout, index) }

func (a *App) relTabCount(rel string) int {
	n := 0
	walkGroups(a.layout, func(g *editorGroup) {
		if _, ok := g.fileTab(rel); ok {
			n++
		}
	})
	if a.editorWindowFor(rel) != nil {
		n++
	}
	return n
}

func (a *App) groupActiveDoc(g *editorGroup) *buffers.Doc {
	if g == nil || a.bufs == nil {
		return nil
	}
	if t, ok := g.activeTab(); ok {
		if d, ok := a.bufs.Get(t.Rel); ok {
			return d
		}
	}
	return nil
}

// focusGroup makes g the focused leaf and saves the outgoing doc under
// onFocusChange autosave.
func (a *App) focusGroup(g *editorGroup) {
	if g == nil {
		return
	}
	if prev := a.focusedGroupPeek(); prev != nil && prev.ID != g.ID {
		a.saveOnFocusChange(a.groupActiveDoc(prev))
	}
	a.focusedGroupID.Set(g.ID)
	a.syncFocusedTabState()
	if el, ok := a.editorEls[g.ID]; ok && el.Valid() {
		el.Focus()
		g.focusPending = false
	} else {
		g.focusPending = true
	}
	a.saveSessionSoon()
}

func (a *App) focusGroupIndex(index int) {
	if g := a.groupAt(index); g != nil {
		a.focusGroup(g)
		return
	}
	if index >= 0 {
		a.toastMsg(locales.ToastEditorGroupNotOpen(strconv.Itoa(index + 1)))
	}
}

func (a *App) focusNextGroup() {
	if a.groupCount() < 2 {
		return
	}
	groups := a.leafGroups()
	idx := 0
	for i, g := range groups {
		if g.ID == a.focusedGroupPeek().ID {
			idx = i
		}
	}
	a.focusGroup(groups[(idx+1)%len(groups)])
}

func (a *App) leafGroups() []*editorGroup {
	var groups []*editorGroup
	walkGroups(a.layout, func(g *editorGroup) { groups = append(groups, g) })
	return groups
}

// openTabInFocusedGroup opens/activates a tab in the focused group.
func (a *App) openTabInFocusedGroup(t groupTab) {
	a.openTabInGroup(a.focusedGroupPeek(), t)
}

// openTabInGroup adds or activates t in g. A file already shown in
// another group opens here as a second view sharing the buffer (D-10).
func (a *App) openTabInGroup(g *editorGroup, t groupTab) {
	if g == nil {
		return
	}
	if _, ok := g.findTab(t.ID); ok {
		g.Active.Set(t.ID)
		g.touchMRU(t.ID)
		if t.Kind == tabMDPreview {
			g.Preview.Set(t.Rel)
		} else {
			g.Preview.Set("")
		}
		if t.Kind == tabFile {
			a.ensureStateForTab(g, t)
		}
		g.bump()
		a.syncFocusedTabState()
		a.scrollActiveTabIntoView(g)
		return
	}

	g.addTab(t)
	if t.Kind == tabFile {
		a.ensureStateForTab(g, t)
	}
	a.syncFocusedTabState()
	a.scrollActiveTabIntoView(g)
}

// activateTabInGroup activates one tab and focuses its group.
func (a *App) activateTabInGroup(g *editorGroup, id string) {
	if g == nil {
		return
	}
	t, ok := g.findTab(id)
	if !ok {
		return
	}
	if prev := a.groupActiveDoc(a.focusedGroupPeek()); prev != nil && prev.Rel != t.Rel {
		if t.Kind == tabFile {
			a.pushCurrent()
		}
		a.saveOnFocusChange(prev)
	}
	g.Active.Set(id)
	g.touchMRU(id)
	if t.Kind == tabMDPreview {
		g.Preview.Set(t.Rel)
	} else {
		g.Preview.Set("")
	}
	g.bump()
	a.focusedGroupID.Set(g.ID)
	a.clearMarkdownPreviewInGroup(g.ID)
	a.syncFocusedTabState()
	a.scrollActiveTabIntoView(g)
	if t.Kind == tabFile {
		a.autoRevealRel(t.Rel)
	}
	a.applyBlameInlays()
	a.saveSessionSoon()
}

// closeTabInGroup closes one tab. Only the last view of a dirty file
// asks to save/discard; earlier views just drop the tab (D-11).
func (a *App) closeTabInGroup(g *editorGroup, id string) {
	if g == nil {
		return
	}
	t, ok := g.findTab(id)
	if !ok {
		return
	}
	if t.ID == a.previewDiffID {
		a.previewDiffID = ""
	}
	if a.tabDrag != nil && a.tabDrag.From == g.ID && a.tabDrag.Tab.ID == id {
		a.cancelTabDrag()
	}
	if t.Kind == tabMDPreview && len(g.Tabs) == 1 && a.markdownSidePreviewGroup(t.Rel) == g {
		if a.startGroupRetract(g, func() {
			if _, ok := g.findTab(id); ok {
				g.removeTab(id)
			}
			if a.pruneEmptyGroups() {
				return
			}
			a.groupTabsChanged()
		}) {
			return
		}
	}
	if t.Kind == tabFile && a.relTabCount(t.Rel) == 1 {
		a.CloseDoc(t.Rel)
		return
	}
	if t.Kind == tabFile {
		a.releaseTabState(g, t)
	}
	g.removeTab(id)
	if a.pruneEmptyGroups() {
		return
	}
	a.groupTabsChanged()
}

func (a *App) closeOthersInGroup(g *editorGroup, keep string) {
	if g == nil {
		return
	}
	for _, t := range slices.Clone(g.Tabs) {
		if t.ID != keep {
			a.closeTabInGroup(g, t.ID)
		}
	}
}

func (a *App) closeAllInGroup(g *editorGroup) {
	if g == nil {
		return
	}
	for _, t := range slices.Clone(g.Tabs) {
		a.closeTabInGroup(g, t.ID)
	}
}

func (a *App) closeTabsToRightInGroup(g *editorGroup, id string) {
	if g == nil {
		return
	}
	idx := g.tabIndex(id)
	if idx < 0 {
		return
	}
	for _, t := range slices.Clone(g.Tabs[idx+1:]) {
		a.closeTabInGroup(g, t.ID)
	}
}

func (a *App) closeSavedInGroup(g *editorGroup) {
	if g == nil || a.bufs == nil {
		return
	}
	for _, t := range slices.Clone(g.Tabs) {
		d, ok := a.bufs.Get(t.Rel)
		if !ok || !d.Buffer.Modified() {
			a.closeTabInGroup(g, t.ID)
		}
	}
}

// refreshEditorElMirrors repoints the legacy editorEl/editorEl2
// shortcuts at the first two surviving groups after a structural change.
func (a *App) refreshEditorElMirrors() {
	a.editorEl = ui.Element{}
	a.editorEl2 = ui.Element{}
	for i, g := range a.leafGroups() {
		el, ok := a.editorEls[g.ID]
		if !ok {
			continue
		}
		switch i {
		case 0:
			a.editorEl = el
		case 1:
			a.editorEl2 = el
		}
	}
}

// removeEmptyGroup detaches one empty leaf and drops its cached UI/state.
// Callers keep at least one group in the tree.
func (a *App) removeEmptyGroup(g *editorGroup) {
	if g == nil || a.layout == nil || len(g.Tabs) > 0 {
		return
	}
	a.layout = removeGroupNode(a.layout, g.ID)
	if g.minimap != nil {
		g.minimap.stopThumbMotion()
	}
	for rel, st := range g.States {
		if st != nil {
			a.releaseEditorState(st)
		}
		delete(g.States, rel)
		if a.primaryGroup[rel] == g.ID {
			delete(a.primaryGroup, rel)
		}
	}
	for id := range g.Diffs {
		delete(g.Diffs, id)
	}
	for id := range g.Loading {
		delete(g.Loading, id)
	}
	for id := range g.DiffGen {
		delete(g.DiffGen, id)
	}
	for rel, p := range a.pendingGoto {
		if p.Group == g.ID {
			delete(a.pendingGoto, rel)
		}
	}
	delete(a.editorEls, g.ID)
	delete(a.groupTabBars, g.ID)
	delete(a.groupContents, g.ID)
	delete(a.tabChips, g.ID)
	delete(a.tabTitles, g.ID)
	delete(a.stickyControllers, g.ID)
	delete(a.tabScrolls, g.ID)
	if a.mdPreviewGroup == g.ID {
		a.setMarkdownPreview(false)
	}
}

// pruneEmptyGroups collapses empty leaves so closing the last tab of a
// group (or moving it out) reclaims the space. It keeps one group when
// every leaf is empty and moves focus to the neighbor at the old slot.
func (a *App) pruneEmptyGroups() bool { return a.pruneEmptyGroupsMode(true) }

func (a *App) pruneEmptyGroupsQuiet() bool { return a.pruneEmptyGroupsMode(false) }

func (a *App) pruneEmptyGroupsMode(persist bool) bool {
	if a.layout == nil {
		return false
	}
	groups := a.leafGroups()
	if len(groups) <= 1 {
		return false
	}
	focused := a.focusedGroupPeek()
	focusID, focusIdx := 0, 0
	for i, g := range groups {
		if g == focused {
			focusID, focusIdx = g.ID, i
			break
		}
	}
	var remove []*editorGroup
	for _, g := range groups {
		if len(g.Tabs) == 0 {
			remove = append(remove, g)
		}
	}
	if len(remove) == 0 {
		return false
	}
	if len(remove) == len(groups) {
		keep := groups[0]
		if focused != nil && len(focused.Tabs) == 0 {
			keep = focused
		}
		kept := remove[:0]
		for _, g := range remove {
			if g != keep {
				kept = append(kept, g)
			}
		}
		remove = kept
	}
	for _, g := range remove {
		a.removeEmptyGroup(g)
	}
	if a.layout == nil {
		a.layout = freshNode(a.newGroup())
	}
	groups = a.leafGroups()
	if len(groups) == 0 {
		return false
	}
	if findEditorGroup(a.layout, focusID) == nil {
		idx := focusIdx
		if idx >= len(groups) {
			idx = len(groups) - 1
		}
		if idx < 0 {
			idx = 0
		}
		if a.focusedGroupID != nil {
			a.focusedGroupID.Set(groups[idx].ID)
		}
	}
	a.refreshEditorElMirrors()
	a.bumpLayoutVersion()
	if persist {
		a.saveSessionSoon()
	}
	return true
}

// closeGroup removes g atomically: every last-reference dirty doc must
// be confirmed first, and any cancel keeps the whole group (D-11).
func (a *App) closeGroup(g *editorGroup) {
	if g == nil || a.layout == nil {
		return
	}
	if len(g.Tabs) == 1 && g.Tabs[0].Kind == tabMDPreview && a.markdownSidePreviewGroup(g.Tabs[0].Rel) == g {
		if a.startGroupRetract(g, func() { a.closeGroupNow(g) }) {
			return
		}
	}
	a.closeGroupNow(g)
}

func (a *App) closeGroupNow(g *editorGroup) {
	if g == nil || a.layout == nil {
		return
	}
	if a.tabDrag != nil && a.tabDrag.From == g.ID {
		a.cancelTabDrag()
	}
	var closeRels []string
	for _, t := range g.Tabs {
		if t.Kind != tabFile || a.relTabCount(t.Rel) > 1 {
			continue
		}
		d, ok := a.bufs.Get(t.Rel)
		if !ok || !d.Buffer.Modified() {
			closeRels = append(closeRels, t.Rel)
			continue
		}
		switch confirmClose(a, d) {
		case closeSave:
			if !a.saveDocWithOptions(d, saveOptions{intent: saveIntentCloseTab}) || d.Buffer.Modified() {
				return
			}
			a.clearPendingSave(d, false)
		case closeDiscard:
		default:
			return
		}
		closeRels = append(closeRels, t.Rel)
	}
	for _, t := range g.Tabs {
		if t.Kind == tabFile {
			a.releaseTabState(g, t)
		}
	}
	idx := groupIndex(a.layout, g.ID)
	a.layout = removeGroupNode(a.layout, g.ID)
	if a.layout == nil {
		a.layout = freshNode(a.newGroup())
		idx = 0
	}
	for _, t := range g.Tabs {
		delete(g.Diffs, t.ID)
		delete(g.States, t.Rel)
	}
	for _, rel := range closeRels {
		if _, ok := a.bufs.Get(rel); ok {
			a.closeDocNoConfirm(rel)
			a.pushClosed(rel)
		}
	}
	groups := a.leafGroups()
	if idx >= len(groups) {
		idx = len(groups) - 1
	}
	if idx < 0 {
		idx = 0
	}
	delete(a.editorEls, g.ID)
	delete(a.groupTabBars, g.ID)
	delete(a.groupContents, g.ID)
	delete(a.tabChips, g.ID)
	delete(a.tabTitles, g.ID)
	delete(a.stickyControllers, g.ID)
	delete(a.tabScrolls, g.ID)
	a.refreshEditorElMirrors()
	a.dropStalePreviewDiff()
	if a.mdPreviewGroup == g.ID {
		a.setMarkdownPreview(false)
	}
	a.focusedGroupID.Set(groups[idx].ID)
	a.bumpLayoutVersion()
	a.saveSessionSoon()
}

// rekeyGroupTabs follows Save As: the file tab keeps its slot but its
// rel/ID change, and non-file tabs for the old rel are dropped.
func (a *App) rekeyGroupTabs(oldRel, newRel string) {
	if a.tabDrag != nil && a.tabDrag.Tab.Rel == oldRel {
		a.cancelTabDrag()
	}
	walkGroups(a.layout, func(g *editorGroup) {
		for _, t := range slices.Clone(g.Tabs) {
			if t.Rel != oldRel {
				continue
			}
			if t.Kind != tabFile {
				if t.ID == a.previewDiffID {
					a.previewDiffID = ""
				}
				g.removeTab(t.ID)
				continue
			}
			wasActive := g.Active.Peek() == t.ID
			nt := fileGroupTab(newRel)
			idx := g.tabIndex(t.ID)
			if idx < 0 {
				continue
			}
			g.Tabs[idx] = nt
			if st := g.States[oldRel]; st != nil {
				st.Label = newRel
				g.States[newRel] = st
				delete(g.States, oldRel)
			}
			if g.Preview.Peek() == oldRel {
				g.Preview.Set("")
			}
			if wasActive {
				g.Active.Set(nt.ID)
			}
		}
		g.bump()
	})
	if a.primaryGroup == nil {
		a.primaryGroup = map[string]int{}
	}
	primary := a.primaryGroup[oldRel]
	delete(a.primaryGroup, oldRel)
	if primary != 0 && findEditorGroup(a.layout, primary) != nil {
		a.primaryGroup[newRel] = primary
	} else {
		a.primaryGroup[newRel] = a.focusedGroupPeek().ID
	}
	a.pruneEmptyGroups()
	a.groupTabsChanged()
}

// removeRelTabs drops every tab showing rel from every group.
func (a *App) removeRelTabs(rel string) {
	if a.tabDrag != nil && a.tabDrag.Tab.Rel == rel {
		a.cancelTabDrag()
	}
	walkGroups(a.layout, func(g *editorGroup) {
		for _, t := range slices.Clone(g.Tabs) {
			if t.Rel == rel {
				if t.Kind == tabFile {
					a.dropRelState(g, rel)
				}
				if t.ID == a.previewDiffID {
					a.previewDiffID = ""
				}
				g.removeTab(t.ID)
			}
		}
	})
	delete(a.primaryGroup, rel)
	a.pruneEmptyGroups()
	a.dropStalePreviewDiff()
}

// groupTabsChanged updates focused-tab state and schedules session save.
func (a *App) groupTabsChanged() {
	a.dropStalePreviewDiff()
	a.syncFocusedTabState()
	a.saveSessionSoon()
}

func (a *App) bumpLayoutVersion() {
	if a.layoutVer != nil {
		a.layoutVer.Update(func(v int) int { return v + 1 })
	}
	a.syncFocusedTabState()
}

func (a *App) focusedGroupIndex() int {
	if g := a.focusedGroupPeek(); g != nil {
		return groupIndex(a.layout, g.ID)
	}
	return 0
}

func (a *App) markdownPreviewRels() []string {
	var out []string
	walkGroups(a.layout, func(g *editorGroup) {
		for _, t := range g.Tabs {
			if t.Kind == tabMDPreview && !slices.Contains(out, t.Rel) {
				out = append(out, t.Rel)
			}
		}
	})
	return out
}

// syncFocusedTabState keeps activeRel and the focused diff/commit tab
// state aligned with the editor group tree.
func (a *App) syncFocusedTabState() {
	if a.layout == nil || a.activeRel == nil {
		return
	}
	a.activeRel.Set(firstGroup(a.layout).activeRel())
	a.syncFocusedTabMirrors(a.focusedGroupPeek())
}

func (a *App) syncFocusedTabMirrors(g *editorGroup) {
	var diffRel, commitRel string
	var ds *editor.DiffState
	if g != nil {
		if t, ok := g.activeTab(); ok {
			switch t.Kind {
			case tabDiff:
				diffRel = t.Rel
				ds = g.Diffs[t.ID]
			case tabCommitDiff:
				commitRel = t.Rel
				ds = g.Diffs[t.ID]
			}
		}
	}
	a.diffState = ds
	if a.gitState != nil {
		a.gitState.diffRel.Set(diffRel)
		a.gitState.commitDiff.Set(commitRel)
	}
}

// docNameForTab resolves a tab's short display name.
func (a *App) docNameForTab(rel string) string {
	if a.bufs != nil {
		if d, ok := a.bufs.Get(rel); ok {
			return d.Name()
		}
	}
	return path.Base(rel)
}

// focusedTab is the focused group's active tab.
func (a *App) focusedTab() (groupTab, bool) {
	if g := a.focusedGroupPeek(); g != nil {
		return g.activeTab()
	}
	return groupTab{}, false
}

func (a *App) focusedFileRel() string {
	if t, ok := a.focusedTab(); ok {
		return t.Rel
	}
	return ""
}

func (a *App) toastGroupLimit() {
	a.toastMsg(locales.ToastEditorGroupsLimited(strconv.Itoa(maxEditorGroups)))
}
