package app

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
)

// editorWindowTab is one file tab inside a satellite editor window.
type editorWindowTab struct {
	rel         string
	doc         *buffers.Doc
	state       *editor.State
	ownsPrimary bool // state == doc.State (taken over on detach)
	returnGroup int
	returnIndex int // -1 = append at the focused group end on return
}

// editorWindow is a satellite editor-only window (D-20): it shares the
// owner App's Doc/Buffer/LSP with the workbench, holds no project
// ownership, and never enters the orchestrator entries or Windows[].
// One host App owns at most one editor window, holding many tabs.
type editorWindow struct {
	owner       *App
	win         *mygo.Window
	tabs        []*editorWindowTab
	active      string // rel of the active tab, "" = first
	ver         *ui.Signal[int]
	title       string
	id          int
	el          ui.Element
	elRel       string
	cleaned     bool
	ctx         *ui.Context
	toast       func(string)
	toastAction func(string, string, func())
	dragRel     string
	dragStart   ui.Point
	dragActive  bool
}

func (ew *editorWindow) tabFor(rel string) *editorWindowTab {
	if ew == nil {
		return nil
	}
	for _, t := range ew.tabs {
		if t.rel == rel {
			return t
		}
	}
	return nil
}

func (ew *editorWindow) activeTab() *editorWindowTab {
	if ew == nil || len(ew.tabs) == 0 {
		return nil
	}
	if ew.active != "" {
		if t := ew.tabFor(ew.active); t != nil {
			return t
		}
	}
	return ew.tabs[0]
}

func (ew *editorWindow) bump() {
	if ew != nil && ew.ver != nil {
		ew.ver.Update(func(v int) int { return v + 1 })
	}
}

func (ew *editorWindow) syncTitle() {
	if ew == nil {
		return
	}
	title := ""
	if t := ew.activeTab(); t != nil {
		title = filepath.Base(t.rel)
	}
	ew.title = title
	if ew.win != nil {
		ew.win.SetTitle(title)
	}
}

func (ew *editorWindow) activateTab(rel string) {
	if ew == nil || ew.tabFor(rel) == nil {
		return
	}
	ew.active = rel
	ew.syncTitle()
	ew.bump()
}

func (ew *editorWindow) focusEditor() {
	if ew != nil && ew.el.Valid() {
		ew.el.Focus()
	}
}

func (a *App) editorWindowFor(rel string) *editorWindow {
	if a == nil || a.orchestrator == nil {
		return nil
	}
	for _, ew := range a.orchestrator.editorWindows {
		if ew.owner != a {
			continue // another workbench window's satellite is not this App's
		}
		if ew.tabFor(rel) != nil {
			return ew
		}
	}
	return nil
}

func (a *App) editorWindowTabFor(rel string) (*editorWindow, *editorWindowTab) {
	ew := a.editorWindowFor(rel)
	if ew == nil {
		return nil, nil
	}
	return ew, ew.tabFor(rel)
}

// soleEditorWindow returns the owner's one editor window, if any.
func (a *App) soleEditorWindow() *editorWindow {
	if a == nil || a.orchestrator == nil {
		return nil
	}
	for _, ew := range a.orchestrator.editorWindows {
		if ew.owner == a {
			return ew
		}
	}
	return nil
}

// virtualReturnIndex converts a group index captured while other tabs
// sit in the editor window into the index the tab would hold if they
// were all returned: each already-out tab at or before it shifts it.
func virtualReturnIndex(idx int, existing []*editorWindowTab, groupID int) int {
	out := idx
	for _, t := range existing {
		if t.returnGroup == groupID && t.returnIndex >= 0 && t.returnIndex <= out {
			out++
		}
	}
	return out
}

func (ew *editorWindow) addTab(t *editorWindowTab) *editorWindowTab {
	if ew == nil || t == nil {
		return nil
	}
	if cur := ew.tabFor(t.rel); cur != nil {
		ew.activateTab(t.rel)
		return cur
	}
	ew.tabs = append(ew.tabs, t)
	ew.activateTab(t.rel)
	return t
}

