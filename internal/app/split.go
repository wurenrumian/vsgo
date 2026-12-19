package app

import (
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
	"vsgo/internal/locales"
)

// One editor.State must not mount twice (mount detaches and reuses the
// embedded editor); a second group gets its own secondary State.

// splitNarrowWidth is the window width below which an open split
const splitNarrowWidth float32 = 900

// focusedPanePeek returns the focused pane (0 left, 1 right) for the
// legacy two-pane helpers; extra groups report 1.
func (a *App) focusedPanePeek() int {
	if g := a.focusedGroupPeek(); g != nil {
		if groupIndex(a.layout, g.ID) >= 1 {
			return 1
		}
	}
	return 0
}

// focusedDocRel is the focused group's active tab rel (bound read).
func (a *App) focusedDocRel() string {
	if a.layoutVer != nil {
		_ = a.layoutVer.Get()
	}
	if a.focusedGroupID != nil {
		_ = a.focusedGroupID.Get()
	}
	g := a.focusedGroupPeek()
	if g == nil {
		return ""
	}
	_ = g.Ver.Get()
	id := g.Active.Get()
	if t, ok := g.findTab(id); ok {
		return t.Rel
	}
	return ""
}

// focusActiveEditor focuses the focused group's editor surface.
func (a *App) focusActiveEditor() {
	if g := a.focusedGroupPeek(); g != nil {
		if el, ok := a.editorEls[g.ID]; ok && el.Valid() {
			el.Focus()
			return
		}
	}
	if a.editorEl.Valid() {
		a.editorEl.Focus()
	}
}

// focusedEffectiveRelPeek returns the focused group's effective rel:
// its active Markdown preview, else its active tab's rel.
func (a *App) focusedEffectiveRelPeek() string {
	if g := a.focusedGroupPeek(); g != nil {
		if rel := g.Preview.Peek(); rel != "" {
			return rel
		}
		return g.activeRel()
	}
	return ""
}

// setFocusedPaneDoc assigns rel to the focused group.
func (a *App) setFocusedPaneDoc(rel string) {
	if rel == "" {
		return
	}
	a.openTabInFocusedGroup(fileGroupTab(rel))
}

// focusPane makes pane's group the focused one.
func (a *App) focusPane(pane int) {
	if g := a.groupAt(pane); g != nil {
		a.focusGroup(g)
	}
}

// noteEditorInputFocus records which group an editor input event came
// from by its State, so two views of one file route keys correctly.
func (a *App) noteEditorInputFocus(d *buffers.Doc, st *editor.State) {
	if d == nil || st == nil || a.groupCount() < 2 {
		return
	}
	if ew := a.editorWindowFor(d.Rel); ew != nil {
		if wt := ew.tabFor(d.Rel); wt != nil && wt.state == st {
			return // editor-window input never moves host group focus
		}
	}
	if g := a.groupForState(d, st); g != nil && g.ID != a.focusedGroupPeek().ID {
		a.focusGroup(g)
	}
}

// splitEditorRight splits the focused group to the right.
func (a *App) splitEditorRight() { a.splitFocusedGroup(splitAxisRow, false) }

// splitEditorDown splits the focused group downward.
func (a *App) splitEditorDown() { a.splitFocusedGroup(splitAxisColumn, false) }

// splitEditorLeft splits the focused group to the left.
func (a *App) splitEditorLeft() { a.splitFocusedGroup(splitAxisRow, true) }

// splitEditorUp splits the focused group upward.
func (a *App) splitEditorUp() { a.splitFocusedGroup(splitAxisColumn, true) }

// splitFocusedGroup adds a group on the requested axis and copies the
// focused file into it as an independent view (Ctrl+\, D-10).
func (a *App) splitFocusedGroup(axis string, before bool) {
	a.ensureLayout()
	if a.groupCount() >= maxEditorGroups {
		a.toastGroupLimit()
		return
	}
	target := a.focusedGroupPeek()
	if target == nil {
		return
	}
	var copyTab groupTab
	if t, ok := target.activeTab(); ok {
		copyTab = t
	}
	if copyTab.ID == "" {
		a.toastMsg(locales.ToastNoActiveFileToSplit())
		return
	}
	fresh := a.newGroup()
	root, ok := insertGroup(a.layout, target.ID, fresh, axis, before)
	if !ok {
		return
	}
	a.layout = root
	a.openTabInGroup(fresh, copyTab)
	a.focusGroup(fresh)
	a.bumpLayoutVersion()
	a.saveSessionSoon()
}

