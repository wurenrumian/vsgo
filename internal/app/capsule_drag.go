package app

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// capsuleDragThresholdPx is how far a chip press must travel before
// it counts as a drag instead of a click.
const capsuleDragThresholdPx float32 = 6

type capsuleDragState struct {
	Key      string
	From     int
	Start    ui.Point
	Pos      ui.Point
	Insert   int
	Active   bool
	Consumed bool
}

func (a *App) ensureCapsuleDrag() {
	if a.capsuleDragVer == nil {
		a.capsuleDragVer = ui.NewSignal(0)
	}
	if a.capsuleChipEls == nil {
		a.capsuleChipEls = map[string]ui.Element{}
	}
}

func (a *App) bumpCapsuleDrag() {
	a.ensureCapsuleDrag()
	a.capsuleDragVer.Update(func(v int) int { return v + 1 })
}

func (a *App) cacheCapsuleChip(key string, el ui.Element) {
	if key == "" {
		return
	}
	a.ensureCapsuleDrag()
	a.capsuleChipEls[key] = el
}

// capsuleDragConsumesClick reports whether the click ending a press
// belonged to a drag and must not open the project through the chip.
func (a *App) capsuleDragConsumesClick() bool {
	return a.capsuleDrag != nil && a.capsuleDrag.Consumed
}

// capsuleChipPointer is the chip's pointer path: a primary press
// starts a possible drag once it travels past the threshold, moves
// resolve the insertion slot, and release writes the new order.
func (a *App) capsuleChipPointer(v projectCapsuleView, ev ui.PointerEvent) {
	switch ev.Kind {
	case ui.PointerPress:
		if ev.Button != 0 {
			return
		}
		a.capsuleDrag = nil
		key := sessionKeyForDesc(v.desc)
		idx := a.projectShortcutIndex(key)
		if idx < 0 {
			return
		}
		a.capsuleDrag = &capsuleDragState{Key: key, From: idx, Start: ev.Window, Pos: ev.Window, Insert: idx}
		a.bumpCapsuleDrag()
	case ui.PointerMove:
		a.moveCapsuleDrag(ev)
	case ui.PointerRelease:
		a.endCapsuleDrag(ev)
	case ui.PointerCancel:
		a.cancelCapsuleDrag()
	}
}

func (a *App) moveCapsuleDrag(ev ui.PointerEvent) {
	d := a.capsuleDrag
	if d == nil {
		return
	}
	if !d.Active {
		dx, dy := ev.Window.X-d.Start.X, ev.Window.Y-d.Start.Y
		if dx*dx+dy*dy < capsuleDragThresholdPx*capsuleDragThresholdPx {
			return
		}
		d.Active = true
	}
	d.Pos = ev.Window
	d.Insert = a.capsuleInsertIndex(ev.Window.X)
	a.bumpCapsuleDrag()
}

func (a *App) endCapsuleDrag(ev ui.PointerEvent) {
	d := a.capsuleDrag
	if d == nil {
		return
	}
	if !d.Active {
		a.capsuleDrag = nil
		a.bumpCapsuleDrag()
		return
	}
	d.Pos = ev.Window
	insert := a.capsuleInsertIndex(ev.Window.X)
	to := insert
	if d.From < to {
		to--
	}
	d.Insert = insert
	d.Active = false
	d.Consumed = true
	a.moveProjectShortcut(d.From, to)
	a.bumpCapsuleDrag()
}

func (a *App) cancelCapsuleDrag() {
	d := a.capsuleDrag
	if d == nil {
		return
	}
	d.Active = false
	d.Consumed = true
	a.bumpCapsuleDrag()
}

// capsuleInsertIndex finds the insertion slot from the chip centres
// in settings order.
func (a *App) capsuleInsertIndex(x float32) int {
	a.ensureCapsuleDrag()
	for i, r := range a.settings.ProjectShortcuts {
		el := a.capsuleChipEls[sessionKeyForDesc(r)]
		if !el.Valid() {
			continue
		}
		b := el.Bounds()
		if x < b.X+b.W/2 {
			return i
		}
	}
	return len(a.settings.ProjectShortcuts)
}

func (a *App) capsuleInsertPoint(insert int) (x, y, h float32, ok bool) {
	a.ensureCapsuleDrag()
	chip := func(i int) (ui.Element, bool) {
		if i < 0 || i >= len(a.settings.ProjectShortcuts) {
			return ui.Element{}, false
		}
		el := a.capsuleChipEls[sessionKeyForDesc(a.settings.ProjectShortcuts[i])]
		return el, el.Valid()
	}
	if el, valid := chip(insert); valid {
		b := el.Bounds()
		return b.X - 3, b.Y, b.H, true
	}
	if el, valid := chip(len(a.settings.ProjectShortcuts) - 1); valid {
		b := el.Bounds()
		return b.X + b.W + 3, b.Y, b.H, true
	}
	if d := a.capsuleDrag; d != nil {
		if el, valid := chip(d.From); valid {
			b := el.Bounds()
			return b.X + b.W + 3, b.Y, b.H, true
		}
	}
	return 0, 0, 0, false
}

// capsuleDragOverlay paints the insertion line above the title bar
// while a chip is dragged.
func (a *App) capsuleDragOverlay() {
	a.ensureCapsuleDrag()
	ui.Dynamic(func() {
		_ = a.capsuleDragVer.Get()
		d := a.capsuleDrag
		if d == nil || !d.Active {
			return
		}
		layer := ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Width(s.Fill), s.Height(s.Fill),
			s.ZIndex(80)).PassThrough(true)
		layer.Children(func() {
			layerRect := a.capsuleDragLayer.Bounds()
			if x, y, h, ok := a.capsuleInsertPoint(d.Insert); ok {
				ui.Box().Style(s.Position(s.Absolute), s.Left(x-1-layerRect.X), s.Top(y-layerRect.Y),
					s.Width(2), s.Height(h), s.Radius(1), s.Background(s.Palette.Accent))
			}
		})
		a.capsuleDragLayer = layer
	})
}
