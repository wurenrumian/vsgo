package app

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"vsgo/internal/buffers"
	"vsgo/internal/lsp"
)

// lspStatus reports the active document's language-server state from
// the manager-fed lspStates (the OnServerState transitions wired in
// openProject): the first spec in the language's preference chain
// with a recorded transition wins. ok=false when there is no active
// document, its language has no server spec, or no transition has
// arrived yet — unknown is never dressed up as a status. The manager
// exposes no status query or restart API, so the click target is a
// real panel, never a guessed restart.
func (a *App) lspStatus() (text string, failed, ok bool) {
	d := a.activeDocPeek()
	if d == nil {
		return "", false, false
	}
	states := a.lspStates.Get()
	for _, spec := range lsp.SpecsForLanguage(d.LanguageID()) {
		switch states[spec.Name] {
		case "running":
			return spec.Name + " running", false, true
		case "failed":
			return spec.Name + " failed", true, true
		}
	}
	return "", false, false
}

// statusBar is the bottom bar as a floating card matching the
// editor pane and sidebar card: inset 8px on both sides and at the
// bottom, rounded corners, separated by color alone (no rule). It
// takes the sidebar card's neutral face instead of VS Code's accent
// blue — the saturated strip read as abrupt against the softened
// chrome; accents survive only in the branch/diagnostic glyphs.
func (a *App) statusBar() {
	bg := s.Background(colSidebarBG)
	fg := s.TextColor(colChromeText)
	small := s.Of(s.FontSize(12))
	ui.Row().Style(bg, s.Width(s.Fill), s.Height(24), s.Padding(0, 12), s.Gap(16), s.Align(s.Center),
		s.Radius(radiusTab), s.Overflow(s.Clip), s.Cursor(s.CursorDefault)).Children(func() {
		ui.Row().Style(s.Grow(1), s.Gap(16), s.Align(s.Center)).Children(func() {
			// Branch: click switches to the Source Control view
			// (Ctrl+Shift+G), like VS Code's status-bar branch item.
			branchText := func() string {
				st := a.gitState.status.Get()
				if st == nil || st.NotRepo {
					return "no git"
				}
				text := st.Branch
				if st.Ahead > 0 {
					text += fmt.Sprintf(" ↑%d", st.Ahead)
				}
				if st.Behind > 0 {
					text += fmt.Sprintf(" ↓%d", st.Behind)
				}
				n := gitChangeCount(st)
				if n > 0 {
					text += fmt.Sprintf(" · %d changed", n)
				}
				return text
			}
			ui.Button("").
				Style(s.Height(18), s.Padding(0, 6), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
					s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
					s.FontSize(12), s.TextColor(colChromeText)).
				Children(func() {
					ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
						ui.Icon(iconBranch).Style(s.Width(14), s.Height(14), s.TextColor(s.Palette.Accent))
						ui.Text(branchText).Style(fg, small)
					})
				}).
				Label(branchText).
				Tooltip(fmt.Sprintf("Source Control (%s)", a.commandKeyText("workbench.view.scm"))).
				OnClick(func() { a.setActivity("git") })
			ui.Button(func() string {
				if n := a.diagCount.Get(); n > 0 {
					return fmt.Sprintf("✗ %d", n)
				}
				return "✓ 0"
			}).Style(s.Height(18), s.Padding(0, 6), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
				s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
				s.FontSize(12), s.TextColor(func() s.Color {
					if a.diagCount.Get() > 0 {
						return colError
					}
					return colChromeMuted
				})).Tooltip(fmt.Sprintf("Problems (%s)", a.commandKeyText("workbench.action.toggleProblemsPanel"))).
				OnClick(func() { a.toggleProblems() })
			ui.Show(func() bool { return len(a.errorEntries.Get()) > 0 }, func() {
				ui.Button(func() string {
					return fmt.Sprintf("Errors (%d)", len(a.errorEntries.Get()))
				}).Style(s.Height(18), s.Padding(0, 6), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
					s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
					s.FontSize(12), s.TextColor(colError)).
					Tooltip(func() string {
						return fmt.Sprintf("%d recorded errors. Click to show the Errors panel.", len(a.errorEntries.Get()))
					}).
					OnClick(func() { a.toggleErrors() })
			})
		})
		ui.Row().Style(s.Gap(16)).Children(func() {
			ui.Show(func() bool { return a.remoteHost.Get() != "" }, func() {
				a.remoteChip()
			})
			// Zoom indicator, only while zoomed (click resets, like
			// VS Code's status-bar zoom readout).
			ui.Show(func() bool { return ui.Current().Zoom() != 1 }, func() {
				ui.Button(func() string { return zoomPercent(ui.Current().Zoom()) }).
					Style(s.Height(18), s.Padding(0, 6), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
						s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
						s.FontSize(12), s.TextColor(colChromeText)).
					Tooltip(fmt.Sprintf("Reset Zoom (%s)", a.commandKeyText("workbench.action.zoomReset"))).
					OnClick(func() { a.resetZoom() })
			})
			// Ln/Col: click opens the picker's ":" line mode.
			ui.Show(func() bool { return a.activeDocPeek() != nil }, func() {
				ui.Button(func() string {
					d := a.activeDocPeek()
					if d == nil {
						return ""
					}
					p := d.State.CursorPos()
					return fmt.Sprintf("Ln %d, Col %d", p.Line+1, p.Col+1)
				}).Style(s.Height(18), s.Padding(0, 6), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
					s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
					s.FontSize(12), s.TextColor(colChromeText)).
					Tooltip("Go to Line/Column").
					OnClick(func() { a.openLinePicker() })
			})
			// Encoding/EOL of the active doc (T-0038): the coding it
			// was read with and will be written back in as, e.g.
			// "GBK · LF" or "UTF-16 LE BOM · CRLF". Display only —
			// there is no encoding-switch action to offer yet, so
			// (unlike its clickable neighbors) this stays a label.
			// No active doc keeps the old "UTF-8" default look.
			ui.Text(func() string {
				d := a.activeDocPeek()
				if d == nil {
					return "UTF-8"
				}
				return d.EncodingStatusLabel()
			}).Style(fg, small)
			// Language mode: click opens the language picker for
			// the focused document (editor.action.changeLanguageMode).
			ui.Button(func() string {
				d := a.activeDocPeek()
				if d == nil {
					return ""
				}
				if lid := d.LanguageID(); lid != "" {
					return lid
				}
				return "plaintext"
			}).Style(s.Height(18), s.Padding(0, 6), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
				s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
				s.FontSize(12), s.TextColor(colChromeText)).
				Tooltip("Change Language Mode").
				OnClick(func() { a.changeLanguageMode() })
			// Language-server state for the active document's
			// language, from the manager's own transitions only
			// (lspStatus); hidden while unknown. Click opens the
			// panel that explains it: Errors after a failure (the
			// failure was recorded there), Problems while running.
			ui.Show(func() bool { _, _, ok := a.lspStatus(); return ok }, func() {
				ui.Button(func() string {
					text, _, _ := a.lspStatus()
					return text
				}).Style(s.Height(18), s.Padding(0, 6), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
					s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
					s.FontSize(12), s.TextColor(func() s.Color {
						if _, failed, _ := a.lspStatus(); failed {
							return colError
						}
						return colChromeText
					})).
					Tooltip(func() string {
						text, failed, _ := a.lspStatus()
						if failed {
							return text + ". Click to show the Errors panel."
						}
						return text + ". Click to show the Problems panel."
					}).
					OnClick(func() {
						if _, failed, _ := a.lspStatus(); failed {
							a.toggleErrors()
						} else {
							a.toggleProblems()
						}
					})
			})
		})
	})
}