// getOrCreateEditorWindow returns the owner's editor window, creating
// the one native window on first use. A configured opener returning
// no window is a creation failure (nil); the default opener returns
// nil only headless, where the record is the whole point.
func (a *App) getOrCreateEditorWindow() *editorWindow {
	if ew := a.soleEditorWindow(); ew != nil {
		return ew
	}
	o := a.Orchestrator()
	o.nextEditorID++
	ew := &editorWindow{
		owner: a, id: o.nextEditorID, ver: ui.NewSignal(0),
	}
	o.editorWindows = append(o.editorWindows, ew)
	custom := o.openEditorNative != nil
	openNative := o.openEditorNative
	if openNative == nil {
		openNative = defaultOpenEditorNative
	}
	ew.win = openNative(ew)
	if ew.win == nil && custom {
		o.editorWindows = slices.DeleteFunc(o.editorWindows, func(x *editorWindow) bool { return x == ew })
		return nil
	}
	if ew.win != nil {
		// No OnClose veto: closing the window returns the tabs to the host.
		ew.win.OnClosed(func() { a.closeEditorWindow(ew, true) })
		ew.win.OnFocus(func() { a.activeEditorWindow = ew })
		ew.win.OnBlur(func() {
			if a.activeEditorWindow == ew {
				a.activeEditorWindow = nil
			}
		})
	}
	return ew
}

func (a *App) focusEditorWindow(ew *editorWindow) {
	if ew != nil && ew.win != nil {
		ew.win.Show()
		ew.win.Focus()
	}
}

func defaultOpenEditorNative(ew *editorWindow) *mygo.Window {
	if !mygo.App.IsReady() || ew == nil || ew.owner == nil {
		return nil
	}
	owner := ew.owner
	return mygo.NewWindow(mygo.WindowOptions{
		Title:         "Editor",
		Width:         900,
		Height:        700,
		MinWidth:      480,
		MinHeight:     320,
		TitleBarStyle: mygo.TitleBarHidden,
		StateKey:      fmt.Sprintf("editor-%s-%d", owner.slotID(), ew.id),
		Content:       ui.View(func() { owner.editorWindowView(ew) }),
	})
}

// openEditorWindow opens (or focuses) the editor window tab for rel with a
// fresh secondary state. Used outside the detach path; detachTabToEditorWindow
// prepares the state itself (primary takeover when possible).
func (a *App) openEditorWindow(rel string, returnGroup, returnIndex int) *editorWindow {
	if ew := a.editorWindowFor(rel); ew != nil {
		a.pinPreviewForEditorWindow(rel)
		ew.activateTab(rel)
		a.focusEditorWindow(ew)
		return ew
	}
	if a.bufs == nil {
		return nil
	}
	d, ok := a.bufs.Get(rel)
	if !ok || d.State == nil {
		return nil
	}
	st := a.newSecondaryEditorState(d)
	if st == nil {
		return nil
	}
	a.applyFontPrefsToState(st)
	ew := a.getOrCreateEditorWindow()
	if ew == nil {
		delete(a.wiredStates, st)
		return nil
	}
	ew.addTab(&editorWindowTab{
		rel: rel, doc: d, state: st, ownsPrimary: false,
		returnGroup: returnGroup, returnIndex: returnIndex,
	})
	a.pinPreviewForEditorWindow(rel)
	return ew
}

// openInEditorWindow brings rel into the editor window without landing
// it in the host layout: a layout tab detaches (takeover rules), an
// already-open doc joins with a secondary state, and an unopened file
// is opened through the project transport first.
func (a *App) openInEditorWindow(rel string, pos *editor.Pos) *editorWindowTab {
	if rel == "" || a.bufs == nil || a.proj == nil {
		return nil
	}
	if ew, t := a.editorWindowTabFor(rel); ew != nil && t != nil {
		a.pinPreviewForEditorWindow(rel)
		ew.activateTab(rel)
		a.focusEditorWindow(ew)
		if pos != nil && t.state != nil {
			t.state.GoTo(*pos)
		}
		return t
	}
	// A layout tab detaches under the usual takeover rules.
	for _, g := range a.leafGroups() {
		if gt, ok := g.fileTab(rel); ok {
			if !a.detachTabToEditorWindow(g, gt) {
				return nil
			}
			_, t := a.editorWindowTabFor(rel)
			if t != nil && pos != nil && t.state != nil {
				t.state.GoTo(*pos)
			}
			return t
		}
	}
	d, ok := a.bufs.Get(rel)
	if !ok {
		d = a.openDocForEditorWindow(rel)
		if d == nil {
			return nil
		}
	}
	if d.State == nil || d.Buffer == nil || d.IsImage || d.IsBinary {
		return nil
	}
	st := a.newSecondaryEditorState(d)
	if st == nil {
		return nil
	}
	a.applyFontPrefsToState(st)
	if pos != nil {
		st.GoTo(*pos)
	}
	ew := a.getOrCreateEditorWindow()
	if ew == nil {
		delete(a.wiredStates, st)
		return nil
	}
	rg := 0
	if g := a.focusedGroupPeek(); g != nil {
		rg = g.ID
	}
	t := ew.addTab(&editorWindowTab{
		rel: rel, doc: d, state: st, ownsPrimary: false,
		returnGroup: rg, returnIndex: -1,
	})
	a.pinPreviewForEditorWindow(rel)
	a.focusEditorWindow(ew)
	a.saveSessionSoon()
	return t
}

