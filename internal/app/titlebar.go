package app

import (
	"fmt"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"vsgo/internal/locales"
)

// themeToggleButton cycles the theme mode system -> dark/light
func (a *App) themeToggleButton() {
	el := ui.Button("").Style(
		s.Width(40), s.Height(40), s.Radius(10), s.BorderWidth(0), s.Padding(0), s.Cursor(s.CursorPointer),
		s.Justify(s.Center), s.Align(s.Center),
		s.Background(s.Transparent),
		s.Hover(s.Background(s.RGBA(255, 255, 255, 0.08))),
		s.Pressed(s.Background(s.RGBA(255, 255, 255, 0.18))),
		ui.Animate(motionMicro),
	)
	el.Children(func() {
		ui.Icon(func() *ui.SVG {
			return themeModeIcon(a.effectiveThemeModeBound())
		}).Style(s.Width(24), s.Height(24), s.TextColor(s.Hex("#a8a8a8"))).
			ContentTransition(motionContentIcon)
	})
	el.Label(locales.TitlebarThemeToggle()).Tooltip(func() string {
		return themeButtonTip(a.effectiveThemeModeBound(), a.effectiveDarkBound(), a.folderHas("themeMode"))
	}).OnClick(func() { a.cycleThemeSetting() })
}

// flatButton is a borderless title-bar command (classic VS Code).
func flatButton(label string, onClick func()) ui.Element {
	return ui.Button(label).Style(styleFlatButton).OnClick(onClick)
}

// titleActionsVisible reports whether the title bar's right-side
func titleActionsVisible(width int) bool {
	return narrowBand(width) > 0
}

// titleBarButton is one flat action in the title bar.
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

func (a *App) projectCapsuleMenu(m *ui.Menu, v projectCapsuleView) {
	styleMenu(m)
	key := sessionKeyForDesc(v.desc)
	if v.bundle != nil && v.bundle != a.activeBundle {
		m.Item(locales.MenuActivate()).OnClick(func() { a.activateBundleByKey(v.bundle.key) })
	}
	if v.bundle != nil {
		m.Item(locales.MenuCloseProject()).OnClick(func() { a.closeBundle(v.bundle) })
	}
	if !v.openNow() {
		m.Item(locales.MenuOpen()).OnClick(func() { a.openShortcutProject(v.desc) })
	}
	m.Separator()
	m.Item(locales.MenuRemoveFromShortcuts()).OnClick(func() { a.removeProjectShortcut(key) })
	m.Item(locales.MenuCopyPath()).OnClick(func() {
		if v.bundle != nil {
			a.copyText(a.bundlePathLabel(v.bundle))
			return
		}
		a.copyText(v.desc.Label())
	})
}

// capsuleChip renders one shortcut chip regardless of whether its
// project is open here, open elsewhere, or closed.
func (a *App) capsuleChip(v projectCapsuleView, compact bool) {
	minW, maxW := float32(0), float32(240)
	if compact {
		minW, maxW = 56, 120
	}
	b := v.bundle
	active := func() bool {
		_ = a.bundlesVer.Get()
		return b != nil && a.activeBundle == b
	}
	hover := ui.NewSignal(false)
	el := ui.Button("").Style(
		s.Height(24), s.Padding(0, 10), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
		s.FontSize(13), s.TextColor(colChromeText),
		s.Background(func() s.Color {
			if active() {
				return colEditorBG
			}
			if hover.Get() {
				return colChromeHover
			}
			return s.Transparent
		}),
		s.Pressed(s.Background(colChromePressed)),
		ui.Animate(motionTabChip),
		s.Enter(s.Opacity(0), s.Y(2)),
		s.Exit(s.Opacity(0)))
	el.OnHover(func(in bool) { hover.Set(in) })
	el.Checked(active)
	el.Children(func() {
		ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			if a.shortcutIsRemote(v) {
				ui.Icon(iconGlobe).Style(s.Width(16), s.Height(16), s.TextColor(colChromeText))
			}
			if a.shortcutUntrusted(v) {
				ui.Icon(iconLock).Style(s.Width(14), s.Height(14), s.TextColor(colChromeText))
			}
			ui.Text(v.name()).Style(
				s.FontSize(13), s.TextColor(colChromeText), s.SingleLine(true),
				s.MinWidth(minW), s.MaxWidth(maxW))
			ui.Show(func() bool { return b != nil && bundleDirtyCount(b) > 0 }, func() {
				ui.Box().Style(s.Width(7), s.Height(7), s.Radius(4), s.Background(s.Palette.Accent),
					ui.Animate(motionPop),
					s.Enter(s.Opacity(0), s.Scale(0.4)),
					s.Exit(s.Opacity(0), s.Scale(0.4)))
			})
		})
	})
	el.Label(v.name()).
		Tooltip(func() string { return a.capsuleTooltip(v) }).
		OnClick(func() {
			if a.capsuleDragConsumesClick() {
				return
			}
			a.activateShortcut(v)
		})
	el.OnPointer(func(ev ui.PointerEvent) { a.capsuleChipPointer(v, ev) })
	a.cacheCapsuleChip(sessionKeyForDesc(v.desc), el)
	el.ContextMenu(func(m *ui.Menu) { a.projectCapsuleMenu(m, v) })
}

