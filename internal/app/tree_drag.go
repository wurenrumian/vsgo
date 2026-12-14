package app

import (
	"context"
	"path"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"vsgo/internal/locales"
	"vsgo/internal/transport"
	"vsgo/internal/workspace"
)

// treeDragThresholdPx is how far a press must travel before it counts
// as a drag instead of a click.
const treeDragThresholdPx float32 = 4

type treeDragState struct {
	Node     workspace.Node
	Start    ui.Point
	Pos      ui.Point
	Active   bool
	Refused  bool
	Consumed bool

	TargetDir    string
	MultiAtPress int
	TargetRel    string
	TargetOK     bool
	TargetReason string
	checkedDir   string
}

func (a *App) ensureTreeDrag() {
	if a.treeDragVer == nil {
		a.treeDragVer = ui.NewSignal(0)
	}
	if a.treeRowEls == nil {
		a.treeRowEls = map[string]ui.Element{}
	}
}

func (a *App) bumpTreeDrag() {
	a.ensureTreeDrag()
	a.treeDragVer.Update(func(v int) int { return v + 1 })
}

func (a *App) cacheTreeRowEl(rel string, el ui.Element) {
	a.ensureTreeDrag()
	a.treeRowEls[rel] = el
}

// treeDragConsumesClick reports whether the click that ends a press
// belonged to a drag (or a refused/cancelled one) and must not toggle,
// preview, or re-select through the row's own click handlers.
func (a *App) treeDragConsumesClick() bool {
	return a.treeDrag != nil && a.treeDrag.Consumed
}

func (a *App) clearTreeDragState() {
	a.treeDrag = nil
}

func (a *App) beginTreeDrag(n workspace.Node, ev ui.PointerEvent) {
	if a.proj == nil || n.Rel == "" || n.Rel == "." {
		return
	}
	if a.treeRenameRel != nil && a.treeRenameRel.Peek() == n.Rel {
		return
	}
	a.ensureTreeDrag()
	multi := 0
	if a.treeMulti != nil {
		multi = a.treeMulti.PeekLen()
	}
	a.treeDrag = &treeDragState{Node: n, Start: ev.Window, Pos: ev.Window, MultiAtPress: multi}
	a.bumpTreeDrag()
}

func (a *App) moveTreeDrag(ev ui.PointerEvent) {
	d := a.treeDrag
	if d == nil || d.Refused {
		return
	}
	if !d.Active {
		dx, dy := ev.Window.X-d.Start.X, ev.Window.Y-d.Start.Y
		if dx*dx+dy*dy < treeDragThresholdPx*treeDragThresholdPx {
			return
		}
		if d.MultiAtPress > 1 || (a.treeMulti != nil && a.treeMulti.PeekLen() > 1) {
			d.Refused = true
			d.Consumed = true
			a.toastMsg(locales.ToastMoveOneItemAtTime())
			a.bumpTreeDrag()
			return
		}
		d.Active = true
	}
	d.Pos = ev.Window
	a.retargetTreeDrag(d, ev.Window)
	a.bumpTreeDrag()
}

func (a *App) endTreeDrag(ev ui.PointerEvent) {
	d := a.treeDrag
	if d == nil {
		return
	}
	if !d.Active {
		if !d.Refused {
			a.clearTreeDragState()
		}
		a.bumpTreeDrag()
		return
	}
	d.Pos = ev.Window
	a.retargetTreeDrag(d, ev.Window)
	d.Active = false
	d.Consumed = true
	if d.TargetOK {
		a.moveNodeToDir(d.Node, d.TargetDir)
	} else if d.TargetReason != "" {
		a.toastMsg(d.TargetReason)
	}
	a.bumpTreeDrag()
}

func (a *App) cancelTreeDrag() {
	d := a.treeDrag
	if d == nil {
		return
	}
	d.Active = false
	d.Consumed = true
	a.bumpTreeDrag()
}

// retargetTreeDrag resolves the drop target under pos and validates it
// once per directory (validation may stat/list).
func (a *App) retargetTreeDrag(d *treeDragState, pos ui.Point) {
	dirRel, nodeRel, inTree, isFile := a.treeDropAt(pos)
	d.TargetRel = nodeRel
	switch {
	case !inTree:
		d.TargetDir, d.TargetOK, d.TargetReason = "", false, ""
	case isFile:
		d.TargetDir, d.TargetOK, d.TargetReason = "", false, locales.ToastDropTargetsMustBeFolders()
	default:
		d.TargetDir = dirRel
		if d.checkedDir != dirRel {
			d.checkedDir = dirRel
			d.TargetReason, d.TargetOK = a.validateTreeMove(d.Node, dirRel)
		}
	}
}

