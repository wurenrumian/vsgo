package app

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/locales"
)

var (
	editorPartPanelStyle = s.Of(
		s.MinWidth(0), s.Gap(4), s.Padding(6),
		s.Background(colOverlayBG), s.BorderWidth(0),
		s.Radius(radiusCard), s.Cursor(s.CursorDefault),
		s.Shadow(s.BoxShadow{Y: 3, Blur: 10, Color: s.RGBA(0, 0, 0, 0.18)}),
		stylePopoverMotion,
	)
	editorPartFieldStyle = s.Of(
		s.Width(220), s.MinWidth(0), s.MinHeight(24), s.Padding(3, 6),
		s.FontSize(12), s.Background(colInputBG), s.BorderWidth(0),
		s.Radius(radiusControl), s.Cursor(s.CursorText),
		ui.Animate(motionTheme),
	)
	editorPartButtonStyle = s.Of(
		s.Padding(2, 6), s.MinHeight(22), s.FontSize(12),
		s.BorderWidth(0), s.Radius(radiusControl),
		s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
		s.TextColor(colChromeText), s.Cursor(s.CursorPointer),
		ui.Animate(motionMicro),
	)
	editorPartToggleStyle = s.Of(
		s.Padding(2, 5), s.MinHeight(22), s.FontSize(11),
		s.BorderWidth(0), s.Radius(radiusControl),
		s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
		s.TextColor(colChromeText), s.Cursor(s.CursorPointer),
		s.Checked(s.Background(s.Palette.Accent), s.TextColor(s.Palette.AccentText)),
		ui.Animate(motionMicro),
	)
	editorPartStatusStyle = s.Of(
		s.FontSize(11), s.TextColor(colChromeMuted),
		s.MinWidth(64), s.Cursor(s.CursorDefault),
	)
)

const editorTopBarCloseDelay = motionBase

// editorTopBarAnim owns one bar's closing/searching signals and timers.
// Enter uses editorPartPanelStyle's native stylePopoverMotion (s.Enter),
// matching v2.1.2 without hiding frame 1 behind a separate signal.
type editorTopBarAnim struct {
	closing      *ui.Signal[bool]
	searching    *ui.Signal[bool]
	openedAt     time.Time
	cancel       func()
	cancelSearch func()
}

type editorGoToBarState struct {
	st     *editor.State
	anim   *editorTopBarAnim
	shownY float64
	savedY float64
}

// editorTopBarActions are the app hooks a rendered Find / Go to Line bar
// uses for closing, animated jumps, and keyboard commands.
type editorTopBarActions struct {
	closeFind   func()
	closeGoTo   func()
	commitGoTo  func()
	previewGoTo func()
	queryJump   func()
	findStep    func(dir int) bool
	findCommand func(cmd editor.Command, repeat bool) bool
	goToCommand func(repeat bool) bool
}

func newEditorTopBarAnim(now time.Time) *editorTopBarAnim {
	return &editorTopBarAnim{
		closing:   ui.NewSignal(false),
		searching: ui.NewSignal(false),
		openedAt:  now,
	}
}

func (anim *editorTopBarAnim) cancelPendingSearch() {
	if anim == nil {
		return
	}
	if anim.cancelSearch != nil {
		anim.cancelSearch()
		anim.cancelSearch = nil
	}
	anim.searching.Set(false)
}

func (a *App) topBarNow() time.Time {
	if a != nil && a.viewCtx != nil {
		return a.viewCtx.Now()
	}
	return time.Now()
}

func (a *App) topBarMotionOn() bool {
	return ui.Untrack(func() bool {
		return a != nil && a.viewCtx != nil && !a.viewCtx.Preferences().ReduceMotion && !a.viewCtx.Instant()
	})
}

func (a *App) animateTopBarClose(anim *editorTopBarAnim, finish func()) {
	if anim != nil {
		anim.cancelPendingSearch()
	}
	if anim == nil || !a.topBarMotionOn() {
		if anim != nil && anim.cancel != nil {
			anim.cancel()
			anim.cancel = nil
		}
		finish()
		return
	}
	if anim.closing.Peek() {
		return
	}
	anim.closing.Set(true)
	anim.cancel = a.viewCtx.After(editorTopBarCloseDelay, func() {
		anim.cancel = nil
		finish()
	})
}

