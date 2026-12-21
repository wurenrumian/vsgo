package app

import (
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

// editorFindCommand reports whether (mods, key) triggers Find or FindReplace
// under bindings (with editor.DefaultBindings fallback).
func editorFindCommand(bindings []editor.Binding, mods ui.Modifiers, key ui.Key) editor.Command {
	for _, list := range [][]editor.Binding{bindings, editor.DefaultBindings()} {
		for _, b := range list {
			if b.ThenKey != 0 {
				continue
			}
			if b.Mods == mods && b.Key == key {
				if b.Command == editor.Find || b.Command == editor.FindReplace {
					return b.Command
				}
				return editor.NoCommand
			}
		}
	}
	return editor.NoCommand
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

// toggleOpenFindBar handles a repeated Find/Replace shortcut while f is open:
// Find closes the bar; FindReplace expands the replace row when hidden and
// closes the bar when already replacing (or read-only).
func toggleOpenFindBar(f *editor.FindBar, bindings []editor.Binding, mods ui.Modifiers, key ui.Key, repeat bool) bool {
	if f == nil {
		return false
	}
	cmd := editorFindCommand(bindings, mods, key)
	if cmd == editor.NoCommand {
		return false
	}
	if repeat {
		return true
	}
	switch cmd {
	case editor.Find:
		closeFindBar(f)
		return true
	case editor.FindReplace:
		if f.CanReplace() && !f.Replacing().Peek() {
			f.Replacing().Set(true)
			return true
		}
		closeFindBar(f)
		return true
	}
	return false
}

func (a *App) handleOpenFindToggle(st *editor.State, mods ui.Modifiers, key ui.Key, repeat bool) bool {
	if st == nil || a.openFindBars == nil {
		return false
	}
	return toggleOpenFindBar(a.openFindBars[st], st.Bindings, mods, key, repeat)
}

// renderEditorFindBar builds the editor's in-pane Find/Replace bar.
// Marking bar and its passive text Unselectable stops pointer tracking from
// bubbling up to editor.View's PointerCursor (which otherwise forces the
// text I-beam cursor over buttons and chrome).
func renderEditorFindBar(bar ui.Element, f *editor.FindBar, bindings func() []editor.Binding) {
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
	ui.Column().Style(editorPartPanelStyle, s.Gap(4)).OnKey(func(k ui.KeyEvent) bool {
		if k.Key == ui.KeyEscape && k.Mods == 0 {
			closeFindBar(f)
			return true
		}
		var bs []editor.Binding
		if bindings != nil {
			bs = bindings()
		}
		return toggleOpenFindBar(f, bs, k.Mods, k.Key, k.Repeat)
	}).Children(func() {
		ui.Row().Style(s.Gap(4), s.Align(s.Center), s.Cursor(s.CursorDefault)).Children(func() {
			in := f.QueryInput(ui.TextInput(f.Query()).Placeholder(locales.FindPlaceholder()))
			in.Label(locales.FindPlaceholder()).Style(s.Dynamic(func() s.Attr {
				if f.Invalid().Get() {
					return s.Of(editorPartFieldStyle, s.BorderWidth(1), s.BorderColor(s.Palette.Danger))
				}
				return editorPartFieldStyle
			}))
			ui.Show(func() bool { return size.Get() > 0 }, func() {
				toggle(f.CaseSensitive(), "Aa", locales.FindMatchCase())
				toggle(f.WholeWord(), "ab", locales.FindWholeWord())
				toggle(f.Regexp(), ".*", locales.FindRegex())
				toggle(f.InSelection(), "[ ]", locales.FindInSelection())
			})
			ui.Show(func() bool { return size.Get() > 1 }, func() {
				ui.Text(f.Status()).Unselectable().Style(editorPartStatusStyle).Role(ui.RoleStatus)
			})
			ui.Show(func() bool { return size.Get() > 0 }, func() {
				button("↑", locales.FindPrevious(), f.Previous)
				button("↓", locales.FindNext(), f.Next)
			})
			if f.CanReplace() {
				r := f.Replacing()
				button("⇄", locales.DialogReplace(), func() { r.Set(!r.Peek()) })
			}
			button("✕", locales.MenuClose(), func() { closeFindBar(f) })
		})
		ui.Show(f.Replacing(), func() {
			ui.Row().Style(s.Gap(4), s.Align(s.Center), s.Cursor(s.CursorDefault), styleCollapseVertMotion).Children(func() {
				f.ReplacementInput(ui.TextInput(f.Replacement()).Placeholder(locales.FindReplacePlaceholder())).Label(locales.DialogReplace()).Style(editorPartFieldStyle)
				ui.Show(func() bool { return size.Get() > 0 }, func() {
					button(locales.DialogReplace(), locales.DialogReplace(), f.Replace)
					button(locales.FindReplaceAll(), locales.FindReplaceAll(), f.ReplaceAll)
				})
			})
		})
	})
}

func renderEditorGoToLine(bar ui.Element, g *editor.GoToLineBar) {
	bar.Unselectable().Style(s.Cursor(s.CursorDefault))
	ui.Row().Style(editorPartPanelStyle, s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8)).Children(func() {
		g.Input(ui.TextInput(g.Text()).Placeholder(g.Range().Peek())).Label(locales.FindGotoLine()).Style(editorPartFieldStyle)
		ui.Text(g.Status()).Unselectable().Style(editorPartStatusStyle)
	})
}

func (a *App) bindDiffTopBars(ds *editor.DiffState) {
	if ds == nil || ds.RenderFindBar != nil || ds.RenderGoToLine != nil {
		return
	}
	ds.RenderFindBar = func(bar ui.Element, f *editor.FindBar) {
		renderEditorFindBar(bar, f, func() []editor.Binding { return ds.Bindings })
	}
	ds.RenderGoToLine = func(bar ui.Element, g *editor.GoToLineBar) {
		renderEditorGoToLine(bar, g)
	}
}
