package app

import (
	"fmt"
	"path"
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"vsgo/internal/locales"
)

func pickerFocusRingAttr(selected bool) s.Attr {
	if !selected {
		return s.Of(s.BorderWidth(0), s.BorderColor(s.Transparent))
	}
	return s.Of(s.BorderWidth(1), s.BorderColor(s.Palette.Accent), s.Radius(radiusControl))
}

// pickerPanel renders the quick-pick as a centered floating card
func (a *App) pickerPanel() {
	// Quick pick is a floating overlay, not a modal dialog: no scrim.
	// styleBackdropMotion drives the root enter/exit fade that Show keys on.
	ui.Row().Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Right(0), s.ZIndex(50),
		styleBackdropMotion,
		s.Padding(72, 24, 0), s.Justify(s.Center)).Children(func() {
		// Transparent backdrop catches clicks outside the picker.
		ui.Column().Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Right(0),
			s.Background(s.Transparent)).OnClick(func() { a.closePicker() })
		ui.Column().Style(
			s.Dynamic(func() s.Attr {
				sz := ui.Current().Size().Get()
				return s.Of(s.Width(cardWidthFor(sz.Width, 620, 32, 300)), s.Height(cardHeightFor(sz.Height, 340, 96, 200)))
			}), s.Padding(10), s.Gap(6), s.Background(colOverlayBG), s.Radius(radiusCard), s.Cursor(s.CursorDefault), s.Shadow(s.BoxShadow{Y: 12, Blur: 32, Color: s.RGBA(0, 0, 0, 0.35)}), styleDialogCardMotion).
			OverlayShortcut(0, ui.KeyEscape, func() { a.closePicker() }).Children(func() {
			searchField := ui.SearchField(a.pickerQuery)
			searchField.Placeholder(func() string {
				switch a.pickerEffectiveMode() {
				case "commands":
					return locales.PickerPlaceholderCommands()
				case "recent":
					return locales.PickerPlaceholderRecent()
				case "addproject":
					return locales.PickerPlaceholderAddproject()
				case "moveTab":
					return locales.PickerPlaceholderMoveTab()
				case "locations":
					return locales.PickerPlaceholderLocations()
				case "symbols":
					return locales.PickerPlaceholderSymbols()
				case "wsSymbols":
					return locales.PickerPlaceholderWsSymbols()
				case "codeactions":
					return locales.PickerPlaceholderCodeactions()
				case "line":
					return locales.PickerPlaceholderLine()
				default:
					return locales.PickerPlaceholderFiles()
				}
			})
			search := searchField.Style(s.Width(s.Fill), s.Height(28), s.Radius(radiusControl), s.BorderWidth(0), s.Background(colInputBG), ui.Animate(motionTheme))
			search.Ref(&a.pickerInputEl)
			search.Focus()
			search.OnKey(func(k ui.KeyEvent) bool {
				switch k.Key {
				case ui.KeyEscape:
					a.closePicker()
					return true
				case ui.KeyBackspace:
					if k.Mods == 0 && a.pickerQuery.Peek() == "" && a.pickerFromFiles && a.proj != nil {
						switch a.pickerMode.Peek() {
						case "commands", "symbols", "line":
							a.pickerFromFiles = false
							a.pickerMode.Set("files")
							a.resetPickerSelection()
							return true
						}
					}
				case ui.KeyEnter:
					if items := a.pickerItems.Peek(); len(items) > 0 {
						a.choosePick(items[a.pickerSelectedIndex(items)])
						return true
					}
				case ui.KeyDown:
					if k.Mods == 0 {
						a.stepPicker(1)
						return true
					}
				case ui.KeyUp:
					if k.Mods == 0 {
						a.stepPicker(-1)
						return true
					}
				case ui.KeyPageDown:
					if k.Mods == 0 {
						a.stepPicker(10)
						return true
					}
				case ui.KeyPageUp:
					if k.Mods == 0 {
						a.stepPicker(-10)
						return true
					}
				}
				return false
			})
			ui.Text(func() string {
				return locales.PickerResults(strconv.Itoa(len(a.pickerItems.Get())))
			}).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.Padding(0, 4)).
				ContentTransition(motionContentNumeric)
			list := ui.List(a.pickerItems,
				func(it pickItem) string { return it.ID },
				func(it pickItem, r ui.ListRow) {
					r.Element().OnClick(func() { a.choosePick(it) })
					ui.Row().Style(s.Gap(8), s.Padding(0, 8), s.Align(s.Center), s.Height(a.listRowHeight(24)),
						ui.Animate(motionMicro),
						s.Dynamic(func() s.Attr { return pickerFocusRingAttr(r.Selected()) })).Children(func() {
						if it.File {
							a.fileIcon(path.Base(it.Rel))
							base := path.Base(it.Rel)
							if it.Line > 0 {
								if it.Col > 0 {
									base += fmt.Sprintf(":%d:%d", it.Line, it.Col)
								} else {
									base += fmt.Sprintf(":%d", it.Line)
								}
							}
							ui.Text(base).Style(s.FontSize(13), s.SingleLine(true), s.MinWidth(0))
							if dir := path.Dir(it.Rel); dir != "." {
								ui.Text(dir).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
							} else {
								ui.Box().Style(s.Grow(1))
							}
							if it.RecentGroup {
								ui.Text(locales.PickerRecent()).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true))
							}
							return
						}
						if it.Loc != nil {
							// Location/symbol rows in the files
							ui.Text(it.Title).Style(s.FontSize(13), s.SingleLine(true), s.MinWidth(0))
							if it.Sub != "" {
								ui.Text(it.Sub).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
							} else {
								ui.Box().Style(s.Grow(1))
							}
							return
						}
						ui.Text(it.Title).Style(s.FontSize(13), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
						switch {
						case it.Sub != "" && it.Keybinding != "":
							ui.Text(it.Sub+" · "+it.Keybinding).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true))
						case it.Keybinding != "":
							ui.Text(it.Keybinding).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true))
						case it.Sub != "":
							ui.Text(it.Sub).Style(mutedText, s.SingleLine(true))
						}
					})
				})
			list.Style(s.Grow(1), s.Width(s.Fill), s.Cursor(s.CursorPointer)).
				Select(a.pickerSel).
				SelectionColor(colSelection).
				RowHeight(a.listRowHeight(24)).
				MoveAnimation(motionListMove).
				RowLabel(func(it pickItem) string { return it.Title }).
				OnActivate(func(it pickItem) { a.choosePickMode(it, true) })
			list.KeepFocus()
			ui.Show(func() bool { return len(a.pickerItems.Get()) == 0 }, func() {
				ui.Dynamic(func() {
					if a.pickerShowLoading() {
						text := locales.PickerLoading()
						if a.pickerEffectiveMode() == "symbols" {
							text = locales.PickerLoadingSymbols()
						}
						ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Padding(0, 10, 0, 4)).Children(func() {
							ui.Spinner().Style(s.Width(14), s.Height(14))
							ui.Text(text).Style(mutedText)
						})
						return
					}
					ui.Text(func() string {
						switch a.pickerEffectiveMode() {
						case "commands":
							return locales.PickerEmptyCommands()
						case "recent":
							return locales.PickerEmptyRecent()
						case "addproject":
							return locales.PickerEmptyAddproject()
						case "moveTab":
							return locales.PickerEmptyMoveTab()
						case "locations":
							return locales.PickerEmptyLocations()
						case "symbols":
							return locales.PickerEmptySymbols()
						case "line":
							return locales.PickerEmptyLine()
						default:
							return locales.PickerEmptyFiles()
						}
					}).Style(mutedText, s.Padding(0, 10, 0, 4))
				})
			})
		})
	})
}
