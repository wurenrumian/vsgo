package app

import (
	"fmt"
	"path/filepath"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// themeToggleButton cycles the theme mode system -> dark/light
// forced. Its icon shows the appearance currently on screen
// (moon while dark, sun while light — T-0077) in every mode, and
// the tooltip names the mode plus the current appearance.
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
			return themeStateIcon(a.effectiveDarkBound())
		}).Style(s.Width(24), s.Height(24), s.TextColor(s.Hex("#a8a8a8")))
	})
	el.Label("Toggle Theme").Tooltip(func() string {
		return themeButtonTip(a.effectiveThemeModeBound(), a.effectiveDarkBound(), a.folderHas("themeMode"))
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

// --- Project capsules (T-0061) -----------------------------------
//
// With fewer than two resident bundles the title bar is pixel-for-
// pixel the pre-bundle bar (Open Folder… / Connect SSH… buttons).
// With two or more, those buttons yield to per-project capsules:
// full names at >=1050px window width, compact (56px floor, 120px
// cap) at 900..1049, and a single "[n ▾]" fold capsule below 900
// that opens projectsPanel. Total capsule width is capped at 45%
// of the window so the centered title cannot be pushed off-center.
// Capsule face: the flat title-button register (24px, radius
// control, 0/10 padding); the active capsule lifts to colEditorBG
// via the Checked state (which merges over Hover, so hovering the
// active capsule keeps its fill).

func (a *App) projectCapsuleMenu(m *ui.Menu, b *projectBundle) {
	if b != a.activeBundle {
		m.Item("Activate").OnClick(func() { a.activateBundleByKey(b.key) })
	}
	m.Item("Close Project").OnClick(func() { a.closeBundle(b) })
	m.Item("Close Other Projects").OnClick(func() { a.closeOtherBundles(b) })
	m.Item("Copy Path").OnClick(func() { a.copyText(a.bundlePathLabel(b)) })
}

func (a *App) projectCapsule(b *projectBundle, compact bool) {
	minW, maxW := float32(0), float32(240)
	if compact {
		minW, maxW = 56, 120
	}
	// Active fill is a dynamic Background reading bundlesVer (the
	// searchToggle pattern): a plain-field Checked func is not
	// re-evaluated when the active bundle pointer swaps, so the
	// fill would stick to whichever capsule rendered first.
	// Checked stays only as the hover merge (active fill survives
	// hover), with its func reading bundlesVer for the same reason.
	el := ui.Button("").Style(styleFlatButton, s.Padding(0, 10),
		s.Background(func() s.Color {
			_ = a.bundlesVer.Get()
			if a.activeBundle == b {
				return colEditorBG
			}
			return s.Transparent
		}),
		s.Checked(s.Background(colEditorBG), s.TextColor(colChromeText)))
	el.Checked(func() bool {
		_ = a.bundlesVer.Get()
		return a.activeBundle == b
	})
	el.Children(func() {
		ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			if a.bundleIsRemote(b) {
				ui.Icon(iconGlobe).Style(s.Width(16), s.Height(16), s.TextColor(colChromeText))
			}
			ui.Show(func() bool { return !bundleTrustedOf(b) }, func() {
				ui.Icon(iconLock).Style(s.Width(14), s.Height(14), s.TextColor(colChromeText))
			})
			ui.Text(func() string { return bundleDisplayName(b) }).Style(
				s.FontSize(13), s.TextColor(colChromeText), s.SingleLine(true),
				s.MinWidth(minW), s.MaxWidth(maxW))
			ui.Show(func() bool { return bundleDirtyCount(b) > 0 }, func() {
				ui.Box().Style(s.Width(7), s.Height(7), s.Radius(4), s.Background(s.Palette.Accent))
			})
		})
	})
	el.Label(func() string { return bundleDisplayName(b) }).
		Tooltip(func() string { return a.bundleTooltip(b) }).
		OnClick(func() {
			if a.activeBundle != b {
				a.activateBundleByKey(b.key)
			}
		})
	el.ContextMenu(func(m *ui.Menu) { a.projectCapsuleMenu(m, b) })
}

func (a *App) projectCapsulesRow(width int) {
	// No bundlesVer read here: mygo vet bans untracked signal reads
	// in a view body. Re-rendering on bundle changes is driven by
	// the parent DynamicOn key in titleBar (ver + width tiers):
	// a plain ui.Show(bool) would miss 2 -> 3 -> 4 opens and
	// 3 -> 2 closes, which never flip its predicate.
	ui.Row().Style(s.Gap(6), s.Align(s.Center), s.MaxWidth(float32(width*45/100))).Children(func() {
		for _, b := range a.bundles {
			a.projectCapsule(b, width < 1050)
		}
		plus := ui.Button("+").Style(styleFlatButton, s.Padding(0, 8))
		plus.Label("Add Project").Tooltip("Open Local Folder or Connect SSH").
			OnClick(func() { a.openAddProjectPicker() })
	})
}

