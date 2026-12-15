package app

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"vsgo/internal/buffers"
	"vsgo/internal/locales"
)

var (
	fill        = s.Of(s.Width(s.Fill), s.Height(s.Fill))
	mutedText   = s.Of(s.FontSize(13), s.TextColor(colChromeMuted))
	sectionHead = s.Of(s.FontSize(11), s.TextColor(colChromeMuted), s.Padding(10, 12, 4))
	// Horizontal air comes from the parent padding, not margins: with Fill width,
	// margins do not shrink the box and the right edge overflows.
	editorPane = s.Of(s.Width(s.Fill), s.Height(s.Fill),
		s.MarginTop(4), s.MarginBottom(8), s.Radius(radiusCard),
		s.Overflow(s.Clip), s.Background(colEditorBG))
)

// cardWidthFor/cardHeightFor clamp an overlay card's size to w/h:
// min(max, max(min, win-margin)).
func cardWidthFor(w, maxW, margin, minW float32) float32 {
	return min(maxW, max(minW, w-margin))
}

func cardHeightFor(h, maxH, margin, minH float32) float32 {
	return min(maxH, max(minH, h-margin))
}

// cardWidth/cardHeight clamp to the host window size. Read inside style
// bindings so they re-evaluate on host resize.
func (a *App) cardWidth(maxW, margin, minW float32) float32 {
	w := maxW
	if a.winSize != nil {
		w = a.winSize.Get().Width
	}
	return cardWidthFor(w, maxW, margin, minW)
}

func (a *App) cardHeight(maxH, margin, minH float32) float32 {
	h := maxH
	if a.winSize != nil {
		h = a.winSize.Get().Height
	}
	return cardHeightFor(h, maxH, margin, minH)
}

// windowNarrow reports the narrow band (narrowBand 0, <900px). The
// tracked Get keeps DynamicOn callers rebuilding across the edge.
func (a *App) windowNarrow() bool {
	return a.winSize != nil && a.winSize.Get().Width < splitNarrowWidth
}

// listRowHeight maps a comfortable base row height to the density in
// force: compact subtracts 4px, floored at 18 so rows stay clickable.
// This runs in row styles, not bindings, so it must not track: density
// changes rebuild the pane through applyThemeNow.
func (a *App) listRowHeight(base float32) float32 {
	if a.uiDensity != nil {
		_ = a.uiDensity.Peek()
	}
	if normalizeUIDensity(a.settings.UiDensity) == "compact" {
		if v := base - 4; v > 18 {
			return v
		}
		return 18
	}
	return base
}

func (a *App) syncUIDensitySignal() {
	if a.uiDensity != nil {
		a.uiDensity.Set(normalizeUIDensity(a.settings.UiDensity))
	}
}

// applyUIDensity pushes the density pref now: the signal rebuilds
// Dynamic lists (sidebar) and the theme re-apply rebuilds the rest.
func (a *App) applyUIDensity() {
	a.syncUIDensitySignal()
	a.applyThemeNow()
}

var (
	colorModified = s.RGB(0xd0, 0x8a, 0x2e) // orange-ish worktree changes
	colorAdded    = s.RGB(0x4b, 0xa3, 0x5f) // green staged/added
	colorUntrack  = s.RGB(0x8a, 0x8f, 0x98) // grey untracked
	colorDeleted  = s.RGB(0xc0, 0x39, 0x2b) // red deleted / conflicted
	colorRenamed  = s.RGB(0x4c, 0x7d, 0xa8) // blue renamed / copied
)

// ThemedView is the window content: menus drawn in-window follow the theme.
// Exported for main.go's window.
func (a *App) ThemedView() {
	ui.Current().SetMenuPresentation(ui.PopoverMenus)
	a.View()
}