func (a *App) bindFindBarAnim(f *editor.FindBar) *editorTopBarAnim {
	anim := newEditorTopBarAnim(a.topBarNow())
	if a.findBarAnims == nil {
		a.findBarAnims = map[*editor.FindBar]*editorTopBarAnim{}
	}
	a.findBarAnims[f] = anim
	return anim
}

func (a *App) releaseFindBarAnim(f *editor.FindBar, anim *editorTopBarAnim) {
	if anim != nil {
		anim.cancelPendingSearch()
	}
	if anim != nil && anim.cancel != nil {
		anim.cancel()
		anim.cancel = nil
	}
	if a.findBarAnims != nil && a.findBarAnims[f] == anim {
		delete(a.findBarAnims, f)
	}
}

func (a *App) bindGoToBarState(g *editor.GoToLineBar, state *editorGoToBarState) {
	if a.goToBarStates == nil {
		a.goToBarStates = map[*editor.GoToLineBar]*editorGoToBarState{}
	}
	a.goToBarStates[g] = state
}

func (a *App) releaseGoToBarState(g *editor.GoToLineBar, state *editorGoToBarState) {
	if state != nil && state.anim != nil {
		state.anim.cancelPendingSearch()
	}
	if state != nil && state.anim != nil && state.anim.cancel != nil {
		state.anim.cancel()
		state.anim.cancel = nil
	}
	if a.goToBarStates != nil && a.goToBarStates[g] == state {
		delete(a.goToBarStates, g)
	}
}

func editorBindingCommand(bindings []editor.Binding, mods ui.Modifiers, key ui.Key) (editor.Command, bool) {
	for _, list := range [][]editor.Binding{bindings, editor.DefaultBindings()} {
		for _, b := range list {
			if b.ThenKey != 0 {
				continue
			}
			if b.Mods == mods && b.Key == key {
				return b.Command, true
			}
		}
	}
	return editor.NoCommand, false
}

func closeFindBar(f *editor.FindBar) {
	if f == nil {
		return
	}
	// Close first so syncParts does not overwrite p.replacing back to true
	// before the replacing effect flushes ed.find.replacing = false.
	f.Close()
	f.Replacing().Set(false)
}

func (a *App) requestFindClose(f *editor.FindBar) {
	if f == nil {
		return
	}
	if a.findBarAnims == nil {
		closeFindBar(f)
		return
	}
	anim := a.findBarAnims[f]
	a.animateTopBarClose(anim, func() { closeFindBar(f) })
}

func (a *App) handleFindBarCommand(f *editor.FindBar, cmd editor.Command, repeat bool) bool {
	if f == nil {
		return false
	}
	if repeat {
		return true
	}
	switch cmd {
	case editor.Find:
		a.requestFindClose(f)
		return true
	case editor.FindReplace:
		if f.CanReplace() && !f.Replacing().Peek() {
			f.Replacing().Set(true)
			return true
		}
		a.requestFindClose(f)
		return true
	}
	return false
}

func (a *App) handleOpenFindToggle(st *editor.State, mods ui.Modifiers, key ui.Key, repeat bool) bool {
	if st == nil || a.openFindBars == nil {
		return false
	}
	f := a.openFindBars[st]
	if f == nil {
		return false
	}
	cmd, ok := editorBindingCommand(st.Bindings, mods, key)
	if !ok || cmd != editor.Find && cmd != editor.FindReplace {
		return false
	}
	return a.handleFindBarCommand(f, cmd, repeat)
}

func (a *App) handleEditorTopBarKey(st *editor.State, ev editor.InputEvent) bool {
	if ev.Kind != editor.InputKeyDown {
		return false
	}
	return a.handleOpenFindToggle(st, ev.Mods, ev.Key, ev.Repeat) ||
		a.handleOpenGoToToggle(st, ev.Mods, ev.Key, ev.Repeat) ||
		a.handleOpenFindStepToggle(st, ev.Mods, ev.Key, ev.Repeat)
}

