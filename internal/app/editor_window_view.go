package app

import (
	"path/filepath"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/locales"
)

// editorWindowView is the editor window's chrome: a 32px tab strip over
// the editor card, plus this window's own picker/rename overlays.
// Workbench commands stay with the host window's View except the
// registered picker shortcuts below; undo/redo/find ride the editor
// state's own bindings (wired by wireEditorState).
func (a *App) editorWindowView(ew *editorWindow) {
	if ew == nil || ew.owner == nil {
		return
	}
	a = ew.owner
	c := ui.Current()
	ew.ctx = c
	ew.toast = c.Toast
	ew.toastAction = c.ToastAction
	c.SetMenuPresentation(ui.PopoverMenus)
	a.applyTheme(c)
	a.watchWindowButtonsTheme(c)
	c.SetTooltipStyle(styleTooltipMotion)
	installAnimatedToasts()
	if z := a.settings.Zoom; z != 0 {
		c.SetZoom(z)
	} else {
		c.SetZoom(1)
	}
	if a.themeMode != nil {
		ui.Watch(func() string { return a.themeMode.Get() }, func(mode, prev string) {
			if mode != prev {
				a.applyTheme(c)
			}
		})
	}
	ui.Shortcut(ui.Cmd, ui.KeyS, func() {
		if t := ew.activeTab(); t != nil && t.doc != nil {
			a.saveDoc(t.doc)
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyW, func() {
		if t := ew.activeTab(); t != nil {
			a.closeEditorWindowTab(ew, t.rel)
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyP, func() { a.openFilesPicker() })
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyP, func() { a.openCommandsPicker() })
	ui.Shortcut(0, ui.KeyF1, func() { a.openCommandsPicker() })
	ui.Shortcut(ui.Cmd, ui.KeyG, func() { a.openLinePicker() })
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyO, func() { a.openSymbolsPicker() })
	bar := c.TitleBar()
	ui.Column().Style(fill, s.Background(colFrameBG), ui.Animate(motionTheme)).Children(func() {
		ui.Row().DragWindow().Style(s.Dynamic(func() s.Attr {
			b := bar.Get()
			return s.Of(s.Width(s.Fill), s.Height(32), s.Padding(0, max(b.Right, 8), 0, 8))
		}), s.Gap(8), s.Align(s.Center), s.Background(colFrameBG), ui.Animate(motionTheme)).Children(func() {
			ui.ScrollView().Style(s.Overflow(s.ScrollX), s.Grow(1), s.MinWidth(0), s.Height(28)).Children(func() {
				ui.Row().Style(s.Gap(6), s.Align(s.Center)).Role(ui.RoleTabList).Label("Open Editors").Children(func() {
					ui.For(func() []*editorWindowTab {
						if ew.ver != nil {
							_ = ew.ver.Get()
						}
						return slices.Clone(ew.tabs)
					}, func(t *editorWindowTab) string { return t.rel }, func(t *editorWindowTab) {
						a.editorWindowTabChip(ew, t)
					})
				})
			})
			flatButton(locales.WindowReturn(), func() { a.closeEditorWindow(ew, true) })
		})
		ui.Show(func() bool { return a.renameOpen.Get() && a.renameOwner == ew }, func() {
			a.renamePanel()
		})
		ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.Padding(0, 8, 8, 8)).Role(ui.RoleMain).Label("Editor").Children(func() {
			ui.Column().Style(editorPane).Children(func() {
				type ewActiveKey struct {
					rel   string
					state *editor.State
				}
				ui.DynamicOn(func() ewActiveKey {
					if ew.ver != nil {
						_ = ew.ver.Get()
					}
					t := ew.activeTab()
					if t == nil {
						return ewActiveKey{}
					}
					return ewActiveKey{rel: t.rel, state: t.state}
				}, func(k ewActiveKey) {
					if k.state == nil {
						ui.Text(locales.FileNoLongerOpen()).Style(mutedText)
						return
					}
					el := editor.View(k.state).Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.MarginTop(2), s.Cursor(s.CursorPointer))
					attachEditorSmoothScroll(el, k.state, a.zoomBy)
					ew.el = el
					if ew.elRel != k.rel {
						ew.elRel = k.rel
						el.Focus()
					}
				})
			})
		})
		ui.Show(func() bool { return a.pickerOpen.Get() && a.pickerOwner == ew }, func() {
			a.pickerPanel()
		})
	})
}

// editorWindowTabChip draws one editor-window tab: icon, name, dirty
// dot and a close button. The active chip sits on the editor background.
func (a *App) editorWindowTabChip(ew *editorWindow, t *editorWindowTab) {
	active := func() bool {
		if ew.ver != nil {
			_ = ew.ver.Get()
		}
		cur := ew.activeTab()
		return cur != nil && cur.rel == t.rel
	}
	hover := ui.NewSignal(false)
	chip := ui.Row().Style(
		s.Height(28), s.Padding(0, 4, 0, 10), s.Gap(6), s.Align(s.Center),
		s.Radius(radiusTab), s.Cursor(s.CursorPointer), s.Overflow(s.Clip),
		s.Background(func() s.Color {
			if active() {
				return colEditorBG
			}
			if hover.Get() {
				return colChromeHover
			}
			return s.Transparent
		}),
		styleTabChipMotion)
	chip.OnHover(func(in bool) { hover.Set(in) })
	chip.OnPointer(func(ev ui.PointerEvent) { a.editorWindowTabPointer(ew, t, ev) })
	chip.Children(func() {
		a.fileIcon(filepath.Base(t.rel))
		ui.Text(filepath.Base(t.rel)).Style(s.FontSize(13), s.SingleLine(true), s.NoShrink(true))
		if t.state != nil && t.doc != nil {
			st, doc := t.state, t.doc
			saveRev := a.ensureDocSaveRev(doc)
			ui.Show(func() bool {
				_ = st.Version()
				if saveRev != nil {
					_ = saveRev.Get()
				}
				return doc.Buffer.Modified()
			}, func() {
				ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(colChromeMuted),
					ui.Animate(motionPop),
					s.Enter(s.Opacity(0), s.Scale(0.4)),
					s.Exit(s.Opacity(0), s.Scale(0.4))).Label("Unsaved " + filepath.Base(t.rel))
			})
		}
		closeBtn := ui.Button("×").Style(
			s.Width(20), s.Height(20), s.Padding(0), s.BorderWidth(0),
			s.Radius(radiusControl), s.Background(s.Transparent),
			s.Hover(s.Background(colChromeHover)), s.Pressed(s.Background(colChromePressed)),
			s.TextColor(colChromeMuted), s.FontSize(14), s.Cursor(s.CursorPointer),
			s.Justify(s.Center), s.Align(s.Center), ui.Animate(motionMicro)).FocusRing(false)
		closeName := locales.TabCloseNamed(filepath.Base(t.rel))
		closeBtn.Label(closeName).Tooltip(closeName).
			OnClick(func() { a.closeEditorWindowTab(ew, t.rel) }).
			OnPointer(func(ev ui.PointerEvent) {
				if ev.Kind == ui.PointerPress && ev.Button == 2 {
					a.closeEditorWindowTab(ew, t.rel)
				}
			})
	})
}
