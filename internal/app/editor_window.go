package app

import (
	"fmt"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"path/filepath"
	"slices"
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
		a.applyWindowButtonsTheme(ew.win)
		ew.win.OnFocus(func() { a.activeEditorWindow = ew })
		ew.win.OnBlur(func() {
			if a.activeEditorWindow == ew {
				a.activeEditorWindow = nil
			}
		})
		ew.win.OnFileDrop(func(ev *mygo.FileDropEvent) {
			if ew.owner == nil || ev == nil || len(ev.Paths) == 0 {
				return
			}
			ew.owner.openDroppedPaths(ev.Paths)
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