func (a *App) handleOpenFindStepToggle(st *editor.State, mods ui.Modifiers, key ui.Key, repeat bool) bool {
	if st == nil || a.openFindBars == nil {
		return false
	}
	f := a.openFindBars[st]
	if f == nil {
		return false
	}
	cmd, ok := editorBindingCommand(st.Bindings, mods, key)
	if !ok || cmd != editor.FindNext && cmd != editor.FindPrevious {
		return false
	}
	if repeat {
		return true
	}
	if cmd == editor.FindPrevious {
		a.animatedFindStep(st, f, -1)
	} else {
		a.animatedFindStep(st, f, 1)
	}
	return true
}

func (a *App) handleOpenGoToToggle(st *editor.State, mods ui.Modifiers, key ui.Key, repeat bool) bool {
	if st == nil || a.openGoToBars == nil {
		return false
	}
	g := a.openGoToBars[st]
	if g == nil {
		return false
	}
	cmd, ok := editorBindingCommand(st.Bindings, mods, key)
	if !ok || cmd != editor.GoToLine {
		return false
	}
	if repeat {
		return true
	}
	if state := a.goToBarStates[g]; state != nil {
		a.cancelGoToBar(g, state)
	} else {
		g.Close()
	}
	return true
}

func (a *App) findCommandForState(st *editor.State, cmd editor.Command, repeat bool) bool {
	if repeat {
		return true
	}
	if f := a.openFindBars[st]; f != nil {
		return a.handleFindBarCommand(f, cmd, repeat)
	}
	st.Run(cmd)
	return true
}

func (a *App) findStepForState(st *editor.State, dir int) bool {
	f := a.openFindBars[st]
	if f == nil {
		return false
	}
	a.animatedFindStep(st, f, dir)
	return true
}

func (a *App) goToCommandForState(st *editor.State, repeat bool) bool {
	if repeat {
		return true
	}
	if g := a.openGoToBars[st]; g != nil {
		if state := a.goToBarStates[g]; state != nil {
			a.cancelGoToBar(g, state)
		} else {
			g.Close()
		}
		return true
	}
	st.Run(editor.GoToLine)
	return true
}

func (a *App) cancelGoToBar(g *editor.GoToLineBar, state *editorGoToBarState) {
	if g == nil || state == nil {
		return
	}
	st := state.st
	finish := func() {
		displayed := state.shownY
		g.Close()
		if st == nil {
			return
		}
		if !a.topBarMotionOn() {
			state.shownY = state.savedY
			return
		}
		st.SetScrollY(displayed)
		st.Refresh()
		a.glideEditorScroll(st, displayed, state.savedY, func(y float64) { state.shownY = y })
	}
	a.animateTopBarClose(state.anim, finish)
}

func (a *App) commitGoToBar(g *editor.GoToLineBar, state *editorGoToBarState) {
	if g == nil || state == nil {
		return
	}
	pos, ok := g.Target()
	if !ok {
		return
	}
	st := state.st
	finish := func() {
		g.Go()
		if st != nil {
			// Go() starts a revealCenter; keep the glide's position instead.
			st.SetScrollY(st.ScrollY())
			st.Refresh()
		}
	}
	if st == nil {
		a.animateTopBarClose(state.anim, finish)
		return
	}
	fromY := state.shownY
	targetY := editorGoToCenterY(st, pos.Line)
	st.GoTo(pos)
	if a.topBarMotionOn() {
		st.SetScrollY(targetY)
		toY := st.ScrollY()
		st.SetScrollY(fromY)
		st.Refresh()
		if math.Abs(toY-fromY) >= 0.5 {
			a.glideEditorScroll(st, fromY, toY, func(y float64) { state.shownY = y })
		} else {
			state.shownY = toY
		}
	} else {
		st.SetScrollY(targetY)
		state.shownY = st.ScrollY()
	}
	a.animateTopBarClose(state.anim, finish)
}

func (a *App) previewGoToBar(g *editor.GoToLineBar, state *editorGoToBarState) {
	if g == nil || state == nil || state.st == nil || state.anim.closing.Peek() {
		return
	}
	pos, ok := g.Target()
	if !ok {
		return
	}
	st := state.st
	fromY := state.shownY
	targetY := editorGoToCenterY(st, pos.Line)
	if !a.topBarMotionOn() {
		st.SetScrollY(targetY)
		st.Refresh()
		state.shownY = st.ScrollY()
		return
	}
	st.SetScrollY(targetY)
	toY := st.ScrollY()
	st.SetScrollY(fromY)
	st.Refresh()
	if math.Abs(toY-fromY) < 0.5 {
		state.shownY = toY
		return
	}
	a.glideEditorScroll(st, fromY, toY, func(y float64) { state.shownY = y })
}

