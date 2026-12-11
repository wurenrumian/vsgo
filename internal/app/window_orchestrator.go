package app

import (
	"fmt"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type windowEntry struct {
	id  int
	app *App
	win *mygo.Window // nil for headless/Tester entries
}

type windowOrchestrator struct {
	hub        *runtimeHub
	entries    []*windowEntry
	activeID   int
	nextID     int
	newApp     func() *App
	openNative func(a *App, id int) *mygo.Window
	wired      map[*mygo.Window]bool
}

func newWindowOrchestrator() *windowOrchestrator {
	return newWindowOrchestratorWithHub(nil)
}

func newWindowOrchestratorWithHub(hub *runtimeHub) *windowOrchestrator {
	o := &windowOrchestrator{hub: hub, wired: map[*mygo.Window]bool{}}
	o.newApp = func() *App { return NewWithHub(o.hub) }
	return o
}

// ensureRegistered returns a's entry, creating it (and making
func (o *windowOrchestrator) ensureRegistered(a *App) *windowEntry {
	if e := o.entryForApp(a); e != nil {
		return e
	}
	o.nextID++
	e := &windowEntry{id: o.nextID, app: a}
	a.orchestrator = o
	a.windowID = e.id
	a.secondaryWindow = e.id > 1
	o.entries = append(o.entries, e)
	o.activeID = e.id
	if o.hub == nil {
		o.hub = a.hub
	}
	if o.hub != nil && a.hub == o.hub {
		o.hub.register(a)
	}
	return e
}

func (o *windowOrchestrator) entryForApp(a *App) *windowEntry {
	for _, e := range o.entries {
		if e.app == a {
			return e
		}
	}
	return nil
}

func (o *windowOrchestrator) entry(id int) *windowEntry {
	for _, e := range o.entries {
		if e.id == id {
			return e
		}
	}
	return nil
}

// entriesSnapshot is the live entry list (creation order). Callers
func (o *windowOrchestrator) entriesSnapshot() []*windowEntry {
	return o.entries
}

// apps returns every registered window's App, in creation order.
func (o *windowOrchestrator) apps() []*App {
	apps := make([]*App, len(o.entries))
	for i, e := range o.entries {
		apps[i] = e.app
	}
	return apps
}

func (o *windowOrchestrator) len() int { return len(o.entries) }

// active returns the active window's App (the last opened, focused
func (o *windowOrchestrator) active() *App {
	if e := o.entry(o.activeID); e != nil {
		return e.app
	}
	if n := len(o.entries); n > 0 {
		return o.entries[n-1].app
	}
	return nil
}

// activate marks entry id active; it reports whether id existed.
func (o *windowOrchestrator) activate(id int) bool {
	if o.entry(id) == nil {
		return false
	}
	o.activeID = id
	if e := o.entry(id); e != nil && e.win != nil {
		e.win.Focus()
	}
	return true
}

// activeEntry returns the active entry (falling back to the last
func (o *windowOrchestrator) activeEntry() *windowEntry {
	if e := o.entry(o.activeID); e != nil {
		return e
	}
	if n := len(o.entries); n > 0 {
		return o.entries[n-1]
	}
	return nil
}

// focusActive shows+focuses the active entry's native window.
func (o *windowOrchestrator) focusActive() bool {
	e := o.activeEntry()
	if e == nil || e.win == nil {
		return false
	}
	e.win.Show()
	e.win.Focus()
	return true
}

// ActiveOrSelf returns the orchestrator's active window's App when
// one is registered, else a itself. Second-instance launches route
func (a *App) ActiveOrSelf() *App {
	if a == nil {
		return nil
	}
	if act := a.Orchestrator().active(); act != nil {
		return act
	}
	return a
}

// FocusActiveWindow shows+focuses the active entry's native
// window; false when none/headless. Exported for main.go's
func (a *App) FocusActiveWindow() bool {
	if a == nil {
		return false
	}
	return a.Orchestrator().focusActive()
}

// windowStateKey is the framework window-state store key
func windowStateKey(id int) string {
	if id <= 1 {
		return "main"
	}
	return fmt.Sprintf("main-%d", id)
}

// defaultOpenNativeWindow creates the real native window with the
// same options as main.go's first window. Headless (ui.Tester
func defaultOpenNativeWindow(a *App, id int) *mygo.Window {
	if !mygo.App.IsReady() {
		return nil
	}
	return mygo.NewWindow(mygo.WindowOptions{
		Title:         "vsgo",
		Width:         1280,
		Height:        800,
		MinWidth:      640,
		MinHeight:     400,
		StateKey:      windowStateKey(id),
		TitleBarStyle: mygo.TitleBarHidden,
		Content:       ui.View(a.ThemedView),
	})
}

// openWindow registers from (if needed), mints a skeleton App
func (o *windowOrchestrator) openWindow(from *App) *windowEntry {
	o.ensureRegistered(from)
	na := o.newApp()
	na.skeletonWindow = true
	e := o.ensureRegistered(na)
	openNative := o.openNative
	if openNative == nil {
		openNative = defaultOpenNativeWindow
	}
	e.win = openNative(na, e.id)
	o.wireWindow(e.win, na)
	return e
}

// openNewWindow is the command action behind
func (a *App) openNewWindow() {
	if a.orchestrator == nil {
		a.orchestrator = newWindowOrchestrator()
	}
	a.orchestrator.openWindow(a)
}

// openBundleInNewWindow opens an independent window on the same project.
// It opens rather than moves: the source capsule stays untouched.
func (a *App) openBundleInNewWindow(b *projectBundle) {
	if b == nil {
		return
	}
	e := a.Orchestrator().openWindow(a)
	na := e.app
	if b.desc.Kind == "ssh" {
		na.openRecentSSH(b.desc)
		return
	}
	dir := b.desc.Path
	if b.t != nil {
		dir = b.t.RootAbs()
	}
	if dir != "" {
		na.openProjectLocal(dir)
	}
}

// AttachWindow registers a (the main window's App) with its
// orchestrator and wires w's quit-confirm/focus hooks. main.go
func (a *App) AttachWindow(w *mygo.Window) {
	if a.orchestrator == nil {
		a.orchestrator = newWindowOrchestrator()
	}
	e := a.orchestrator.ensureRegistered(a)
	e.win = w
	a.orchestrator.wireWindow(w, a)
}

// Orchestrator returns a's window orchestrator, creating it lazily
// for Apps that bypassed New. Exported for main.go wiring/tests.
func (a *App) Orchestrator() *windowOrchestrator {
	if a.orchestrator == nil {
		a.orchestrator = newWindowOrchestrator()
	}
	return a.orchestrator
}

// wireWindow registers the quit-confirm, closed and focus hooks
func (o *windowOrchestrator) wireWindow(w *mygo.Window, a *App) {
	if w == nil || o.wired[w] {
		return
	}
	o.wired[w] = true
	e := o.ensureRegistered(a)
	e.win = w
	w.OnClose(func(ev *mygo.CloseEvent) {
		if !o.confirmCloseFor(a) {
			ev.PreventDefault()
		}
	})
	w.OnClosed(func() { o.removeEntry(e.id) })
	w.OnFocus(func() { o.activeID = e.id })
}

// confirmCloseFor is the per-window close verdict for a's window:
// today's confirmQuit口径 applied to that window's App only
func (o *windowOrchestrator) confirmCloseFor(a *App) bool {
	return a.confirmQuit()
}

func (o *windowOrchestrator) confirmAllQuit() bool {
	if o.hub != nil {
		shared := len(o.entries) > 0
		for _, e := range o.entries {
			if e.app.hub != o.hub {
				shared = false
				break
			}
		}
		if shared {
			return o.hub.confirmAllQuit()
		}
	}
	apps := make([]*App, len(o.entries))
	for i, e := range o.entries {
		apps[i] = e.app
	}
	ok := confirmAllQuitApps(apps)
	if ok && o.hub != nil {
		o.hub.mu.Lock()
		o.hub.quitting = true
		o.hub.mu.Unlock()
	}
	return ok
}

func confirmAllQuitApps(apps []*App) bool {
	anyDirty := false
	for _, app := range apps {
		dirty := app.dirtyDocs()
		if len(dirty) == 0 {
			continue
		}
		anyDirty = true
		for _, d := range dirty {
			if !app.confirmDiscardDoc(d) {
				return false
			}
		}
	}
	if anyDirty {
		return true
	}
	for _, app := range apps {
		if quitNeedsExtraConfirm(app.settings.ConfirmBeforeQuit, 0) {
			return app.confirmCloseRemote("Quit vsgo?", "Quit")
		}
	}
	return true
}

// removeEntry disposes the App for window close; disposeForClose does not persist an empty OpenProjects.
func (o *windowOrchestrator) removeEntry(id int) bool {
	for i, e := range o.entries {
		if e.id != id {
			continue
		}
		o.entries = append(o.entries[:i], o.entries[i+1:]...)
		if e.win != nil {
			delete(o.wired, e.win)
		}
		e.app.disposeForClose()
		if e.app.hub != nil {
			e.app.hub.unregister(e.app)
		}
		if o.activeID == id {
			o.activeID = 0
			if n := len(o.entries); n > 0 {
				o.activeID = o.entries[n-1].id
			}
		}
		return true
	}
	return false
}

// closeWindow closes entry id: natively when it has a window (the
// close runs confirmCloseFor and, if allowed, OnClosed removes
func (o *windowOrchestrator) closeWindow(id int) bool {
	e := o.entry(id)
	if e == nil {
		return false
	}
	if e.win != nil {
		e.win.Close()
		return true
	}
	return o.removeEntry(id)
}
