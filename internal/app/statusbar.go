package app

import (
	"fmt"
	"strings"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
	"vsgo/internal/lsp"
)

// selectionRuneCount counts runes in d's non-empty selections.
func selectionRuneCount(d *buffers.Doc) int {
	return selectionRuneCountState(d, docState(d))
}

func selectionRuneCountState(d *buffers.Doc, st *editor.State) int {
	if st == nil {
		st = docState(d)
	}
	if d == nil || st == nil || d.Buffer == nil {
		return 0
	}
	n := 0
	for _, sel := range st.Selections() {
		if sel.Empty() {
			continue
		}
		n += utf8.RuneCountInString(d.Buffer.Slice(sel.Start(), sel.End()))
	}
	return n
}

// lnColText is the Ln/Col status text, with a selection count suffix.
func lnColText(d *buffers.Doc) string {
	return lnColTextState(d, docState(d))
}

func lnColTextState(d *buffers.Doc, st *editor.State) string {
	if st == nil {
		st = docState(d)
	}
	if d == nil || st == nil {
		return ""
	}
	p := st.CursorPos()
	text := fmt.Sprintf("Ln %d, Col %d", p.Line+1, p.Col+1)
	if n := selectionRuneCountState(d, st); n > 0 {
		text += fmt.Sprintf(" (%d selected)", n)
	}
	return text
}

// indentLabel is the status-bar indent text for d.
func indentLabel(d *buffers.Doc) string {
	return indentLabelState(d, docState(d))
}

func indentLabelState(d *buffers.Doc, st *editor.State) string {
	if st == nil {
		st = docState(d)
	}
	kind, size := "Spaces", 4
	if d != nil && st != nil {
		size = stateTabSize(d, st)
		if st.Indent == editor.IndentTabs {
			kind = "Tabs"
		}
	}
	return fmt.Sprintf("%s: %d", kind, size)
}

// applyDocIndent sets d's indent style and/or tab size; IndentAuto and
// 0 leave that field unchanged. Runtime only, never persisted.
func applyDocIndent(d *buffers.Doc, style editor.IndentStyle, tabSize int) {
	applyDocIndentState(d, docState(d), style, tabSize)
}

func applyDocIndentState(d *buffers.Doc, st *editor.State, style editor.IndentStyle, tabSize int) {
	if st == nil {
		st = docState(d)
	}
	if d == nil || st == nil {
		return
	}
	if style != editor.IndentAuto {
		st.Indent = style
	}
	if tabSize > 0 {
		st.TabSize = tabSize
	}
	st.Refresh()
}

// docState peeks a doc's own editor state (the primary view's).
func docState(d *buffers.Doc) *editor.State {
	if d == nil {
		return nil
	}
	return d.State
}

// stateTabSize is the view's tab width, else the doc's, else 4.
func stateTabSize(d *buffers.Doc, st *editor.State) int {
	if st != nil && st.TabSize > 0 {
		return st.TabSize
	}
	return docTabSize(d)
}

// lspStatus reports the active document's language-server state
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
		case "starting":
			return spec.Name + " starting…", false, true
		case "failed":
			return spec.Name + " failed", true, true
		}
	}
	return "", false, false
}