// projectFoldCapsule is the <900px collapsed form: "[n ▾]" plus a
// dirty dot when any non-active bundle has unsaved docs. It opens
// projectsPanel, which can activate, close and add projects.
func (a *App) projectFoldCapsule() {
	label := func() string { return fmt.Sprintf("%d ▾", len(a.bundles)) }
	el := ui.Button("").Style(styleFlatButton, s.Padding(0, 10))
	el.Children(func() {
		ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Text(label).Style(s.FontSize(13), s.TextColor(colChromeText), s.SingleLine(true))
			ui.Show(func() bool {
				for _, b := range a.bundles {
					if b != a.activeBundle && bundleDirtyCount(b) > 0 {
						return true
					}
				}
				return false
			}, func() {
				ui.Box().Style(s.Width(7), s.Height(7), s.Radius(4), s.Background(s.Palette.Accent))
			})
		})
	})
	el.Label(label).Tooltip("Open Projects").OnClick(func() { a.projectsOpen.Set(true) })
}

func (a *App) closeProjectsPanel() {
	a.projectsOpen.Set(false)
	a.focusActiveEditor()
}

// projectsPanel is the narrow-window project list card (the picker
// panel's scrim/card skeleton): every bundle row activates on
// click, non-active rows carry a × close button, and the footer
// reaches both add flows. Esc and outside clicks close it.
func (a *App) projectsPanel() {
	ui.Row().Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Right(0), s.ZIndex(50),
		s.Padding(72, 24, 0), s.Justify(s.Center)).Children(func() {
		ui.Column().Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Right(0),
			s.Background(s.Transparent)).OnClick(func() { a.closeProjectsPanel() })
		ui.Column().Style(s.Width(420), s.Padding(10), s.Gap(6), s.Background(colOverlayBG), s.Radius(radiusCard), s.Cursor(s.CursorDefault), s.Shadow(s.BoxShadow{Y: 12, Blur: 32, Color: s.RGBA(0, 0, 0, 0.35)})).
			OverlayShortcut(0, ui.KeyEscape, func() { a.closeProjectsPanel() }).Children(func() {
			// bundlesVer subscription lives in the Show predicate
			// at the call site (view.go), not in this body.
			ui.Text("Open Projects").Style(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(colChromeText), s.Padding(0, 4))
			for _, b := range a.bundles {
				b := b
				ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Height(32), s.Padding(0, 6)).Children(func() {
					name := ui.Button(bundleDisplayName(b)).Style(styleFlatButton, s.Padding(0, 8))
					name.Label(bundleDisplayName(b)).OnClick(func() {
						a.closeProjectsPanel()
						if a.activeBundle != b {
							a.activateBundleByKey(b.key)
						}
					})
					ui.Text(func() string { return a.bundleStatusText(b) }).Style(
						s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
					if b == a.activeBundle {
						ui.Text("Active").Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true))
					} else {
						x := ui.Button("×").Style(styleFlatButton, s.Padding(0, 8))
						x.Label("Close " + bundleDisplayName(b)).Tooltip("Close Project").
							OnClick(func() {
								a.closeBundle(b)
								if len(a.bundles) < 2 {
									a.projectsOpen.Set(false)
								}
							})
					}
				})
			}
			ui.Row().Style(s.Gap(2), s.Align(s.Center), s.Padding(4, 0, 0)).Children(func() {
				local := ui.Button("Open Local Folder…").Style(styleFlatButton, s.Padding(0, 8))
				local.Label("Open Local Folder…").OnClick(func() {
					a.closeProjectsPanel()
					a.openLocalFolder()
				})
				ssh := ui.Button("Connect SSH…").Style(styleFlatButton, s.Padding(0, 8))
				ssh.Label("Connect SSH…").OnClick(func() {
					a.closeProjectsPanel()
					a.sshOpen.Set(true)
				})
			})
		})
	})
}