// View is the window's interface. It runs once when the window opens.
// Layout follows VS Code: activity bar | primary sidebar | editor area
func (a *App) View() {
	c := ui.Current()
	a.postMu.Lock()
	a.post = c.Post
	a.toast = c.Toast
	a.toastAction = c.ToastAction
	a.viewCtx = c
	pending := a.pendingPost
	a.pendingPost = nil
	a.postMu.Unlock()
	for _, fn := range pending {
		c.Post(fn)
	}
	a.applyAppIcon()
	a.wireQuitConfirm()
	a.initUpdater()

	a.applyTheme(c)
	a.watchWindowButtonsTheme(c)
	if a.settings.Zoom != 0 && a.settings.Zoom != 1 {
		c.SetZoom(a.settings.Zoom)
	}
	ui.Watch(func() string { return a.themeMode.Get() }, func(mode, prev string) {
		if mode != prev {
			a.settings.ThemeMode = mode
			a.saveSettings()
			a.applyTheme(c)
		}
	})
	ui.Watch(func() float32 { return a.sidebarW.Get() }, func(w, prev float32) {
		clamped := clampSidebarWidth(w)
		if clamped != w {
			a.sidebarW.Set(clamped)
		}
		if w > 0 && w != prev {
			a.settings.SidebarWidth = clamped
			a.saveSettingsSoon()
		}
	})
	ui.Watch(func() float32 { return a.bottomPanelH.Get() }, func(h, prev float32) {
		clamped := clampBottomPanelHeight(h)
		if clamped != h {
			a.bottomPanelH.Set(clamped)
		}
		if h > 0 && h != prev {
			a.settings.BottomPanelHeight = clamped
			a.saveSettingsSoon()
		}
	})
	ui.Watch(func() string { return a.search.query.Get() }, func(q, prev string) {
		if a.search.histNav {
			a.search.histNav = false
		} else {
			a.search.histIdx = -1
			a.search.histDraft = ""
		}
		a.scheduleSearch()
		a.scheduleReplacePreview()
	})
	ui.Watch(func() string { return a.search.replace.Get() }, func(v, prev string) {
		a.scheduleReplacePreview()
	})
	ui.Watch(func() bool { return a.search.regex.Get() }, func(v, prev bool) {
		a.scheduleReplacePreview()
	})
	ui.Watch(func() bool { return a.search.matchCase.Get() }, func(v, prev bool) {
		a.scheduleReplacePreview()
	})
	ui.Watch(func() bool { return a.search.word.Get() }, func(v, prev bool) {
		a.scheduleReplacePreview()
	})
	ui.Watch(func() string { return a.search.include.Get() }, func(v, prev string) {
		a.scheduleSearch()
	})
	ui.Watch(func() string { return a.search.exclude.Get() }, func(v, prev string) {
		a.scheduleSearch()
	})
	ui.Watch(func() string { return a.pickerQuery.Get() }, func(q, prev string) {
		if a.pickerMode.Peek() == "files" && q != "" {
			switch q[0] {
			case '>':
				a.pickerFromFiles = true
				a.pickerMode.Set("commands")
				a.pickerQuery.Set(q[1:])
				return
			case '@':
				a.pickerFromFiles = true
				a.pickerMode.Set("symbols")
				a.pickerQuery.Set(q[1:])
				a.loadSymbols()
				return
			case ':':
				a.pickerFromFiles = true
				a.pickerMode.Set("line")
				a.pickerQuery.Set(q[1:])
				return
			}
		}
		if a.pickerOpen.Peek() && a.pickerMode.Peek() == "wsSymbols" {
			a.scheduleWorkspaceSymbols(q)
		}
		a.resetPickerSelection()
	})
	ui.Watch(func() string { return a.pickerMode.Get() }, func(mode, prev string) {
		a.resetPickerSelection()
	})
	ui.Watch(func() int { return a.fileCandsVer.Get() }, func(v, prev int) {
		a.resetPickerSelection()
	})
	ui.Watch(func() int { return a.symVer.Get() }, func(v, prev int) {
		a.resetPickerSelection()
	})
	ui.Watch(func() bool { return a.sshOpen.Get() }, func(open, prev bool) {
		if open {
			a.refreshSSHImportedHosts()
		}
	})
	winSize := c.Size()
	a.winSize = winSize
	ui.WatchFunc(func() int { return int(winSize.Get().Width) }, func(w, prev int) {
		a.applyNarrowSidebar(w)
	}, func(x, y int) bool { return narrowBand(x) == narrowBand(y) })

	a.restoreLastProject()
	if a.pendingRoot != nil {
		t := a.pendingRoot
		intent := a.pendingRootIntent
		a.pendingRoot = nil
		a.pendingRootIntent = trustIntentRestore
		a.openProjectIntent(t, intent)
	}
	if len(a.pendingFiles) > 0 {
		files := a.pendingFiles
		a.pendingFiles = nil
		a.openLaunchFiles(files)
	}
	if len(a.pendingSkippedFiles) > 0 {
		skipped := a.pendingSkippedFiles
		a.pendingSkippedFiles = nil
		a.toastSkippedLaunchFiles(skipped)
	}

	for _, c := range a.commandList() {
		if c.DefaultKey == 0 || c.EditorHandled {
			continue
		}
		cmd := c
		ui.Shortcut(cmd.DefaultMods, cmd.DefaultKey, func() { cmd.Run() })
	}
	for _, e := range a.escShortcutOccupancy() {
		ui.Shortcut(e.Mods, e.Key, e.Run)
	}
	ui.Shortcut(0, ui.KeyF1, func() { a.openCommandsPicker() })
	a.registerKeybindings()

	ui.Watch(func() string { return a.gitState.sel.Get() }, func(rel, prev string) {
		if rel == "" || rel == prev {
			return
		}
		a.loadFileHunks(rel)
		a.openDiff(rel)
	})
	ui.Watch(func() string { return a.gitState.branchSel.Get() }, func(name, prev string) {
		if name == "" || name == prev {
			return
		}
		for _, b := range a.gitState.branches.Peek() {
			if b.Name == name {
				a.selectBranch(b)
				return
			}
		}
	})
	ui.Watch(func() string { return a.gitState.commitSel.Get() }, func(hash, prev string) {
		if hash == "" || hash == prev {
			return
		}
		a.showCommitStat(hash)
	})
	ui.Watch(func() string { return a.problemSel.Get() }, func(id, prev string) {
		if id == "" || id == prev {
			return
		}
		for _, row := range a.problemRowsMemo.Peek() {
			if row.ID == id && !row.Header {
				a.jumpToProblem(row.Item)
				return
			}
		}
	})
	ui.Watch(func() string { return a.gitState.blameSel.Get() }, func(id, prev string) {
		if id == "" || id == prev {
			return
		}
		for _, bl := range a.gitState.blameLines.Peek() {
			if blameRowID(bl) == id {
				a.jumpToBlame(bl)
				return
			}
		}
	})
	ui.Watch(func() string { return a.search.sel.Get() }, func(id, prev string) {
		if id == "" || id == prev {
			return
		}
		for _, row := range a.search.rowsMemo.Peek() {
			if row.ID != id {
				continue
			}
			if row.Header {
				a.search.collapsed[row.Rel] = !a.search.collapsed[row.Rel]
				a.search.foldVer.Update(func(v int) int { return v + 1 })
				return
			}
			a.openSearchHit(row)
			return
		}
	})

	ui.Watch(func() string { return a.treeSel.Get() }, func(rel, prev string) {
		if rel == "" || rel == prev || a.proj == nil || a.revealGuard {
			return
		}
		if a.revealSkipRel != "" && rel == a.revealSkipRel {
			a.revealSkipRel = ""
			return
		}
		a.revealSkipRel = ""
		// Multi-select gestures move the current row too, but only a
		// plain single choice previews its file.
		if a.treeMulti != nil && a.treeMulti.PeekLen() == 1 && !a.treeMulti.PeekHas(rel) {
			return
		}
		if a.treeMulti != nil && a.treeMulti.PeekLen() > 1 {
			return
		}
		if n, ok := a.proj.Find(rel); ok && !n.IsDir {
			a.openPreviewRel(rel, nil)
		}
	})

	ui.Watch(func() string {
		if a.treeOpen == nil {
			return ""
		}
		keys := a.treeOpen.Keys()
		slices.Sort(keys)
		return strings.Join(keys, "\x00")
	}, func(_, _ string) {
		a.pruneTreeMulti()
	})

	ui.Column().Style(fill, s.Background(colFrameBG), s.Cursor(s.CursorDefault)).Children(func() {
		ui.Show(func() bool { return a.editorOnlyOn() }, func() {
			a.editorOnlyView(c)
		})
		ui.Show(func() bool { return !a.editorOnlyOn() }, func() {
			a.titleBar(c)
			ui.Row().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
				a.activityBar()
				ui.Show(func() bool { return a.sidebarVisible.Get() }, func() {
					a.sidebarPane()
				})
				a.mainArea()
			})
			// Inset by wrapper padding, not own margins: Fill-width margins overflow the right edge.
			ui.Column().Style(s.Padding(0, 8, 8, 8)).Children(func() {
				a.statusBar()
			})
		})
		ui.Show(func() bool { return a.settingsOpen.Get() }, func() {
			a.settingsPanel()
		})
		ui.Show(func() bool { return a.kbPageOpen.Get() }, func() {
			a.keybindingsPanel()
		})
		a.tabDragOverlay()
		a.capsuleDragOverlay()
	})
}