// openDocForEditorWindow opens rel like openRelMode but never touches
// the host layout: no group tab, no pending goto, no pane focus.
func (a *App) openDocForEditorWindow(rel string) *buffers.Doc {
	d, err := a.bufs.Open(rel)
	if err != nil {
		if errors.Is(err, buffers.ErrTooLarge) {
			pd, perr := a.bufs.OpenPreview(rel)
			if perr == nil {
				d = pd
				if pd.Truncated {
					a.toastMsg(fmt.Sprintf("%s is large; showing a read-only preview of the first 2 MiB.", rel))
				}
			}
		}
		if d == nil {
			a.toastError(err.Error())
			return nil
		}
	}
	a.applyStoredLanguage(d)
	if d.DiskSize > largeFileToastBytes && !d.Truncated && !a.warnedLarge[d.Rel] {
		if a.warnedLarge == nil {
			a.warnedLarge = map[string]bool{}
		}
		a.warnedLarge[d.Rel] = true
		a.toastMsg(fmt.Sprintf("%s is large (%d MiB) and may open slowly.", rel, d.DiskSize>>20))
	}
	if !d.IsImage {
		if a.lspm != nil && !d.IsBinary && !d.External() && !d.Truncated {
			a.lspm.Track(d)
		}
		a.wireEditor(d)
	}
	a.noteRecentFile(rel)
	a.tabs.Set(a.bufs.Docs())
	if a.gitState.diffRel != nil {
		a.gitState.diffRel.Set("")
	}
	d.Transient = false
	if a.previewRel == rel {
		a.previewRel = ""
	}
	if !d.IsImage && !d.Truncated {
		a.attachBase(d)
	}
	return d
}