// logoCellWidth is the title-bar logo cell width (T-0068): the
// cell starts where the row's Dynamic left padding puts it
// (max(b.Left, 8), the same source the row padding reads) and
// ends at the activity card's right edge (activityCardInset +
// activityCardWidth = 56 absolute), so on Windows/Linux
// (inset 8) the cell is the activity card's 48px span and the
// centered logo shares the activity buttons' center x (32 —
// the 48px card itself sits at x 8..56 inside the frame air,
// so its center is 32, not 24). When the inset is large —
// macOS, where b.Left reserves the traffic-light cluster — the
// span collapses and the width clamps to the logo's own content
// width: the pre-T-0068 layout, with the logo still clear of
// the system controls by the row padding.
func logoCellWidth(rowLeftInset, contentWidth float32) float32 {
	w := float32(activityCardInset+activityCardWidth) - rowLeftInset
	if w < contentWidth {
		return contentWidth
	}
	return w
}

// openLocalIconButton is the icon-only "back to local" button
// (T-0068): the rail theme toggle's 40px-wide icon face (32px
// tall to fit the title bar's 32px band — a 40px-tall face
// overflows the bar, measured Y=-4 in the tester), iconMonitor
// (the local machine) at 24px. The Label keeps the old text
// button's a11y/tester name and the tooltip keeps its full
// wording. It lives OUTSIDE the titleActionsVisible fold (see
// titleBar): while a remote session is active this is the only
// visible way back to the local host, so it must never fold
// away at narrow widths.
func (a *App) openLocalIconButton() {
	el := ui.Button("").Style(
		s.Width(40), s.Height(32), s.Radius(10), s.BorderWidth(0), s.Padding(0), s.Cursor(s.CursorPointer),
		s.Justify(s.Center), s.Align(s.Center),
		s.Background(s.Transparent),
		s.Hover(s.Background(s.RGBA(255, 255, 255, 0.08))),
		s.Pressed(s.Background(s.RGBA(255, 255, 255, 0.18))),
	)
	el.Children(func() {
		ui.Icon(iconMonitor).Style(s.Width(24), s.Height(24), s.TextColor(colChromeText))
	})
	el.Label("Open Local Folder…").Tooltip("Open Local Folder (leaves this remote session)").OnClick(func() {
		a.closeRemoteFolderBrowser()
		a.openLocalFolder()
	})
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
		// Logo cell (T-0068): spans the activity card's column
		// (see logoCellWidth) so the centered logo aligns with
		// the activity icons below; the width reads the same
		// bar.Get() Left source as the row's Dynamic padding.
		ui.Row().Style(s.Dynamic(func() s.Attr {
			b := bar.Get()
			content := float32(18)
			if a.appIconSourcePeek() == nil {
				content = 36
			}
			return s.Of(s.Width(logoCellWidth(max(b.Left, 8), content)))
		}), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			if src := a.appIconSourcePeek(); src != nil {
				img := ui.Image(func() ui.ImageSource { return a.appIconSource() }).Fit(ui.Contain)
				img.Label("vsgo").Style(s.Width(18), s.Height(18))
			} else {
				ui.Text("vsgo").Style(s.FontWeight(s.Bold), s.FontSize(13), s.TextColor(colChromeText))
			}
		})
		// Single-project form (unchanged pre-bundle bar): dynamic
		// Open Folder label (remote session opens the remote
		// browser, both reach openFolder()) plus Connect SSH…
		ui.Show(func() bool {
			_ = a.bundlesVer.Get()
			return len(a.bundles) < 2
		}, func() {
			titleBarButton(iconFolder, func() string {
				if a.remoteHost.Get() != "" {
					return "Open Remote Folder…"
				}
				return "Open Folder…"
			}, "Open a folder on this machine or the connected remote", func() { a.openFolder() })
			titleBarButton(iconGlobe, func() string { return "Connect SSH…" }, "Connect via SSH", func() { a.sshOpen.Set(!a.sshOpen.Peek()) })
		})
		// Multi-project form (T-0061): capsules take the two text
		// buttons' place (the [+] picker and the fold card below
		// 900px carry the add flows). DynamicOn, not Show(bool):
		// Show only rebuilds on bool transitions, so opening
		// project #3/#4 or closing 1 of 3 (which keep len>=2
		// true) would never update the row, and crossing the
		// 1050px compact tier while staying >=900px would never
		// re-tier. The key buckets width to 40px steps so minor
		// drags do not rebuild either (batch34 W1, T-0084A).
		type capsuleKey struct {
			ver     int
			tabsLen int
			n       int
			fold    bool
			compact bool
			bucketW int
		}
		ui.DynamicOn(func() capsuleKey {
			w := int(size.Get().Width)
			return capsuleKey{
				ver:     a.bundlesVer.Get(),
				tabsLen: len(a.tabs.Get()),
				n:       len(a.bundles),
				fold:    w < 900,
				compact: w < 1050,
				bucketW: (w / 40) * 40,
			}
		}, func(k capsuleKey) {
			if len(a.bundles) < 2 {
				return
			}
			if k.fold {
				a.projectFoldCapsule()
				return
			}
			a.projectCapsulesRow(int(size.Peek().Width))
		})
		// Centered classic title ("deep.go - myproj - vsgo"), truncated
		// with an ellipsis instead of pushing the bar wider.
		ui.Text(func() string {
			proj := a.projectName.Get()
			base := ""
			if proj != "" {
				base = filepath.Base(proj)
			}
			if rel := a.focusedDocRel(); rel != "" && a.bufs != nil {
				if d, ok := a.bufs.Get(rel); ok && base != "" {
					return d.Name() + " - " + base + " - vsgo"
				}
			}
			if base != "" {
				return base + " - vsgo"
			}
			return ""
		}).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.TextAlign(s.Center), s.FontSize(13), s.TextColor(colChromeMuted)).TooltipTruncated()
		// Right-side group (T-0046 actions, T-0068 Open Local):
		// the return-to-local icon button leads it while a
		// remote session is active (the command exists too,
		// but a hidden command is no way back). It is EXEMPT
		// from the <900 fold: only Commands/Settings/Theme
		// fold, so the way back stays visible at any width —
		// the centered title (Grow + MinWidth(0) + truncation)
		// yields instead. Commands/Settings/Theme fold below
		// 900 so the title never collides with them: the
		// command palette (the one entry to every command),
		// Settings, and the theme cycle — same
		// cycleThemeSetting the rail toggle calls, mirrored
		// here where the eye already is. Still no Save/Diff
		// buttons (classic VS Code has none): saving is
		// Ctrl+S / the editor's right-click menu, diffing is
		// a click in Source Control.
		ui.Row().Style(s.Gap(2), s.Align(s.Center)).Children(func() {
			ui.Show(func() bool { return a.remoteHost.Get() != "" }, func() {
				a.openLocalIconButton()
			})
			ui.Show(func() bool {
				_ = a.bundlesVer.Get()
				return a.activeBundle != nil && !a.activeBundle.trusted
			}, func() {
				a.titleTrustButton()
			})
			ui.Show(func() bool { return titleActionsVisible(int(size.Get().Width)) }, func() {
				ui.Row().Style(s.Gap(2), s.Align(s.Center)).Children(func() {
					titleBarButton(iconTerminal, func() string { return "Commands" }, fmt.Sprintf("Command Palette (%s)", a.commandKeyText("workbench.action.showCommands")), func() { a.openCommandsPicker() })
					titleBarButton(iconSliders, func() string { return "Settings" }, fmt.Sprintf("Settings (%s)", a.commandKeyText("workbench.action.openSettings")), func() { a.openSettings() })
					a.titleThemeButton()
				})
			})
		})
	})
}

