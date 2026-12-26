package app

import (
	"fmt"
	"strconv"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
	"vsgo/internal/locales"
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
	snap := d.Buffer.Snapshot()
	lineCount := snap.LineCount()
	n := 0
	for _, sel := range st.Selections() {
		if sel.Empty() {
			continue
		}
		start, end := sel.Start(), sel.End()
		if end <= start {
			continue
		}
		sp := snap.Pos(start)
		ep := snap.Pos(end)
		if sp.Line == ep.Line {
			line := snap.Line(sp.Line)
			sCol := min(max(sp.Col, 0), len(line))
			eCol := min(max(ep.Col, sCol), len(line))
			n += utf8.RuneCountInString(line[sCol:eCol])
			continue
		}
		if sp.Line >= 0 && sp.Line < lineCount {
			line := snap.Line(sp.Line)
			sCol := min(max(sp.Col, 0), len(line))
			n += utf8.RuneCountInString(line[sCol:]) + 1 // + '\n'
		}
		for ln := sp.Line + 1; ln < ep.Line && ln < lineCount; ln++ {
			n += utf8.RuneCountInString(snap.Line(ln)) + 1 // + '\n'
		}
		if ep.Line >= 0 && ep.Line < lineCount {
			line := snap.Line(ep.Line)
			eCol := min(max(ep.Col, 0), len(line))
			n += utf8.RuneCountInString(line[:eCol])
		}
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
	text := locales.StatusLnCol(strconv.Itoa(p.Line+1), strconv.Itoa(p.Col+1))
	if n := selectionRuneCountState(d, st); n > 0 {
		text += " " + locales.StatusSelected(strconv.Itoa(n))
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
	kind, size := locales.StatusIndentSpaces(), 4
	if d != nil && st != nil {
		size = stateTabSize(d, st)
		if st.Indent == editor.IndentTabs {
			kind = locales.StatusIndentTabs()
		}
	}
	return locales.StatusIndent(kind, strconv.Itoa(size))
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
func (a *App) lspStatus() (text string, failed, starting, ok bool) {
	d := a.activeDocPeek()
	if d == nil {
		return "", false, false, false
	}
	states := a.lspStates.Get()
	for _, spec := range lsp.SpecsForLanguage(d.LanguageID()) {
		switch states[spec.Name] {
		case "running":
			return locales.StatusLspRunning(spec.Name), false, false, true
		case "starting":
			return locales.StatusLspStarting(spec.Name), false, true, true
		case "failed":
			return locales.StatusLspFailed(spec.Name), true, false, true
		}
	}
	return "", false, false, false
}

// statusTextButton builds a status-bar button whose text crossfades or
// rolls in place as its bound string changes, and whose appearance can
// collapse horizontally with motionStatusItem.
func statusTextButton(text, label func() string, st, textSt s.Attr, ct ui.ContentTransition, tip func() string, onClick func()) ui.Element {
	b := ui.Button("").Style(st).Label(label).Tooltip(tip)
	if onClick != nil {
		b.OnClick(onClick)
	}
	b.Children(func() {
		ui.Text(text).Style(textSt).ContentTransition(ct)
	})
	return b
}

// statusBar is the bottom bar as a floating card matching the
// editor pane and sidebar card: inset 8px on both sides
func (a *App) statusBar() {
	bg := s.Background(colSidebarBG)
	fg := s.TextColor(colChromeText)
	small := s.Of(s.FontSize(12))
	ui.Row().Style(bg, ui.Animate(motionTheme), s.Width(s.Fill), s.Height(24), s.Padding(0, 12), s.Gap(16), s.Align(s.Center),
		s.Radius(radiusTab), s.Overflow(s.Clip), s.Cursor(s.CursorDefault)).Children(func() {
		ui.Row().Style(s.Grow(1), s.Gap(16), s.Align(s.Center)).Children(func() {
			branchText := func() string {
				st := a.gitState.status.Get()
				if st == nil || st.NotRepo {
					if a.hasProject.Get() && a.gitState.loading != nil && a.gitState.loading.Get() {
						return locales.StatusLoadingGit()
					}
					return locales.StatusNoGit()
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
					text += " " + locales.StatusChanged(strconv.Itoa(n))
				}
				return text
			}
			ui.Button("").
				Style(s.Height(18), s.Padding(0, 6), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
					s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
					s.FontSize(12), s.TextColor(colChromeText), ui.Animate(motionMicro)).
				Children(func() {
					ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
						ui.Icon(iconBranch).Style(s.Width(14), s.Height(14), s.TextColor(s.Palette.Accent))
						ui.Text(branchText).Style(fg, small).ContentTransition(motionContentFade)
					})
				}).
				Label(branchText).
				Tooltip(locales.StatusSourceControl(a.commandKeyText("workbench.view.scm"))).
				OnClick(func() { a.revealActivity("git") })
			problemsText := func() string {
				if n := a.diagCount.Get(); n > 0 {
					return locales.StatusProblemsCount(strconv.Itoa(n))
				}
				return locales.StatusProblemsOk()
			}
			statusTextButton(problemsText, problemsText,
				s.Of(s.Height(18), s.Padding(0, 6), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
					s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
					ui.Animate(motionStatusItem)),
				s.Of(s.FontSize(12), s.TextColor(func() s.Color {
					if a.diagCount.Get() > 0 {
						return colError
					}
					return colChromeMuted
				})),
				motionContentFade,
				func() string {
					return locales.StatusProblemsTooltip(a.commandKeyText("workbench.action.toggleProblemsPanel"))
				},
				func() { a.toggleProblems() })
			ui.Show(func() bool { return len(a.errorEntries.Get()) > 0 }, func() {
				errText := func() string { return locales.StatusErrors(strconv.Itoa(len(a.errorEntries.Get()))) }
				statusTextButton(errText, errText,
					s.Of(s.Height(18), s.Padding(0, 6), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
						s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
						ui.Animate(motionStatusItem),
						s.Enter(s.Collapse(true), s.Opacity(0), s.Scale(0.94)),
						s.Exit(s.Collapse(true), s.Opacity(0), s.Scale(0.94))),
					s.Of(s.FontSize(12), s.TextColor(colError)),
					motionContentNumeric,
					func() string { return locales.StatusRecordedErrors(len(a.errorEntries.Get())) },
					func() { a.toggleErrors() })
			})
		})
		ui.Row().Style(s.Gap(16)).Children(func() {
			ui.Show(func() bool { return a.updateAvailableSig().Get() != "" }, func() {
				updateText := func() string {
					prefix := "↑ "
					if a.updateInstalledSig().Get() {
						prefix = "↻ "
					}
					return prefix + formatUpdateVersion(a.updateAvailableSig().Get())
				}
				statusTextButton(updateText, updateText,
					s.Of(s.Height(18), s.Padding(0, 6), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
						s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
						ui.Animate(motionStatusItem),
						s.Enter(s.Collapse(true), s.Opacity(0), s.Scale(0.94)),
						s.Exit(s.Collapse(true), s.Opacity(0), s.Scale(0.94))),
					s.Of(s.FontSize(12), s.TextColor(colChromeText)),
					motionContentFade,
					func() string {
						ver := formatUpdateVersion(a.updateAvailableSig().Get())
						if a.updateInstalledSig().Get() {
							return locales.StatusUpdateReadyToRestart(ver)
						}
						return locales.StatusUpdateAvailable(ver)
					},
					func() { a.checkForUpdatesNow() })
			})
			ui.Show(func() bool {
				return a.remoteHost.Get() != "" || (a.remoteDialTarget != nil && a.remoteDialTarget.Get() != "")
			}, func() {
				a.remoteChip()
			})
			ui.Show(func() bool { return ui.Current().Zoom() != 1 }, func() {
				zoomText := func() string { return zoomPercent(ui.Current().Zoom()) }
				statusTextButton(zoomText, zoomText,
					s.Of(s.Height(18), s.Padding(0, 6), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
						s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
						ui.Animate(motionStatusItem),
						s.Enter(s.Collapse(true), s.Opacity(0), s.Scale(0.94)),
						s.Exit(s.Collapse(true), s.Opacity(0), s.Scale(0.94))),
					s.Of(s.FontSize(12), s.TextColor(colChromeText)),
					motionContentNumeric,
					func() string { return locales.StatusResetZoom(a.commandKeyText("workbench.action.zoomReset")) },
					func() { a.resetZoom() })
			})
			docOpen := func() bool { return a.activeDocPeek() != nil && a.activeEditorState() != nil }
			ui.Show(docOpen, func() {
				lnColMemo := ui.NewMemo(func() string { return lnColTextState(a.activeDocPeek(), a.activeEditorState()) })
				lnColText := func() string { return lnColMemo.Get() }
				statusTextButton(lnColText, lnColText,
					s.Of(s.Height(18), s.Padding(0, 6), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
						s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
						ui.Animate(motionStatusItem),
						s.Enter(s.Collapse(true), s.Opacity(0), s.Scale(0.94)),
						s.Exit(s.Collapse(true), s.Opacity(0), s.Scale(0.94))),
					s.Of(s.FontSize(12), s.TextColor(colChromeText)),
					motionContentNumeric,
					func() string { return locales.StatusGoToLineColumn() },
					func() { a.openLinePicker() })
			})
			ui.Show(docOpen, func() {
				indentText := func() string {
					if a.tabs != nil {
						_ = a.tabs.Get() // repaint after an indent change (notifyTabs)
					}
					return indentLabelState(a.activeDocPeek(), a.activeEditorState())
				}
				indentBtn := statusTextButton(indentText, indentText,
					s.Of(s.Height(18), s.Padding(0, 6), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
						s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
						ui.Animate(motionStatusItem)),
					s.Of(s.FontSize(12), s.TextColor(colChromeText)),
					motionContentFade,
					func() string {
						d := a.activeDocPeek()
						if d == nil {
							return ""
						}
						return locales.StatusIndentTooltip(indentLabelState(d, a.activeEditorState()))
					},
					nil)
				indentBtn.Menu(func(m *ui.Menu) {
					styleMenu(m)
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
					m.Item(locales.StatusIndentUsingSpaces()).Checked(st.Indent == editor.IndentSpaces).
						OnClick(apply(editor.IndentSpaces, 0))
					m.Item(locales.StatusIndentUsingTabs()).Checked(st.Indent == editor.IndentTabs).
						OnClick(apply(editor.IndentTabs, 0))
					m.Separator()
					for _, n := range []int{2, 4, 8} {
						m.Item(locales.StatusTabSize(strconv.Itoa(n))).Checked(stateTabSize(d, st) == n).
							OnClick(apply(editor.IndentAuto, n))
					}
				})
			})
			encodingText := func() string {
				d := a.activeDocPeek()
				if d == nil {
					return "UTF-8"
				}
				return d.EncodingLabel()
			}
			ui.Text(encodingText).Style(s.FontSize(12), s.TextColor(colChromeText)).
				ContentTransition(motionContentFade)
			ui.Show(docOpen, func() {
				eolText := func() string {
					if a.tabs != nil {
						_ = a.tabs.Get() // repaint after toggleActiveEOL's notifyTabs
					}
					d := a.activeDocPeek()
					if d == nil {
						return ""
					}
					return d.EOL().String()
				}
				statusTextButton(eolText, eolText,
					s.Of(s.Height(18), s.Padding(0, 6), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
						s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
						ui.Animate(motionStatusItem),
						s.Enter(s.Collapse(true), s.Opacity(0), s.Scale(0.94)),
						s.Exit(s.Collapse(true), s.Opacity(0), s.Scale(0.94))),
					s.Of(s.FontSize(12), s.TextColor(colChromeText)),
					motionContentFade,
					func() string { return locales.StatusChangeEol() },
					func() { a.toggleActiveEOL() })
			})
			langText := func() string {
				d := a.activeDocPeek()
				if d == nil {
					return ""
				}
				if lid := d.LanguageID(); lid != "" {
					return lid
				}
				return "plaintext"
			}
			statusTextButton(langText, langText,
				s.Of(s.Height(18), s.Padding(0, 6), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
					s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
					ui.Animate(motionStatusItem)),
				s.Of(s.FontSize(12), s.TextColor(colChromeText)),
				motionContentFade,
				func() string { return locales.StatusChangeLanguageMode() },
				func() { a.changeLanguageMode() })
			ui.Show(func() bool { _, _, _, ok := a.lspStatus(); return ok }, func() {
				lspText := func() string {
					text, _, _, _ := a.lspStatus()
					return text
				}
				statusTextButton(lspText, lspText,
					s.Of(s.Height(18), s.Padding(0, 6), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
						s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
						ui.Animate(motionStatusItem),
						s.Enter(s.Collapse(true), s.Opacity(0), s.Scale(0.94)),
						s.Exit(s.Collapse(true), s.Opacity(0), s.Scale(0.94))),
					s.Of(s.FontSize(12), s.TextColor(func() s.Color {
						if _, failed, _, _ := a.lspStatus(); failed {
							return colError
						}
						return colChromeText
					})),
					motionContentFade,
					func() string {
						text, failed, starting, _ := a.lspStatus()
						if failed {
							return locales.StatusLspTooltipErrors(text)
						}
						if starting {
							return locales.StatusLspTooltipStarting(text)
						}
						return locales.StatusLspTooltipProblems(text)
					},
					func() {
						if _, failed, _, _ := a.lspStatus(); failed {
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
		a.toastMsg(locales.StatusNoActiveFile())
		return
	}
	a.openLanguagePicker(d.Rel)
}

// toggleActiveEOL flips the active doc's line ending; a clean doc is
// written back through the unified save chain (conflict-checked, async
// on remote transports, no LSP format steps), a dirty one picks it up on
// the next save.
func (a *App) toggleActiveEOL() {
	d := a.activeDoc()
	if d == nil || d.IsImage || d.IsBinary || d.External() {
		return
	}
	if !d.Buffer.Modified() && a.saveChainInFlight[d] {
		return
	}
	prev := d.EOL()
	next := buffers.EOLCRLF
	if prev == buffers.EOLCRLF {
		next = buffers.EOLLF
	}
	d.SetEOL(next)
	if !d.Buffer.Modified() {
		rollback := func() {
			if d.EOL() == next {
				d.SetEOL(prev)
				a.notifyTabs()
				a.saveSessionSoon()
			}
		}
		if !a.saveDocWithOptions(d, saveOptions{checkClean: true, skipChain: true, onAbort: rollback}) {
			rollback()
			return
		}
	}
	a.notifyTabs()
	a.saveSessionSoon()
}

// activeDocPeek is activeDoc for bindings: it subscribes to the
// focused group's active document identity.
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
	remoteText := func() string {
		if a.remoteDialTarget != nil {
			if target := a.remoteDialTarget.Get(); target != "" {
				return locales.StatusRemoteConnecting(target)
			}
		}
		text := locales.StatusRemote(a.remoteHost.Get())
		if st := a.remoteState.Get(); st != "" && st != remoteStateConnected {
			text += " " + locales.StatusRemoteState(st)
		} else if a.remoteHost.Get() != "" && remoteWorkspaceBusy() {
			text += " " + locales.StatusRemotePreparing()
		}
		return text
	}
	statusTextButton(remoteText, remoteText,
		s.Of(s.Height(18), s.Padding(0, 6), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
			s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
			ui.Animate(motionStatusItem),
			s.Enter(s.Collapse(true), s.Opacity(0), s.Scale(0.94)),
			s.Exit(s.Collapse(true), s.Opacity(0), s.Scale(0.94))),
		s.Of(s.FontSize(12), fg),
		motionContentFade,
		func() string {
			if a.remoteDialTarget != nil {
				if target := a.remoteDialTarget.Get(); target != "" {
					return locales.StatusRemoteTooltipConnecting(target)
				}
			}
			st := a.remoteState.Get()
			if st == "" {
				return ""
			}
			if st == remoteStateConnected && remoteWorkspaceBusy() {
				return locales.StatusRemoteTooltipPreparing()
			}
			return locales.StatusRemoteTooltipSession(st)
		},
		func() { a.sshOpen.Set(true) })
}