// detachTabToEditorWindow live-moves a file tab out of g into an editor
// window: the Doc stays in bufs (no close, no LSP untrack, no re-read).
// The sole primary view is taken over by the editor window; any other
// remaining view keeps doc.State and the editor window gets a secondary.
func (a *App) detachTabToEditorWindow(g *editorGroup, t groupTab) bool {
	if g == nil {
		return false
	}
	if _, ok := g.findTab(t.ID); !ok {
		return false
	}
	if t.Kind != tabFile {
		a.toastMsg("Only file tabs can move to an editor window.")
		return false
	}
	if buffers.IsExternalKey(t.Rel) || buffers.IsUntitledKey(t.Rel) {
		a.toastMsg("Only project file tabs can move to an editor window.")
		return false
	}
	if a.bufs == nil {
		return false
	}
	d, ok := a.bufs.Get(t.Rel)
	if !ok || d.State == nil || d.Buffer == nil {
		a.toastMsg("The tab's file is no longer open.")
		return false
	}
	if d.IsImage || d.IsBinary {
		a.toastMsg("Only text file tabs can move to an editor window.")
		return false
	}
	if ew := a.editorWindowFor(t.Rel); ew != nil {
		a.pinPreviewForEditorWindow(t.Rel)
		ew.activateTab(t.Rel)
		a.focusEditorWindow(ew)
		return true
	}
	snap := a.captureTabViewSnapshot(g, t)
	idx := g.tabIndex(t.ID)
	otherViews := a.relTabCount(t.Rel) - 1
	ownsPrimary := a.primaryGroupFor(t.Rel) == g.ID && otherViews == 0
	// Capture pre-release wiring so a failed window creation can roll
	// the tab and its states back exactly (tab stays in g until the
	// editor window exists).
	prevDocState := d.State
	prevPrimary := a.primaryGroupFor(t.Rel)
	prevGroupState := g.States[t.Rel]
	var promoteTarget *editorGroup
	for _, other := range a.leafGroups() {
		if other.ID == g.ID {
			continue
		}
		if _, ok := other.fileTab(t.Rel); ok {
			promoteTarget = other
			break
		}
	}
	rollback := func(ewSt *editor.State) {
		a.undoDetachRelease(g, t, d, prevDocState, prevPrimary, prevGroupState, promoteTarget, ewSt)
	}
	a.releaseTabState(g, t)
	var st *editor.State
	if ownsPrimary {
		st = d.State
	} else {
		st = a.newSecondaryEditorState(d)
	}
	if st == nil {
		rollback(nil)
		a.toastMsg("Could not move the tab to an editor window.")
		return false
	}
	if snap.Cursor.Line > 0 || snap.Cursor.Col > 0 {
		st.GoTo(snap.Cursor)
	}
	if snap.Scroll > 0 {
		st.ScrollTo(snap.Scroll)
	}
	a.applyFontPrefsToState(st)
	var existing []*editorWindowTab
	if ew0 := a.soleEditorWindow(); ew0 != nil {
		existing = ew0.tabs
	}
	ew := a.getOrCreateEditorWindow()
	if ew == nil {
		rollback(st)
		a.toastMsg("Could not move the tab to an editor window.")
		return false
	}
	ew.addTab(&editorWindowTab{
		rel: t.Rel, doc: d, state: st, ownsPrimary: ownsPrimary,
		returnGroup: g.ID, returnIndex: virtualReturnIndex(idx, existing, g.ID),
	})
	a.pinPreviewForEditorWindow(t.Rel)
	g.removeTab(t.ID)
	if !a.pruneEmptyGroups() {
		a.groupTabsChanged()
	}
	a.toastMsg(fmt.Sprintf("Moved %s to an editor window.", a.docNameForTab(t.Rel)))
	return true
}

// undoDetachRelease reverses releaseTabState after a failed detach:
// restores doc.State, primaryGroup and the group's secondary slot, and
// moves a promoted secondary back to its owning group.
func (a *App) undoDetachRelease(g *editorGroup, t groupTab, d *buffers.Doc, prevDocState *editor.State, prevPrimary int, prevGroupState *editor.State, promoteTarget *editorGroup, ewSt *editor.State) {
	if ewSt != nil && ewSt != prevDocState && ewSt != d.State {
		delete(a.wiredStates, ewSt)
	}
	var promoted *editor.State
	if promoteTarget != nil && prevDocState != nil && d.State != prevDocState {
		promoted = d.State
	}
	if prevDocState != nil {
		d.State = prevDocState
		a.wireEditorState(d, prevDocState)
	}
	if a.primaryGroup == nil {
		a.primaryGroup = map[string]int{}
	}
	if prevPrimary != 0 {
		a.primaryGroup[t.Rel] = prevPrimary
	} else {
		delete(a.primaryGroup, t.Rel)
	}
	// Write the promoted secondary back only after doc.State and
	// primaryGroup are restored: bump can re-render synchronously,
	// and ensureStateForTab would drop a secondary slot whose group
	// still claims primary.
	if promoted != nil {
		promoteTarget.States[t.Rel] = promoted
		promoteTarget.shownRel = ""
		promoteTarget.bump()
	}
	if prevGroupState != nil {
		g.States[t.Rel] = prevGroupState
		a.wireEditorState(d, prevGroupState)
	} else {
		delete(g.States, t.Rel)
	}
}

func (a *App) moveActiveTabToEditorWindow() {
	g := a.focusedGroupPeek()
	if g == nil {
		a.toastMsg("No active tab to move.")
		return
	}
	t, ok := g.activeTab()
	if !ok {
		a.toastMsg("No active tab to move.")
		return
	}
	a.detachTabToEditorWindow(g, t)
}