// Activity-bar card geometry, shared with the title-bar logo cell
const (
	activityCardInset = 8
	activityCardWidth = 48
	// editorAreaInset is the frame gap between the sidebar and the
	// editor content; the sidebar grip centers inside this gap.
	editorAreaInset = 8
	// editorGroupGap is the gutter between split editor cards; the
	// frame background shows through it, so the split reads at rest.
	editorGroupGap = 8
)

// activityBar is the narrow icon strip on the far left (classic
func (a *App) activityBar() {
	ui.Column().Style(s.Height(s.Fill), s.Padding(activityCardInset)).Children(func() {
		ui.Column().Style(s.Width(activityCardWidth), s.Height(s.Fill), s.Background(colActivityBG),
			s.Radius(radiusCard), s.Padding(8, 4, 8, 4), s.Align(s.Center), s.Gap(4)).Role(ui.RoleNavigation).Label("Activity Bar").Children(func() {
			a.activityButton("explorer", iconFiles, "Explorer")
			a.activityButton("search", iconSearch, "Search")
			a.activityButton("git", iconBranch, "Source Control")
			ui.Box().Style(s.Grow(1))
			a.settingsRailButton()
			a.themeToggleButton()
		})
	})
}

func (a *App) activityButton(id string, icon *ui.SVG, label string) {
	active := func() bool { return a.activity.Get() == id }
	ink := func() s.Color {
		if active() {
			return s.Hex("#ffffff")
		}
		return s.Hex("#a8a8a8")
	}
	el := ui.Button("").Style(
		s.Width(40), s.Height(40), s.Radius(10), s.BorderWidth(0), s.Padding(0), s.Cursor(s.CursorPointer),
		s.Justify(s.Center), s.Align(s.Center),
		s.Background(func() s.Color {
			if active() {
				return s.RGBA(255, 255, 255, 0.14)
			}
			return s.Transparent
		}),
		s.Hover(s.Background(s.RGBA(255, 255, 255, 0.08))),
		s.Pressed(s.Background(s.RGBA(255, 255, 255, 0.18))),
		s.Checked(s.Background(s.RGBA(255, 255, 255, 0.14))),
	)
	el.Children(func() {
		ui.ZStack().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Icon(icon).Style(s.Width(24), s.Height(24), s.TextColor(ink))
			if id == "git" {
				ui.Show(func() bool { return gitChangeCount(a.gitState.status.Get()) > 0 }, func() {
					ui.Box().Style(
						s.MinWidth(14), s.Height(14), s.Padding(0, 3), s.Radius(7),
						s.Background(s.Hex("#4c7da8")), s.Justify(s.Center), s.Align(s.Center),
						s.JustifySelf(s.End), s.AlignSelf(s.End), s.Margin(2),
					).Children(func() {
						ui.Text(func() string { return badgeCount(gitChangeCount(a.gitState.status.Get())) }).Style(
							s.FontSize(9), s.TextColor(s.Hex("#ffffff")), s.SingleLine(true),
						)
					})
				})
			}
		})
	})
	el.Checked(active)
	el.Label(label).Tooltip(label).OnClick(func() { a.activateActivityFromBar(id) })
}

