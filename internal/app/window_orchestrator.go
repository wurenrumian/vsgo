package app

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"vsgo/internal/locales"
	isettings "vsgo/internal/settings"
	"vsgo/internal/transport"
)

type windowEntry struct {
	id   int // slot number; 1 = "main"
	slot string
	app  *App
	win  *mygo.Window // nil for headless/Tester entries
}

type windowOrchestrator struct {
	hub              *runtimeHub
	entries          []*windowEntry
	editorWindows    []*editorWindow
	nextEditorID     int
	activeID         int
	newApp           func() *App
	openNative       func(a *App, id int) *mygo.Window
	openEditorNative func(ew *editorWindow) *mygo.Window
	wired            map[*mygo.Window]bool
}

func newWindowOrchestrator() *windowOrchestrator {
	return newWindowOrchestratorWithHub(nil)
}

func newWindowOrchestratorWithHub(hub *runtimeHub) *windowOrchestrator {
	o := &windowOrchestrator{hub: hub, wired: map[*mygo.Window]bool{}}
	o.newApp = func() *App {
		app := NewWithHub(o.hub)
		if len(o.entries) > 0 && o.entries[0].app != nil && o.entries[0].app.appVersion != "" {
			app.SetAppVersion(o.entries[0].app.appVersion)
		}
		return app
	}
	return o
}

// ensureRegistered returns a's window entry, registering it if needed.
func (o *windowOrchestrator) ensureRegistered(a *App) *windowEntry {
	if e := o.entryForApp(a); e != nil {
		return e
	}
	used := make(map[int]bool, len(o.entries))
	for _, e := range o.entries {
		used[e.id] = true
	}
	num := 1
	for used[num] {
		num++
	}
	slot := slotForNum(num)
	e := &windowEntry{id: num, slot: slot, app: a}
	a.orchestrator = o
	a.windowID = num
	a.slot = slot
	o.entries = append(o.entries, e)
	o.activeID = e.id
	if o.hub == nil {
		o.hub = a.hub
	}
	if o.hub != nil && a.hub == o.hub {
		o.hub.register(a)
		o.hub.setSlot(a, slot)
	}
	a.syncProjectRegistry()
	return e
}

func (o *windowOrchestrator) entryForSlot(slot string) *windowEntry {
	for _, e := range o.entries {
		if e.slot == slot {
			return e
		}
	}
	return nil
}

func (o *windowOrchestrator) appForSlot(slot string) *App {
	if e := o.entryForSlot(slot); e != nil {
		return e.app
	}
	if o.hub != nil {
		return o.hub.appForSlot(slot)
	}
	return nil
}