// titleTrustButton is the restricted-project indicator + one-click
// trust (T-0065): shown outside the <900px fold (like the
// return-to-local button) so the way to re-enable LSP, folder
// settings and git writes is never folded away. Same flat face
// and text-label pattern as titleThemeButton; the click runs the
// same trustActiveProject the trustProject command runs.
func (a *App) titleTrustButton() {
	el := ui.Button("").Style(styleFlatButton, s.Padding(0, 10))
	el.Children(func() {
		ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Icon(iconLock).Style(s.Width(16), s.Height(16), s.TextColor(colChromeText))
			ui.Text("Trust").Style(s.FontSize(13), s.TextColor(colChromeText), s.SingleLine(true))
		})
	})
	el.Label("Trust").Tooltip("Project not trusted: language servers are off, folder settings are not applied, and git write commands are blocked. Click to trust this project.").OnClick(func() { a.trustActiveProject() })
}

// titleThemeButton is the title-bar twin of the rail's theme toggle:
// same state icon by effective appearance (T-0077), same
// cycleThemeSetting handler, same tooltip — in the title bar's
// flat-button size with a visible "Theme" label so the two never share a tester
// or assistive-tech name ("Toggle Theme" stays the rail's alone).
func (a *App) titleThemeButton() {
	el := ui.Button("").Style(styleFlatButton, s.Padding(0, 10))
	el.Children(func() {
		ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Icon(func() *ui.SVG {
				return themeStateIcon(a.effectiveDarkBound())
			}).Style(s.Width(16), s.Height(16), s.TextColor(colChromeText))
			ui.Text("Theme").Style(s.FontSize(13), s.TextColor(colChromeText), s.SingleLine(true))
		})
	})
	el.Label("Theme").Tooltip(func() string {
		return themeButtonTip(a.effectiveThemeModeBound(), a.effectiveDarkBound(), a.folderHas("themeMode"))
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