// changeLanguageMode opens the language picker for the focused
// document (status-bar Language click and
// editor.action.changeLanguageMode); no active file toasts.
func (a *App) changeLanguageMode() {
	d := a.activeDocPeek()
	if d == nil {
		a.toastMsg("No active file")
		return
	}
	a.openLanguagePicker(d.Rel)
}

// activeDocPeek is activeDoc for bindings: it subscribes to the
// focused pane's identity (splitOpen, paneFocus, both pane rels,
// both preview rels via focusedDocRel) so Ln/Col, encoding,
// language and LSP status follow pane switches — not just
// left-pane tab switches (batch34 W1, T-0084A fix 6).
func (a *App) activeDocPeek() *buffers.Doc {
	_ = a.focusedDocRel()
	return a.activeDoc()
}

// remoteChip is the persistent status-bar identity for an SSH project
// ("SSH user@host"). It reads remoteHost, not serverText, so an LSP
// status can never cover it; the state colors and tooltip explain the
// connection. Clicking opens the SSH panel.
func (a *App) remoteChip() {
	fg := s.TextColor(func() s.Color {
		switch a.remoteState.Get() {
		case remoteStateDisconnected:
			return colError
		case remoteStateConnecting, remoteStateReconnecting:
			return colWarning
		default:
			return colChromeText
		}
	})
	ui.Button(func() string {
		text := "SSH " + a.remoteHost.Get()
		if st := a.remoteState.Get(); st != "" && st != remoteStateConnected {
			text += " (" + st + ")"
		}
		return text
	}).Style(s.Height(18), s.Padding(0, 6), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
		s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
		s.FontSize(12), fg).
		Tooltip(func() string {
			st := a.remoteState.Get()
			if st == "" {
				return ""
			}
			return "SSH remote session: " + st + ". Click to open the SSH panel."
		}).
		OnClick(func() { a.sshOpen.Set(true) })
}
