package app

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// pressPinWindow bounds the double-press gesture: a second press within
// this window pins immediately, ignoring PointerEvent.Clicks.
const pressPinWindow = 1000 * time.Millisecond

// pressPinSlop is how far the pointer may move between the two presses
// of a double-press. Fast single-click browsing moves the pointer to
// another row; treating that as a double-press would pin the second
// file and leave the first floating preview open.
const pressPinSlop float32 = 6

// noteDiffTabPress pins or floats a diff tab on double-press.
func (a *App) noteDiffTabPress(g *editorGroup, id string, ev ui.PointerEvent) {
	a.noteDiffTabPressAt(g, id, ev, ui.Current().Now())
}

func (a *App) noteDiffTabPressAt(g *editorGroup, id string, ev ui.PointerEvent, now time.Time) {
	if g == nil || id == "" {
		return
	}
	key := "difftab:" + id
	second := ev.Button == 0 && a.lastPressButton == 0 &&
		!a.lastPressAt.IsZero() && now.Sub(a.lastPressAt) <= pressPinWindow &&
		pressNear(a.lastPressPoint, ev.Window)
	same := second && key == a.lastPressRel
	a.lastPressRel = key
	a.lastPressAt = now
	a.lastPressPoint = ev.Window
	a.lastPressButton = ev.Button
	if !same || g.Active.Peek() != id {
		return
	}
	a.toggleDiffPreview(g, id)
}

// noteRowPress records a primary press on a file row and pins its tab
// when it is the second press of a double-press: same spot, same row
// (or the row that reflowed under the pointer), within pressPinWindow.
// A second press on another row that moved the pointer is just the next
// single-click preview, not a double-press.
func (a *App) noteRowPress(rel string, ev ui.PointerEvent) {
	a.noteRowPressAt(rel, ev, ui.Current().Now())
}

func (a *App) noteRowPressAt(rel string, ev ui.PointerEvent, now time.Time) {
	if rel == "" || a.bufs == nil {
		return
	}
	second := ev.Button == 0 && a.lastPressButton == 0 &&
		!a.lastPressAt.IsZero() && now.Sub(a.lastPressAt) <= pressPinWindow &&
		pressNear(a.lastPressPoint, ev.Window)
	sameRow := second && rel == a.lastPressRel
	a.lastPressRel = rel
	a.lastPressAt = now
	a.lastPressPoint = ev.Window
	a.lastPressButton = ev.Button
	if !second {
		return
	}
	if sameRow && !a.pressLandedOn(rel) {
		return
	}
	a.pinRelNow(rel)
}

// noteTabPress pins on the second press of the same tab at nearly the
// same spot; a click on another tab only activates it.
func (a *App) noteTabPress(rel string, ev ui.PointerEvent) {
	a.noteTabPressAt(rel, ev, ui.Current().Now())
}

func (a *App) noteTabPressAt(rel string, ev ui.PointerEvent, now time.Time) {
	if rel == "" || a.bufs == nil {
		return
	}
	second := ev.Button == 0 && a.lastPressButton == 0 &&
		!a.lastPressAt.IsZero() && now.Sub(a.lastPressAt) <= pressPinWindow &&
		rel == a.lastPressRel && pressNear(a.lastPressPoint, ev.Window)
	a.lastPressRel = rel
	a.lastPressAt = now
	a.lastPressPoint = ev.Window
	a.lastPressButton = ev.Button
	if second && a.pressLandedOn(rel) {
		a.toggleTabPreview(rel)
	}
}

// pressNear reports whether p is within the system-like double-click
// slop of q; a moved pointer is a new single click, not a double-press.
func pressNear(q, p ui.Point) bool {
	dx := p.X - q.X
	dy := p.Y - q.Y
	return dx*dx+dy*dy <= pressPinSlop*pressPinSlop
}

// pressLandedOn reports whether rel is the currently active document.
func (a *App) pressLandedOn(rel string) bool {
	d := a.activeDoc()
	return d != nil && d.Rel == rel
}

// pinRelNow pins rel's tab immediately: an open transient doc clears
func (a *App) pinRelNow(rel string) {
	a.pinPreviewDiffForRel(rel)
	if d, ok := a.bufs.Get(rel); ok {
		if d.Transient {
			a.pinEditedPreview(d)
		}
		return
	}
	a.openRelAsync(rel, nil, false, false)
}

// armRowReclick arms one ui.List/ui.Tree row for re-click activation
func (a *App) armRowReclick(el ui.Element, pinRel func() string, selected func() bool, activate func()) {
	was := false
	el.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && ev.Button == 0 {
			was = selected()
			if pinRel != nil {
				a.noteRowPress(pinRel(), ev)
			}
		}
	})
	el.OnClick(func() {
		if was {
			activate()
		}
	})
}