// activateShortcut routes a chip click: open here, or jump to the
// window that already holds the project.
func (a *App) activateShortcut(v projectCapsuleView) {
	switch {
	case v.bundle != nil:
		if a.activeBundle != v.bundle {
			a.activateBundle(v.bundle)
		}
	case v.foreign != nil:
		a.focusProjectOwner(v.foreign.Key)
	default:
		a.openShortcutProject(v.desc)
	}
}

// shortcutIsRemote/Untrusted describe a chip; an open project answers
// from its live bundle, a closed one from the descriptor and trust map.
func (a *App) shortcutIsRemote(v projectCapsuleView) bool {
	switch {
	case v.bundle != nil:
		return a.bundleIsRemote(v.bundle)
	case v.foreign != nil:
		return v.foreign.Remote
	default:
		return isRemoteKind(v.desc.Kind)
	}
}

func (a *App) shortcutUntrusted(v projectCapsuleView) bool {
	switch {
	case v.bundle != nil:
		return !bundleTrustedOf(v.bundle)
	case v.foreign != nil:
		return !v.foreign.Trusted
	default:
		_, ok := a.settings.TrustedProjects[sessionKeyForDesc(v.desc)]
		return !ok
	}
}

func (a *App) capsuleTooltip(v projectCapsuleView) string {
	switch {
	case v.bundle != nil:
		return a.bundleTooltip(v.bundle)
	case v.foreign != nil:
		return v.foreign.Name + "\n" + locales.TitlebarProjectOpenInAnotherWindow()
	default:
		return v.name() + "\n" + v.desc.Label() + "\n" + locales.TitlebarShortcutClosed()
	}
}

// openShortcutProject opens a pinned project's chip in this window.
func (a *App) openShortcutProject(desc RecentProject) {
	if isRemoteKind(desc.Kind) {
		a.openRecentProject(desc)
		return
	}
	if desc.Path != "" {
		a.openProjectLocal(desc.Path)
	}
}

// removeProjectShortcut drops a chip. Removing the project this window
// has open closes it too, so the row and the window stay in sync.
func (a *App) removeProjectShortcut(key string) {
	if key == "" {
		return
	}
	if a.activeBundle != nil && sessionKeyForDesc(a.activeBundle.desc) == key {
		a.closeBundle(a.activeBundle)
	}
	a.unpinProjectShortcut(key)
}

// capsuleChipKey keeps a chip's element stable while its project stays in
// the same open/closed state, so switching the active project animates the
// chip's own selection state instead of rebuilding it.
func capsuleChipKey(a *App, v projectCapsuleView) string {
	key, state := sessionKeyForDesc(v.desc), "closed"
	if v.bundle != nil {
		state = fmt.Sprintf("own:%p", v.bundle)
	} else if v.foreign != nil {
		state = fmt.Sprintf("foreign:%p", v.foreign)
	}
	return fmt.Sprintf("%s|%s|%t|%t", key, state, a.shortcutIsRemote(v), a.shortcutUntrusted(v))
}

func (a *App) projectCapsulesRow(compact bool, size ui.Reader[ui.Size]) {
	// No bundlesVer read here: untracked signal reads in a view body are banned;
	// the parent DynamicOn key drives structural re-renders, while ui.For keeps
	// stable chips mounted so their selection colors can transition.
	ui.Row().Style(s.Gap(6), s.Align(s.Center), s.MaxWidth(func() float32 {
		return float32(int(size.Get().Width) * 45 / 100)
	})).Children(func() {
		ui.For(func() []projectCapsuleView {
			_ = a.bundlesVer.Get()
			return a.sharedProjectCapsules()
		}, func(v projectCapsuleView) string {
			return capsuleChipKey(a, v)
		}, func(v projectCapsuleView) {
			a.capsuleChip(v, compact)
		})
		plus := ui.Button("+").Style(styleFlatButton, s.Padding(0, 8))
		plus.Label("Add Project Shortcut").Tooltip(locales.TitlebarAddShortcut()).
			OnClick(func() { a.openAddProjectPicker() })
	})
}