// closeEditorGroup closes the focused group (Ctrl+K W); a single group
// cannot be closed.
func (a *App) closeEditorGroup() {
	g := a.focusedGroupPeek()
	if g == nil {
		return
	}
	if a.groupCount() < 2 {
		a.toastMsg(locales.ToastLastEditorGroupCannotClose())
		return
	}
	a.closeGroup(g)
}

// toggleEditorGroupLayout flips the root split between left/right and
// top/bottom (Shift+Alt+0).
func (a *App) toggleEditorGroupLayout() {
	if a.layout == nil || a.layout.leaf() {
		return
	}
	if a.layout.Axis == splitAxisRow {
		a.layout.Axis = splitAxisColumn
	} else {
		a.layout.Axis = splitAxisRow
	}
	a.bumpLayoutVersion()
	a.saveSessionSoon()
}

// openSelectedToSide opens the explorer selection in a new right
// group (Ctrl+Enter while the tree has focus).
func (a *App) openSelectedToSide() bool {
	if a.proj == nil || a.treeSel == nil {
		return false
	}
	rel := a.treeSel.Peek()
	if rel == "" {
		return false
	}
	n, ok := a.proj.Find(rel)
	if !ok || n.IsDir {
		return false
	}
	a.openFileToSide(rel)
	return true
}

// openActiveToSide opens the focused file in a new group on the right.
func (a *App) openActiveToSide() {
	if t, ok := a.focusedTab(); ok && t.Kind == tabFile {
		a.openFileToSide(t.Rel)
		return
	}
	a.toastMsg(locales.ToastNoActiveFileToOpenToSide())
}

// openFileToSide opens rel in a fresh group to the right of the focused
// one (file tree's Open to the Side).
func (a *App) openFileToSide(rel string) {
	if rel == "" {
		return
	}
	a.ensureLayout()
	if a.groupCount() >= maxEditorGroups {
		a.toastGroupLimit()
		return
	}
	target := a.focusedGroupPeek()
	if target == nil {
		return
	}
	fresh := a.newGroup()
	root, ok := insertGroup(a.layout, target.ID, fresh, splitAxisRow, false)
	if !ok {
		return
	}
	a.layout = root
	a.openTabInGroup(fresh, fileGroupTab(rel))
	a.focusGroup(fresh)
	a.bumpLayoutVersion()
	a.saveSessionSoon()
}

// openSearchPreview opens rel as a transient preview in the dedicated
// right-hand search group, creating it on first use and reusing it
// afterwards. At the group limit it falls back to the focused group.
func (a *App) openSearchPreview(rel string, pos *editor.Pos) *buffers.Doc {
	a.ensureLayout()
	if a.layout == nil || a.focusedGroupID == nil {
		return a.openPreviewRel(rel, pos)
	}
	focused := a.focusedGroupPeek()
	if focused == nil {
		return a.openPreviewRel(rel, pos)
	}
	// Already visible in the focused group: activate it there instead
	// of duplicating the preview.
	if _, ok := focused.fileTab(rel); ok {
		return a.openPreviewRel(rel, pos)
	}
	if a.searchPreviewGroupID != 0 {
		if g := findEditorGroup(a.layout, a.searchPreviewGroupID); g != nil {
			return a.openPreviewInGroup(g, rel, pos)
		}
		a.searchPreviewGroupID = 0
	}
	// Nothing to keep visible in an empty group: use it.
	if _, ok := focused.activeTab(); !ok {
		return a.openPreviewRel(rel, pos)
	}
	if a.groupCount() >= maxEditorGroups {
		return a.openPreviewRel(rel, pos)
	}
	fresh := a.newGroup()
	root, ok := insertGroup(a.layout, focused.ID, fresh, splitAxisRow, false)
	if !ok {
		return a.openPreviewRel(rel, pos)
	}
	a.layout = root
	a.searchPreviewGroupID = fresh.ID
	a.focusGroup(fresh)
	a.bumpLayoutVersion()
	return a.openPreviewInGroup(fresh, rel, pos)
}