func editorBarMotionAttrs(anim *editorTopBarAnim) []s.Attr {
	return []s.Attr{
		s.Dynamic(func() s.Attr {
			if anim.closing.Get() {
				return s.Of(s.Opacity(0), s.Scale(0.98), s.Y(-4))
			}
			return s.Attr{}
		}),
	}
}

// renderEditorFindBar builds the editor's in-pane Find/Replace bar.
// Marking bar and its passive text Unselectable stops pointer tracking from
// bubbling up to editor.View's PointerCursor (which otherwise forces the
// text I-beam cursor over buttons and chrome).
func renderEditorFindBar(bar ui.Element, f *editor.FindBar, bindings func() []editor.Binding, anim *editorTopBarAnim, actions editorTopBarActions) {
	bar.Unselectable().Style(s.Cursor(s.CursorDefault))
	size := f.Size()
	button := func(label, tip string, fn func()) ui.Element {
		return ui.Button(label).Label(tip).Tooltip(tip).Style(editorPartButtonStyle).FocusRing(false).OnClick(fn)
	}
	toggle := func(on *ui.Signal[bool], label, tip string) {
		ui.Button(label).Label(tip).Tooltip(tip).Style(editorPartToggleStyle).FocusRing(false).Checked(on).OnClick(func() {
			on.Set(!on.Peek())
		})
	}
	attrs := []s.Attr{editorPartPanelStyle, s.Gap(4)}
	if anim != nil {
		attrs = append(attrs, editorBarMotionAttrs(anim)...)
	}
	if actions.queryJump != nil {
		ui.Watch(func() string { return f.Query().Get() }, func(_, _ string) {
			actions.queryJump()
		})
	}
	ui.Column().Style(attrs...).OnKey(func(k ui.KeyEvent) bool {
		if k.Key == ui.KeyEscape && k.Mods == 0 {
			actions.closeFind()
			return true
		}
		var bs []editor.Binding
		if bindings != nil {
			bs = bindings()
		}
		cmd, matched := editorBindingCommand(bs, k.Mods, k.Key)
		if !matched {
			return false
		}
		switch cmd {
		case editor.Find, editor.FindReplace:
			return actions.findCommand(cmd, k.Repeat)
		case editor.GoToLine:
			return actions.goToCommand(k.Repeat)
		case editor.FindNext:
			if k.Repeat {
				return true
			}
			return actions.findStep(1)
		case editor.FindPrevious:
			if k.Repeat {
				return true
			}
			return actions.findStep(-1)
		}
		return false
	}).Children(func() {
		ui.Row().Style(s.Gap(4), s.Align(s.Center), s.Cursor(s.CursorDefault)).Children(func() {
			in := f.QueryInput(ui.TextInput(f.Query()).Placeholder(locales.FindPlaceholder()))
			in.Label(locales.FindPlaceholder()).Style(s.Dynamic(func() s.Attr {
				if f.Invalid().Get() {
					return s.Of(editorPartFieldStyle, s.BorderWidth(1), s.BorderColor(s.Palette.Danger))
				}
				return editorPartFieldStyle
			}))
			if anim != nil {
				in.ReadOnly(anim.closing)
			}
			in.OnTextKey(func(k ui.TextKey) bool {
				if k.Key != ui.KeyEnter || k.Mods&ui.Alt != 0 {
					return false
				}
				if k.Mods&ui.Shift != 0 {
					return actions.findStep(-1)
				}
				return actions.findStep(1)
			})
			ui.Show(func() bool { return size.Get() > 0 }, func() {
				toggle(f.CaseSensitive(), "Aa", locales.FindMatchCase())
				toggle(f.WholeWord(), "ab", locales.FindWholeWord())
				toggle(f.Regexp(), ".*", locales.FindRegex())
				toggle(f.InSelection(), "[ ]", locales.FindInSelection())
			})
			ui.Show(func() bool { return size.Get() > 1 }, func() {
				ui.Row().Unselectable().Style(s.MinWidth(64), s.Align(s.Center), s.Cursor(s.CursorDefault)).Children(func() {
					if anim != nil {
						ui.Show(anim.searching, func() {
							ui.Spinner().Label(locales.SearchStatusSearching()).Style(s.Width(12), s.Height(12), stylePanelFadeMotion)
						})
						ui.Show(func() bool { return !anim.searching.Get() }, func() {
							ui.Text(f.Status()).Unselectable().Style(s.FontSize(11), s.TextColor(colChromeMuted), s.Cursor(s.CursorDefault), stylePanelFadeMotion).Role(ui.RoleStatus)
						})
						return
					}
					ui.Text(f.Status()).Unselectable().Style(editorPartStatusStyle).Role(ui.RoleStatus)
				})
			})
			ui.Show(func() bool { return size.Get() > 0 }, func() {
				button("↑", locales.FindPrevious(), func() { actions.findStep(-1) })
				button("↓", locales.FindNext(), func() { actions.findStep(1) })
			})
			if f.CanReplace() {
				r := f.Replacing()
				button("⇄", locales.DialogReplace(), func() { r.Set(!r.Peek()) })
			}
			button("✕", locales.MenuClose(), func() { actions.closeFind() })
		})
		ui.Show(f.Replacing(), func() {
			ui.Row().Style(s.Gap(4), s.Align(s.Center), s.Cursor(s.CursorDefault), styleCollapseVertMotion).Children(func() {
				rin := f.ReplacementInput(ui.TextInput(f.Replacement()).Placeholder(locales.FindReplacePlaceholder()))
				if anim != nil {
					rin.ReadOnly(anim.closing)
				}
				rin.Label(locales.DialogReplace()).Style(editorPartFieldStyle)
				ui.Show(func() bool { return size.Get() > 0 }, func() {
					button(locales.DialogReplace(), locales.DialogReplace(), f.Replace)
					button(locales.FindReplaceAll(), locales.FindReplaceAll(), f.ReplaceAll)
				})
			})
		})
	})
}