// projectFoldCapsule is the <900px collapsed form: one project shows
// its name, several show "[n ▾]"; either opens the project panel.
func (a *App) projectFoldCapsule() {
	label := func() string {
		_ = a.bundlesVer.Get()
		shared := a.sharedProjectCapsules()
		if len(shared) == 1 {
			return shared[0].name()
		}
		return fmt.Sprintf("%d ▾", len(shared))
	}
	el := ui.Button("").Style(styleFlatButton, s.Padding(0, 10))
	el.Children(func() {
		ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Text(label).Style(s.FontSize(13), s.TextColor(colChromeText), s.SingleLine(true), s.MaxWidth(140))
			ui.Show(func() bool {
				_ = a.bundlesVer.Get()
				for _, b := range a.bundles {
					if b != a.activeBundle && bundleDirtyCount(b) > 0 {
						return true
					}
				}
				return len(a.bundles) == 1 && bundleDirtyCount(a.bundles[0]) > 0
			}, func() {
				ui.Box().Style(s.Width(7), s.Height(7), s.Radius(4), s.Background(s.Palette.Accent))
			})
		})
	})
	el.Label(label).Tooltip(locales.TitlebarOpenProjects()).OnClick(func() { a.projectsOpen.Set(true) })
}

func (a *App) closeProjectsPanel() {
	a.projectsOpen.Set(false)
	a.focusActiveEditor()
}

// projectsPanel renders the narrow-window project switcher overlay.
func (a *App) projectsPanel() {
	ui.Row().Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Right(0), s.ZIndex(50),
		styleBackdropMotion,
		s.Padding(72, 24, 0), s.Justify(s.Center)).Children(func() {
		ui.Column().Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Right(0),
			styleModalScrim).AccessHidden(true).OnClick(func() { a.closeProjectsPanel() })
		ui.Column().Style(s.Width(420), s.Padding(10), s.Gap(6), s.Background(colOverlayBG), s.Radius(radiusCard), s.Cursor(s.CursorDefault), s.Shadow(s.BoxShadow{Y: 12, Blur: 32, Color: s.RGBA(0, 0, 0, 0.35)}), styleDialogCardMotion).
			Role(ui.RoleDialog).Label(locales.TitlebarOpenProjects()).
			OverlayShortcut(0, ui.KeyEscape, func() { a.closeProjectsPanel() }).Children(func() {
			ui.Text(locales.TitlebarOpenProjects()).Style(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(colChromeText), s.Padding(0, 4))
			for _, v := range a.sharedProjectCapsules() {
				own := v.bundle
				ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Height(32), s.Padding(0, 6)).Children(func() {
					name := ui.Button(v.name()).Style(styleFlatButton, s.Padding(0, 8))
					name.Label(v.name()).OnClick(func() {
						a.closeProjectsPanel()
						a.activateShortcut(v)
					})
					status := ""
					switch {
					case own != nil:
						status = a.bundleStatusText(own)
					case v.foreign != nil:
						status = locales.TitlebarProjectInAnotherWindow()
					default:
						status = locales.TitlebarShortcutClosed()
					}
					ui.Text(status).Style(
						s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
					if own == nil {
						return
					}
					if own == a.activeBundle {
						ui.Text(locales.TitlebarActive()).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true))
						return
					}
					x := ui.Button("×").Style(styleFlatButton, s.Padding(0, 8))
					x.Label("Close " + v.name()).Tooltip(locales.MenuCloseProject()).
						OnClick(func() {
							a.closeBundle(own)
							if len(a.bundles) < 2 {
								a.projectsOpen.Set(false)
							}
						})
				})
			}
			ui.Row().Style(s.Gap(2), s.Align(s.Center), s.Padding(4, 0, 0)).Children(func() {
				local := ui.Button(locales.TitlebarOpenLocalFolder()).Style(styleFlatButton, s.Padding(0, 8))
				local.Label(locales.TitlebarOpenLocalFolder()).OnClick(func() {
					a.closeProjectsPanel()
					a.openLocalFolder()
				})
				ssh := ui.Button(locales.TitlebarConnectSSH()).Style(styleFlatButton, s.Padding(0, 8))
				ssh.Label(locales.TitlebarConnectSSH()).OnClick(func() {
					a.closeProjectsPanel()
					a.sshOpen.Set(true)
				})
			})
		})
	})
}

// logoCellWidth is the title-bar logo cell width: the
// cell starts where the row's Dynamic left padding puts
func logoCellWidth(rowLeftInset, contentWidth float32) float32 {
	w := float32(activityCardInset+activityCardWidth) - rowLeftInset
	if w < contentWidth {
		return contentWidth
	}
	return w
}

