package app

import (
	"fmt"
	"path/filepath"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
	"vsgo/internal/transport"
)

// Cross-window tab move (snapshot reopen): the live buffers/LSP/SSH/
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
	if b.desc.Kind == "ssh" {
		return true
	}
	if b.t != nil {
		_, ok := b.t.(*transport.SSH)
		return ok
	}
	return false
}

// planCrossWindowMove decides how target can host t's project; a
// non-empty fail message aborts before anything is settled or closed.
// Single-window ownership (D-15): target hosts the project only when it
// already owns the bundle, or when the moved tab is the source bundle's
// last doc and the whole bundle transfers (snapshot reopen in target).
func (a *App) planCrossWindowMove(g *editorGroup, t groupTab, target *App) (tabMoveMode, string) {
	b := a.activeBundle
	if b == nil || b.destroyed {
		return 0, "No project is open in this window."
	}
	key := b.key
	if key == "" {
		key = a.projectKey
	}
	hub := a.ensureHub()
	if target != nil {
		if dst := target.bundleByKey(key); dst != nil {
			if owner, owned := hub.projectOwnerSlot(key); owned && owner != target.slotID() {
				return 0, fmt.Sprintf("Project %s is already open in another window.", bundleDisplayName(b))
			}
			if bundleIsSSH(dst) && !dst.built {
				return 0, "The remote project is not connected in the target window yet."
			}
			return tabMoveExisting, ""
		}
		if owner, owned := hub.projectOwnerSlot(key); owned && owner != a.slotID() {
			return 0, fmt.Sprintf("Project %s is already open in another window.", bundleDisplayName(b))
		}
	}
	// Relinquish path: the source bundle transfers wholesale.
	if bundleIsSSH(b) {
		return 0, "Remote tabs can only move to a window that already has the project connected."
	}
	if !a.tabIsLastProjectDoc(t) {
		return 0, fmt.Sprintf("Project %s stays in this window while it has other tabs open (single-window ownership).", bundleDisplayName(b))
	}
	return tabMoveTransfer, ""
}

// settleTabForMove runs the unsaved-changes confirm for a moved tab:
// save, discard, or abort.
func (a *App) settleTabForMove(d *buffers.Doc) bool {
	if d == nil || !d.Buffer.Modified() {
		return true
	}
	switch confirmClose(a, d) {
	case closeSave:
		if !a.saveDoc(d) {
			a.toastMsg("Tab move canceled: the file could not be saved.")
			return false
		}
		if _, open := a.bufs.Get(d.Rel); !open || d.Buffer.Modified() {
			a.toastMsg("Tab move canceled: the file could not be saved.")
			return false
		}
		return true
	case closeDiscard:
		return true
	default:
		a.toastMsg("Tab move canceled.")
		return false
	}
}

// detachTabForMove drops t's source view after the move settled, with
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