// openPreviewInGroup replaces the transient preview inside g without
// emptying the group first, so repeated replacements never collapse and
// rebuild the search pane or replay its open animation.
func (a *App) openPreviewInGroup(g *editorGroup, rel string, pos *editor.Pos) *buffers.Doc {
	if a.bufs == nil || g == nil {
		return nil
	}
	if d, ok := a.bufs.Get(rel); ok && !d.Transient {
		a.focusGroup(g)
		return a.openRel(rel, pos, false)
	}
	oldRel := a.previewRel
	closeOld := ""
	if oldRel != "" && oldRel != rel {
		if pd, ok := a.bufs.Get(oldRel); ok {
			if g.hasTab(fileGroupTab(oldRel).ID) {
				if pd.Buffer.Modified() {
					pd.Transient = false
					a.previewRel = ""
					a.refreshTabStateFor(oldRel)
				} else {
					closeOld = oldRel
				}
			} else {
				// The previous floating preview lives in another pane:
				// pin it instead of closing, so opening the search split
				// never empties and prunes the pane the user is reading.
				pd.Transient = false
				a.previewRel = ""
				a.refreshTabStateFor(oldRel)
			}
		}
	}
	a.focusGroup(g)
	d := a.openRel(rel, pos, false)
	if d == nil {
		return nil
	}
	if closeOld != "" {
		a.closeDocNow(closeOld)
	}
	d.Transient = true
	a.previewRel = rel
	a.refreshTabStateFor(rel)
	a.saveSessionSoon()
	return d
}

// closeSplitEditor closes the focused group (when more than one exists).
func (a *App) closeSplitEditor() {
	if a.groupCount() <= 1 {
		return
	}
	a.closeGroup(a.focusedGroupPeek())
}

// setMarkdownPreview scopes the whole-pane preview to the focused group,
// so another group's Markdown tab keeps showing its editor.
func (a *App) setMarkdownPreview(on bool) {
	if a.mdPreview == nil {
		return
	}
	var owner *editorGroup
	if !on {
		owner = findEditorGroup(a.layout, a.mdPreviewGroup)
		a.mdPreviewGroup = 0
		if owner != nil {
			owner.bump()
		}
		a.mdPreview.Set(false)
	} else {
		owner = a.focusedGroupPeek()
		if owner != nil {
			a.mdPreviewGroup = owner.ID
			owner.bump()
		}
		a.mdPreview.Set(true)
	}
}

// clearMarkdownPreviewInGroup leaves another group's preview mode alone.
func (a *App) clearMarkdownPreviewInGroup(id int) {
	if a.mdPreview == nil || !a.mdPreview.Peek() {
		return
	}
	if a.mdPreviewGroup == 0 || a.mdPreviewGroup == id {
		a.setMarkdownPreview(false)
	}
}

// openMarkdownPreviewTab opens or activates the focused doc's preview tab.
func (a *App) openMarkdownPreviewTab() {
	rel := a.focusedEffectiveRelPeek()
	if rel == "" || !isMarkdownPath(displayRelForMarkdown(rel, a.bufsDoc(rel))) {
		a.toastMsg(locales.ToastMarkdownPreviewOnlyMarkdown())
		return
	}
	g := a.focusedGroupPeek()
	a.openTabInGroup(g, markdownPreviewGroupTab(rel))
	a.activateTabInGroup(g, markdownPreviewGroupTab(rel).ID)
	a.saveSessionSoon()
}

// openMarkdownPreviewToSide splits a lone group right with its
// source kept left and the preview tab in the new group; with
// groups already present it opens/activates the preview in the
// focused group (editor.action.markdownPreviewToSide).
func (a *App) openMarkdownPreviewToSide() {
	rel := a.focusedEffectiveRelPeek()
	if rel == "" || !isMarkdownPath(displayRelForMarkdown(rel, a.bufsDoc(rel))) {
		a.toastMsg(locales.ToastMarkdownPreviewOnlyMarkdown())
		return
	}
	if a.groupCount() > 1 {
		a.openMarkdownPreviewTab()
		return
	}
	a.splitFocusedGroup(splitAxisRow, false)
	if a.groupCount() < 2 {
		return
	}
	g := a.focusedGroupPeek()
	if g == nil {
		return
	}
	if ft, ok := g.fileTab(rel); ok {
		g.removeTab(ft.ID)
	}
	a.openTabInGroup(g, markdownPreviewGroupTab(rel))
	a.activateTabInGroup(g, markdownPreviewGroupTab(rel).ID)
	a.saveSessionSoon()
}