// settingsRailButton is the activity rail's bottom-group Settings
// entry: a 40x40 icon button in activityButton's style, but it opens
// the settings panel instead of switching the sidebar activity.
func (a *App) settingsRailButton() {
	el := ui.Button("").Style(
		s.Width(40), s.Height(40), s.Radius(10), s.BorderWidth(0), s.Padding(0), s.Cursor(s.CursorPointer),
		s.Justify(s.Center), s.Align(s.Center),
		s.Background(s.Transparent),
		s.Hover(s.Background(s.RGBA(255, 255, 255, 0.08))),
		s.Pressed(s.Background(s.RGBA(255, 255, 255, 0.18))),
	)
	el.Children(func() {
		ui.Icon(iconSliders).Style(s.Width(24), s.Height(24), s.TextColor(s.Hex("#a8a8a8")))
	})
	el.Label("Settings").Tooltip(fmt.Sprintf("Settings (%s)", a.commandKeyText("workbench.action.openSettings"))).OnClick(func() { a.openSettings() })
}

func (a *App) mainArea() {
	ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.Background(colFrameBG),
		s.Padding(0, editorAreaInset, 0, editorAreaInset)).Role(ui.RoleMain).Label("Editor").Children(func() {
		ui.Show(func() bool { return a.renameOpen.Get() && a.renameOwner == nil }, func() {
			a.renamePanel()
		})
		ui.Show(func() bool { return a.promptOpen.Get() }, func() {
			a.promptPanel()
		})
		ui.Show(func() bool { return a.sshOpen.Get() }, func() {
			a.sshPanel()
		})
		ui.Show(func() bool { return a.remoteBrowse.open.Get() }, func() {
			a.remoteFolderBrowserView()
		})
		ui.Show(func() bool { return a.remoteBannerVisible() }, func() {
			a.remoteBanner()
		})
		ui.Show(func() bool { return a.remotePreparingVisible() }, func() {
			a.remotePreparingBanner()
		})
		// Structure changes rebuild the tree; focus/ratio only read
		// signals. Narrow windows render the focused group alone.
		editorArea := func() {
			type editorAreaKey struct {
				ver    int
				narrow bool
				focus  int
			}
			ui.DynamicOn(func() editorAreaKey {
				narrow := a.winSize != nil && a.winSize.Get().Width < splitNarrowWidth && a.groupCount() > 1
				k := editorAreaKey{ver: a.layoutVer.Get(), narrow: narrow}
				if narrow {
					k.focus = a.focusedGroupID.Get()
				}
				return k
			}, func(k editorAreaKey) {
				if g := a.focusedGroupPeek(); g != nil {
					g.focusPending = true // the tree just (re)mounted
				}
				if k.narrow {
					a.groupView(a.focusedGroupPeek())
					return
				}
				a.renderSplit(a.layout)
			})
		}
		ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			editorArea()
			ui.Show(func() bool { return a.anyBottomPanelOpen() }, func() {
				ui.Column().Style(s.Width(s.Fill),
					s.Dynamic(func() s.Attr {
						return s.Of(s.Height(clampBottomPanelHeight(a.bottomPanelH.Get())))
					}),
					s.Gap(4), s.Padding(0, 0, 8)).Children(func() {
					ui.Show(func() bool { return a.openBottomPanelCount() > 1 }, func() {
						a.bottomPanelTabsBar()
					})
					ui.Show(func() bool { return a.activeBottomTab() == "problems" }, func() {
						a.problemsPanel()
					})
					ui.Show(func() bool { return a.activeBottomTab() == "errors" }, func() {
						a.errorsPanel()
					})
					ui.Show(func() bool { return a.activeBottomTab() == "blame" }, func() {
						a.blamePanel()
					})
					ui.Show(func() bool { return a.activeBottomTab() == "references" }, func() {
						a.referencesPanel()
					})
				})
			})
		})
		ui.Show(func() bool { return a.anyBottomPanelOpen() }, func() {
			grip := ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Height(editorAreaInset),
				s.Dynamic(func() s.Attr {
					return s.Of(s.Bottom(clampBottomPanelHeight(a.bottomPanelH.Get()) + editorAreaInset - editorAreaInset/2))
				}),
				s.Background(s.Transparent), s.Cursor(s.CursorResizeRow))
			grip.Label("bottom-panel-grip").OnPointer(func(ev ui.PointerEvent) {
				switch ev.Kind {
				case ui.PointerPress:
					if ev.Clicks >= 2 {
						a.setBottomPanelHeight(bottomPanelDefaultHeight)
						return
					}
					a.gripDragOn = true
					a.gripStartY = ev.Window.Y
					a.gripStartH = a.bottomPanelH.Peek()
				case ui.PointerMove:
					if a.gripDragOn {
						a.setBottomPanelHeight(a.gripStartH + (a.gripStartY - ev.Window.Y))
					}
				case ui.PointerRelease:
					a.gripDragOn = false
				}
			})
		})
		ui.Show(func() bool { return a.commitStatVisible() }, func() {
			ui.Row().Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Right(0), s.ZIndex(40),
				s.Padding(72, 24, 0), s.Justify(s.Center)).Children(func() {
				ui.Column().Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Right(0),
					s.Background(s.Transparent)).OnClick(func() { a.closeCommitStat() })
				card := ui.Column().Style(
					s.Dynamic(func() s.Attr {
						return s.Of(s.Width(a.cardWidth(680, 48, 320)))
					}), s.Padding(14, 16), s.Gap(8),
					s.Background(colOverlayBG), s.Radius(radiusCard), s.Cursor(s.CursorDefault),
					s.Shadow(s.BoxShadow{Y: 12, Blur: 32, Color: s.RGBA(0, 0, 0, 0.35)}),
					s.Height(func() float32 {
						h := 168 + float32(len(a.gitState.commitFiles.Get()))*24
						if h > 440 {
							h = 440
						}
						if h < 190 {
							h = 190
						}
						return min(h, a.cardHeight(440, 96, 190))
					}))
				card.OverlayShortcut(0, ui.KeyEscape, func() { a.closeCommitStat() }).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
						ui.Text("Commit").Style(s.FontWeight(s.Bold), s.FontSize(13), s.TextColor(colChromeText))
						ui.Box().Style(s.Grow(1))
						ui.Button("×").Style(s.Width(22), s.Height(22), s.Padding(0), s.Radius(radiusControl),
							s.BorderWidth(0), s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
							s.FontSize(13), s.TextColor(colChromeMuted)).FocusRing(false).Label("Close Commit").
							Tooltip("Close").OnClick(func() { a.closeCommitStat() })
					})
					ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
						ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
							ui.Text(func() string {
								return parseCommitStat(a.gitState.commitStat.Get()).Subject
							}).Style(s.FontSize(14), s.FontWeight(s.Bold), s.TextColor(colChromeText))
							ui.Text(func() string {
								info := parseCommitStat(a.gitState.commitStat.Get())
								var parts []string
								for _, p := range []string{info.Short, info.Author, info.Date} {
									if p != "" {
										parts = append(parts, p)
									}
								}
								return strings.Join(parts, " · ")
							}).Style(s.FontSize(11), s.TextColor(colChromeMuted))
							ui.Text(func() string {
								return parseCommitStat(a.gitState.commitStat.Get()).Summary
							}).Style(s.FontSize(12), s.TextColor(colChromeMuted))
							ui.Show(func() bool { return len(a.gitState.commitFiles.Get()) > 0 }, func() {
								ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
									ui.Text(func() string {
										return fmt.Sprintf("Files (%d)", len(a.gitState.commitFiles.Get()))
									}).Style(s.FontWeight(s.Bold), s.FontSize(12), s.TextColor(colChromeText))
									ui.Box().Style(s.Grow(1))
									ui.Text(func() string {
										add, _ := commitNumstatTotals(a.getCommitNumstat())
										if add == 0 {
											return ""
										}
										return fmt.Sprintf("+%d", add)
									}).Style(s.FontSize(11), s.TextColor(colorAdded), s.NoShrink(true))
									ui.Text(func() string {
										_, del := commitNumstatTotals(a.getCommitNumstat())
										if del == 0 {
											return ""
										}
										return fmt.Sprintf("-%d", del)
									}).Style(s.FontSize(11), s.TextColor(colorDeleted), s.NoShrink(true))
								})
							})
							ui.Dynamic(func() {
								hash := a.gitState.commitSel.Get()
								numstat := a.getCommitNumstat()
								for _, f := range a.gitState.commitFiles.Get() {
									f := f
									letter, ink := commitFileChip(f)
									btn := ui.Button("").Style(s.Width(s.Fill), s.Height(22), s.Padding(0, 6), s.Radius(radiusControl),
										s.BorderWidth(0), s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
										s.Justify(s.Start), s.Cursor(s.CursorPointer))
									btn.FocusRing(false).Label(f.Path).Tooltip(f.Path).
										OnClick(func() { a.openCommitDiff(hash, f.Path) })
									btn.Children(func() {
										ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
											ui.Text(letter).Style(s.Width(14), s.FontSize(11), s.FontWeight(s.Bold), s.TextAlign(s.Center), s.TextColor(ink), s.NoShrink(true))
											ui.Text(f.Path).Style(s.FontSize(12), s.TextColor(colChromeText), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
											if st, ok := numstat[f.Path]; ok {
												if st.Additions > 0 {
													ui.Text(fmt.Sprintf("+%d", st.Additions)).Style(s.FontSize(11), s.TextColor(colorAdded), s.NoShrink(true))
												}
												if st.Deletions > 0 {
													ui.Text(fmt.Sprintf("-%d", st.Deletions)).Style(s.FontSize(11), s.TextColor(colorDeleted), s.NoShrink(true))
												}
											}
										})
									})
								}
							})
						})
					})
				})
			})
		})
		ui.Show(func() bool { return a.pickerOpen.Get() && a.pickerOwner == nil }, func() {
			a.pickerPanel()
		})
		// Narrow-window project list card, same overlay
		type projectsPanelKey struct {
			open bool
			ver  int
		}
		ui.DynamicOn(func() projectsPanelKey {
			return projectsPanelKey{open: a.projectsOpen.Get(), ver: a.bundlesVer.Get()}
		}, func(k projectsPanelKey) {
			if k.open {
				a.projectsPanel()
			}
		})
	})
}

