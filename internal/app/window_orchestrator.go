package app

import (
	"fmt"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// Multi-window orchestration (T-0050 / A4, tranche 1 — skeleton).
//
// 定版 (batch31 W1 audit, 2026-12-11):
//
//   - 正式路径 = process-internal multi-window: one App per window,
//     owned by a windowOrchestrator. The main window's App registers
//     itself via AttachWindow (main.go); workbench.action.newWindow
//     asks the orchestrator for a second App+window.
//   - VSGO_NEW_INSTANCE=1 (main.go) keeps its process-level escape
//     semantics unchanged: a whole second process, its own single-
//     instance lock bypass, its own watcher set — coordinated with
//     the first process only through the A2 settings merge layer.
//     It is no longer the way to open another editor window; the
//     in-process path above is.
//   - A skeleton window (orchestrator-opened) starts on the empty
//     welcome face: restoreLastProject returns early and
//     saveSessionSoon is a no-op for it (session.go), so
//     Settings.Sessions[projectKey] and Last keep exactly today's
//     single-writer semantics — owned by the main window's App.
//     Prefs still merge-save through A2 like any other instance.
//   - Window/session key design (NEXT tranche, not this one): the
//     choice recorded here is Sessions keyed by
//     (projectKey, windowID) over a Windows[]-style state partition
//     — per-window keys keep each window's session mergeable by the
//     existing per-entry A2 splice (settings_merge.go mergeKeyed-
//     Entries) without a schema migration of the partition shape.
//     A Windows[] list was rejected for tranche 1: it would force
//     every state.json reader to learn a new top-level shape before
//     any window actually persists. The persisted switch itself
//     (key format + restore matrix) is deferred, not done here.
//   - LSP/Transport per window: each App builds its own project
//     bundles (buffers/LSP/git per App, project_bundle.go), so two
//     windows on one project mean two gopls processes on the same
//     root. That conflict surface is T-0050 risk ④, recorded and
//     deliberately NOT solved in this tranche (the skeleton window
//     opens no project, so it spawns none).
//   - Settings single-writer: unchanged. The A2 merge layer
//     (per-App snapshot + dirty-key splice, settings_merge.go)
//     serves N Apps in-process exactly as it served N processes;
//     each App keeps its own watcher, save timer and merge mutex
//     (known residual: two in-process Apps' merge mutexes are
//     distinct, so simultaneous saves can interleave read-splice-
//     write cycles — last writer wins per key, files stay atomic).
//
// Threading: the orchestrator is UI-thread state (open/close/quit
// all arrive as window events or command runs on the main thread).
// No locking, matching App's other main-thread bookkeeping.
//
// Testability: ui.Tester runs one engine per NewTester call and
// mygo.NewWindow panics before the app is ready, so native window
// creation sits behind openNative (nil = defaultOpenNativeWindow,
// which is a no-op headless entry in a Tester). Tests inject a fake
// or assert on entries; the native path is exercised only under
// mygo.App.Run in production.

type windowEntry struct {
	id  int
	app *App
	win *mygo.Window // nil for headless/Tester entries
}

type windowOrchestrator struct {
	entries  []*windowEntry // creation order
	activeID int            // window id of the active window (0 = none yet)
	nextID   int
	// newApp mints the App for a new window (New in production).
	newApp func() *App
	// openNative creates the native window for a new entry; nil
	// selects defaultOpenNativeWindow.
	openNative func(a *App, id int) *mygo.Window
	// wired tracks native windows whose OnClose/OnClosed/OnFocus
	// the orchestrator already registered, so View's
	// wireQuitConfirm and AttachWindow/openWindow never stack a
	// second quit-confirm handler on one window.
	wired map[*mygo.Window]bool
}

func newWindowOrchestrator() *windowOrchestrator {
	return &windowOrchestrator{
		newApp: New,
		wired:  map[*mygo.Window]bool{},
	}
}

// ensureRegistered returns a's entry, creating it (and making it
// active) on first sight. Registration order is creation order.
func (o *windowOrchestrator) ensureRegistered(a *App) *windowEntry {
	if e := o.entryForApp(a); e != nil {
		return e
	}
	o.nextID++
	e := &windowEntry{id: o.nextID, app: a}
	a.orchestrator = o
	o.entries = append(o.entries, e)
	o.activeID = e.id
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
// must not mutate it.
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
// or explicitly activated entry), or nil with no entries.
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
// registered entry), or nil with no entries.
func (o *windowOrchestrator) activeEntry() *windowEntry {
	if e := o.entry(o.activeID); e != nil {
		return e
	}
	if n := len(o.entries); n > 0 {
		return o.entries[n-1]
	}
	return nil
}

// focusActive shows+focuses the active entry's native window. It
// reports false when there is no entry or the entry is headless
// (no native window), so callers can fall back (main.go's
// focusFirstWindow for a second-instance launch racing startup).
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
// here so paths land in the live active window even after the
// first window closed (main.go OnSecondInstance).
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
// second-instance focus fallback chain.
func (a *App) FocusActiveWindow() bool {
	if a == nil {
		return false
	}
	return a.Orchestrator().focusActive()
}

// windowStateKey is the framework window-state store key for a
// window id: the historical "main" for the first window, unique
// keys after that (two windows sharing one StateKey would fight
// over the same remembered bounds).
func windowStateKey(id int) string {
	if id <= 1 {
		return "main"
	}
	return fmt.Sprintf("main-%d", id)
}

// defaultOpenNativeWindow creates the real native window with the
// same options as main.go's first window. Headless (ui.Tester, no
// App.Run) it returns nil and the entry stays window-less: the
// IsReady guard keeps NewWindow's before-ready panic unreachable.
func defaultOpenNativeWindow(a *App, id int) *mygo.Window {
	if !mygo.App.IsReady() {
		return nil
	}
	return mygo.NewWindow(mygo.WindowOptions{
		Title:     "vsgo",
		Width:     1280,
		Height:    800,
		MinWidth:  640,
		MinHeight: 400,
		StateKey:  windowStateKey(id),
		// Same chrome as main.go: hidden native title bar, the
		// view draws the classic VS Code title bar.
		TitleBarStyle: mygo.TitleBarHidden,
		Content:       ui.View(a.View),
	})
}

// openWindow registers from (if needed), mints a skeleton App,
// registers it as the new active entry and opens its native window
// when one is available.
func (o *windowOrchestrator) openWindow(from *App) *windowEntry {
	o.ensureRegistered(from)
	na := o.newApp()
	na.skeletonWindow = true
	// ensureRegistered stamps na.orchestrator = o and activates.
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
// workbench.action.newWindow: open a second window from this one.
// It lazily creates the orchestrator for Apps that bypassed New
// (test literals): New always creates one.
func (a *App) openNewWindow() {
	if a.orchestrator == nil {
		a.orchestrator = newWindowOrchestrator()
	}
	a.orchestrator.openWindow(a)
}

// AttachWindow registers a (the main window's App) with its
// orchestrator and wires w's quit-confirm/focus hooks. main.go
// calls it right after NewWindow; wireQuitConfirm from View may
// run first — both funnel through wireWindow's wired set, so the
// window gets exactly one handler set.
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

// wireWindow registers the quit-confirm, closed and focus hooks on
// one native window exactly once. A nil window (Tester/headless)
// is a no-op.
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
// (dirty docs confirm per-document; a clean tree asks the extra
// confirm only when its setting asks). Closing one of several
// windows must not prompt for another window's documents.
func (o *windowOrchestrator) confirmCloseFor(a *App) bool {
	return a.confirmQuit()
}

// tree never also gets the total confirm (existing口径).
func (o *windowOrchestrator) confirmAllQuit() bool {
	anyDirty := false
	for _, e := range o.entries {
		dirty := e.app.dirtyDocs()
		if len(dirty) == 0 {
			continue
		}
		anyDirty = true
		for _, d := range dirty {
			if !e.app.confirmDiscardDoc(d) {
				return false
			}
		}
	}
	if anyDirty {
		return true
	}
	for _, e := range o.entries {
		if quitNeedsExtraConfirm(e.app.settings.ConfirmBeforeQuit, 0) {
			return e.app.confirmCloseRemote("Quit vsgo?", "Quit")
		}
	}
	return true
}

// removeEntry drops entry id, disposes its App for window close
// (disposeForClose: session/settings flush, bundles destroyed
// without persisting an empty OpenProjects, timers/dial/watcher
// stopped, so nothing outlives the window) and falls the active
// mark back to the last remaining entry. It reports whether the
// entry existed.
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
// close runs confirmCloseFor and, if allowed, OnClosed removes the
// entry), directly when headless.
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
