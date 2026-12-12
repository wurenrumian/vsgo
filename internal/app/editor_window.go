package app

import (
	"fmt"
	"path/filepath"
	"slices"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
)

// editorWindow is a satellite editor-only window (D-20): it shares the
// owner App's Doc/Buffer/LSP with the workbench, holds no project
// ownership, and never enters the orchestrator entries or Windows[].
type editorWindow struct {
	owner       *App
	win         *mygo.Window
	rel         string
	doc         *buffers.Doc
	returnGroup int
	returnIndex int
	state       *editor.State
	ownsPrimary bool // state == doc.State (taken over on detach)
	id          int
	el          ui.Element
	cleaned     bool
	focused     bool
	ctx         *ui.Context
	toast       func(string)
	toastAction func(string, string, func())
}

func (a *App) editorWindowFor(rel string) *editorWindow {
	if a == nil || a.orchestrator == nil {
		return nil
	}
	for _, ew := range a.orchestrator.editorWindows {
		if ew.rel == rel {
			return ew
		}
	}
	return nil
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
		Title:         filepath.Base(ew.rel),
		Width:         900,
		Height:        700,
		MinWidth:      480,
		MinHeight:     320,
		TitleBarStyle: mygo.TitleBarHidden,
		StateKey:      fmt.Sprintf("editor-%s-%d", owner.slotID(), ew.id),
		Content:       ui.View(func() { owner.editorWindowView(ew) }),
	})
}