// moveTabToWindow moves tab t of group g to target (nil = a new
// window) by snapshot reopen. It reports whether the tab landed.
func (a *App) moveTabToWindow(target *App, g *editorGroup, t groupTab) bool {
	if g == nil {
		return false
	}
	if _, ok := g.findTab(t.ID); !ok {
		return false
	}
	if t.Kind != tabFile {
		a.toastMsg("Only file tabs can move to another window.")
		return false
	}
	if buffers.IsExternalKey(t.Rel) || buffers.IsUntitledKey(t.Rel) {
		a.toastMsg("Only project file tabs can move to another window.")
		return false
	}
	if target == a {
		a.toastMsg("This tab is already in this window.")
		return false
	}
	if target != nil && a.orchestrator != nil && a.orchestrator.entryForApp(target) == nil {
		a.toastMsg("The target window is closed.")
		return false
	}
	mode, fail := a.planCrossWindowMove(g, t, target)
	if fail != "" {
		a.toastMsg(fail)
		return false
	}
	doc, ok := a.bufs.Get(t.Rel)
	if !ok {
		a.toastMsg("The tab's file is no longer open.")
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

	switch mode {
	case tabMoveExisting:
		target.activateBundleByKey(bundle.key)
		pos := snap.Cursor
		td := target.openRel(t.Rel, &pos, false)
		if td == nil {
			a.toastMsg(fmt.Sprintf("Could not open %s in the target window.", t.Rel))
			return false
		}
		target.applyTabViewSnapshot(t.Rel, snap)
		a.detachTabForMove(g, t)
	case tabMoveTransfer:
		var pending transport.Transport
		if target == nil {
			if root == "" {
				a.toastMsg("Could not resolve the project root for the new window.")
				return false
			}
			lt, err := transport.NewLocal(root)
			if err != nil {
				a.toastMsg("Could not open the project in a new window: " + err.Error())
				return false
			}
			pending = lt
		}
		a.detachTabForMove(g, t)
		a.flushSessionAndSettings()
		a.closeBundle(bundle)
		a.flushSessionAndSettings()
		if target == nil {
			target = a.Orchestrator().openWindow(a).app
			// Let the new window's first View open the project/file on its
			// own UI thread; touching them here races its background work.
			target.pendingRoot = pending
			target.pendingRootIntent = trustIntentExplicitLocal
			target.pendingFiles = []string{filepath.Join(root, filepath.FromSlash(t.Rel))}
			target.pendingGoto[t.Rel] = pendingJumpPos{Pos: snap.Cursor}
			target.pendingScroll[t.Rel] = snap.Scroll
		} else {
			if root != "" {
				target.openProjectLocal(root)
			}
			if target.bundleByKey(bundle.key) == nil {
				a.toastMsg(fmt.Sprintf("Could not open project %s in the target window.", bundleDisplayName(bundle)))
				return false
			}
			pos := snap.Cursor
			td := target.openRel(t.Rel, &pos, false)
			if td == nil {
				target.toastMsg(fmt.Sprintf("Could not open %s.", t.Rel))
				return false
			}
			target.applyTabViewSnapshot(t.Rel, snap)
		}
	}
	if a.orchestrator != nil {
		a.orchestrator.activateSlot(target.slotID())
	}
	a.toastMsg(fmt.Sprintf("Moved %s to %s.", name, moveWindowTitle(target)))
	return true
}

// moveTabToNewWindow is the drag-out drop: a fresh window, then the
// transfer path (planned before any window is created).
func (a *App) moveTabToNewWindow(g *editorGroup, t groupTab) bool {
	return a.moveTabToWindow(nil, g, t)
}

// --- window picker (Move Tab to Window… command / tab menu) ---

func moveWindowTitle(app *App) string {
	return "Window " + app.slotID()
}

func moveWindowSub(app *App) string {
	if app == nil {
		return "Closed window"
	}
	if app.activeBundle != nil {
		return bundleDisplayName(app.activeBundle)
	}
	if app.hasProject != nil && app.hasProject.Peek() && app.projectName != nil {
		if n := app.projectName.Peek(); n != "" {
			return n
		}
	}
	return "No project open"
}

// moveTabWindowItems lists every other registered window.
func (a *App) moveTabWindowItems() []pickItem {
	o := a.Orchestrator()
	var items []pickItem
	for _, e := range o.entriesSnapshot() {
		if e.app == a {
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
		a.toastMsg("No active tab to move.")
		return
	}
	t, ok := g.activeTab()
	if !ok {
		a.toastMsg("No active tab to move.")
		return
	}
	a.openMoveTabWindowPickerFor(g, t)
}

func (a *App) openMoveTabWindowPickerFor(g *editorGroup, t groupTab) {
	if len(a.moveTabWindowItems()) == 0 {
		a.toastMsg("No other window is open.")
		return
	}
	a.moveTabGroupID = g.ID
	a.moveTabID = t.ID
	a.pickerMode.Set("moveTab")
	a.pickerQuery.Set("")
	a.pickerOpen.Set(true)
	a.resetPickerSelection()
	a.focusPickerInput()
}

func (a *App) chooseMoveTabWindow(slot string) {
	dst := a.Orchestrator().appForSlot(slot)
	if dst == nil || dst == a {
		a.toastMsg("The target window is closed.")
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
	a.moveTabToWindow(dst, g, t)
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
// over another window it moves there (snapshot reopen); anywhere else
// a file tab live-detaches into an editor window, falling back to the
// snapshot move when detach does not apply.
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
			a.moveTabToWindow(dst, g, d.Tab)
			return
		}
		return
	}
	if a.detachTabToEditorWindow(g, d.Tab) {
		return
	}
	a.moveTabToNewWindow(g, d.Tab)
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
