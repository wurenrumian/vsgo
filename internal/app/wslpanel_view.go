package app

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"vsgo/internal/locales"
)

// wslPanel renders the WSL connect overlay: the distribution list
// (recent profiles + installed distros) and the connection form with
// its in-panel folder browser, mirroring the SSH panel.
func (a *App) wslPanel() {
	ui.Row().Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Right(0), s.ZIndex(50),
		styleBackdropMotion,
		s.Padding(50, 24, 0), s.Justify(s.Center)).Children(func() {
		ui.Column().Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Right(0),
			styleModalScrim).AccessHidden(true).OnClick(func() {
			if !a.wslConnecting.Peek() {
				a.closeWSLPanel()
			}
		})
		ui.Column().Style(s.Width(500), s.AlignSelf(s.Start), s.Padding(10), s.Gap(8), s.Background(colOverlayBG), s.Radius(radiusCard), s.Overflow(s.Clip), s.Cursor(s.CursorDefault), s.Shadow(s.BoxShadow{Y: 12, Blur: 32, Color: s.RGBA(0, 0, 0, 0.35)}), styleDialogCardHeightMotion).OverlayShortcut(0, ui.KeyEscape, func() {
			if a.wslConnecting.Peek() {
				a.cancelWSLConnect()
			} else {
				a.closeWSLPanel()
			}
		}).Children(func() {
			ui.Text(locales.WslTitle()).Style(s.FontWeight(s.Bold), s.FontSize(13), s.TextColor(colChromeText))
			submitOnEnter := func(input *ui.TextInputElement) {
				input.OnSubmit(func() { a.connectWSL() })
				input.OnKey(func(k ui.KeyEvent) bool {
					if k.Key == ui.KeyEscape {
						if a.wslConnecting.Peek() {
							a.cancelWSLConnect()
						} else {
							a.closeWSLPanel()
						}
						return true
					}
					return false
				})
			}
			row := func(label, placeholder string, sig *ui.Signal[string]) {
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Text(label).Style(s.Width(110))
					input := ui.TextInput(sig)
					input.Placeholder(placeholder)
					submitOnEnter(input)
					input.Style(s.Width(320), s.Height(26), s.Radius(radiusControl), s.BorderWidth(0), s.Background(colInputBG), ui.Animate(motionTheme))
				})
			}
			rowWithButton := func(label, placeholder string, sig *ui.Signal[string], button string, onClick func()) {
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Text(label).Style(s.Width(110))
					input := ui.TextInput(sig)
					input.Placeholder(placeholder)
					submitOnEnter(input)
					input.Style(s.Width(236), s.Height(26), s.Radius(radiusControl), s.BorderWidth(0), s.Background(colInputBG), ui.Animate(motionTheme))
					ui.Button(button).Style(styleBoxButton, s.Height(26)).OnClick(onClick)
				})
			}
			listRow := func(label string, onClick func()) {
				el := ui.Button("").Style(s.Height(32), s.Padding(0, 12), s.Radius(9), s.BorderWidth(0),
					s.Cursor(s.CursorPointer), s.Background(s.Transparent),
					s.Hover(s.Background(colChromeHover)), s.Pressed(s.Background(colChromePressed)),
					s.Width(s.Fill), s.Justify(s.Start), ui.Animate(motionMicro))
				el.Children(func() {
					ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
						ui.Text(label).Style(s.FontSize(13), s.TextColor(colChromeText), s.SingleLine(true))
						ui.Box().Style(s.Grow(1))
						ui.Text("›").Style(s.FontSize(14), s.TextColor(colChromeMuted))
					})
				})
				el.Label(label).FocusRing(false).OnClick(onClick)
			}
			ui.DynamicOn(func() bool { return a.wslFormMode() }, func(form bool) {
				if form {
					ui.Column().Style(s.Width(s.Fill), s.Gap(8), styleViewSwitchMotion).Children(func() {
						ui.Show(func() bool {
							return len(a.wslRecentProfiles()) > 0 || len(a.wslDistros.Get()) > 0
						}, func() {
							ui.Button(locales.WslBackToList()).Style(styleFlatButton, s.Justify(s.Start)).FocusRing(false).OnClick(func() { a.showWSLList() })
						})
						row(locales.WslLabelDistro(), locales.WslPlaceholderDistro(), a.wslDistro)
						row(locales.WslLabelUser(), locales.WslPlaceholderUser(), a.wslUser)
						rowWithButton(locales.WslLabelRoot(), locales.WslPlaceholderRoot(), a.wslRoot, locales.WslBrowse(), func() { a.openWSLBrowser() })
						ui.Show(func() bool { return a.wslBrowse.open.Get() }, func() {
							a.folderBrowserView(a.wslBrowse, a.wslBrowseT, a.closeWSLBrowser, a.navigateWSLBrowser)
						})
						ui.Text(locales.WslHint()).Style(mutedText)
						ui.Show(func() bool { return a.wslErr.Get() != "" }, func() {
							ui.Text(a.wslErr).Style(s.FontSize(12), s.TextColor(colError))
						})
						ui.Row().Style(s.Gap(8)).Children(func() {
							ui.Show(func() bool { return a.wslConnecting.Get() }, func() {
								ui.PrimaryButton(locales.WslConnecting()).Style(s.Height(28), s.Radius(radiusControl), s.Padding(0, 12), s.Cursor(s.CursorPointer)).Disabled(true)
								ui.Button(locales.DialogCancel()).Style(styleBoxButton, s.Height(28)).OnClick(func() { a.cancelWSLConnect() })
							}, func() {
								ui.PrimaryButton(locales.WslConnect()).Style(s.Height(28), s.Radius(radiusControl), s.Padding(0, 12), s.Cursor(s.CursorPointer)).OnClick(func() { a.connectWSL() })
								ui.Button(locales.DialogCancel()).Style(styleBoxButton, s.Height(28)).OnClick(func() { a.closeWSLPanel() })
							})
						})
					})
					return
				}
				ui.Column().Style(s.Width(s.Fill), s.Gap(8), styleViewSwitchMotion).Children(func() {
					ui.Show(func() bool { return len(a.wslRecentProfiles()) > 0 }, func() {
						ui.Column().Style(s.Gap(4)).Children(func() {
							ui.Text(locales.WslRecent()).Style(mutedText)
							for _, r := range a.wslRecentProfiles() {
								item := r
								listRow(wslRecentLabel(item), func() { a.fillWSLFromRecent(item) })
							}
						})
					})
					ui.Show(func() bool { return a.wslLoading.Get() }, func() {
						loadingLine(locales.WslLoading())
					})
					ui.Show(func() bool { return a.wslErr.Get() != "" }, func() {
						ui.Text(a.wslErr).Style(s.FontSize(12), s.TextColor(colError))
					})
					ui.Show(func() bool {
						return !a.wslLoading.Get() && a.wslErr.Get() == "" && len(a.wslDistros.Get()) == 0
					}, func() {
						ui.Text(locales.WslNoDistros()).Style(mutedText)
					})
					ui.Show(func() bool { return len(a.wslDistros.Get()) > 0 }, func() {
						ui.Column().Style(s.Gap(4)).Children(func() {
							ui.Text(locales.WslDistros()).Style(mutedText)
							ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(220)).Children(func() {
								ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
									ui.For(func() []string { return a.wslDistros.Get() }, func(name string) string { return name }, func(distro string) {
										listRow(distro, func() { a.fillWSLFromDistro(distro) })
									})
								})
							})
						})
					})
					ui.Row().Style(s.Gap(8)).Children(func() {
						ui.Button(locales.DialogCancel()).Style(styleBoxButton, s.Height(28)).OnClick(func() { a.closeWSLPanel() })
					})
				})
			})
		})
	})
}