const (
	editorFindBarHeight     = float32(36)
	editorFindReplaceHeight = float32(64)
	editorFindBarGap        = float32(4)
)

func editorGoToLineOffset(layout *editorTopBarLayout) func() float32 {
	return func() float32 {
		if layout == nil || !layout.findOpen.Get() {
			return 0
		}
		if layout.findReplacing.Get() {
			return editorFindReplaceHeight + editorFindBarGap
		}
		return editorFindBarHeight + editorFindBarGap
	}
}

func editorGoToLineRightInset(noTrack func() bool) func() float32 {
	return func() float32 {
		if noTrack() {
			return 0
		}
		return scrollbarTrackWidth
	}
}

func renderEditorGoToLine(bar ui.Element, g *editor.GoToLineBar, offset, rightInset func() float32, bindings func() []editor.Binding, anim *editorTopBarAnim, actions editorTopBarActions) {
	bar.Unselectable().Style(
		s.Cursor(s.CursorDefault),
		s.MarginLeft(s.AutoMargin),
		s.Dynamic(func() s.Attr { return s.MarginRight(rightInset()) }),
		s.Y(offset),
		ui.Animate(motionSlide),
	)
	attrs := []s.Attr{editorPartPanelStyle, s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8)}
	if anim != nil {
		attrs = append(attrs, editorBarMotionAttrs(anim)...)
	}
	if actions.previewGoTo != nil {
		ui.Watch(func() string { return g.Text().Get() }, func(_, _ string) {
			actions.previewGoTo()
		})
	}
	ui.Row().Style(attrs...).OnKey(func(k ui.KeyEvent) bool {
		if k.Key == ui.KeyEscape && k.Mods == 0 {
			actions.closeGoTo()
			return true
		}
		var bs []editor.Binding
		if bindings != nil {
			bs = bindings()
		}
		cmd, matched := editorBindingCommand(bs, k.Mods, k.Key)
		if !matched {
			return false
		}
		switch cmd {
		case editor.GoToLine:
			return actions.goToCommand(k.Repeat)
		case editor.Find, editor.FindReplace:
			return actions.findCommand(cmd, k.Repeat)
		case editor.FindNext:
			if k.Repeat {
				return true
			}
			return actions.findStep(1)
		case editor.FindPrevious:
			if k.Repeat {
				return true
			}
			return actions.findStep(-1)
		}
		return false
	}).Children(func() {
		in := g.Input(ui.TextInput(g.Text()).Placeholder(g.Range().Peek()))
		if anim != nil {
			in.ReadOnly(anim.closing)
		}
		in.Label(locales.FindGotoLine()).Style(editorPartFieldStyle)
		in.OnTextKey(func(k ui.TextKey) bool {
			if k.Key != ui.KeyEnter {
				return false
			}
			actions.commitGoTo()
			return true
		})
		ui.Text(g.Status()).Unselectable().Style(editorPartStatusStyle)
	})
}

