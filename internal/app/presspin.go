package app

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// press on a file row (or tab) landing within this window of the
// previous press pins the SECOND press's file, synchronously at that
// press (batch30 W1). It deliberately ignores the framework's
// PointerEvent.Clicks count, which the user report showed losing the
// pin in practice:
//
//   - The platform counter (mygo internal/platform/clicks.go,
//     DefaultDoubleClick = 500ms; Windows reads GetDoubleClickTime,
//     default 500ms, in internal/windows/surface.go pointer()) counts
//     by MESSAGE timestamps within a few pixels of the last press —
//     a second press that drifts a few pixels while the first click's
//     preview is still opening counts as a fresh single click.
//   - The ui engine additionally restarts the count when the press
//     target element differs from the last press's (ui/input.go
//     pointerDown: target != countAt resets clicks to 1) — and the
//     first click's preview open rebuilds the editor pane around the
//     row, so the row under the pointer is routinely a NEW element
//     by the second press.
//   - The list OnActivate that used to carry the pin fires only when
//     Clicks == 2 survives both filters (ui/list.go mountRow).
//
// The window is 1000ms of PROCESSING time (ui.Current().Now(): the
// window clock in production, the Tester's virtual clock in tests —
// PointerEvent carries no timestamp, so processing time is all the
// app layer can see): the system's 500ms double-click interval,
// measured between physical press message times, plus one further
// 500ms allowance for the first click's synchronous preview cost on
// the UI thread (openPreviewRel -> openRel: file read over the
// transport, editor wiring/LSP track, git base attach — over SSH the
// read alone can eat the system interval). That cost is exactly the
// pressPinWindow bounds the double-press gesture: a second press within
// this window pins immediately, ignoring PointerEvent.Clicks.
// the second press's pin. Tradeoff, accepted: two deliberate presses
// on file rows within a second pin the second one — including a
// press2 that lands on a different row than press1 (错行守卫: the pin
// target is always the pressed row's rel, never previewRel or the
// selection state).
const pressPinWindow = 1000 * time.Millisecond

// noteRowPress records a primary press on the file rel (a list row or
// a tab chip) and, when a previous press landed within
// pressPinWindow, pins rel NOW — at this press, before the list's own
// press handling chooses/previews and long before release. The row's
// OnPointer runs before the list's press handler (framework
// noteRowPress records a primary press on a list-row file rel and,
// when a previous press landed within pressPinWindow, pins rel NOW
// — at this press, before the list's own press handling
// chooses/previews and long before release. The row's OnPointer
// runs before the list's press handler (framework beforePointer),
// so this pin precedes the release2 reclick path (armRowReclick),
// whose openPreviewRel on an already-pinned doc re-opens it pinned
// and therefore never demotes this pin (audited per surface in
// tmp/batch30-w1-report.md).
//
// Two guards keep deliberate re-clicks (T-0073/T-0071 semantics)
// floating, pinned targets always being the pressed row:
//   - a second press on a DIFFERENT row pins that pressed row
//     (错行守卫: press1=A, press2 lands on B — pin B, never A or
//     previewRel);
//   - a second press on the SAME row pins only when the first
//     press's landing is still the active doc. A re-click after the
//     user moved to another doc (the already-selected row re-click
//     re-preview path, active doc != rel) stays floating.
//
// rel == "" (folder/header/commit/branch rows) records nothing.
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

// noteTabPress is the tab-chip variant (batch30 W1 (a)): a tab pins
// only on a second press of the SAME tab while its first press's
// activation is still current — clicking from one tab to another
// (T-0071 rule 3: a tab click only activates) never pins, however
// fast. The release still only activates (activateTab); the pin
// itself lands at the second press.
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
// the landing of the previous press is still showing.
func (a *App) pressLandedOn(rel string) bool {
	d := a.activeDoc()
	return d != nil && d.Rel == rel
}

// pinRelNow pins rel's tab immediately: an open transient doc clears
// Transient and frees the preview slot only if it points at rel
// (pinEditedPreview — the T-0071 rule-4 pin, plus saveSessionSoon).
// A rel that is not open yet (press2 landed on a row whose press1
// preview never opened, or on a different row than press1) opens
// pinned through openRel; the selection watch's following
// openPreviewRel keeps a pinned doc pinned, so the landing (line/col
// for search rows) still applies.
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
// (T-0073): the framework's row press only CHOOSES the row (Select),
// and the Select watches in View activate on a change — so a click
// on the already-selected row changed nothing and never entered.
// The row element's OnPointer runs BEFORE the list's own press
// handler (framework beforePointer), so its press snapshot of
// "already selected" is exact; the release OnClick then activates
// only in that case, and the first click stays solely with the
// watch's activation (exactly one activation per click).
//
// pinRel (may be nil for folder/header/commit/branch rows) arms the
// batch30-W1 press gesture on the same press: a second press within
// pressPinWindow pins pinRel()'s file synchronously at that press
// (presspin.go), before this release's reclick activation runs —
// the reclick entries (openPreviewRel/jump/openDiff) never demote a
// pinned doc, so the pin survives release2 on every surface. The
// list's OnActivate (framework Clicks==2) remains as the Enter /
// framework-double-click path; both land pinned and idempotent.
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