func (o *windowOrchestrator) activateSlot(slot string) bool {
	e := o.entryForSlot(slot)
	if e == nil {
		return o.appForSlot(slot) != nil
	}
	return o.activate(e.id)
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

// active returns the active window's App.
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

// activeEntry returns the active window entry.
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

// windowStateKey is the framework window-state store key for a slot number.
func windowStateKey(id int) string { return slotForNum(id) }

func windowStateKeyForSlot(slot string) string {
	if slot == "" {
		return "main"
	}
	return slot
}

// defaultOpenNativeWindow creates a native window matching main.go options.
func defaultOpenNativeWindow(a *App, id int) *mygo.Window {
	if !mygo.App.IsReady() {
		return nil
	}
	title, stateKey := "vsgo", windowStateKey(id)
	if a.isEditorOnly() {
		title = a.editorWindowTitle()
		stateKey = "editor-" + windowStateKey(id)
	}
	return mygo.NewWindow(mygo.WindowOptions{
		Title:         title,
		Width:         1280,
		Height:        800,
		MinWidth:      640,
		MinHeight:     400,
		StateKey:      stateKey,
		TitleBarStyle: mygo.TitleBarHidden,
		Content:       ui.View(a.ThemedView),
	})
}

// openWindow registers from (if needed), mints a blank App in the
// smallest free slot, and opens its native window when ready.
func (o *windowOrchestrator) openWindow(from *App) *windowEntry {
	return o.openWindowPrepared(from, nil)
}

// openEditorOnlyWindow mints an editor-only window: prepare runs
// before the first captureAllWindows so the slot never enters
// Windows[] even transiently, and the pending root/files are set
// before openNative so the window is titled from the first file.
func (o *windowOrchestrator) openEditorOnlyWindow(from *App, root transport.Transport, files []string) *windowEntry {
	return o.openWindowPrepared(from, func(na *App) {
		na.setEditorOnly(true)
		na.pendingEditorRoot = true
		na.queuePendingRoot(root, trustIntentExplicitLocal)
		na.pendingFiles = append(na.pendingFiles, files...)
	})
}

func (o *windowOrchestrator) openWindowPrepared(from *App, prepare func(*App)) *windowEntry {
	o.ensureRegistered(from)
	na := o.newApp()
	na.restoredLast = true // blank window: startup restore is per-state, not Last-based
	if from != nil {
		na.settings.Zoom = from.settings.Zoom
	}
	if prepare != nil {
		prepare(na)
	}
	e := o.ensureRegistered(na)
	if o.hub != nil {
		o.hub.dropWindowState(e.slot)
	}
	o.captureAllWindows()
	openNative := o.openNative
	if openNative == nil {
		openNative = defaultOpenNativeWindow
	}
	e.win = openNative(na, e.id)
	o.wireWindow(e.win, na)
	return e
}

// captureAllWindows snapshots every entry into the hub's canonical
// Windows list (creation order) and mirrors it into each App.
// Editor-only windows never enter Windows[]; when every entry is
// editor-only the previous canonical snapshot is kept verbatim, so
// closing the last (editor-only) window cannot erase the main
// window's retained snapshot.
func (o *windowOrchestrator) captureAllWindows() []isettings.WindowState {
	if len(o.entries) == 0 {
		return nil
	}
	states := make([]isettings.WindowState, 0, len(o.entries))
	for _, e := range o.entries {
		if e.app != nil && e.app.isEditorOnly() {
			continue
		}
		states = append(states, captureWindowState(e.app))
	}
	if len(states) == 0 {
		if o.hub != nil {
			return o.hub.windowStates()
		}
		return nil
	}
	if o.hub != nil {
		o.hub.setWindowStates(states)
	}
	for _, e := range o.entries {
		if e.app != nil && e.app.isEditorOnly() {
			continue
		}
		e.app.settings.Windows = cloneWindowStates(states)
	}
	return states
}

func (o *windowOrchestrator) publisherApp() *App {
	for _, e := range o.entries {
		if e.slot == "main" && !e.app.isEditorOnly() {
			return e.app
		}
	}
	for _, e := range o.entries {
		if !e.app.isEditorOnly() {
			return e.app
		}
	}
	if len(o.entries) > 0 {
		return o.entries[0].app
	}
	return nil
}

// flushAllWindows captures every window, flushes each session, then
// publishes the canonical Windows snapshot once more.
func (o *windowOrchestrator) flushAllWindows() {
	// Editor windows return their tabs first so flushed sessions include
	// them; they never enter Windows[] themselves.
	for _, e := range o.entries {
		e.app.returnAllEditorWindows()
	}
	o.captureAllWindows()
	for _, e := range o.entries {
		e.app.flushSessionAndSettings()
	}
	o.captureAllWindows()
	if pub := o.publisherApp(); pub != nil {
		pub.saveSettingsSync()
	}
}

// openWindowWithState opens a window in a free slot and restores it
// from state: the active local project queues for the first View, the
// active SSH project dials, and other projects stay clickable stubs.
// Opening a local project here would start its git/LSP work before the
// window's View exists and race the mount.
func (o *windowOrchestrator) openWindowWithState(from *App, state isettings.WindowState) *windowEntry {
	e := o.openWindow(from)
	na := e.app
	na.applyWindowState(state)
	// Zoom is process-global: a live source window's level wins over a
	// stale persisted per-window value; unset (0) keeps the restored one.
	if from != nil && from.settings.Zoom != 0 {
		na.settings.Zoom = from.settings.Zoom
	}
	na.seedStubsFrom(activeProjectFirst(state.OpenProjects, state.ActiveProject))
	if na.restoreLastEnabled() {
		target := na.bundleByKey(state.ActiveProject)
		if target == nil && len(na.bundles) > 0 {
			target = na.bundles[0]
		}
		if target != nil {
			if target.desc.Kind == "local" {
				if lt, err := transport.NewLocal(target.desc.Path); err == nil {
					na.pendingRoot = lt
					na.pendingRootIntent = trustIntentRestore
				}
			} else {
				na.activateBundle(target)
			}
		}
	}
	o.captureAllWindows()
	return e
}

// RestoreAdditionalWindows recreates every non-main persisted window.
func (a *App) RestoreAdditionalWindows() {
	o := a.Orchestrator()
	o.ensureRegistered(a)
	for _, st := range a.settings.Windows {
		if st.ID == "main" || st.ID == "" {
			continue
		}
		o.openWindowWithState(a, st)
	}
}

// openNewWindow is the command action behind
func (a *App) openNewWindow() {
	if a.orchestrator == nil {
		a.orchestrator = newWindowOrchestrator()
	}
	a.orchestrator.openWindow(a)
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

// toggleFullScreenCmd is the test seam for the native fullscreen toggle.
var toggleFullScreenCmd = func(w *mygo.Window) {
	if w != nil {
		w.ToggleFullScreen()
	}
}

// toggleFullScreen toggles full screen on this App's own window.
func (a *App) toggleFullScreen() {
	var w *mygo.Window
	if a.orchestrator != nil {
		if e := a.orchestrator.entryForApp(a); e != nil {
			w = e.win
		}
	}
	toggleFullScreenCmd(w)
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
	if a != nil {
		a.applyWindowButtonsTheme(w)
		a.syncProjectRegistry()
	}
	w.OnClose(func(ev *mygo.CloseEvent) {
		if o.hub != nil && o.hub.isQuitting() {
			return
		}
		if !o.confirmCloseFor(a) {
			ev.PreventDefault()
		}
	})
	w.OnClosed(func() { o.removeEntry(e.id) })
	w.OnFocus(func() { o.activeID = e.id })
	w.OnFileDrop(func(ev *mygo.FileDropEvent) {
		if a == nil || ev == nil || len(ev.Paths) == 0 {
			return
		}
		a.openDroppedPaths(ev.Paths)
	})
}

// confirmCloseFor is the per-window close verdict for a's window.
// During a global quit (hub.quitting) per-window confirms are skipped:
// confirmAllQuit already asked once for every window.
func (o *windowOrchestrator) confirmCloseFor(a *App) bool {
	if a.hub != nil && a.hub.isQuitting() {
		return true
	}
	return a.confirmQuit()
}

// handleBeforeQuit is the mygo.App.OnBeforeQuit body: one confirm
// round for all windows, then capture+flush every window snapshot.
func (o *windowOrchestrator) handleBeforeQuit(e *mygo.QuitEvent) {
	if e.SessionEnding {
		if o.hub != nil {
			o.hub.setQuitting(true)
		}
		o.flushAllWindows()
		return
	}
	if !o.confirmAllQuit() {
		e.PreventDefault()
		return
	}
	o.flushAllWindows()
}

// InstallQuitHandlers wires OnBeforeQuit/OnQuitCanceled for this
// process (main.go). A canceled quit clears the quitting flag so
// per-window confirms resume.
func (a *App) InstallQuitHandlers() {
	o := a.Orchestrator()
	o.ensureRegistered(a)
	if o.hub == nil && a.hub != nil {
		o.hub = a.hub
	}
	mygo.App.OnBeforeQuit(o.handleBeforeQuit)
	mygo.App.OnQuitCanceled(func() {
		if o.hub != nil {
			o.hub.setQuitting(false)
		}
	})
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
		o.hub.setQuitting(true)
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
			return app.confirmCloseRemote(locales.DialogQuitConfirm(), locales.DialogQuit())
		}
	}
	return true
}