// markdownPreviewOpenMode reports how rel's preview is currently
// showing: "pane", "tab", "side", or "" when none is open.
func (a *App) markdownPreviewOpenMode(rel string) string {
	if a.mdPreview != nil && a.mdPreview.Peek() {
		g := findEditorGroup(a.layout, a.mdPreviewGroup)
		if g == nil {
			g = a.focusedGroupPeek()
		}
		if g != nil && g.activeRel() == rel {
			return "pane"
		}
	}
	var previewG *editorGroup
	walkGroups(a.layout, func(g *editorGroup) {
		if t, ok := g.activeTab(); ok && t.Kind == tabMDPreview && t.Rel == rel {
			previewG = g
		}
	})
	if previewG == nil {
		return ""
	}
	side := false
	walkGroups(a.layout, func(g *editorGroup) {
		if g != previewG {
			if t, ok := g.activeTab(); ok && t.Kind == tabFile && t.Rel == rel {
				side = true
			}
		}
	})
	if side {
		return "side"
	}
	return "tab"
}

// markdownSidePreviewGroup returns the group holding rel's preview tab
// when another group keeps the source open beside it, else nil.
func (a *App) markdownSidePreviewGroup(rel string) *editorGroup {
	if a.markdownPreviewOpenMode(rel) != "side" {
		return nil
	}
	var out *editorGroup
	walkGroups(a.layout, func(g *editorGroup) {
		if t, ok := g.activeTab(); ok && t.Kind == tabMDPreview && t.Rel == rel {
			out = g
		}
	})
	return out
}

// startGroupRetract begins collapsing g out of its parent split before
// done prunes it; false when no visible split branch can animate it.
func (a *App) startGroupRetract(g *editorGroup, done func()) bool {
	if g == nil || a.layout == nil || done == nil || a.groupCount() < 2 || a.narrowGroups() {
		return false
	}
	branch := findParentBranch(a.layout, g.ID)
	if branch == nil {
		return false
	}
	if branch.retract != nil {
		return true
	}
	content, ok := a.groupContents[g.ID]
	if !ok || !content.Valid() {
		return false
	}
	b := content.Bounds()
	extent := b.W
	if branch.Axis == splitAxisColumn {
		extent = b.H
		if bar, ok := a.groupTabBars[g.ID]; ok && bar.Valid() {
			extent += bar.Bounds().H
		}
	}
	if extent <= 0 {
		return false
	}
	second := branch.Second != nil && branch.Second.Group == g
	branch.retract = &splitRetract{groupID: g.ID, second: second, extent: extent + editorGroupGap, done: done}
	if a.focusedGroupPeek() == g {
		groups := a.leafGroups()
		idx := 0
		for i, grp := range groups {
			if grp == g {
				idx = i
				break
			}
		}
		rest := make([]*editorGroup, 0, len(groups)-1)
		for _, grp := range groups {
			if grp != g {
				rest = append(rest, grp)
			}
		}
		if len(rest) > 0 {
			if idx >= len(rest) {
				idx = len(rest) - 1
			}
			if a.focusedGroupID != nil {
				a.focusedGroupID.Set(rest[idx].ID)
			}
		}
	}
	a.bumpLayoutVersion()
	return true
}

// closeMarkdownPreviewFor closes rel's visible preview in any mode;
// a side preview's emptied group is pruned so no blank pane remains.
func (a *App) closeMarkdownPreviewFor(rel string) {
	if a.markdownPreviewOpenMode(rel) == "pane" {
		a.setMarkdownPreview(false)
		return
	}
	if g := a.markdownSidePreviewGroup(rel); g != nil && len(g.Tabs) == 1 {
		if a.startGroupRetract(g, func() { a.closeSidePreviewGroupNow(g, rel) }) {
			return
		}
	}
	a.closeMarkdownPreviewNow(rel)
}

func (a *App) closeMarkdownPreviewNow(rel string) {
	a.closeMarkdownPreviewTab(rel)
	a.pruneEmptyGroups()
}