// confirmAction asks a destructive-action question; true when the
// user picked the (destructive) confirm button.
func confirmAction(a *App, message, okLabel string) bool {
	if a.confirmDialog != nil {
		return a.confirmDialog(message, okLabel)
	}
	res, err := mygo.Dialog.Message(mygo.MessageOptions{
		Type:               mygo.MessageWarning,
		Message:            message,
		Buttons:            []string{locales.DialogCancel(), okLabel},
		DestructiveButtons: []int{1},
	})
	return err == nil && res.Button == 1
}

// closeChoice is the answer to closing a modified tab.
type closeChoice int

const (
	closeCancel closeChoice = iota
	closeSave
	closeDiscard
)

func confirmClose(a *App, d *buffers.Doc) closeChoice {
	if a.closeDialog != nil {
		return a.closeDialog(d)
	}
	res, err := mygo.Dialog.Message(mygo.MessageOptions{
		Type:               mygo.MessageWarning,
		Message:            locales.DialogUnsavedChanges(d.DisplayPath()),
		Buttons:            []string{locales.DialogCancel(), locales.DialogSave(), locales.DialogDontSave()},
		DefaultButton:      int(closeCancel),
		CancelButton:       int(closeCancel),
		DestructiveButtons: []int{int(closeDiscard)},
	})
	if err != nil {
		return closeCancel
	}
	switch closeChoice(res.Button) {
	case closeSave, closeDiscard:
		return closeChoice(res.Button)
	}
	return closeCancel
}