// removeEntry disposes the App for window close. A single-window
// close drops only that slot from Windows (its project Sessions stay);
// closing the last window (or a global quit) retains every snapshot.
func (o *windowOrchestrator) removeEntry(id int) bool {
	for i, e := range o.entries {
		if e.id != id {
			continue
		}
		quitting := o.hub != nil && o.hub.isQuitting()
		last := len(o.entries) == 1
		o.captureAllWindows()
		o.entries = append(o.entries[:i], o.entries[i+1:]...)
		if e.win != nil {
			delete(o.wired, e.win)
		}
		if !last && !quitting && o.hub != nil {
			o.hub.dropWindowState(e.slot)
			o.captureAllWindows()
		}
		e.app.disposeForClose()
		if e.app.hub != nil {
			e.app.hub.releaseAllProjects(e.slot)
			e.app.hub.clearWindowProjects(e.slot)
			e.app.hub.unregister(e.app)
			e.app.hub.notifyProjectRegistryChanged(e.app)
		}
		if o.activeID == id {
			o.activeID = 0
			if n := len(o.entries); n > 0 {
				o.activeID = o.entries[n-1].id
			}
		}
		if !last && !quitting {
			if pub := o.publisherApp(); pub != nil {
				pub.saveSettings()
			}
		}
		return true
	}
	return false
}

// closeWindow closes window entry id natively when present.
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