// openLocalIconButton is the "back to local" button shown during remote sessions.
func (a *App) openLocalIconButton() {
	el := ui.Button("").Style(styleFlatButton, s.Padding(0, 10))
	el.Children(func() {
		ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Icon(iconFolder).Style(s.Width(16), s.Height(16), s.TextColor(colChromeText))
			ui.Text(locales.TitlebarLocal()).Style(s.FontSize(13), s.TextColor(colChromeText), s.SingleLine(true))
		})
	})
	el.Label(locales.TitlebarOpenLocalFolder()).Tooltip(locales.TitlebarOpenLocalFolderTip()).OnClick(func() {
		a.closeRemoteFolderBrowser()
		a.openLocalFolder()
	})
}

func (a *App) titleBar(c *ui.Context) {
	bar := c.TitleBar()
	size := c.Size()
	ui.Row().DragWindow().Style(s.Dynamic(func() s.Attr {
		b := bar.Get()
		return s.Of(s.Height(max(b.Height, 32)), s.Padding(0, max(b.Right, 8), 0, max(b.Left, 8)))
	}), s.Width(s.Fill), s.Gap(2), s.Align(s.Center), s.Background(colTitleBG), ui.Animate(motionTheme)).Children(func() {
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
		ui.Show(func() bool {
			_ = a.bundlesVer.Get()
			return len(a.sharedProjectCapsules()) == 0 && a.remoteHost.Get() == ""
		}, func() {
			titleBarButton(iconFolder, func() string { return locales.TitlebarOpenFolder() },
				locales.TitlebarOpenFolderTip(), func() { a.openFolder() })
		})
		ui.Show(func() bool {
			_ = a.bundlesVer.Get()
			return len(a.sharedProjectCapsules()) == 0
		}, func() {
			titleBarButton(iconGlobe, func() string { return locales.TitlebarConnectSSH() }, locales.TitlebarConnectSSHTip(), func() { a.sshOpen.Set(!a.sshOpen.Peek()) })
		})
		// DynamicOn, not Show(bool): Show misses count changes that keep len>=1 true.
		type capsuleKey struct {
			fold     bool
			compact  bool
			nonempty bool
		}
		ui.DynamicOn(func() capsuleKey {
			_ = a.bundlesVer.Get()
			w := int(size.Get().Width)
			return capsuleKey{
				fold:     w < 900,
				compact:  w < 1050,
				nonempty: len(a.sharedProjectCapsules()) > 0,
			}
		}, func(k capsuleKey) {
			if len(a.sharedProjectCapsules()) == 0 {
				return
			}
			if k.fold {
				a.projectFoldCapsule()
				return
			}
			a.projectCapsulesRow(k.compact, size)
		})
		ui.Text(func() string {
			if rel := a.focusedDocRel(); rel != "" && a.bufs != nil {
				if d, ok := a.bufs.Get(rel); ok {
					return d.Name() + " - vsgo"
				}
			}
			return ""
		}).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.TextAlign(s.Center), s.FontSize(13), s.TextColor(colChromeMuted), ui.Animate(motionTheme)).ContentTransition(motionContentFade).TooltipTruncated()
		ui.Row().Style(s.Gap(2), s.Align(s.Center)).Children(func() {
			// The remote-session folder switch lives with the other
			// session controls on the right so it never crowds the
			// project capsules on the left.
			ui.Show(func() bool { return a.remoteHost.Get() != "" }, func() {
				titleBarButton(iconGlobe, func() string { return locales.TitlebarOpenRemote() },
					locales.TitlebarOpenRemoteTip(), func() { a.openFolder() })
			})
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
					titleBarButton(iconWindow, func() string { return locales.TitlebarNewWindow() }, locales.TitlebarNewWindow()+" ("+a.commandKeyText("workbench.action.newWindow")+")", func() { a.openNewWindow() })
					titleBarButton(iconTerminal, func() string { return locales.TitlebarCommands() }, fmt.Sprintf("Command Palette (%s)", a.commandKeyText("workbench.action.showCommands")), func() { a.openCommandsPicker() })
				})
			})
		})
	})
}

// titleTrustButton is the restricted-project indicator + one-click
func (a *App) titleTrustButton() {
	el := ui.Button("").Style(styleFlatButton, s.Padding(0, 10))
	el.Children(func() {
		ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Icon(iconLock).Style(s.Width(16), s.Height(16), s.TextColor(colChromeText))
			ui.Text(locales.TitlebarTrust()).Style(s.FontSize(13), s.TextColor(colChromeText), s.SingleLine(true))
		})
	})
	el.Label(locales.TitlebarTrust()).Tooltip(locales.TitlebarTrustTip()).OnClick(func() { a.trustActiveProject() })
}

// openLocalFolder opens the local folder dialog.
func (a *App) openLocalFolder() {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Directory: true, Title: locales.TitlebarOpenProjectFolderTitle()})
	if err != nil || len(paths) == 0 {
		return
	}
	a.openProjectLocal(paths[0])
}
