package app

import (
	"time"

	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"
)

// tabDropKind is where a dragged tab would land.
type tabDropKind int

const (
	tabDropNone tabDropKind = iota
	tabDropBar
	tabDropEdge
)

type tabDropTarget struct {
	Kind   tabDropKind
	Group  int
	Index  int
	Axis   string
	Before bool
}

type tabDragState struct {
	Tab     groupTab
	From    int
	Start   ui.Point
	Pos     ui.Point
	Active  bool
	Outside bool
	Target  tabDropTarget
}

func (a *App) bumpTabDrag() {
	if a.tabDragVer != nil {
		a.tabDragVer.Update(func(v int) int { return v + 1 })
	}
}

// tabChipPointer is the tab chip's pointer path: middle/right close,
// primary press starts a possible drag, moves resolve the drop target.
func (a *App) tabChipPointer(g *editorGroup, t groupTab, ev ui.PointerEvent) {
	if g == nil {
		return
	}
	switch ev.Kind {
	case ui.PointerPress:
		if ev.Button == 2 {
			a.closeTabInGroup(g, t.ID)
			return
		}
		if ev.Button != 0 {
			return
		}
		if t.Kind == tabFile {
			a.noteTabPress(t.Rel, ev)
		} else if t.Kind == tabDiff || t.Kind == tabCommitDiff {
			a.noteDiffTabPress(g, t.ID, ev)
		}
		a.beginTabDrag(g, t, ev)
	case ui.PointerMove:
		a.moveTabDrag(ev)
	case ui.PointerRelease:
		a.endTabDrag(ev)
	case ui.PointerCancel:
		a.cancelTabDrag()
	}
}

func (a *App) beginTabDrag(g *editorGroup, t groupTab, ev ui.PointerEvent) {
	a.tabDrag = &tabDragState{Tab: t, From: g.ID, Start: ev.Window, Pos: ev.Window}
	a.bumpTabDrag()
}

func (a *App) moveTabDrag(ev ui.PointerEvent) {
	d := a.tabDrag
	if d == nil {
		return
	}
	if !d.Active {
		dx, dy := ev.Window.X-d.Start.X, ev.Window.Y-d.Start.Y
		if dx*dx+dy*dy < 36 {
			return
		}
		d.Active = true
	}
	d.Pos = ev.Window
	d.Target = a.resolveTabTarget(d.Pos)
	d.Outside = d.Target.Kind == tabDropNone && a.pointOutsideWindow(d.Pos.X, d.Pos.Y)
	a.autoScrollTabBar(d)
	a.bumpTabDrag()
}

func (a *App) endTabDrag(ev ui.PointerEvent) {
	d := a.tabDrag
	if d == nil {
		return
	}
	a.tabDrag = nil
	if d.Active {
		// A drag is not the first half of a double-click.
		a.lastPressAt = time.Time{}
		d.Pos = ev.Window
		d.Target = a.resolveTabTarget(d.Pos)
		d.Outside = d.Target.Kind == tabDropNone && a.pointOutsideWindow(d.Pos.X, d.Pos.Y)
		if d.Outside {
			a.dropTabOutsideWindow(d, d.Pos)
		} else {
			a.dropTab(d)
		}
	}
	a.bumpTabDrag()
}

func (a *App) cancelTabDrag() {
	if a.tabDrag == nil {
		return
	}
	a.lastPressAt = time.Time{}
	a.tabDrag = nil
	a.bumpTabDrag()
}

// resolveTabTarget checks bars first, then the four content edges.
func (a *App) resolveTabTarget(pos ui.Point) tabDropTarget {
	for _, g := range a.leafGroups() {
		el := a.groupTabBars[g.ID]
		if el.Valid() && el.Bounds().Contains(pos) {
			return tabDropTarget{Kind: tabDropBar, Group: g.ID, Index: a.tabInsertIndex(g, pos.X)}
		}
	}
	for _, g := range a.leafGroups() {
		el := a.groupContents[g.ID]
		if !el.Valid() {
			continue
		}
		r := el.Bounds()
		if r.W <= 0 || r.H <= 0 || !r.Contains(pos) {
			continue
		}
		best := tabDropTarget{Kind: tabDropNone}
		bestDist := float32(2)
		consider := func(t tabDropTarget, dist float32) {
			if dist < bestDist {
				best, bestDist = t, dist
			}
		}
		xr := (pos.X - r.X) / r.W
		yr := (pos.Y - r.Y) / r.H
		const edge = 0.2
		if xr < edge {
			consider(tabDropTarget{Kind: tabDropEdge, Group: g.ID, Axis: splitAxisRow, Before: true}, xr)
		}
		if 1-xr < edge {
			consider(tabDropTarget{Kind: tabDropEdge, Group: g.ID, Axis: splitAxisRow}, 1-xr)
		}
		if yr < edge {
			consider(tabDropTarget{Kind: tabDropEdge, Group: g.ID, Axis: splitAxisColumn, Before: true}, yr)
		}
		if 1-yr < edge {
			consider(tabDropTarget{Kind: tabDropEdge, Group: g.ID, Axis: splitAxisColumn}, 1-yr)
		}
		if best.Kind != tabDropNone {
			return best
		}
	}
	return tabDropTarget{}
}

