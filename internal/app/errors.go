package app

import (
	"fmt"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The Errors panel (T-0030): a persistent record of the failures that
// used to vanish with their toast. Independent of the Problems panel
// (diagnostics): both may be open at once, stacked in the bottom slot.

// errorEntry is one recorded failure. seq keeps list keys stable even
// when several entries land in the same minute.
type errorEntry struct {
	At  time.Time
	Msg string
	seq int
}

// maxErrorEntries caps the history; the oldest entries are dropped.
const maxErrorEntries = 50

// recordError appends msg to the error history (oldest dropped past
// the cap). It does not toast: toastError pairs the two.
func (a *App) recordError(msg string) {
	if a.errorEntries == nil {
		return
	}
	a.errorSeq++
	entries := append(slices.Clone(a.errorEntries.Peek()), errorEntry{
		At: time.Now(), Msg: msg, seq: a.errorSeq,
	})
	if len(entries) > maxErrorEntries {
		entries = entries[len(entries)-maxErrorEntries:]
	}
	a.errorEntries.Set(entries)
}

// notice is the single funnel payload for every user-facing toast.
type notice struct {
	msg         string
	actionLabel string
	action      func()
	recordErr   bool
	rateLimit   bool
}

// notify is the one dispatch path: rate-limit suppression first
// (suppressed repeats are neither toasted nor recorded), then error
// recording, then ToastAction when an action is wired, else Toast.
// Headless/bare Apps with nil toast funcs degrade to record-only.
func (a *App) notify(n notice) {
	if n.rateLimit {
		now := time.Now()
		if n.msg == a.toastLastMsg && now.Sub(a.toastLastAt) < 30*time.Second {
			return
		}
		a.toastLastMsg, a.toastLastAt = n.msg, now
	}
	if n.recordErr {
		a.recordError(n.msg)
	}
	if n.actionLabel != "" && n.action != nil && a.toastAction != nil {
		a.toastAction(n.msg, n.actionLabel, n.action)
		return
	}
	if a.toast != nil {
		a.toast(n.msg)
	}
}

// toastMsg shows a plain toast.
func (a *App) toastMsg(msg string) { a.notify(notice{msg: msg}) }

// toastError shows msg and records it in the error history.
func (a *App) toastError(msg string) { a.notify(notice{msg: msg, recordErr: true}) }

// toastRateLimited shows msg at most once per 30s and records shown
// failures (see notify). Failure paths that can repeat (crashing LSP,
// search while typing) must not stack toasts.
func (a *App) toastRateLimited(msg string) {
	a.notify(notice{msg: msg, recordErr: true, rateLimit: true})
}

// toastWithAction shows msg with an action button (Undo/Trust/Open…);
// falls back to plain toast when toastAction is nil.
func (a *App) toastWithAction(msg, label string, fn func()) {
	a.notify(notice{msg: msg, actionLabel: label, action: fn})
}

// toggleErrors shows or hides the bottom Errors panel.
func (a *App) toggleErrors() {
	a.showErrors.Set(!a.showErrors.Peek())
}

// clearErrors empties the error history.
func (a *App) clearErrors() {
	a.errorEntries.Set(nil)
}

// errorCount is the recorded-error count (handler/test access).
func (a *App) errorCount() int {
	return len(a.errorEntries.Peek())
}

// formatErrorEntry is the clipboard form: "HH:MM:SS <message>".
func formatErrorEntry(e errorEntry) string {
	return e.At.Format("15:04:05") + " " + e.Msg
}

func (a *App) copyErrorEntry(e errorEntry) {
	ui.Current().Clipboard().SetText(formatErrorEntry(e))
	a.toastMsg("Copied error to clipboard")
}

func (a *App) copyAllErrors() {
	entries := a.errorEntries.Peek()
	lines := make([]string, len(entries))
	for i, e := range entries {
		lines[i] = formatErrorEntry(e)
	}
	ui.Current().Clipboard().SetText(strings.Join(lines, "\n"))
	a.toastMsg("Copied all errors to clipboard")
}

// errorsPanel is the VS Code-style bottom panel: header with a Clear
// action over a scrolling list of "HH:MM  message" rows.
func (a *App) errorsPanel() {
	ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.Background(colSidebarBG),
		s.Radius(radiusCard), s.Overflow(s.Clip)).Children(func() {
		ui.Row().Style(s.Height(28), s.Padding(0, 4, 0, 12), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text("ERRORS").Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(colChromeText))
			ui.Text(func() string {
				if n := len(a.errorEntries.Get()); n > 0 {
					return fmt.Sprintf("(%d)", n)
				}
				return ""
			}).Style(s.FontSize(11), s.TextColor(colChromeMuted))
			ui.Box().Style(s.Grow(1))
			ui.Button("Copy All").Style(s.Height(22), s.Padding(0, 8), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
				s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
				s.FontSize(12), s.TextColor(colChromeMuted)).
				Tooltip("Copy all recorded errors to the clipboard").
				OnClick(func() { a.copyAllErrors() })
			ui.Button("Clear").Style(s.Height(22), s.Padding(0, 8), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
				s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
				s.FontSize(12), s.TextColor(colChromeMuted)).
				Tooltip("Clear the recorded error history").
				OnClick(func() { a.clearErrors() })
			ui.Button("×").Style(s.Width(22), s.Height(22), s.Padding(0), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
				s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
				s.FontSize(13), s.TextColor(colChromeMuted)).
				Tooltip("Close Errors").
				OnClick(func() { a.showErrors.Set(false) })
		})
		ui.Show(func() bool {
			return len(a.errorEntries.Get()) == 0
		}, func() {
			ui.Text("No errors recorded").Style(mutedText, s.Padding(6, 12))
		})
		list := ui.List(a.errorEntries,
			func(e errorEntry) string { return fmt.Sprintf("err-%d", e.seq) },
			func(e errorEntry, r ui.ListRow) {
				ui.Row().Style(s.Gap(8), s.Padding(0, 8), s.Align(s.Center)).Tooltip(e.Msg).Children(func() {
					ui.Text(e.At.Format("15:04")).Style(s.FontSize(12), s.TextColor(colError), s.SingleLine(true))
					ui.Text(e.Msg).Style(s.FontSize(13), s.TextColor(colChromeText), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
					ui.Button("Copy").Style(s.Height(18), s.Padding(0, 6), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
						s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
						s.FontSize(11), s.TextColor(colChromeMuted)).
						Tooltip("Copy this error").
						OnClick(func() { a.copyErrorEntry(e) })
				})
			})
		list.Style(s.Grow(1), s.Width(s.Fill)).
			RowHeight(22).
			RowLabel(func(e errorEntry) string {
				return e.At.Format("15:04") + " " + e.Msg
			})
	})
}