// disposeEditorWindowTabState unwires a tab's secondary state once the
// tab leaves the editor window without staying mounted as doc.State.
func (a *App) disposeEditorWindowTabState(t *editorWindowTab) {
	if a == nil || t == nil || t.state == nil {
		return
	}
	if t.doc == nil || t.state != t.doc.State {
		delete(a.wiredStates, t.state)
	}
	t.state = nil
}

// closeEditorWindow ends an editor window exactly once. With returnTab it
// reinserts every tab into the host layout (native X, Return button, host
// close/quit flush); secondary states are discarded, taken-over or
// promoted primary states stay mounted as doc.State.
func (a *App) closeEditorWindow(ew *editorWindow, returnTab bool) {
	if ew == nil || ew.cleaned {
		return
	}
	ew.cleaned = true
	a = ew.owner
	if a != nil && a.activeEditorWindow == ew {
		a.activeEditorWindow = nil
	}
	if a != nil && a.pickerOwner == ew {
		a.pickerOwner = nil
		a.pickerOpen.Set(false)
	}
	if a != nil && a.renameOwner == ew {
		a.renameOwner = nil
		a.renameOpen.Set(false)
	}
	if a != nil && a.orchestrator != nil {
		o := &a.orchestrator.editorWindows
		for i, x := range *o {
			if x == ew {
				*o = slices.Delete(*o, i, i+1)
				break
			}
		}
	}
	if a != nil && returnTab {
		for len(ew.tabs) > 0 {
			t := ew.tabs[0]
			ew.tabs = ew.tabs[1:]
			a.insertEditorWindowTab(ew, t)
			a.disposeEditorWindowTabState(t)
		}
	} else if a != nil {
		for _, t := range ew.tabs {
			a.disposeEditorWindowTabState(t)
		}
		ew.tabs = nil
	}
	if ew.win != nil {
		ew.win.Close()
	}
	ew.ctx = nil
	ew.toast = nil
	ew.toastAction = nil
}

// pinPreviewForEditorWindow pins rel's doc so it cannot float as a
// preview once it lives in (or returns from) an editor window.
func (a *App) pinPreviewForEditorWindow(rel string) {
	if a == nil || rel == "" {
		return
	}
	if a.bufs != nil {
		if d, ok := a.bufs.Get(rel); ok && d != nil {
			d.Transient = false
		}
	}
	if a.previewRel == rel {
		a.previewRel = ""
	}
	for _, g := range a.leafGroups() {
		if g != nil && g.Preview != nil && g.Preview.Peek() == rel {
			g.Preview.Set("")
		}
	}
}

// promoteHostViewAfterEditorTabClose makes the first host view of rel
// the primary when the closing editor tab owned doc.State.
func (a *App) promoteHostViewAfterEditorTabClose(t *editorWindowTab) {
	if a == nil || t == nil || t.doc == nil {
		return
	}
	if !t.ownsPrimary || t.state == nil || t.state != t.doc.State {
		return
	}
	for _, g := range a.leafGroups() {
		if _, ok := g.fileTab(t.rel); !ok {
			continue
		}
		st := g.States[t.rel]
		if st == nil || st == t.doc.State {
			return
		}
		old := t.doc.State
		t.doc.State = st
		a.wireEditorState(t.doc, st)
		if a.primaryGroup == nil {
			a.primaryGroup = map[string]int{}
		}
		a.primaryGroup[t.rel] = g.ID
		delete(g.States, t.rel)
		delete(a.wiredStates, old)
		g.shownRel = ""
		g.bump()
		return
	}
}

// closeEditorWindowTab closes one editor-window tab with the same
// semantics as closeTabInGroup: the sole view closes (and confirms)
// the doc, while a file the host also shows only drops this view.
func (a *App) closeEditorWindowTab(ew *editorWindow, rel string) {
	if ew == nil || ew.owner == nil {
		return
	}
	a = ew.owner
	t := ew.tabFor(rel)
	if t == nil {
		return
	}
	if a.relTabCount(rel) <= 1 {
		a.CloseDoc(rel)
		if !ew.cleaned {
			ew.syncTitle()
			ew.bump()
			ew.focusEditor()
		}
		return
	}
	a.promoteHostViewAfterEditorTabClose(t)
	a.removeEditorWindowTab(rel)
	if !ew.cleaned {
		ew.syncTitle()
		ew.bump()
		ew.focusEditor()
	}
}