// tabInsertIndex finds the insertion slot from the chip centres.
func (a *App) tabInsertIndex(g *editorGroup, x float32) int {
	if g == nil {
		return 0
	}
	for i, t := range g.Tabs {
		el := a.tabChips[g.ID][t.ID]
		if !el.Valid() {
			continue
		}
		r := el.Bounds()
		if x < r.X+r.W/2 {
			return i
		}
	}
	return len(g.Tabs)
}

func (a *App) tabInsertX(g *editorGroup, index int) float32 {
	bar, ok := a.groupTabBars[g.ID]
	if !ok || !bar.Valid() {
		return 0
	}
	br := bar.Bounds()
	if index < len(g.Tabs) {
		if el := a.tabChips[g.ID][g.Tabs[index].ID]; el.Valid() {
			return el.Bounds().X - 3
		}
	}
	if len(g.Tabs) > 0 {
		if el := a.tabChips[g.ID][g.Tabs[len(g.Tabs)-1].ID]; el.Valid() {
			return el.Bounds().X + el.Bounds().W + 3
		}
	}
	return br.X + 8
}

// autoScrollTabBar reveals the edge under the pointer, so long tab
// strips scroll while a tab is dragged to their ends.
func (a *App) autoScrollTabBar(d *tabDragState) {
	if d == nil || d.Target.Kind != tabDropBar {
		return
	}
	bar, ok := a.groupTabBars[d.Target.Group]
	if !ok || !bar.Valid() {
		return
	}
	r := bar.Bounds()
	if !r.Contains(d.Pos) || r.W <= 48 {
		return
	}
	g := findEditorGroup(a.layout, d.Target.Group)
	if g == nil || len(g.Tabs) == 0 {
		return
	}
	local := d.Pos.X - r.X
	if local < 24 {
		if el := a.tabChips[g.ID][g.Tabs[0].ID]; el.Valid() {
			el.ScrollIntoView(ui.ScrollIntoViewOptions{Align: s.Start})
		}
		return
	}
	if local > r.W-24 {
		if el := a.tabChips[g.ID][g.Tabs[len(g.Tabs)-1].ID]; el.Valid() {
			el.ScrollIntoView(ui.ScrollIntoViewOptions{Align: s.End})
		}
	}
}

func (a *App) dropTab(d *tabDragState) {
	if d == nil || d.Target.Kind == tabDropNone {
		return
	}
	from := findEditorGroup(a.layout, d.From)
	to := findEditorGroup(a.layout, d.Target.Group)
	if from == nil || to == nil {
		return
	}
	switch d.Target.Kind {
	case tabDropBar:
		if to.ID == from.ID {
			if a.reorderGroupTab(to, d.Tab.ID, d.Target.Index) {
				a.groupTabsChanged()
			}
			return
		}
		_, existed := to.findTab(d.Tab.ID)
		if !a.moveTabBetweenGroups(from, to, d.Tab.ID) {
			return
		}
		if !existed {
			a.reorderGroupTab(to, d.Tab.ID, d.Target.Index)
		}
		a.focusGroup(to)
		a.groupTabsChanged()
	case tabDropEdge:
		a.splitGroupWithTab(from, to, d.Tab.ID, d.Target.Axis, d.Target.Before)
	}
}

// reorderGroupTab moves one tab to index in the same group; the active
// tab keeps its identity.
func (a *App) reorderGroupTab(g *editorGroup, id string, index int) bool {
	from := g.tabIndex(id)
	if from < 0 {
		return false
	}
	if index < 0 {
		index = 0
	}
	if index > len(g.Tabs) {
		index = len(g.Tabs)
	}
	if from < index {
		index--
	}
	if index == from {
		return false
	}
	t := g.Tabs[from]
	tabs := make([]groupTab, 0, len(g.Tabs))
	tabs = append(tabs, g.Tabs[:from]...)
	tabs = append(tabs, g.Tabs[from+1:]...)
	tabs = append(tabs, groupTab{})
	copy(tabs[index+1:], tabs[index:])
	tabs[index] = t
	g.Tabs = tabs
	g.bump()
	return true
}