// treeDropAt hit-tests pos against the cached row elements: a folder
// row or the tree's empty area (project root) names a target directory.
func (a *App) treeDropAt(pos ui.Point) (dirRel, nodeRel string, inTree, isFile bool) {
	if a.treeEl == nil {
		return "", "", false, false
	}
	for _, n := range a.visibleTreeNodes() {
		el, ok := a.treeRowEls[n.Rel]
		if !ok || !el.Valid() {
			continue
		}
		if el.Bounds().Contains(pos) {
			if !n.IsDir {
				return "", n.Rel, true, true
			}
			return n.Rel, n.Rel, true, false
		}
	}
	if a.treeEl.Valid() && a.treeEl.Bounds().Contains(pos) {
		return ".", "", true, false
	}
	return "", "", false, false
}

// validateTreeMove reports whether src may move into dirRel. An empty
// reason with ok=false is a silent no-op (already in that folder).
func (a *App) validateTreeMove(src workspace.Node, dirRel string) (string, bool) {
	if a.proj == nil || a.proj.T == nil {
		return locales.ToastNoProjectOpen(), false
	}
	if src.Rel == "" || src.Rel == "." {
		return locales.ToastCannotMoveProjectRoot(), false
	}
	if !a.activeTrusted() {
		return locales.ToastProjectNotTrusted(), false
	}
	if dirRel == path.Dir(src.Rel) {
		return "", false
	}
	if dirRel == src.Rel {
		return locales.ToastCannotDropOntoItself(), false
	}
	if src.IsDir && strings.HasPrefix(dirRel, src.Rel+"/") {
		return locales.ToastCannotMoveIntoOwnSubfolder(), false
	}
	remote := a.remoteHost != nil && a.remoteHost.Peek() != ""
	if remote && !a.proj.Cached(dirRel) {
		return locales.ToastFolderNotLoadedYet(), false
	}
	if dirRel != "." {
		tn, ok := a.proj.Find(dirRel)
		if !ok || !tn.IsDir {
			return locales.ToastDropTargetsMustBeFolders(), false
		}
	}
	if _, isLocal := a.proj.T.(*transport.Local); isLocal {
		newRel, err := joinRel(dirRel, path.Base(src.Rel))
		if err != nil {
			return err.Error(), false
		}
		if _, err := a.proj.T.Stat(context.Background(), newRel); err == nil {
			return locales.ToastNameAlreadyExistsInFolder(path.Base(src.Rel)), false
		}
	}
	return "", true
}

// treeDragOverlay paints the drop highlight and ghost above the
// explorer pane while a drag is active.
func (a *App) treeDragOverlay() {
	ui.Dynamic(func() {
		a.ensureTreeDrag()
		_ = a.treeDragVer.Get()
		d := a.treeDrag
		if d == nil || !d.Active {
			return
		}
		layer := ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Width(s.Fill), s.Height(s.Fill),
			s.ZIndex(80)).PassThrough(true)
		layer.Children(func() {
			a.treeDragPreview(d, layer)
		})
		a.treeDragLayer = layer
	})
}

func (a *App) treeDragPreview(d *treeDragState, layer ui.Element) {
	if !layer.Valid() {
		return
	}
	lr := layer.Bounds()
	px := func(v float32) float32 { return v - lr.X }
	py := func(v float32) float32 { return v - lr.Y }
	if d.TargetOK && d.TargetRel != "" {
		if el, ok := a.treeRowEls[d.TargetRel]; ok && el.Valid() {
			r := el.Bounds()
			ui.Box().Style(s.Position(s.Absolute), s.Left(px(r.X)), s.Top(py(r.Y)), s.Width(r.W), s.Height(r.H),
				s.Radius(radiusControl), s.Background(s.RGBA(76, 125, 168, 0.18)))
		}
	}
	name := path.Base(d.Node.Rel)
	if r := []rune(name); len(r) > 28 {
		name = string(r[:27]) + "…"
	}
	ghost := ui.Box().Style(s.Position(s.Absolute), s.Left(px(d.Pos.X+12)), s.Top(py(d.Pos.Y+10)),
		s.Height(24), s.Padding(0, 10), s.Radius(radiusTab), s.Background(colOverlayBG),
		s.Opacity(0.7), s.Align(s.Center))
	ghost.Children(func() {
		ui.Text(name).Style(s.FontSize(12), s.TextColor(colChromeText), s.SingleLine(true))
	})
}
