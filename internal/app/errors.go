package app

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"vsgo/internal/locales"
)

// errorEntry is one recorded failure. seq keeps list keys stable even
type errorEntry struct {
	At     time.Time
	Msg    string
	Detail string
	seq    int
}

// maxErrorEntries caps the history; the oldest entries are dropped.
const maxErrorEntries = 50

func (a *App) recordError(msg string) { a.recordErrorDetail(msg, "") }

// recordErrorDetail appends msg with copy-only detail (hidden from
// the one-line panel row, included in Copy/Export text).
func (a *App) recordErrorDetail(msg, detail string) {
	if a.errorEntries == nil {
		return
	}
	a.errorSeq++
	entries := append(slices.Clone(a.errorEntries.Peek()), errorEntry{
		At: time.Now(), Msg: msg, Detail: detail, seq: a.errorSeq,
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
	toast, toastAction := a.toast, a.toastAction
	if ew := a.activeEditorWindow; ew != nil && ew.toast != nil {
		// A focused satellite window owns its notices: LSP startup and
		// save messages must not pop over the host workbench.
		toast, toastAction = ew.toast, ew.toastAction
	}
	if n.actionLabel != "" && n.action != nil && toastAction != nil {
		toastAction(n.msg, n.actionLabel, n.action)
		return
	}
	if toast != nil {
		toast(n.msg)
	}
}

// toastMsg shows a plain toast.
func (a *App) toastMsg(msg string) { a.notify(notice{msg: msg}) }

// toastError shows msg and records it in the error history.
func (a *App) toastError(msg string) { a.notify(notice{msg: msg, recordErr: true}) }

// toastRateLimited shows msg at most once per 30s and records shown
// search while typing) must not stack toasts.
func (a *App) toastRateLimited(msg string) {
	a.notify(notice{msg: msg, recordErr: true, rateLimit: true})
}

// toastRateLimitedMsg shows msg at most once per 30s without recording.
func (a *App) toastRateLimitedMsg(msg string) {
	a.notify(notice{msg: msg, rateLimit: true})
}

// toastWithAction shows msg with an action button (Undo/Trust/Open…);
// falls back to plain toast when toastAction is nil.
func (a *App) toastWithAction(msg, label string, fn func()) {
	a.notify(notice{msg: msg, actionLabel: label, action: fn})
}

// toggleErrors shows or hides the bottom Errors panel.
func (a *App) toggleErrors() {
	if a.showErrors.Peek() && a.activeBottomTabPeek() != "errors" {
		a.setBottomTab("errors")
		return
	}
	next := !a.showErrors.Peek()
	a.showErrors.Set(next)
	if next {
		a.setBottomTab("errors")
	}
}

// clearErrors empties the error history.
func (a *App) clearErrors() {
	a.errorEntries.Set(nil)
}

// errorCount is the recorded-error count (handler/test access).
func (a *App) errorCount() int {
	return len(a.errorEntries.Peek())
}

// formatErrorEntry is the clipboard form: "HH:MM:SS <message>" plus
// copy-only detail lines when present.
func formatErrorEntry(e errorEntry) string {
	s := e.At.Format("15:04:05") + " " + e.Msg
	if e.Detail != "" {
		s += "\n" + e.Detail
	}
	return s
}

// formatErrorEntries renders entries one per line, trailing newline.
func formatErrorEntries(entries []errorEntry) string {
	if len(entries) == 0 {
		return ""
	}
	lines := make([]string, len(entries))
	for i, e := range entries {
		lines[i] = formatErrorEntry(e)
	}
	return strings.Join(lines, "\n") + "\n"
}

// saveErrorDialog is the native save dialog; a test seam.
var saveErrorDialog = mygo.Dialog.Save

// exportErrors writes the recorded error history to a local text file.
func (a *App) exportErrors() {
	var entries []errorEntry
	if a.errorEntries != nil {
		entries = a.errorEntries.Peek()
	}
	if len(entries) == 0 {
		a.toastMsg(locales.ToastErrorsNoneToExport())
		return
	}
	name := "vsgo-errors-" + time.Now().Format("20060102-150405") + ".txt"
	defaultPath := name
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		defaultPath = filepath.Join(home, name)
	}
	path, err := saveErrorDialog(mygo.SaveDialogOptions{Title: locales.ErrorsExportTitle(), DefaultPath: defaultPath})
	if err != nil || path == "" {
		return
	}
	if err := os.WriteFile(path, []byte(formatErrorEntries(entries)), 0o644); err != nil {
		a.toastError(locales.ToastErrorsExportError(err.Error()))
		return
	}
	a.toastMsg(locales.ToastErrorsExportedTo(path))
}

func (a *App) copyErrorEntry(e errorEntry) {
	ui.Current().Clipboard().SetText(formatErrorEntry(e))
	a.toastMsg(locales.ToastErrorsCopied())
}

func (a *App) copyAllErrors() {
	entries := a.errorEntries.Peek()
	lines := make([]string, len(entries))
	for i, e := range entries {
		lines[i] = formatErrorEntry(e)
	}
	ui.Current().Clipboard().SetText(strings.Join(lines, "\n"))
	a.toastMsg(locales.ToastErrorsCopiedAll())
}

// errorsPanel is the VS Code-style bottom panel: header with a Clear
func (a *App) errorsPanel() {
	ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.Background(colSidebarBG),
		s.Radius(radiusCard), s.Overflow(s.Clip), stylePanelFadeMotion).Role(ui.RoleRegion).Label(locales.BottomTabErrors()).Children(func() {
		ui.Row().Style(s.Height(28), s.Padding(0, 4, 0, 12), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text(locales.PanelErrors()).Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(colChromeText))
			ui.Text(func() string {
				if n := len(a.errorEntries.Get()); n > 0 {
					return fmt.Sprintf("(%d)", n)
				}
				return ""
			}).Style(s.FontSize(11), s.TextColor(colChromeMuted)).ContentTransition(motionContentNumeric)
			ui.Box().Style(s.Grow(1))
			ui.Button(locales.ErrorsCopyAll()).Style(s.Height(22), s.Padding(0, 8), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
				s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
				s.FontSize(12), s.TextColor(colChromeMuted), ui.Animate(motionMicro)).
				Tooltip(locales.ErrorsTooltipCopyAll()).
				OnClick(func() { a.copyAllErrors() })
			ui.Button(locales.ErrorsExport()).Style(s.Height(22), s.Padding(0, 8), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
				s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
				s.FontSize(12), s.TextColor(colChromeMuted), ui.Animate(motionMicro)).
				Tooltip(locales.ErrorsTooltipExport()).
				OnClick(func() { a.exportErrors() })
			ui.Button(locales.ErrorsLogs()).Style(s.Height(22), s.Padding(0, 8), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
				s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
				s.FontSize(12), s.TextColor(colChromeMuted), ui.Animate(motionMicro)).
				Tooltip(locales.ErrorsTooltipLogs()).
				OnClick(func() { a.openCrashLogFolder() })
			ui.Button(locales.ErrorsClear()).Style(s.Height(22), s.Padding(0, 8), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
				s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
				s.FontSize(12), s.TextColor(colChromeMuted), ui.Animate(motionMicro)).
				Tooltip(locales.ErrorsTooltipClear()).
				OnClick(func() { a.clearErrors() })
			ui.Button("×").Style(s.Width(22), s.Height(22), s.Padding(0), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
				s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
				s.FontSize(13), s.TextColor(colChromeMuted), ui.Animate(motionMicro)).Label(locales.ErrorsClose()).
				Tooltip(locales.ErrorsClose()).
				OnClick(func() { a.showErrors.Set(false) })
		})
		ui.Show(func() bool {
			return len(a.errorEntries.Get()) == 0
		}, func() {
			ui.Text(locales.PanelNoErrors()).Style(mutedText, s.Padding(6, 12))
		})
		list := ui.List(a.errorEntries,
			func(e errorEntry) string { return fmt.Sprintf("err-%d", e.seq) },
			func(e errorEntry, r ui.ListRow) {
				ui.Row().Style(s.Gap(8), s.Padding(0, 8), s.Align(s.Center)).Tooltip(e.Msg).Children(func() {
					ui.Text(e.At.Format("15:04")).Style(s.FontSize(12), s.TextColor(colError), s.SingleLine(true))
					ui.Text(e.Msg).Style(s.FontSize(13), s.TextColor(colChromeText), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
					ui.Button(locales.ErrorsCopy()).Style(s.Height(18), s.Padding(0, 6), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
						s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
						s.FontSize(11), s.TextColor(colChromeMuted), ui.Animate(motionMicro)).
						Tooltip(locales.ErrorsTooltipCopy()).
						OnClick(func() { a.copyErrorEntry(e) })
				})
			})
		list.Style(s.Grow(1), s.Width(s.Fill)).
			RowHeight(a.listRowHeight(22)).
			MoveAnimation(motionListMove).
			RowLabel(func(e errorEntry) string {
				return e.At.Format("15:04") + " " + e.Msg
			})
		list.OnKey(func(k ui.KeyEvent) bool {
			if k.Key == ui.KeyEscape && k.Mods == 0 {
				a.focusActiveEditor()
				return true
			}
			return false
		})
	})
}