// Save-conflict dialog button indexes: the production
const (
	saveConflictCancel    = 0
	saveConflictOverwrite = 1
	saveConflictReload    = 2
	saveConflictSaveAs    = 3
)

// askSaveConflict confirms a save whose on-disk file changed (or
// vanished) since the doc's snapshot. Native message dialog
func (a *App) askSaveConflict(message string) int {
	if a.saveConflictDialog != nil {
		return a.saveConflictDialog(message)
	}
	res, err := mygo.Dialog.Message(mygo.MessageOptions{
		Type:               mygo.MessageWarning,
		Message:            message,
		Buttons:            []string{locales.DialogCancel(), locales.DialogOverwrite(), locales.DialogReload(), locales.DialogSaveAs()},
		DefaultButton:      saveConflictCancel,
		CancelButton:       saveConflictCancel,
		DestructiveButtons: []int{saveConflictOverwrite},
	})
	if err != nil {
		return saveConflictCancel
	}
	return res.Button
}

// quitNeedsExtraConfirm is the pure quit-confirm decision: an extra
func quitNeedsExtraConfirm(confirmBeforeQuit bool, dirtyCount int) bool {
	return confirmBeforeQuit && dirtyCount == 0
}

// wireQuitConfirm registers the window-close veto once (from View
func (a *App) wireQuitConfirm() {
	if a.quitWired {
		return
	}
	a.quitWired = true
	if a.orchestrator != nil {
		for _, w := range mygo.Windows() {
			a.orchestrator.wireWindow(w, a)
		}
		return
	}
	for _, w := range mygo.Windows() {
		w.OnClose(a.handleWindowClose)
	}
}

