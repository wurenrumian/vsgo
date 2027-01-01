package app

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
	"vsgo/internal/locales"
	"vsgo/internal/transport"
)

// Cross-window tab reopen (snapshot): the live buffers/LSP/SSH/
// editor.State never cross Apps. The source settles and closes its tab;
// the target reopens the same rel from disk and replays cursor/scroll.

type tabViewSnapshot struct {
	Cursor editor.Pos
	Scroll int
}

type tabMoveMode int

const (
	tabMoveExisting tabMoveMode = iota + 1
	tabMoveTransfer
)

// captureTabViewSnapshot reads the view state of t in g.
func (a *App) captureTabViewSnapshot(g *editorGroup, t groupTab) tabViewSnapshot {
	var snap tabViewSnapshot
	st := a.stateForGroupRel(g, t.Rel)
	if st == nil {
		if d, ok := a.bufs.Get(t.Rel); ok {
			st = d.State
		}
	}
	if st != nil {
		snap.Cursor = st.CursorPos()
		snap.Scroll, _ = st.VisibleLines()
	}
	return snap
}

// applyTabViewSnapshot replays a captured cursor/scroll into target's
// freshly opened view of rel.
func (a *App) applyTabViewSnapshot(rel string, snap tabViewSnapshot) {
	if a.bufs == nil {
		return
	}
	d, ok := a.bufs.Get(rel)
	if !ok || d.IsImage {
		return
	}
	st := a.stateForGroupRel(a.focusedGroupPeek(), rel)
	if st == nil {
		st = d.State
	}
	if st == nil {
		return
	}
	st.GoTo(snap.Cursor)
	if snap.Scroll > 0 {
		st.ScrollTo(snap.Scroll)
	}
}

// tabIsLastProjectDoc reports whether every project doc of the active
// bundle is t (and t has exactly one view). Only then may the source
// relinquish the project to another window.
func (a *App) tabIsLastProjectDoc(t groupTab) bool {
	b := a.activeBundle
	if b == nil || b.bufs == nil || a.relTabCount(t.Rel) != 1 {
		return false
	}
	last := true
	for _, d := range b.bufs.Docs() {
		if d.External() || d.Untitled() {
			continue
		}
		if d.Rel != t.Rel {
			last = false
		}
	}
	return last
}

func bundleIsSSH(b *projectBundle) bool {
	if b == nil {
		return false
	}
	if isRemoteKind(b.desc.Kind) {
		return true
	}
	if b.t != nil {
		switch b.t.(type) {
		case *transport.SSH, *transport.WSL:
			return true
		}
	}
	return false
}

// planCrossWindowMove decides how target can host t's project; a
// non-empty fail message aborts before anything is settled or closed.
// target must be an existing workbench window (never nil): creating a
// new workbench window is not a reopen path. Single-window ownership
// (D-15): target hosts the project only when it already owns the
// bundle, or when the reopened tab is the source bundle's last doc and
// the whole bundle transfers (snapshot reopen in target).
func (a *App) planCrossWindowMove(g *editorGroup, t groupTab, target *App) (tabMoveMode, string) {
	if target == nil {
		return 0, locales.ToastReopenNeedsTargetWindow()
	}
	b := a.activeBundle
	if b == nil || b.destroyed {
		return 0, locales.ToastNoProjectOpenWindow()
	}
	key := b.key
	if key == "" {
		key = a.projectKey
	}
	hub := a.ensureHub()
	if dst := target.bundleByKey(key); dst != nil {
		if owner, owned := hub.projectOwnerSlot(key); owned && owner != target.slotID() {
			return 0, locales.ToastProjectNameAlreadyOpenOtherWindow(bundleDisplayName(b))
		}
		if bundleIsSSH(dst) && !dst.built {
			return 0, locales.ToastRemoteNotConnectedTargetWindow()
		}
		return tabMoveExisting, ""
	}
	if owner, owned := hub.projectOwnerSlot(key); owned && owner != a.slotID() {
		return 0, locales.ToastProjectNameAlreadyOpenOtherWindow(bundleDisplayName(b))
	}
	// Relinquish path: the source bundle transfers wholesale.
	if bundleIsSSH(b) {
		return 0, locales.ToastRemoteTabsOnlyConnectedWindow()
	}
	if !a.tabIsLastProjectDoc(t) {
		return 0, locales.ToastReopenFailedProjectStays(bundleDisplayName(b))
	}
	return tabMoveTransfer, ""
}

// settleTabForReopen runs the unsaved-changes confirm for a reopened tab:
// save, discard, or abort.
func (a *App) settleTabForMove(d *buffers.Doc) bool {
	if d == nil || !d.Buffer.Modified() {
		return true
	}
	switch confirmClose(a, d) {
	case closeSave:
		if !a.saveDoc(d) {
			a.toastMsg(locales.ToastReopenCanceledSaveFailed())
			return false
		}
		if _, open := a.bufs.Get(d.Rel); !open || d.Buffer.Modified() {
			a.toastMsg(locales.ToastReopenCanceledSaveFailed())
			return false
		}
		return true
	case closeDiscard:
		return true
	default:
		a.toastMsg(locales.ToastReopenCanceled())
		return false
	}
}