// moveActiveTabInGroup moves the focused group's active tab one
// slot left/right via reorderGroupTab; the ends do not wrap.
func (a *App) moveActiveTabInGroup(delta int) bool {
	g := a.focusedGroupPeek()
	if g == nil {
		return false
	}
	t, ok := g.activeTab()
	if !ok {
		return false
	}
	idx := g.tabIndex(t.ID)
	to := idx + delta
	if idx < 0 || to < 0 || to >= len(g.Tabs) {
		return false
	}
	if delta > 0 {
		return a.reorderGroupTab(g, t.ID, to+1)
	}
	return a.reorderGroupTab(g, t.ID, to)
}

// splitGroupWithTab makes a new group beside target and moves the tab
// into it; the source group is kept even when it becomes empty.
func (a *App) splitGroupWithTab(from, target *editorGroup, id, axis string, before bool) bool {
	if from == nil || target == nil {
		return false
	}
	if a.groupCount() >= maxEditorGroups {
		a.toastGroupLimit()
		return false
	}
	fresh := a.newGroup()
	root, ok := insertGroup(a.layout, target.ID, fresh, axis, before)
	if !ok {
		return false
	}
	a.layout = root
	if !a.moveTabBetweenGroups(from, fresh, id) {
		a.layout = removeGroupNode(a.layout, fresh.ID)
		return false
	}
	a.focusGroup(fresh)
	a.bumpLayoutVersion()
	a.saveSessionSoon()
	return true
}

// tabDragOverlay paints the ghost, insertion line and edge preview
// above the workbench while a tab is dragged.
func (a *App) tabDragOverlay() {
	ui.Dynamic(func() {
		_ = a.tabDragVer.Get()
		d := a.tabDrag
		if d == nil || !d.Active {
			return
		}
		layer := ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Width(s.Fill), s.Height(s.Fill),
			s.ZIndex(80)).PassThrough(true)
		layer.Children(func() {
			a.tabDragPreview(d)
		})
		a.tabDragLayer = layer
	})
}

func (a *App) tabDragPreview(d *tabDragState) {
	layer := a.tabDragLayer.Bounds()
	px := func(v float32) float32 { return v - layer.X }
	py := func(v float32) float32 { return v - layer.Y }
	if d.Target.Kind == tabDropBar {
		if g := findEditorGroup(a.layout, d.Target.Group); g != nil {
			bar, ok := a.groupTabBars[g.ID]
			if ok && bar.Valid() {
				r := bar.Bounds()
				ui.Box().Style(s.Position(s.Absolute), s.Left(px(r.X)), s.Top(py(r.Y)), s.Width(r.W), s.Height(r.H),
					s.Background(s.RGBA(76, 125, 168, 0.08)))
				x := a.tabInsertX(g, d.Target.Index)
				ui.Box().Style(s.Position(s.Absolute), s.Left(px(x-1)), s.Top(py(r.Y+4)),
					s.Width(2), s.Height(r.H-8), s.Radius(1), s.Background(s.Palette.Accent))
			}
		}
	}
	if d.Target.Kind == tabDropEdge {
		if g := findEditorGroup(a.layout, d.Target.Group); g != nil {
			if el, ok := a.groupContents[g.ID]; ok && el.Valid() {
				r := el.Bounds()
				ui.Box().Style(s.Position(s.Absolute), s.Left(px(r.X)), s.Top(py(r.Y)), s.Width(r.W), s.Height(r.H),
					s.Radius(radiusCard), s.Background(s.RGBA(76, 125, 168, 0.10)))
				line := s.Of(s.Position(s.Absolute), s.Background(s.Palette.Accent))
				switch {
				case d.Target.Axis == splitAxisRow && d.Target.Before:
					ui.Box().Style(line, s.Left(px(r.X)), s.Top(py(r.Y)), s.Width(3), s.Height(r.H))
				case d.Target.Axis == splitAxisRow:
					ui.Box().Style(line, s.Left(px(r.X+r.W-3)), s.Top(py(r.Y)), s.Width(3), s.Height(r.H))
				case d.Target.Before:
					ui.Box().Style(line, s.Left(px(r.X)), s.Top(py(r.Y)), s.Width(r.W), s.Height(3))
				default:
					ui.Box().Style(line, s.Left(px(r.X)), s.Top(py(r.Y+r.H-3)), s.Width(r.W), s.Height(3))
				}
			}
		}
	}
	name := tabDisplayName(d.Tab, a.docNameForTab)
	if r := []rune(name); len(r) > 28 {
		name = string(r[:27]) + "…"
	}
	ghost := ui.Box().Style(s.Position(s.Absolute), s.Left(px(d.Pos.X+12)), s.Top(py(d.Pos.Y+10)),
		s.Height(24), s.Padding(0, 10), s.Radius(radiusTab), s.Background(colOverlayBG),
		s.Align(s.Center))
	ghost.Children(func() {
		ui.Text(name).Style(s.FontSize(12), s.TextColor(colChromeText), s.SingleLine(true))
	})
	a.tabDragGhost = ghost
}