// editorWindowDropOnHost reports whether local (editor-window content
// coordinates) falls inside the host window's screen rect.
func editorWindowDropOnHost(local ui.Point, ewRect, hostRect screenRect) bool {
	return hostRect.contains(ewRect.X+int(local.X), ewRect.Y+int(local.Y))
}

func editorWindowScreenRect(ew *editorWindow) screenRect {
	if ew == nil || ew.win == nil {
		return screenRect{}
	}
	b := ew.win.ContentBounds()
	return screenRect{X: b.X, Y: b.Y, W: b.Width, H: b.Height}
}

func (a *App) editorWindowDropOnHostWindow(ew *editorWindow, local ui.Point) bool {
	if a == nil {
		return false
	}
	return editorWindowDropOnHost(local, editorWindowScreenRect(ew), a.windowScreenRect())
}

// editorWindowTabPointer is the editor chip's pointer path: a press
// may become a drag back to the host window; a plain click activates.
func (a *App) editorWindowTabPointer(ew *editorWindow, t *editorWindowTab, ev ui.PointerEvent) {
	if ew == nil || t == nil {
		return
	}
	switch ev.Kind {
	case ui.PointerPress:
		if ev.Button != 0 {
			return
		}
		ew.dragRel = t.rel
		ew.dragStart = ev.Window
		ew.dragActive = false
	case ui.PointerMove:
		if ew.dragRel != t.rel {
			return
		}
		if !ew.dragActive {
			dx, dy := ev.Window.X-ew.dragStart.X, ev.Window.Y-ew.dragStart.Y
			if dx*dx+dy*dy < 36 {
				return
			}
			ew.dragActive = true
		}
	case ui.PointerRelease:
		rel, active := ew.dragRel, ew.dragActive
		ew.dragRel, ew.dragActive = "", false
		if rel != t.rel {
			return
		}
		if !active {
			ew.activateTab(t.rel)
			ew.focusEditor()
			return
		}
		if a.editorWindowDropOnHostWindow(ew, ev.Window) {
			a.returnEditorWindowTabToHost(ew, rel)
		}
	case ui.PointerCancel:
		ew.dragRel, ew.dragActive = "", false
	}
}

// returnEditorWindowTabToHost moves one tab back into the host layout
// (the drag-back landing). The doc stays open; the last tab ends the
// window without returning semantics.
func (a *App) returnEditorWindowTabToHost(ew *editorWindow, rel string) {
	if ew == nil || ew.owner == nil {
		return
	}
	a = ew.owner
	t := ew.tabFor(rel)
	if t == nil {
		return
	}
	a.pinPreviewForEditorWindow(rel)
	idx := slices.Index(ew.tabs, t)
	ew.tabs = slices.Delete(ew.tabs, idx, idx+1)
	if ew.active == rel {
		ew.active = ""
		if len(ew.tabs) > 0 {
			if idx < len(ew.tabs) {
				ew.active = ew.tabs[idx].rel
			} else {
				ew.active = ew.tabs[len(ew.tabs)-1].rel
			}
		}
	}
	a.insertEditorWindowTab(ew, t)
	a.disposeEditorWindowTabState(t)
	if len(ew.tabs) == 0 {
		a.closeEditorWindow(ew, false)
		return
	}
	ew.syncTitle()
	ew.bump()
	ew.focusEditor()
	a.saveSessionSoon()
}

// removeEditorWindowTab drops rel's tab without returning it: the doc
// itself is closing, so only the secondary state is discarded.
func (a *App) removeEditorWindowTab(rel string) {
	if a == nil || a.orchestrator == nil {
		return
	}
	for _, ew := range slices.Clone(a.orchestrator.editorWindows) {
		if ew.owner != a {
			continue
		}
		t := ew.tabFor(rel)
		if t == nil {
			continue
		}
		if len(ew.tabs) == 1 {
			a.closeEditorWindow(ew, false)
			return
		}
		idx := slices.Index(ew.tabs, t)
		ew.tabs = slices.Delete(ew.tabs, idx, idx+1)
		if ew.active == rel {
			ew.active = ""
			if idx < len(ew.tabs) {
				ew.active = ew.tabs[idx].rel
			} else {
				ew.active = ew.tabs[len(ew.tabs)-1].rel
			}
		}
		ew.syncTitle()
		ew.bump()
		a.disposeEditorWindowTabState(t)
		return
	}
}