// detachTabForMove drops t's source view after the reopen settled, with
// no second confirm. A last view closes the buffer without prompting.
func (a *App) detachTabForMove(g *editorGroup, t groupTab) {
	if a.relTabCount(t.Rel) <= 1 {
		a.closeDocNoConfirm(t.Rel)
		return
	}
	a.releaseTabState(g, t)
	g.removeTab(t.ID)
	if !a.pruneEmptyGroups() {
		a.groupTabsChanged()
	}
}

// reopenTabInWindow reopens tab t of group g in target by snapshot.
// target must be an existing workbench window; new windows come from
// New Window (workbench) or Move Editor to New Window (editor window).
// It reports whether the tab landed.
func (a *App) reopenTabInWindow(target *App, g *editorGroup, t groupTab) bool {
	if g == nil {
		return false
	}
	if _, ok := g.findTab(t.ID); !ok {
		return false
	}
	if t.Kind != tabFile {
		a.toastMsg(locales.ToastOnlyFileTabsReopenedAnotherWindow())
		return false
	}
	if buffers.IsExternalKey(t.Rel) || buffers.IsUntitledKey(t.Rel) {
		a.toastMsg(locales.ToastOnlyProjectFileTabsReopenedAnotherWindow())
		return false
	}
	if target == nil {
		a.toastMsg(locales.ToastReopenNeedsTargetWindow())
		return false
	}
	if target == a {
		a.toastMsg(locales.ToastTabAlreadyInWindow())
		return false
	}
	if a.orchestrator != nil && a.orchestrator.entryForApp(target) == nil {
		a.toastMsg(locales.ToastTargetWindowClosed())
		return false
	}
	mode, fail := a.planCrossWindowMove(g, t, target)
	if fail != "" {
		a.toastMsg(fail)
		return false
	}
	doc, ok := a.bufs.Get(t.Rel)
	if !ok {
		a.toastMsg(locales.ToastTabFileNoLongerOpen())
		return false
	}
	if !a.settleTabForMove(doc) {
		return false
	}
	snap := a.captureTabViewSnapshot(g, t)
	bundle := a.activeBundle
	root := descRoot(bundle.desc)
	if bundle.t != nil && bundle.t.RootAbs() != "" {
		root = bundle.t.RootAbs()
	}
	name := a.docNameForTab(t.Rel)

	finish := func() {
		if a.orchestrator != nil {
			a.orchestrator.activateSlot(target.slotID())
		}
		a.toastMsg(locales.ToastReopenedInWindow(name, moveWindowTitle(target)))
	}
	switch mode {
	case tabMoveExisting:
		target.activateBundleByKey(bundle.key)
		pos := snap.Cursor
		target.openRelAsyncThen(t.Rel, &pos, false, false, func(td *buffers.Doc) {
			if td == nil {
				a.toastMsg(locales.ToastCouldNotOpenInTargetWindow(t.Rel))
				return
			}
			target.applyTabViewSnapshot(t.Rel, snap)
			if a.bundleIsActive(bundle) {
				a.detachTabForMove(g, t)
			}
			finish()
		})
	case tabMoveTransfer:
		if !target.retireBundlesForOpen() {
			a.toastMsg(locales.ToastReopenCanceled())
			return false
		}
		a.detachTabForMove(g, t)
		a.flushSessionAndSettings()
		a.closeBundle(bundle)
		a.flushSessionAndSettings()
		if root != "" {
			target.openProjectLocal(root)
		}
		if target.bundleByKey(bundle.key) == nil {
			a.toastMsg(locales.ToastCouldNotOpenProjectInTargetWindow(bundleDisplayName(bundle)))
			return false
		}
		pos := snap.Cursor
		target.openRelAsyncThen(t.Rel, &pos, false, false, func(td *buffers.Doc) {
			if td == nil {
				target.toastMsg(locales.ToastCouldNotOpenPath(t.Rel))
				return
			}
			target.applyTabViewSnapshot(t.Rel, snap)
			finish()
		})
	}
	return true
}

// --- window picker (Reopen Tab in Window… command / tab menu) ---

func moveWindowTitle(app *App) string {
	return locales.MoveWindowTitle(app.slotID())
}

func moveWindowSub(app *App) string {
	if app == nil {
		return locales.MoveWindowClosed()
	}
	if app.activeBundle != nil {
		return bundleDisplayName(app.activeBundle)
	}
	if app.hasProject != nil && app.hasProject.Peek() && app.projectName != nil {
		if n := app.projectName.Peek(); n != "" {
			return n
		}
	}
	return locales.MoveWindowNoProject()
}