func (a *App) handleWindowClose(e *mygo.CloseEvent) {
	if !a.confirmQuit() {
		e.PreventDefault()
	}
}

// dirtyDocs lists every modified open document across ALL bundles
func (a *App) dirtyDocs() []*buffers.Doc {
	var dirty []*buffers.Doc
	seen := map[*buffers.Doc]bool{}
	add := func(mgr *buffers.Manager) {
		if mgr == nil {
			return
		}
		for _, d := range mgr.Docs() {
			if seen[d] {
				continue
			}
			seen[d] = true
			if d.Buffer.Modified() {
				dirty = append(dirty, d)
			}
		}
	}
	add(a.bufs)
	for _, b := range a.bundles {
		if b == nil || b.destroyed {
			continue
		}
		add(b.bufs)
	}
	return dirty
}

// confirmQuit decides a window close: dirty documents ask Save / Don't
// Save / Cancel per document (falling back to the 2-way confirmDialog
// test seam when only that seam is installed). Any cancel or failed
// save aborts the quit.
func (a *App) confirmQuit() bool {
	dirty := a.dirtyDocs()
	if len(dirty) > 0 {
		for _, d := range dirty {
			if !a.confirmQuitDoc(d) {
				return false
			}
		}
		return true
	}
	if !quitNeedsExtraConfirm(a.settings.ConfirmBeforeQuit, 0) {
		return true
	}
	return a.confirmCloseRemote("Quit vsgo?", "Quit")
}

