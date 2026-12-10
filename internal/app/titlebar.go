package app

import (
	"fmt"
	"path/filepath"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// themeToggleButton cycles the theme mode system -> dark/light
// forced: a monitor in follow-system mode, sun in forced dark,
// moon in forced light; the tooltip names the current mode.
func (a *App) themeToggleButton() {
	el := ui.Button("").Style(
		s.Width(40), s.Height(40), s.Radius(10), s.BorderWidth(0), s.Padding(0), s.Cursor(s.CursorPointer),
		s.Justify(s.Center), s.Align(s.Center),
		s.Background(s.Transparent),
		s.Hover(s.Background(s.RGBA(255, 255, 255, 0.08))),
		s.Pressed(s.Background(s.RGBA(255, 255, 255, 0.18))),
	)
	el.Children(func() {
		ui.Icon(func() *ui.SVG {
			switch a.effectiveThemeModeBound() {
			case "dark":
				return iconSun
			case "light":
				return iconMoon
			default:
				return iconMonitor
			}
		}).Style(s.Width(24), s.Height(24), s.TextColor(s.Hex("#a8a8a8")))
	})
	el.Label("Toggle Theme").Tooltip(func() string {
		if a.folder.hasTheme {
			return themeModeTip(a.folder.ThemeMode, a.effectiveDark()) + " (folder override; Toggle writes the folder setting)"
		}
		return themeModeTip(a.themeMode.Get(), a.effectiveDark())
	}).OnClick(func() { a.cycleThemeSetting() })
}

// flatButton is a borderless title-bar command (classic VS Code).
func flatButton(label string, onClick func()) ui.Element {
	return ui.Button(label).Style(styleFlatButton).OnClick(onClick)
}

// titleActionsVisible reports whether the title bar's right-side
// action group fits: below the existing 900px narrow threshold
// (narrowBand, the sidebar fold rule in app.go) the centered title
// keeps the width and the group folds away.
func titleActionsVisible(width int) bool {
	return narrowBand(width) > 0
}

// titleBarButton is one flat action in the title bar (T-0046,
// revised): the shared flat-button face (24px, transparent until
// hover, like the classic VS Code title commands) with a 16px
// line icon and its label side by side. The label
// stays a real text node (and the a11y/tester name), so dynamic
// labels — Open Folder vs Open Remote Folder — keep working.
func titleBarButton(icon *ui.SVG, label func() string, tip string, onClick func()) {
	el := ui.Button("").Style(styleFlatButton, s.Padding(0, 10))
	el.Children(func() {
		ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			if icon != nil {
				ui.Icon(icon).Style(s.Width(16), s.Height(16), s.TextColor(colChromeText))
			}
			ui.Text(label).Style(s.FontSize(13), s.TextColor(colChromeText), s.SingleLine(true))
		})
	})
	el.Label(label).Tooltip(tip).OnClick(onClick)
}