// moveTabWindowItems lists only windows compatible with reopening
// (g, t): planCrossWindowMove must succeed. Editor-only windows are
// satellites, not workbench entries, so they never appear here.
func (a *App) moveTabWindowItems(g *editorGroup, t groupTab) []pickItem {
	if g == nil {
		return nil
	}
	o := a.Orchestrator()
	var items []pickItem
	for _, e := range o.entriesSnapshot() {
		if e.app == a {
			continue
		}
		if _, fail := a.planCrossWindowMove(g, t, e.app); fail != "" {
			continue
		}
		title := moveWindowTitle(e.app)
		sub := moveWindowSub(e.app)
		items = append(items, pickItem{
			ID:      "movetab:" + e.slot,
			Title:   title,
			Sub:     sub,
			WinSlot: e.slot,
			Search:  title + " " + sub + " " + e.slot,
		})
	}
	return items
}

func (a *App) openMoveTabWindowPicker() {
	g := a.focusedGroupPeek()
	if g == nil {
		a.toastMsg(locales.ToastNoActiveTabToReopen())
		return
	}
	t, ok := g.activeTab()
	if !ok {
		a.toastMsg(locales.ToastNoActiveTabToReopen())
		return
	}
	a.openMoveTabWindowPickerFor(g, t)
}

func (a *App) openMoveTabWindowPickerFor(g *editorGroup, t groupTab) {
	if len(a.moveTabWindowItems(g, t)) == 0 {
		a.toastMsg(locales.ToastNoCompatibleWorkbenchWindow())
		return
	}
	a.moveTabGroupID = g.ID
	a.moveTabID = t.ID
	a.pickerMode.Set("moveTab")
	a.pickerQuery.Set("")
	a.showPicker()
	a.resetPickerSelection()
	a.focusPickerInput()
}

func (a *App) chooseMoveTabWindow(slot string) {
	dst := a.Orchestrator().appForSlot(slot)
	if dst == nil || dst == a {
		a.toastMsg(locales.ToastTargetWindowClosed())
		return
	}
	g := findEditorGroup(a.layout, a.moveTabGroupID)
	if g == nil {
		return
	}
	t, ok := g.findTab(a.moveTabID)
	if !ok {
		return
	}
	a.reopenTabInWindow(dst, g, t)
}

// --- drag-out hit testing (pure geometry, screen coordinates) ---

type screenRect struct{ X, Y, W, H int }

func (r screenRect) contains(x, y int) bool {
	return r.W > 0 && r.H > 0 && x >= r.X && x < r.X+r.W && y >= r.Y && y < r.Y+r.H
}

type crossWindowRect struct {
	Slot string
	Rect screenRect
}

// crossWindowAt returns the slot whose rect holds (x,y), or "".
func crossWindowAt(x, y int, wins []crossWindowRect) string {
	for _, w := range wins {
		if w.Rect.contains(x, y) {
			return w.Slot
		}
	}
	return ""
}

// windowScreenRect is a's content rect in screen coordinates; without a
// native window it falls back to the window-local size at the origin.
func (a *App) windowScreenRect() screenRect {
	if a.orchestrator != nil {
		if e := a.orchestrator.entryForApp(a); e != nil && e.win != nil {
			b := e.win.ContentBounds()
			return screenRect{X: b.X, Y: b.Y, W: b.Width, H: b.Height}
		}
	}
	if a.winSize != nil {
		s := a.winSize.Peek()
		return screenRect{W: int(s.Width), H: int(s.Height)}
	}
	return screenRect{}
}

// otherWindowRects lists the screen rects of every other window.
func (a *App) otherWindowRects() []crossWindowRect {
	if a.orchestrator == nil {
		return nil
	}
	var out []crossWindowRect
	for _, e := range a.orchestrator.entriesSnapshot() {
		if e.app == a || e.win == nil {
			continue
		}
		b := e.win.ContentBounds()
		out = append(out, crossWindowRect{Slot: e.slot, Rect: screenRect{X: b.X, Y: b.Y, W: b.Width, H: b.Height}})
	}
	return out
}

// toScreenPoint maps a window-local point to screen coordinates.
func (a *App) toScreenPoint(p ui.Point) (int, int) {
	r := a.windowScreenRect()
	return r.X + int(p.X), r.Y + int(p.Y)
}

// dropTabOutsideWindow resolves a tab released outside this window:
// over another workbench window it reopens there (snapshot); anywhere
// else a file tab live-detaches into an editor window. A failed detach
// keeps its toast; there is no snapshot fallback to a new workbench.
func (a *App) dropTabOutsideWindow(d *tabDragState, pos ui.Point) {
	if d == nil {
		return
	}
	g := findEditorGroup(a.layout, d.From)
	if g == nil {
		return
	}
	sx, sy := a.toScreenPoint(pos)
	if slot := crossWindowAt(sx, sy, a.otherWindowRects()); slot != "" {
		if dst := a.Orchestrator().appForSlot(slot); dst != nil {
			a.reopenTabInWindow(dst, g, d.Tab)
			return
		}
		return
	}
	a.detachTabToEditorWindow(g, d.Tab)
}

// pointOutsideWindow reports whether a window-local point left the
// window's content rect.
func (a *App) pointOutsideWindow(x, y float32) bool {
	if a.winSize == nil {
		return false
	}
	s := a.winSize.Peek()
	return x < 0 || y < 0 || x >= s.Width || y >= s.Height
}