func (a *App) confirmQuitDoc(d *buffers.Doc) bool {
	if a.closeDialog == nil && a.confirmDialog != nil {
		return a.confirmDiscardDoc(d)
	}
	switch confirmClose(a, d) {
	case closeSave:
		return a.saveDirtyDocForQuit(d)
	case closeDiscard:
		return true
	default:
		return false
	}
}

func (a *App) saveDirtyDocForQuit(d *buffers.Doc) bool {
	if d == nil {
		return true
	}
	if a.bufs != nil {
		if cur, ok := a.bufs.Get(d.Rel); ok && cur == d {
			if !a.saveDoc(d) {
				return false
			}
			return !d.Buffer.Modified()
		}
	}
	for _, b := range a.bundles {
		if b == nil || b.destroyed || b.bufs == nil {
			continue
		}
		if cur, ok := b.bufs.Get(d.Rel); ok && cur == d {
			if d.Untitled() {
				a.activateBundleByKey(b.key)
				if !a.saveDoc(d) {
					return false
				}
				return !d.Buffer.Modified()
			}
			if err := b.bufs.Save(d); err != nil {
				a.toastError(err.Error())
				return false
			}
			return !d.Buffer.Modified()
		}
	}
	return !d.Buffer.Modified()
}

// confirmDiscardDoc is the two-way discard confirm for the quit
// path; it stays on the confirmDialog seam, unlike confirmClose.
func (a *App) confirmDiscardDoc(d *buffers.Doc) bool {
	return confirmAction(a, locales.DialogUnsavedChanges(d.DisplayPath()), "Close without saving")
}
