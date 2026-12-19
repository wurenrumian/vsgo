package app

import (
	"time"

	"vsgo/internal/bg"
)

const (
	searchHeaderSuppressWindow = 150 * time.Millisecond
	searchHeaderPressWindow    = 500 * time.Millisecond
)

var searchHeaderDblClickDelay = 220 * time.Millisecond

// searchHeaderClick coordinates single-click jump, double-click fold,
// and chevron presses on search result file headers without misfiring.
type searchHeaderClick struct {
	stopTimer   func()
	timerRel    string
	pressAt     time.Time
	pressRel    string
	suppressRel string
	suppressAt  time.Time

	nowFn   func() time.Time
	afterFn func(delay time.Duration, fn func()) func()
	postFn  func(fn func())
}

func (h *searchHeaderClick) now() time.Time {
	if h.nowFn != nil {
		return h.nowFn()
	}
	return time.Now()
}

func (h *searchHeaderClick) suppressed(rel string, now time.Time) bool {
	return h.suppressRel == rel && now.Sub(h.suppressAt) < searchHeaderSuppressWindow
}

func (h *searchHeaderClick) onChevronPress(rel string) {
	h.suppressRel = rel
	h.suppressAt = h.now()
	h.cancel()
}

func (h *searchHeaderClick) onRowPress(rel string, clicks int, onSelect, onFold, onJump func()) {
	now := h.now()
	if h.suppressed(rel, now) {
		return
	}
	if clicks >= 2 {
		h.cancel()
		h.suppressRel = rel
		h.suppressAt = now
		if onFold != nil {
			onFold()
		}
		return
	}
	h.pressRel = rel
	h.pressAt = now
	if onSelect != nil {
		onSelect()
	}
	h.scheduleJump(rel, onJump)
}

func (h *searchHeaderClick) onActivate(rel string, onJump func()) {
	now := h.now()
	if h.suppressed(rel, now) {
		h.suppressRel = ""
		return
	}
	if h.pressRel == rel && now.Sub(h.pressAt) < searchHeaderPressWindow {
		h.pressRel = ""
		h.scheduleJump(rel, onJump)
		return
	}
	if onJump != nil {
		onJump()
	}
}

func (h *searchHeaderClick) cancel() {
	if h.stopTimer != nil {
		h.stopTimer()
		h.stopTimer = nil
	}
	h.timerRel = ""
}

func (h *searchHeaderClick) scheduleJump(rel string, onJump func()) {
	h.cancel()
	h.timerRel = rel
	run := func() {
		if h.timerRel != rel {
			return
		}
		h.stopTimer = nil
		h.timerRel = ""
		if onJump != nil {
			onJump()
		}
	}
	fire := run
	if h.postFn != nil {
		post := h.postFn
		fire = func() { post(run) }
	}
	if h.afterFn != nil {
		h.stopTimer = h.afterFn(searchHeaderDblClickDelay, fire)
		return
	}
	t := bg.AfterFunc(searchHeaderDblClickDelay, fire)
	h.stopTimer = func() { t.Stop() }
}