func (a *App) bindDiffTopBars(ds *editor.DiffState) {
	if ds == nil || ds.RenderFindBar != nil || ds.RenderGoToLine != nil {
		return
	}
	layout := newEditorTopBarLayout()
	var findBar *editor.FindBar
	var goToBar *editor.GoToLineBar
	var goToState *editorGoToBarState
	ds.RenderFindBar = func(bar ui.Element, f *editor.FindBar) {
		findBar = f
		anim := a.bindFindBarAnim(f)
		ui.Watch(func() bool { return f.Replacing().Get() }, func(replacing, _ bool) {
			layout.findOpen.Set(true)
			layout.findReplacing.Set(replacing)
		})
		ui.OnCleanup(func() {
			if findBar == f {
				findBar = nil
			}
			a.releaseFindBarAnim(f, anim)
			a.postRun(func() {
				layout.findOpen.Set(false)
				layout.findReplacing.Set(false)
			})
		})
		actions := editorTopBarActions{
			closeFind: func() { a.requestFindClose(f) },
			findStep: func(dir int) bool {
				if dir > 0 {
					f.Next()
				} else {
					f.Previous()
				}
				return true
			},
			findCommand: func(cmd editor.Command, repeat bool) bool {
				return a.handleFindBarCommand(f, cmd, repeat)
			},
			goToCommand: func(repeat bool) bool {
				if repeat {
					return true
				}
				if goToBar != nil && goToState != nil {
					a.cancelGoToBar(goToBar, goToState)
					return true
				}
				ds.Run(editor.GoToLine)
				return true
			},
		}
		renderEditorFindBar(bar, f, func() []editor.Binding { return ds.Bindings }, anim, actions)
	}
	ds.RenderGoToLine = func(bar ui.Element, g *editor.GoToLineBar) {
		goToBar = g
		state := &editorGoToBarState{
			anim:   newEditorTopBarAnim(a.topBarNow()),
			shownY: ds.ScrollY(),
			savedY: ds.ScrollY(),
		}
		goToState = state
		a.bindGoToBarState(g, state)
		ui.OnCleanup(func() {
			if goToBar == g {
				goToBar = nil
			}
			if goToState == state {
				goToState = nil
			}
			a.releaseGoToBarState(g, state)
		})
		noTrack := func() bool { return ds.NoScrollbars || ds.FitContent }
		actions := editorTopBarActions{
			closeGoTo:  func() { a.cancelGoToBar(g, state) },
			commitGoTo: func() { a.commitGoToBar(g, state) },
			findStep: func(dir int) bool {
				if findBar == nil {
					return false
				}
				if dir > 0 {
					findBar.Next()
				} else {
					findBar.Previous()
				}
				return true
			},
			findCommand: func(cmd editor.Command, repeat bool) bool {
				if repeat {
					return true
				}
				if findBar != nil {
					return a.handleFindBarCommand(findBar, cmd, repeat)
				}
				ds.Run(cmd)
				return true
			},
			goToCommand: func(repeat bool) bool {
				if repeat {
					return true
				}
				if goToBar != nil {
					a.cancelGoToBar(goToBar, state)
					return true
				}
				ds.Run(editor.GoToLine)
				return true
			},
		}
		renderEditorGoToLine(bar, g, editorGoToLineOffset(layout), editorGoToLineRightInset(noTrack),
			func() []editor.Binding { return ds.Bindings }, state.anim, actions)
	}
}

func newEditorTopBarLayout() *editorTopBarLayout {
	return &editorTopBarLayout{
		findOpen:      ui.NewSignal(false),
		findReplacing: ui.NewSignal(false),
	}
}