// closeSidePreviewGroupNow finishes a retracted side preview without
// touching a preview the user may have reopened in another group meanwhile.
func (a *App) closeSidePreviewGroupNow(g *editorGroup, rel string) {
	if g == nil || findEditorGroup(a.layout, g.ID) == nil {
		return
	}
	if g.Preview.Peek() == rel {
		g.Preview.Set("")
	}
	g.removeTab(markdownPreviewGroupTab(rel).ID)
	if !a.pruneEmptyGroups() {
		a.groupTabsChanged()
	}
}

// openMarkdownPreviewMode opens rel's preview in mode (pane|tab|side)
// in the focused group, closing any other open mode first.
func (a *App) openMarkdownPreviewMode(rel, mode string) {
	if open := a.markdownPreviewOpenMode(rel); open != "" && open != mode {
		a.closeMarkdownPreviewFor(rel)
	}
	switch mode {
	case "tab":
		a.openMarkdownPreviewTab()
	case "side":
		a.openMarkdownPreviewToSide()
	default:
		a.setMarkdownPreview(true)
	}
}

// toggleMarkdownPreviewToSide is the split-icon / Ctrl+Shift+V
// behavior: open the side preview, or close it when already open.
func (a *App) toggleMarkdownPreviewToSide() {
	rel := a.focusedEffectiveRelPeek()
	if rel == "" || !isMarkdownPath(displayRelForMarkdown(rel, a.bufsDoc(rel))) {
		a.toastMsg(locales.ToastMarkdownPreviewOnlyMarkdown())
		return
	}
	if open := a.markdownPreviewOpenMode(rel); open != "" {
		a.closeMarkdownPreviewFor(rel)
		if open == "side" {
			return
		}
	}
	a.openMarkdownPreviewToSide()
}

// toggleMarkdownPreviewBySetting is the eye-button behavior: open
// or close the preview in the remembered markdownPreviewMode.
func (a *App) toggleMarkdownPreviewBySetting() {
	rel := a.focusedEffectiveRelPeek()
	if rel == "" || !isMarkdownPath(displayRelForMarkdown(rel, a.bufsDoc(rel))) {
		a.toastMsg(locales.ToastMarkdownPreviewOnlyMarkdown())
		return
	}
	mode := a.effectiveMarkdownPreviewMode()
	if a.markdownPreviewOpenMode(rel) == mode {
		a.closeMarkdownPreviewFor(rel)
		return
	}
	a.openMarkdownPreviewMode(rel, mode)
}

// applyMarkdownPreviewModeChoice remembers mode and immediately
// opens the preview in it (the eye menu's ▾ choices).
func (a *App) applyMarkdownPreviewModeChoice(mode string) {
	rel := a.focusedEffectiveRelPeek()
	if rel == "" || !isMarkdownPath(displayRelForMarkdown(rel, a.bufsDoc(rel))) {
		a.toastMsg(locales.ToastMarkdownPreviewOnlyMarkdown())
		return
	}
	if err := a.setUserPref("markdownPreviewMode", jsonStringRaw(mode)); err != nil {
		a.toastError(err.Error())
		return
	}
	if a.markdownPreviewOpenMode(rel) != mode {
		a.openMarkdownPreviewMode(rel, mode)
	}
}

// displayRelForMarkdown resolves the path used for the Markdown
func displayRelForMarkdown(rel string, d *buffers.Doc) string {
	if d != nil && d.External() {
		return d.Abs
	}
	return rel
}

// closeMarkdownPreviewTab closes rel's preview tabs in every group.
func (a *App) closeMarkdownPreviewTab(rel string) {
	walkGroups(a.layout, func(g *editorGroup) {
		if g.Preview.Peek() == rel {
			g.Preview.Set("")
		}
		g.removeTab(markdownPreviewGroupTab(rel).ID)
	})
	a.groupTabsChanged()
}

// activateMarkdownPreviewTab shows rel's preview tab in the focused group.
func (a *App) activateMarkdownPreviewTab(rel string) {
	g := a.focusedGroupPeek()
	if g == nil {
		return
	}
	if _, ok := g.findTab(markdownPreviewGroupTab(rel).ID); !ok {
		a.openTabInGroup(g, markdownPreviewGroupTab(rel))
	}
	a.activateTabInGroup(g, markdownPreviewGroupTab(rel).ID)
}

func (a *App) bufsDoc(rel string) *buffers.Doc {
	if a.bufs == nil {
		return nil
	}
	d, _ := a.bufs.Get(rel)
	return d
}