// openEditorWindow opens (or focuses) the editor window for rel with a
// fresh secondary state. Used outside the detach path; detachTabToEditorWindow
// prepares the state itself (primary takeover when possible).
func (a *App) openEditorWindow(rel string, returnGroup, returnIndex int) *editorWindow {
	if ew := a.editorWindowFor(rel); ew != nil {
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
	ew := a.openEditorWindowState(rel, returnGroup, returnIndex, st, false)
	if ew == nil {
		delete(a.wiredStates, st)
		return nil
	}
	ew.doc = d
	return ew
}

func (a *App) openEditorWindowState(rel string, returnGroup, returnIndex int, st *editor.State, ownsPrimary bool) *editorWindow {
	if st == nil {
		return nil
	}
	o := a.Orchestrator()
	o.nextEditorID++
	ew := &editorWindow{
		owner: a, rel: rel, returnGroup: returnGroup, returnIndex: returnIndex,
		state: st, ownsPrimary: ownsPrimary, id: o.nextEditorID,
	}
	o.editorWindows = append(o.editorWindows, ew)
	custom := o.openEditorNative != nil
	openNative := o.openEditorNative
	if openNative == nil {
		openNative = defaultOpenEditorNative
	}
	ew.win = openNative(ew)
	if ew.win == nil && custom {
		// A configured opener returning no window is a creation
		// failure: drop the record so callers can roll back. The
		// default opener returns nil only headless (app not ready),
		// where the record is the whole point.
		o.editorWindows = slices.DeleteFunc(o.editorWindows, func(x *editorWindow) bool { return x == ew })
		return nil
	}
	if ew.win != nil {
		// No OnClose veto: closing the window returns the tab to the host.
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
	ew := a.openEditorWindowState(t.Rel, g.ID, idx, st, ownsPrimary)
	if ew == nil {
		rollback(st)
		a.toastMsg("Could not move the tab to an editor window.")
		return false
	}
	ew.doc = d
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

// closeEditorWindow ends an editor window exactly once. With returnTab it
// reinserts the tab into the host layout (native X, Return button, host
// close/quit flush); the secondary state is discarded, a taken-over or
// promoted primary state stays mounted as doc.State.
func (a *App) closeEditorWindow(ew *editorWindow, returnTab bool) {
	if ew == nil || ew.cleaned {
		return
	}
	ew.cleaned = true
	a = ew.owner
	if a != nil && a.activeEditorWindow == ew {
		a.activeEditorWindow = nil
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
		a.insertEditorWindowTab(ew)
	}
	if a != nil && ew.state != nil {
		if ew.doc == nil || ew.state != ew.doc.State {
			delete(a.wiredStates, ew.state)
		}
		ew.state = nil
	}
	if ew.win != nil {
		ew.win.Close()
	}
	ew.ctx = nil
	ew.toast = nil
	ew.toastAction = nil
}

// insertEditorWindowTab puts ew's tab back at its return slot (falling
// back to the focused group). It sets ew.state = nil when the state stays
// mounted in the host (primary kept or secondary promoted).
func (a *App) insertEditorWindowTab(ew *editorWindow) {
	if a.bufs == nil || ew.doc == nil {
		return
	}
	d, ok := a.bufs.Get(ew.rel)
	if !ok || d != ew.doc || d.State == nil || d.Buffer == nil {
		return // doc parked in another bundle or gone: tab stays out
	}
	var snap tabViewSnapshot
	hasSnap := false
	if ew.state != nil {
		snap.Cursor = ew.state.CursorPos()
		snap.Scroll, _ = ew.state.VisibleLines()
		hasSnap = true
	}
	a.ensureLayout()
	g := findEditorGroup(a.layout, ew.returnGroup)
	if g == nil {
		g = a.focusedGroupPeek()
	}
	if g == nil {
		return
	}
	t := fileGroupTab(ew.rel)
	if _, exists := g.findTab(t.ID); !exists {
		idx := ew.returnIndex
		if idx < 0 {
			idx = 0
		}
		if idx > len(g.Tabs) {
			idx = len(g.Tabs)
		}
		g.Tabs = slices.Insert(g.Tabs, idx, t)
	}
	if a.primaryGroup == nil {
		a.primaryGroup = map[string]int{}
	}
	switch {
	case ew.ownsPrimary && ew.state == d.State:
		a.primaryGroup[ew.rel] = g.ID
		delete(g.States, ew.rel)
		ew.state = nil
	case a.primaryGroupFor(ew.rel) == 0 && ew.state != nil:
		d.State = ew.state
		a.primaryGroup[ew.rel] = g.ID
		delete(g.States, ew.rel)
		ew.state = nil
	}
	if st := a.ensureStateForTab(g, t); st != nil && hasSnap {
		if snap.Cursor.Line > 0 || snap.Cursor.Col > 0 {
			st.GoTo(snap.Cursor)
		}
		if snap.Scroll > 0 {
			st.ScrollTo(snap.Scroll)
		}
	}
	a.activateTabInGroup(g, t.ID)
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
		if bd, ok := b.bufs.Get(ew.rel); ok && bd == ew.doc {
			a.closeEditorWindow(ew, true)
		}
	}
}

// editorWindowView is the editor window's chrome: a 32px file header over
// the editor card. Only save/close shortcuts register here; workbench
// commands stay with the host window's View. Undo/redo/find ride the
// editor state's own bindings (wired by wireEditorState).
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
	doc := ew.doc
	if doc == nil && a.bufs != nil {
		doc, _ = a.bufs.Get(ew.rel)
	}
	ui.Shortcut(ui.Cmd, ui.KeyS, func() {
		if doc != nil {
			a.saveDoc(doc)
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyW, func() { a.closeEditorWindow(ew, true) })
	bar := c.TitleBar()
	ui.Column().Style(fill, s.Background(colFrameBG)).Children(func() {
		ui.Row().DragWindow().Style(s.Dynamic(func() s.Attr {
			b := bar.Get()
			return s.Of(s.Width(s.Fill), s.Height(32), s.Padding(0, max(b.Right, 8), 0, 8))
		}), s.Gap(8), s.Align(s.Center), s.Background(colFrameBG)).Children(func() {
			if doc != nil && doc.State != nil {
				ui.Show(func() bool {
					_ = doc.State.Version()
					return doc.Buffer.Modified()
				}, func() {
					ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(colChromeMuted))
				})
				ui.Text(filepath.Base(ew.rel)).Style(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(colChromeText), s.SingleLine(true))
				ui.Text(ew.rel).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
			} else {
				ui.Text(ew.rel+" is no longer open.").Style(s.FontSize(13), s.TextColor(colChromeMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
			}
			flatButton("Return", func() { a.closeEditorWindow(ew, true) })
			flatButton("Close", func() {
				if ew.win != nil {
					ew.win.Close()
				} else {
					a.closeEditorWindow(ew, true)
				}
			})
		})
		ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.Padding(0, 8, 8, 8)).Children(func() {
			ui.Column().Style(editorPane).Children(func() {
				if ew.state == nil {
					ui.Text("File no longer open").Style(mutedText)
					return
				}
				el := editor.View(ew.state).Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.MarginTop(2), s.Cursor(s.CursorPointer))
				attachEditorSmoothScroll(el, ew.state)
				ew.el = el
				if !ew.focused {
					ew.focused = true
					el.Focus()
				}
			})
		})
	})
}
