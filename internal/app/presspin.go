package app

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// pressPinWindow bounds the double-press gesture: a second press within
// this window pins immediately, ignoring PointerEvent.Clicks.
const pressPinWindow = 1000 * time.Millisecond

// noteRowPress records a primary press on the file rel (a list row or
// a tab chip) and, when a previous press landed within
func (a *App) noteRowPress(rel string) {
	if rel == "" || a.bufs == nil {
		return
	}
	now := ui.Current().Now()
	second := !a.lastPressAt.IsZero() && now.Sub(a.lastPressAt) <= pressPinWindow
	sameRow := second && rel == a.lastPressRel
	a.lastPressRel = rel
	a.lastPressAt = now
	if !second {
		return
	}
	if sameRow && !a.pressLandedOn(rel) {
		return
	}
	a.pinRelNow(rel)
}

// only on a second press of the SAME tab while its first press's
func (a *App) noteTabPress(rel string) {
	if rel == "" || a.bufs == nil {
		return
	}
	now := ui.Current().Now()
	second := !a.lastPressAt.IsZero() && now.Sub(a.lastPressAt) <= pressPinWindow && rel == a.lastPressRel
	a.lastPressRel = rel
	a.lastPressAt = now
	if second && a.pressLandedOn(rel) {
		a.pinRelNow(rel)
	}
}

// pressLandedOn reports whether rel is the currently active doc —
func (a *App) pressLandedOn(rel string) bool {
	d := a.activeDoc()
	return d != nil && d.Rel == rel
}

// pinRelNow pins rel's tab immediately: an open transient doc clears
func (a *App) pinRelNow(rel string) {
	if d, ok := a.bufs.Get(rel); ok {
		if d.Transient {
			a.pinEditedPreview(d)
		}
		return
	}
	a.openRel(rel, nil, false)
}

// armRowReclick arms one ui.List/ui.Tree row for re-click activation
func (a *App) armRowReclick(el ui.Element, pinRel func() string, selected func() bool, activate func()) {
	was := false
	el.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && ev.Button == 0 {
			was = selected()
			if pinRel != nil {
				a.noteRowPress(pinRel())
			}
		}
	})
	el.OnClick(func() {
		if was {
			activate()
		}
	})
}