func (a *App) titleBar(c *ui.Context) {
	// The window's system title bar is hidden (TitleBarHidden in
	// main.go); this bar replaces it. It stays clear of the native
	// window controls overlaid at its right (and left, on macOS),
	// is at least as tall as they are, and drags the window by its
	// empty areas — the classic VS Code custom title bar.
	//
	// Layout stayed a full-width flat strip (T-0046 revised after
	// user feedback: the floating-card experiment read as
	// misaligned — the wrapper air and inset compensation shifted
	// both button groups and the centered title off the bar's
	// original anchors). Left commands and the right-side group
	// are flat title-bar buttons with icons, the title stays
	// centered in the Grow(1) middle, and the Dynamic padding
	// keeps content clear of the native controls by the full
	// inset (max(b.Left, 8) / max(b.Right, 8) from the window
	// edge), exactly as the pre-card bar did. Button clicks are
	// consumed by the buttons and never start a drag.
	bar := c.TitleBar()
	size := c.Size()
	ui.Row().DragWindow().Style(s.Dynamic(func() s.Attr {
		b := bar.Get()
		return s.Of(s.Height(max(b.Height, 32)), s.Padding(0, max(b.Right, 8), 0, max(b.Left, 8)))
	}), s.Width(s.Fill), s.Gap(2), s.Align(s.Center), s.Background(colTitleBG)).Children(func() {
		if src := appIconSource(); src != nil {
			img := ui.Image(func() ui.ImageSource { return src }).Fit(ui.Contain)
			img.Label("vsgo").Style(s.Width(18), s.Height(18), s.Padding(0, 6, 0, 2))
		} else {
			ui.Text("vsgo").Style(s.FontWeight(s.Bold), s.FontSize(13), s.TextColor(colChromeText), s.Padding(0, 6, 0, 2))
		}
		// Dynamic label (the zoom button's pattern): in a remote
		// session Open Folder opens the remote folder browser, so
		// the title-bar button says so; elsewhere it is the local
		// dialog. Both reach openFolder(), which dispatches.
		titleBarButton(iconFolder, func() string {
			if a.remoteHost.Get() != "" {
				return "Open Remote Folder…"
			}
			return "Open Folder…"
		}, "Open a folder on this machine or the connected remote", func() { a.openFolder() })
		titleBarButton(iconGlobe, func() string { return "Connect SSH…" }, "Connect via SSH", func() { a.sshOpen.Set(!a.sshOpen.Peek()) })
		// Return to the local host: visible exactly while a
		// remote session is active (the command exists too,
		// but a hidden command is no way back).
		ui.Show(func() bool { return a.remoteHost.Get() != "" }, func() {
			titleBarButton(iconMonitor, func() string { return "Open Local Folder…" }, "Open a local folder (leaves this remote session)", func() {
				a.closeRemoteFolderBrowser()
				a.openLocalFolder()
			})
		})
		// Centered classic title ("deep.go - myproj - vsgo"), truncated
		// with an ellipsis instead of pushing the bar wider.
		ui.Text(func() string {
			proj := a.projectName.Get()
			base := ""
			if proj != "" {
				base = filepath.Base(proj)
			}
			if rel := a.activeRel.Get(); rel != "" && a.bufs != nil {
				if d, ok := a.bufs.Get(rel); ok && base != "" {
					return d.Name() + " - " + base + " - vsgo"
				}
			}
			if base != "" {
				return base + " - vsgo"
			}
			return ""
		}).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.TextAlign(s.Center), s.FontSize(13), s.TextColor(colChromeMuted)).TooltipTruncated()
		// Right-side high-frequency actions (T-0046), folded
		// away below the 900px narrow threshold so the centered
		// title never collides with them: the command palette
		// (the one entry to every command), Settings, and the
		// theme cycle — same cycleThemeSetting the rail toggle
		// calls, mirrored here where the eye already is. Still
		// no Save/Diff buttons (classic VS Code has none):
		// saving is Ctrl+S / the editor's right-click menu,
		// diffing is a click in Source Control.
		ui.Show(func() bool { return titleActionsVisible(int(size.Get().Width)) }, func() {
			ui.Row().Style(s.Gap(2), s.Align(s.Center)).Children(func() {
				titleBarButton(iconTerminal, func() string { return "Commands" }, fmt.Sprintf("Command Palette (%s)", a.commandKeyText("workbench.action.showCommands")), func() { a.openCommandsPicker() })
				titleBarButton(iconSliders, func() string { return "Settings" }, fmt.Sprintf("Settings (%s)", a.commandKeyText("workbench.action.openSettings")), func() { a.openSettings() })
				a.titleThemeButton()
			})
		})
	})
}

// titleThemeButton is the title-bar twin of the rail's theme toggle:
// same dynamic sun/moon/monitor icon by effective mode, same
// cycleThemeSetting handler, same tooltip — in the title bar's
// flat-button size with a visible "Theme" label so the two never share a tester
// or assistive-tech name ("Toggle Theme" stays the rail's alone).
func (a *App) titleThemeButton() {
	el := ui.Button("").Style(styleFlatButton, s.Padding(0, 10))
	el.Children(func() {
		ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Icon(func() *ui.SVG {
				switch a.effectiveThemeModeBound() {
				case "dark":
					return iconSun
				case "light":
					return iconMoon
				default:
					return iconMonitor
				}
			}).Style(s.Width(16), s.Height(16), s.TextColor(colChromeText))
			ui.Text("Theme").Style(s.FontSize(13), s.TextColor(colChromeText), s.SingleLine(true))
		})
	})
	el.Label("Theme").Tooltip(func() string {
		if a.folder.hasTheme {
			return themeModeTip(a.folder.ThemeMode, a.effectiveDark()) + " (folder override; Toggle writes the folder setting)"
		}
		return themeModeTip(a.themeMode.Get(), a.effectiveDark())
	}).OnClick(func() { a.cycleThemeSetting() })
}

// openLocalFolder is the pre-existing local folder dialog (the
// escape hatch from a remote session, via the "File: Open Local
// Folder" command; openFolder dispatches here only with no
// remote session marker).
func (a *App) openLocalFolder() {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Directory: true, Title: "Open project folder"})
	if err != nil || len(paths) == 0 {
		return
	}
	a.openProjectLocal(paths[0])
}