// statusBar is the bottom bar as a floating card matching the
// editor pane and sidebar card: inset 8px on both sides
func (a *App) statusBar() {
	bg := s.Background(colSidebarBG)
	fg := s.TextColor(colChromeText)
	small := s.Of(s.FontSize(12))
	ui.Row().Style(bg, s.Width(s.Fill), s.Height(24), s.Padding(0, 12), s.Gap(16), s.Align(s.Center),
		s.Radius(radiusTab), s.Overflow(s.Clip), s.Cursor(s.CursorDefault)).Children(func() {
		ui.Row().Style(s.Grow(1), s.Gap(16), s.Align(s.Center)).Children(func() {
			branchText := func() string {
				st := a.gitState.status.Get()
				if st == nil || st.NotRepo {
					if a.hasProject.Get() && a.gitState.loading != nil && a.gitState.loading.Get() {
						return "Loading git…"
					}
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
			ui.Show(func() bool {
				return a.remoteHost.Get() != "" || (a.remoteDialTarget != nil && a.remoteDialTarget.Get() != "")
			}, func() {
				a.remoteChip()
			})
			ui.Show(func() bool { return ui.Current().Zoom() != 1 }, func() {
				ui.Button(func() string { return zoomPercent(ui.Current().Zoom()) }).
					Style(s.Height(18), s.Padding(0, 6), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
						s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
						s.FontSize(12), s.TextColor(colChromeText)).
					Tooltip(fmt.Sprintf("Reset Zoom (%s)", a.commandKeyText("workbench.action.zoomReset"))).
					OnClick(func() { a.resetZoom() })
			})
			ui.Show(func() bool { return a.activeDocPeek() != nil && a.activeEditorState() != nil }, func() {
				ui.Button(func() string {
					return lnColTextState(a.activeDocPeek(), a.activeEditorState())
				}).Style(s.Height(18), s.Padding(0, 6), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
					s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
					s.FontSize(12), s.TextColor(colChromeText)).
					Tooltip("Go to Line/Column").
					OnClick(func() { a.openLinePicker() })
			})
			ui.Show(func() bool { return a.activeDocPeek() != nil && a.activeEditorState() != nil }, func() {
				ui.Button(func() string {
					if a.tabs != nil {
						_ = a.tabs.Get() // repaint after an indent change (notifyTabs)
					}
					return indentLabelState(a.activeDocPeek(), a.activeEditorState())
				}).Style(s.Height(18), s.Padding(0, 6), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
					s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
					s.FontSize(12), s.TextColor(colChromeText)).
					Tooltip(func() string {
						d := a.activeDocPeek()
						if d == nil {
							return ""
						}
						return fmt.Sprintf("Indentation (%s). Applies to the open file.", indentLabelState(d, a.activeEditorState()))
					}).
					Menu(func(m *ui.Menu) {
						d := a.activeDocPeek()
						if d == nil {
							return
						}
						st := a.activeEditorState()
						if st == nil {
							st = d.State
						}
						apply := func(style editor.IndentStyle, tabSize int) func() {
							return func() {
								a.forEachEditorState(d, func(s *editor.State) {
									applyDocIndentState(d, s, style, tabSize)
								})
								a.notifyTabs()
							}
						}
						m.Item("Indent Using Spaces").Checked(st.Indent == editor.IndentSpaces).
							OnClick(apply(editor.IndentSpaces, 0))
						m.Item("Indent Using Tabs").Checked(st.Indent == editor.IndentTabs).
							OnClick(apply(editor.IndentTabs, 0))
						m.Separator()
						for _, n := range []int{2, 4, 8} {
							m.Item(fmt.Sprintf("Tab Size: %d", n)).Checked(stateTabSize(d, st) == n).
								OnClick(apply(editor.IndentAuto, n))
						}
					})
			})
			ui.Text(func() string {
				d := a.activeDocPeek()
				if d == nil {
					return "UTF-8"
				}
				return d.EncodingLabel()
			}).Style(fg, small)
			ui.Show(func() bool { return a.activeDocPeek() != nil && a.activeEditorState() != nil }, func() {
				ui.Button(func() string {
					if a.tabs != nil {
						_ = a.tabs.Get() // repaint after toggleActiveEOL's notifyTabs
					}
					d := a.activeDocPeek()
					if d == nil {
						return ""
					}
					return d.EOL().String()
				}).Style(s.Height(18), s.Padding(0, 6), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
					s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
					s.FontSize(12), s.TextColor(colChromeText)).
					Tooltip("Change End of Line Sequence").
					OnClick(func() { a.toggleActiveEOL() })
			})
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
						if strings.HasSuffix(text, " starting…") {
							return text + " Preparing language features."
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
func (a *App) changeLanguageMode() {
	d := a.activeDocPeek()
	if d == nil {
		a.toastMsg("No active file")
		return
	}
	a.openLanguagePicker(d.Rel)
}

// toggleActiveEOL flips the active doc's line ending; a clean doc is
// written back at once, a dirty one picks it up on the next save.
func (a *App) toggleActiveEOL() {
	d := a.activeDoc()
	if d == nil || d.IsImage || d.IsBinary || d.External() {
		return
	}
	prev := d.EOL()
	next := buffers.EOLCRLF
	if prev == buffers.EOLCRLF {
		next = buffers.EOLLF
	}
	d.SetEOL(next)
	if !d.Buffer.Modified() && !a.saveDocPlain(d) {
		d.SetEOL(prev) // saveDocPlain already toasted the failure
		return
	}
	a.notifyTabs()
	a.saveSessionSoon()
}

// activeDocPeek is activeDoc for bindings: it subscribes to the
// focused pane's identity (splitOpen, paneFocus, both pane rels
func (a *App) activeDocPeek() *buffers.Doc {
	_ = a.focusedDocRel()
	return a.activeDoc()
}

// remoteChip is the persistent status-bar identity for an SSH project
func (a *App) remoteChip() {
	remoteWorkspaceBusy := func() bool {
		files := a.treeLoading != nil && a.treeLoading.Get()
		git := a.gitState != nil && a.gitState.loading != nil && a.gitState.loading.Get()
		return files || git
	}
	fg := s.TextColor(func() s.Color {
		if a.remoteDialTarget != nil && a.remoteDialTarget.Get() != "" {
			return colWarning
		}
		switch a.remoteState.Get() {
		case remoteStateDisconnected:
			return colError
		case remoteStateConnecting, remoteStateReconnecting:
			return colWarning
		default:
			if a.remoteHost.Get() != "" && remoteWorkspaceBusy() {
				return s.Palette.Accent
			}
			return colChromeText
		}
	})
	ui.Button(func() string {
		if a.remoteDialTarget != nil {
			if target := a.remoteDialTarget.Get(); target != "" {
				return "SSH " + target + " (connecting…)"
			}
		}
		text := "SSH " + a.remoteHost.Get()
		if st := a.remoteState.Get(); st != "" && st != remoteStateConnected {
			text += " (" + st + ")"
		} else if a.remoteHost.Get() != "" && remoteWorkspaceBusy() {
			text += " (preparing…)"
		}
		return text
	}).Style(s.Height(18), s.Padding(0, 6), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
		s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
		s.FontSize(12), fg).
		Tooltip(func() string {
			if a.remoteDialTarget != nil {
				if target := a.remoteDialTarget.Get(); target != "" {
					return "Connecting to SSH remote " + target + "… Click to open the SSH panel."
				}
			}
			st := a.remoteState.Get()
			if st == "" {
				return ""
			}
			if st == remoteStateConnected && remoteWorkspaceBusy() {
				return "SSH remote workspace is preparing (loading files/git). Click to open the SSH panel."
			}
			return "SSH remote session: " + st + ". Click to open the SSH panel."
		}).
		OnClick(func() { a.sshOpen.Set(true) })
}