// insertEditorWindowTab puts one editor-window tab back at its return
// slot (falling back to the focused group). It sets t.state = nil when
// the state stays mounted in the host (primary kept or promoted).
// Tabs still out in ew shift the slot back by their virtual indexes.
func (a *App) insertEditorWindowTab(ew *editorWindow, t *editorWindowTab) {
	if a.bufs == nil || t == nil || t.doc == nil {
		return
	}
	d, ok := a.bufs.Get(t.rel)
	if !ok || d != t.doc || d.State == nil || d.Buffer == nil {
		return // doc parked in another bundle or gone: tab stays out
	}
	var snap tabViewSnapshot
	hasSnap := false
	if t.state != nil {
		snap.Cursor = t.state.CursorPos()
		snap.Scroll, _ = t.state.VisibleLines()
		hasSnap = true
	}
	a.ensureLayout()
	g := findEditorGroup(a.layout, t.returnGroup)
	if g == nil {
		g = a.focusedGroupPeek()
	}
	if g == nil {
		return
	}
	gt := fileGroupTab(t.rel)
	if _, exists := g.findTab(gt.ID); !exists {
		idx := t.returnIndex
		if idx < 0 {
			idx = len(g.Tabs)
		} else {
			for _, other := range ew.tabs {
				if other.returnGroup == t.returnGroup && other.returnIndex >= 0 && other.returnIndex < idx {
					idx--
				}
			}
			if idx < 0 {
				idx = 0
			}
			if idx > len(g.Tabs) {
				idx = len(g.Tabs)
			}
		}
		g.Tabs = slices.Insert(g.Tabs, idx, gt)
	}
	if a.primaryGroup == nil {
		a.primaryGroup = map[string]int{}
	}
	switch {
	case t.ownsPrimary && t.state == d.State:
		a.primaryGroup[t.rel] = g.ID
		delete(g.States, t.rel)
		t.state = nil
	case a.primaryGroupFor(t.rel) == 0 && t.state != nil:
		d.State = t.state
		a.primaryGroup[t.rel] = g.ID
		delete(g.States, t.rel)
		t.state = nil
	}
	if st := a.ensureStateForTab(g, gt); st != nil && hasSnap {
		if snap.Cursor.Line > 0 || snap.Cursor.Col > 0 {
			st.GoTo(snap.Cursor)
		}
		if snap.Scroll > 0 {
			st.ScrollTo(snap.Scroll)
		}
	}
	a.activateTabInGroup(g, gt.ID)
}

func (a *App) returnAllEditorWindows() {
	if a == nil || a.orchestrator == nil {
		return
	}
	for _, ew := range slices.Clone(a.orchestrator.editorWindows) {
		if ew.owner == a {
			a.closeEditorWindow(ew, true)
		}
	}
}

func (a *App) returnEditorWindowsForBundle(b *projectBundle) {
	if a == nil || b == nil || b.bufs == nil || a.orchestrator == nil {
		return
	}
	for _, ew := range slices.Clone(a.orchestrator.editorWindows) {
		if ew.owner != a {
			continue
		}
		for _, t := range ew.tabs {
			if bd, ok := b.bufs.Get(t.rel); ok && bd == t.doc {
				a.closeEditorWindow(ew, true)
				break
			}
		}
	}
}

// editorWindowView is the editor window's chrome: a 32px tab strip over
// the editor card, plus this window's own picker/rename overlays.
// Workbench commands stay with the host window's View except the
// registered picker shortcuts below; undo/redo/find ride the editor
// state's own bindings (wired by wireEditorState).
func (a *App) editorWindowView(ew *editorWindow) {
	if ew == nil || ew.owner == nil {
		return
	}
	a = ew.owner
	c := ui.Current()
	ew.ctx = c
	ew.toast = c.Toast
	ew.toastAction = c.ToastAction
	c.SetMenuPresentation(ui.PopoverMenus)
	a.applyTheme(c)
	if a.themeMode != nil {
		ui.Watch(func() string { return a.themeMode.Get() }, func(mode, prev string) {
			if mode != prev {
				a.applyTheme(c)
			}
		})
	}
	ui.Shortcut(ui.Cmd, ui.KeyS, func() {
		if t := ew.activeTab(); t != nil && t.doc != nil {
			a.saveDoc(t.doc)
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyW, func() {
		if t := ew.activeTab(); t != nil {
			a.closeEditorWindowTab(ew, t.rel)
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyP, func() { a.openFilesPicker() })
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyP, func() { a.openCommandsPicker() })
	ui.Shortcut(ui.Cmd, ui.KeyG, func() { a.openLinePicker() })
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyO, func() { a.openSymbolsPicker() })
	bar := c.TitleBar()
	ui.Column().Style(fill, s.Background(colFrameBG)).Children(func() {
		ui.Row().DragWindow().Style(s.Dynamic(func() s.Attr {
			b := bar.Get()
			return s.Of(s.Width(s.Fill), s.Height(32), s.Padding(0, max(b.Right, 8), 0, 8))
		}), s.Gap(8), s.Align(s.Center), s.Background(colFrameBG)).Children(func() {
			ui.ScrollView().Style(s.Overflow(s.ScrollX), s.Grow(1), s.MinWidth(0), s.Height(28)).Children(func() {
				ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
					ui.Dynamic(func() {
						if ew.ver != nil {
							_ = ew.ver.Get()
						}
						active := ew.activeTab()
						for _, t := range ew.tabs {
							a.editorWindowTabChip(ew, t, active != nil && t.rel == active.rel)
						}
					})
				})
			})
			flatButton("Return", func() { a.closeEditorWindow(ew, true) })
		})
		ui.Show(func() bool { return a.renameOpen.Get() && a.renameOwner == ew }, func() {
			a.renamePanel()
		})
		ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.Padding(0, 8, 8, 8)).Children(func() {
			ui.Column().Style(editorPane).Children(func() {
				ui.Dynamic(func() {
					if ew.ver != nil {
						_ = ew.ver.Get()
					}
					t := ew.activeTab()
					if t == nil || t.state == nil {
						ui.Text("File no longer open").Style(mutedText)
						return
					}
					el := editor.View(t.state).Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.MarginTop(2), s.Cursor(s.CursorPointer))
					attachEditorSmoothScroll(el, t.state)
					ew.el = el
					if ew.elRel != t.rel {
						ew.elRel = t.rel
						el.Focus()
					}
				})
			})
		})
		ui.Show(func() bool { return a.pickerOpen.Get() && a.pickerOwner == ew }, func() {
			a.pickerPanel()
		})
	})
}

// editorWindowTabChip draws one editor-window tab: icon, name, dirty
// dot and a close button. The active chip sits on the editor background.
func (a *App) editorWindowTabChip(ew *editorWindow, t *editorWindowTab, active bool) {
	bg := s.Transparent
	if active {
		bg = colEditorBG
	}
	chip := ui.Row().Style(s.Height(28), s.Padding(0, 4, 0, 10), s.Gap(6), s.Align(s.Center), s.Radius(radiusTab), s.Cursor(s.CursorPointer), s.Background(bg))
	chip.OnPointer(func(ev ui.PointerEvent) { a.editorWindowTabPointer(ew, t, ev) })
	chip.Children(func() {
		a.fileIcon(filepath.Base(t.rel))
		ui.Text(filepath.Base(t.rel)).Style(s.FontSize(13), s.SingleLine(true), s.NoShrink(true))
		if t.state != nil && t.doc != nil {
			st, doc := t.state, t.doc
			ui.Show(func() bool {
				_ = st.Version()
				return doc.Buffer.Modified()
			}, func() {
				ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(colChromeMuted))
			})
		}
		closeBtn := ui.Button("×").Style(
			s.Width(20), s.Height(20), s.Padding(0), s.BorderWidth(0),
			s.Radius(radiusControl), s.Background(s.Transparent),
			s.Hover(s.Background(colChromeHover)), s.Pressed(s.Background(colChromePressed)),
			s.TextColor(colChromeMuted), s.FontSize(14), s.Cursor(s.CursorPointer),
			s.Justify(s.Center), s.Align(s.Center)).FocusRing(false)
		closeBtn.Label("Close Tab").Tooltip("Close Tab").
			OnClick(func() { a.closeEditorWindowTab(ew, t.rel) })
	})
}
