package app

import (
	"fmt"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"

	"vsgo/internal/buffers"
	"vsgo/internal/gitsvc"
	"vsgo/internal/lsp"
	"vsgo/internal/workspace"
)

var (
	fill        = s.Of(s.Width(s.Fill), s.Height(s.Fill))
	mutedText   = s.Of(s.FontSize(13), s.TextColor(colChromeMuted))
	sectionHead = s.Of(s.FontSize(11), s.TextColor(colChromeMuted), s.Padding(10, 12, 4))
	// The editor surface as an inset floating pane: 8px air on every
	// side over the frame, card radius clipped so the breadcrumb
	// strip and editor face follow the corners — left and right
	// corners alike, one card. Horizontal air comes from the main
	// column's side padding, NOT this pane's margins: with Fill
	// width, margins offset the box but don't shrink it, so the
	// right edge overflowed to the window edge (pixel-measured).
	editorPane = s.Of(s.Width(s.Fill), s.Height(s.Fill),
		s.MarginTop(4), s.MarginBottom(8), s.Radius(radiusCard),
		s.Overflow(s.Clip), s.Background(colEditorBG))
)

var (
	colorModified = s.RGB(0xd0, 0x8a, 0x2e) // orange-ish worktree changes
	colorAdded    = s.RGB(0x4b, 0xa3, 0x5f) // green staged/added
	colorUntrack  = s.RGB(0x8a, 0x8f, 0x98) // grey untracked
	colorDeleted  = s.RGB(0xc0, 0x39, 0x2b) // red deleted / conflicted
	colorRenamed  = s.RGB(0x4c, 0x7d, 0xa8) // blue renamed / copied
)

// View is the window's interface. It runs once when the window opens.
// Layout follows VS Code: activity bar | primary sidebar | editor area,
// with a full-width status bar at the bottom.
func (a *App) View() {
	c := ui.Current()
	a.post = c.Post
	a.toast = c.Toast
	a.viewCtx = c
	a.wireQuitConfirm()

	// Classic VS Code light/dark themes: follow the system unless the
	// user forced one (toggle at the activity bar's foot, or VSGO_THEME).
	a.applyTheme(c)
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
	// Persist the sidebar width as it is dragged (debounced inside).
	// The split's Limits already clamp drags; clamp again here so a
	// programmatic write outside the range persists (and reads back)
	// in range — the signal is pulled back to the clamped value.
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
	// Persist the bottom panel area height the same way (T-0048).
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
	// Auto-search: re-run a short pause after the query or the
	// include/exclude globs change.
	ui.Watch(func() string { return a.searchQuery.Get() }, func(q, prev string) {
		a.scheduleSearch()
	})
	ui.Watch(func() string { return a.searchInclude.Get() }, func(v, prev string) {
		a.scheduleSearch()
	})
	ui.Watch(func() string { return a.searchExclude.Get() }, func(v, prev string) {
		a.scheduleSearch()
	})
	// Picker choice: a changed query/mode/candidate set re-chooses
	// the first row. In files mode a leading ">", "@" or ":" switches
	// the picker to commands/symbols/line mode and is stripped from
	// the query (setting the query again re-fires this watch, which
	// then just resets).
	ui.Watch(func() string { return a.pickerQuery.Get() }, func(q, prev string) {
		if a.pickerMode.Peek() == "files" && q != "" {
			switch q[0] {
			case '>':
				a.pickerMode.Set("commands")
				a.pickerQuery.Set(q[1:])
				return
			case '@':
				a.pickerMode.Set("symbols")
				a.pickerQuery.Set(q[1:])
				a.loadSymbols()
				return
			case ':':
				a.pickerMode.Set("line")
				a.pickerQuery.Set(q[1:])
				return
			}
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
	// SSH panel opened: refresh the live ~/.ssh/config alias list
	// (sshpanel.go). Centralized here so every sshOpen.Set(true)
	// path (buttons, command toggle, reconnect) refreshes alike.
	ui.Watch(func() bool { return a.sshOpen.Get() }, func(open, prev bool) {
		if open {
			a.refreshSSHImportedHosts()
		}
	})
	// Narrow window (T-0030): fold the sidebar below 900px and
	// restore it at >=960px when the rule hid it. WatchFunc's equal
	// compares width bands, so apply runs on band crossings (and
	// once at registration, which is the startup-narrow edge) rather
	// than per pixel; writing sidebarVisible in apply is legal.
	winSize := c.Size()
	ui.WatchFunc(func() int { return int(winSize.Get().Width) }, func(w, prev int) {
		a.applyNarrowSidebar(w)
	}, func(x, y int) bool { return narrowBand(x) == narrowBand(y) })

	// Reopen last session's project unless one was handed to us.
	a.restoreLastProject()
	if a.pendingRoot != nil {
		t := a.pendingRoot
		a.pendingRoot = nil
		a.openProject(t)
	}
	if len(a.pendingFiles) > 0 {
		files := a.pendingFiles
		a.pendingFiles = nil
		a.openLaunchFiles(files)
	}

	// VS Code keybindings.
	ui.Shortcut(ui.Cmd, ui.KeyS, func() { a.SaveActive() })
	ui.Shortcut(ui.Cmd, ui.KeyP, func() { a.openFilesPicker() })
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyP, func() { a.openCommandsPicker() })
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyO, func() { a.OpenOutline() })
	ui.Shortcut(ui.Shift|ui.Alt, ui.KeyF, func() { a.FormatActive() })
	ui.Shortcut(ui.Shift, ui.KeyF12, func() {
		if d := a.activeDoc(); d != nil {
			a.findReferences(d, d.State.Cursor())
		}
	})
	ui.Shortcut(0, ui.KeyF2, func() { a.BeginRename() })
	ui.Shortcut(ui.Alt, ui.KeyLeft, func() { a.jumpBy(-1) })
	ui.Shortcut(ui.Alt, ui.KeyRight, func() { a.jumpBy(1) })
	// Activity views: Ctrl+Shift+E/F/G, search pops up focused.
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyE, func() { a.setActivity("explorer") })
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyF, func() { a.setActivity("search") })
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyG, func() { a.setActivity("git") })
	// Problems panel: Ctrl+Shift+M (distinct from the editor's
	// Ctrl+M bracket jump — the Shift makes them different chords).
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyM, func() { a.toggleProblems() })
	// Settings panel: Esc closes it wherever focus is — a focused
	// button consumes Escape before the card's OverlayShortcut, so
	// the panel needs this global binding as the reliable path.
	ui.Shortcut(0, ui.KeyEscape, func() {
		if a.settingsOpen.Peek() {
			a.closeSettings()
		}
	})
	// Window zoom: Ctrl+= / Ctrl+- / Ctrl+0 (VS Code), persisted.
	ui.Shortcut(ui.Cmd, ui.KeyEqual, func() { a.zoomBy(1) })
	ui.Shortcut(ui.Cmd, ui.KeyMinus, func() { a.zoomBy(-1) })
	ui.Shortcut(ui.Cmd, ui.Key0, func() { a.resetZoom() })
	ui.Shortcut(ui.Alt, ui.KeyZ, func() { a.toggleWordWrapSetting() })
	ui.Shortcut(0, ui.KeyEscape, func() {
		if a.mdPreview.Peek() {
			a.mdPreview.Set(false)
		}
	})
	// Settings panel: Ctrl+, (VS Code), an overlay over the editor.
	ui.Shortcut(ui.Cmd, ui.KeyComma, func() { a.toggleSettings() })
	// keybindings.json (VS Code format) on top of the defaults:
	// registered last, so its rows win a shared chord (commands.go).
	a.registerKeybindings()

	// Single-click activation for the Search and Source Control lists,
	// via their Select signals (same reliable channel as the tree):
	// VS Code opens the hit/diff on the first click, not the second.
	ui.Watch(func() string { return a.gitSel.Get() }, func(rel, prev string) {
		if rel == "" || rel == prev {
			return
		}
		a.loadFileHunks(rel)
		a.openDiff(rel)
	})
	// Branch panel choice (same Select channel as the SCM file lists:
	// clicking a row's text must still select the row).
	ui.Watch(func() string { return a.branchSel.Get() }, func(name, prev string) {
		if name == "" || name == prev {
			return
		}
		for _, b := range a.branches.Peek() {
			if b.Name == name {
				a.selectBranch(b)
				return
			}
		}
	})
	// A single click on a COMMITS row opens its `git show --stat` card
	// (the list's OnActivate needs a double click / Enter).
	ui.Watch(func() string { return a.commitSel.Get() }, func(hash, prev string) {
		if hash == "" || hash == prev {
			return
		}
		a.showCommitStat(hash)
	})
	// Problems list selection jumps to the diagnostic (same reliable
	// Select channel as search/git: row children swallow clicks).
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
	// Blame list selection jumps to the blamed line (same Select
	// channel as Problems).
	ui.Watch(func() string { return a.blameSel.Get() }, func(id, prev string) {
		if id == "" || id == prev {
			return
		}
		for _, bl := range a.blameLines.Peek() {
			if blameRowID(bl) == id {
				a.jumpToBlame(bl)
				return
			}
		}
	})
	ui.Watch(func() string { return a.searchSel.Get() }, func(id, prev string) {
		if id == "" || id == prev {
			return
		}
		for _, row := range a.searchRowsMemo.Peek() {
			if row.ID != id {
				continue
			}
			if row.Header {
				a.searchCollapsed[row.Rel] = !a.searchCollapsed[row.Rel]
				a.searchFoldVer.Update(func(v int) int { return v + 1 })
				return
			}
			pos := editor.Pos{Line: row.Line - 1, Col: 0}
			a.openPreviewRel(row.Rel, &pos)
			return
		}
	})

	// Tree selection drives file preview: a click (or arrow-key
	// move) onto a file previews it (transient tab); editing,
	// Enter/double-click pins it permanently. Folder toggle is
	// NOT here: a selection watch fires only when the choice
	// changes, so re-clicking the already-selected folder would
	// never collapse it (T-0054). The toggle lives on the row
	// element's OnClick in fileTree, which the framework runs on
	// every row click, selected or not.
	ui.Watch(func() string { return a.treeSel.Get() }, func(rel, prev string) {
		if rel == "" || rel == prev || a.proj == nil || a.revealGuard {
			return
		}
		if n, ok := a.proj.Find(rel); ok && !n.IsDir {
			a.openPreviewRel(rel, nil)
		}
	})

	// The root takes the frame color: it is what shows in the 8px air
	// around every floating card (rail, sidebar, editor, status bar).
	ui.Column().Style(fill, s.Background(colFrameBG), s.Cursor(s.CursorDefault)).Children(func() {
		a.titleBar(c)
		ui.Row().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			a.activityBar()
			ui.Show(func() bool { return a.sidebarVisible.Get() }, func() {
				ui.Split(a.sidebarW, func() {
					a.sidebar()
				}, func() {
					a.mainArea()
				}).Gap(0).Limits(ui.SplitLimits{FirstMin: sidebarMinWidth, FirstMax: sidebarMaxWidth}).Reset(sidebarDefaultWidth).Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill))
			}, func() {
				// Sidebar folded away (settings panel toggle): the
				// editor area takes the row, activity bar stays.
				ui.Row().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
					a.mainArea()
				})
			})
		})
		// Status card inset by wrapper padding, not its own margins:
		// Fill-width rows show the same margin-overflow-to-edge bug
		// as the editor pane did (pixel-measured at the right edge).
		ui.Column().Style(s.Padding(0, 8, 8, 8)).Children(func() {
			a.statusBar()
		})
		// Settings (Ctrl+,) is mounted at the root so its absolute
		// overlay centers on the whole window, not just the editor
		// pane it used to overlay from inside mainArea.
		ui.Show(func() bool { return a.settingsOpen.Get() }, func() {
			a.settingsPanel()
		})
	})
}

// activityBar is the narrow icon strip on the far left (classic
// VS Code: a dark 48px bar in both themes, line icons, the theme
// toggle at its foot where VS Code keeps its gear) — as a floating
// card like the sidebar, editor pane and status bar: 8px air on
// the frame, buttons inset as rounded pills inside it.
func (a *App) activityBar() {
	// Card-in-frame via padding (not margins): with margins on the
	// stretched row child, this card's bottom corners painted square
	// with a spike artifact. The frame is the outer padding; the
	// pill buttons inset by the inner padding paint nothing outside.
	ui.Column().Style(s.Height(s.Fill), s.Padding(8)).Children(func() {
		ui.Column().Style(s.Width(48), s.Height(s.Fill), s.Background(colActivityBG),
			s.Radius(radiusCard), s.Padding(8, 4, 8, 4), s.Align(s.Center), s.Gap(4)).Children(func() {
			a.activityButton("explorer", iconFiles, "Explorer")
			a.activityButton("search", iconSearch, "Search")
			a.activityButton("git", iconBranch, "Source Control")
			ui.Box().Style(s.Grow(1))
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
	// Inset pill button: the active view is a soft white-wash fill.
	// (The old 2px edge bar was sliced by the card's rounded corner
	// into a detached white tick — user-reported as weird.)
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
		// Checked merges over Hover: hovering the active pill must
		// keep its fill, not dim to the inactive hover tint (T-0043).
		s.Checked(s.Background(s.RGBA(255, 255, 255, 0.14))),
	)
	el.Children(func() {
		ui.ZStack().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Icon(icon).Style(s.Width(24), s.Height(24), s.TextColor(ink))
			// Source Control is the only rail view with a count badge
			// (VS Code's SCM badge); Explorer and Search stay plain.
			if id == "git" {
				ui.Show(func() bool { return gitChangeCount(a.gitStatus.Get()) > 0 }, func() {
					ui.Text(func() string { return badgeCount(gitChangeCount(a.gitStatus.Get())) }).Style(
						s.MinWidth(14), s.Height(14), s.Padding(0, 3), s.Radius(7),
						s.Background(s.Hex("#4c7da8")), s.TextColor(s.Hex("#ffffff")),
						s.FontSize(9), s.TextAlign(s.Center), s.SingleLine(true),
						s.JustifySelf(s.End), s.AlignSelf(s.End), s.Margin(2),
					)
				})
			}
		})
	})
	el.Checked(active)
	el.Label(label).Tooltip(label).OnClick(func() { a.setActivity(id) })
}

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
				titleBarButton(iconTerminal, func() string { return "Commands" }, "Command Palette (Ctrl+Shift+P)", func() { a.openCommandsPicker() })
				titleBarButton(iconSliders, func() string { return "Settings" }, "Settings (Ctrl+,)", func() { a.openSettings() })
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

func (a *App) sidebar() {
	// The sidebar as a floating card: 8px air top and bottom over
	// the frame (the rail's right margin and the editor pane's left
	// margin provide the side gaps), card radius clipped. Still no
	// divider lines: background steps alone separate the cards.
	ui.Column().Style(fill, s.Background(colSidebarBG), s.MarginY(8), s.Radius(radiusCard), s.Overflow(s.Clip)).Children(func() {
		ui.Show(func() bool { return !a.hasProject.Get() }, func() {
			ui.Text("No project open.").Style(s.Padding(12))
			ui.Text("Use “Open Folder…” in the title bar.").Style(mutedText, s.Padding(0, 12))
		}, func() {
			ui.Dynamic(func() {
				switch a.activity.Get() {
				case "search":
					a.searchView()
				case "git":
					a.gitView()
				default:
					a.explorerView()
				}
			})
		})
	})
}

func (a *App) explorerView() {
	// The whole Explorer column is the hover group (T-0033, the
	// Mayoi sidebar shape): its actions show while the pointer is
	// anywhere over the Explorer or the tree holds the focus, on
	// the project row inside it (GroupHover/GroupFocusWithin
	// opacity below — the framework's row-actions pattern, no
	// binding runs on hover).
	ui.Column().Group().Style(fill).Children(func() {
		ui.Text("EXPLORER").Style(sectionHead)
		ui.Row().Style(s.Padding(2, 12, 6), s.Gap(4), s.Align(s.Center)).Children(func() {
			// The whole project row (chevron + name)
			// collapses/expands the subtree — clicking the name
			// toggles too, not only the small chevron button
			// (user request 2026-12-10); the tree has no "." root
			// row of its own, so the header owns that state. The
			// hover icon bar below stays a sibling so its buttons
			// never trigger the toggle.
			toggle := ui.Button("").Style(
				s.Grow(1), s.MinWidth(0), s.Height(24), s.Padding(0, 4), s.Radius(radiusControl), s.BorderWidth(0),
				s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
				s.Cursor(s.CursorPointer), s.Justify(s.Start), s.Align(s.Center),
			)
			toggle.Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
					ui.Text(func() string {
						if a.treeRootOpen.Get() {
							return "▾"
						}
						return "▸"
					}).Style(s.FontSize(11), s.TextColor(colChromeMuted), s.NoShrink(true))
					ui.Text(func() string {
						if p := a.projectName.Get(); p != "" {
							return filepath.Base(p)
						}
						return ""
					}).Style(s.FontWeight(s.Bold), s.FontSize(13), s.TextColor(colChromeText), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
				})
			})
			toggle.Label("Toggle Project Folders").Tooltip("Collapse or expand the project").
				OnClick(func() {
					a.treeRootOpen.Set(!a.treeRootOpen.Peek())
					a.saveSessionSoon()
				})
			// (The project name rides inside the toggle button.)
			// Hover icon bar (T-0033): New File / New Folder /
			// Refresh / Collapse All on the project row, shown
			// while the Explorer group is hovered or holds the
			// focus (the tree included). The bar keeps its room
			// while invisible (opacity, the framework pattern),
			// and never shrinks: at narrow widths the project
			// name above truncates instead. Reveal is not here:
			// it stays on its command (workbench.action.
			// revealInExplorer, commands.go), reached from the
			// command palette. Backgrounds alone separate the
			// buttons from the row — no borders, as everywhere.
			ui.Row().Style(s.Gap(2), s.Align(s.Center), s.NoShrink(true),
				s.Opacity(0),
				s.GroupHover(s.Opacity(1)),
				s.GroupFocusWithin(s.Opacity(1))).Children(func() {
				a.explorerIconAction(iconFilePlus, "New File in the selected folder", func() { a.promptNewFile(a.treeTargetDir()) })
				a.explorerIconAction(iconFolderPlus, "New Folder in the selected folder", func() { a.promptNewFolder(a.treeTargetDir()) })
				a.explorerIconAction(iconRefresh, "Refresh Explorer (re-read the tree and git status)", a.refreshExplorer)
				a.explorerIconAction(iconCollapseAll, "Collapse All Folders", a.collapseTree)
			})
		})
		a.fileTree()
	})
}

// explorerIconAction is one flat icon-only Explorer header button
// (T-0033): 22px, no border, hover background only, the full
// sentence as label and tooltip so assistive tech and tests find
// it by words, not by glyph.
func (a *App) explorerIconAction(icon *ui.SVG, tip string, onClick func()) {
	el := ui.Button("").Style(
		s.Width(22), s.Height(22), s.Padding(0), s.Radius(radiusControl), s.BorderWidth(0),
		s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
		s.Cursor(s.CursorPointer), s.Justify(s.Center), s.Align(s.Center), s.NoShrink(true),
	)
	el.Children(func() {
		ui.Icon(icon).Style(s.Width(16), s.Height(16), s.TextColor(colChromeMuted))
	})
	el.Label(tip).Tooltip(tip).OnClick(onClick)
}

func (a *App) fileTree() {
	roots := func() []workspace.Node {
		a.rootsVersion.Get()
		if a.proj == nil || !a.treeRootOpen.Get() {
			return nil
		}
		return a.proj.Roots()
	}
	tree := ui.Tree(roots,
		func(n workspace.Node) string { return n.Rel },
		func(n workspace.Node) []workspace.Node {
			if !n.IsDir {
				return nil
			}
			return a.proj.Children(n.Rel)
		},
		func(n workspace.Node, r ui.TreeRow) {
			// The menu hangs on a full-width row container (not the
			// text): a right-click anywhere in the row — not just on
			// the glyphs — must find it.
			row := ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center))
			row.ContextMenu(func(m *ui.Menu) { a.fileContextMenu(m, n) })
			row.Tooltip(n.Rel)
			if n.IsDir {
				// Whole-row toggle (T-0054): a press anywhere in
				// the row lands on the list's row node (the
				// innermost clickable ancestor): its press
				// chooses the row, its release runs this OnClick
				// — exactly one toggle per click, including
				// re-clicks of the already-selected folder. The
				// chevron never reaches here: the framework's
				// arrow box is innermost there and toggles by
				// itself, so chevron clicks toggle exactly once
				// too, and do not change the selection.
				r.Element().OnClick(func() {
					a.treeOpen.Toggle(n.Rel)
					a.syncWatches() // watch the newly expanded dir (no-op remote)
					a.saveSessionSoon()
				})
			}
			row.Children(func() {
				if n.IsDir {
					a.folderIcon(n.Rel)
				} else {
					a.fileIcon(n.Name)
				}
				ui.Text(n.Name).Style(s.FontSize(13), s.TextColor(func() s.Color {
					// Ignored paths (.gitignore) recede to the muted
					// ink; changed files keep their git color.
					if a.ignoredAt(n.Rel) {
						return colChromeMuted
					}
					return a.gitColor(n.Rel)
				}))
				if n.IsDir {
					// A dot marks a folder with changes beneath it
					// (gitColor already tinted the name; the dot adds
					// the state for the eye, VS Code's badge).
					ui.Show(func() bool { return a.dirDirty(n.Rel) }, func() {
						ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(colorModified))
					})
				} else {
					// Same letter mapping as the SCM lists.
					ui.Show(func() bool { return a.gitFileBadge(n.Rel) != "" }, func() {
						ui.Text(func() string { return a.gitFileBadge(n.Rel) }).Style(
							s.FontSize(11), s.FontWeight(s.Bold), s.Padding(0, 2),
							s.TextColor(func() s.Color { return a.gitFileBadgeColor(n.Rel) }),
						)
					})
				}
			})
		})
	// Explorer rhythm: 26px rows, 14px per indent level — airier
	// than the classic 22/12 (user call: more space between files;
	// the 16px type icons need the headroom to not crowd the text).
	// Rows sit inset from the sidebar edges (padding) and the chosen
	// row fills in quiet slate, not the accent blue. (SelectionColor
	// first, as a statement: it returns the base list element, which
	// would drop the tree's own chainable methods.)
	tree.SelectionColor(colSelection)
	a.treeEl = tree
	tree.Style(s.Grow(1), s.Width(s.Fill), s.Padding(2, 6), s.Cursor(s.CursorPointer)).
		Indent(14).
		RowHeight(26).
		Select(a.treeSel).
		Expanded(a.treeOpen).
		RowLabel(func(n workspace.Node) string { return n.Name }).
		OnActivate(func(n workspace.Node) {
			if !n.IsDir {
				a.openRel(n.Rel, nil, false)
			}
		})
}

// searchView is the VS Code Search panel: query box + result list.
func (a *App) searchView() {
	ui.Column().Style(fill, s.Padding(8), s.Gap(8)).Children(func() {
		ui.Text("SEARCH").Style(sectionHead)
		q := ui.SearchField(a.searchQuery)
		q.Ref(&a.searchInputEl)
		q.OnSubmit(func() { a.RunSearch() })
		// Down moves into the results (first match), Up to the last;
		// the list then owns the arrows, Enter and Esc.
		q.OnKey(func(k ui.KeyEvent) bool {
			switch {
			case k.Mods != 0:
			case k.Key == ui.KeyDown:
				a.focusSearchResults(false)
				return true
			case k.Key == ui.KeyUp:
				a.focusSearchResults(true)
				return true
			}
			return false
		})
		q.Style(s.Width(s.Fill), s.Height(28), s.Radius(radiusControl), s.BorderWidth(0), s.Background(colInputBG))
		if a.searchFocus {
			a.searchFocus = false
			q.Focus()
		}
		// Options row (classic VS Code toggles) + state.
		ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
			a.searchToggle("Aa", a.searchMatchCase, "Match Case")
			a.searchToggle("ab", a.searchWord, "Whole Word")
			a.searchToggle(".*", a.searchRegex, "Regex (search: rg/PCRE, replace: RE2; $1/${name} expand)")
			ui.Text(func() string {
				if a.searchRunning.Get() {
					return "Searching…"
				}
				hits := a.searchResults.Get()
				if len(hits) == 0 {
					if a.searchRan.Get() {
						return "No results found"
					}
					return ""
				}
				files := map[string]bool{}
				for _, h := range hits {
					files[h.Rel] = true
				}
				n := fmt.Sprint(len(hits))
				if a.searchCapped.Get() {
					n += "+"
				}
				if len(files) == 1 {
					return fmt.Sprintf("%s results in 1 file", n)
				}
				return fmt.Sprintf("%s results in %d files", n, len(files))
			}).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
		})
		// Include/exclude globs (rg -g semantics, comma-separated).
		ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
			inc := ui.TextInput(a.searchInclude)
			inc.Placeholder("files to include")
			inc.OnSubmit(func() { a.RunSearch() })
			inc.Style(s.Grow(1), s.MinWidth(0), s.Height(24), s.Radius(radiusControl), s.BorderWidth(0), s.Background(colInputBG))
			exc := ui.TextInput(a.searchExclude)
			exc.Placeholder("files to exclude")
			exc.OnSubmit(func() { a.RunSearch() })
			exc.Style(s.Grow(1), s.MinWidth(0), s.Height(24), s.Radius(radiusControl), s.BorderWidth(0), s.Background(colInputBG))
		})
		// Replace row (literal, or regex with $1/${name} expansion).
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			rep := ui.TextInput(a.replaceQuery)
			rep.Placeholder("Replace…")
			rep.Style(s.Grow(1), s.MinWidth(0), s.Height(26), s.Radius(radiusControl), s.BorderWidth(0), s.Background(colInputBG))
			rep.OnSubmit(func() { a.ReplaceAllInSearch() })
			ui.Button("Replace All").Style(styleBoxButton, s.Height(26)).Tooltip("Replace all matches; regex mode uses RE2 syntax and expands $1/${name}").OnClick(func() { a.ReplaceAllInSearch() })
		})
		list := ui.List(a.searchRowsMemo,
			func(row searchRow) string { return row.ID },
			func(row searchRow, r ui.ListRow) {
				if row.Header {
					ui.Row().Style(s.Gap(6), s.Padding(0, 8), s.Align(s.Center)).Children(func() {
						if a.searchCollapsed[row.Rel] {
							ui.Box().Style(s.Width(14), s.Height(14))
						} else {
							ui.Icon(iconChevronDown).Style(s.Width(14), s.Height(14), s.TextColor(colChromeMuted))
						}
						ui.Text(filepath.Base(row.Rel)).Style(s.FontWeight(s.Bold), s.FontSize(13), s.TextColor(colChromeText), s.SingleLine(true))
						if dir := filepath.Dir(filepath.FromSlash(row.Rel)); dir != "." {
							ui.Text(filepath.ToSlash(dir)).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
						}
						ui.Text(fmt.Sprint(row.Count)).Style(s.FontSize(11), s.TextColor(colChromeMuted))
						// Unsaved-buffer marker: this group's matches came
						// from the editor's memory, not the file on disk.
						if row.Dirty {
							ui.Text("•").Style(s.FontSize(11), s.TextColor(colChromeMuted)).
								Tooltip("Unsaved buffer: matches from editor memory")
						}
					})
					return
				}
				ui.Row().Style(s.Gap(6), s.Padding(0, 8, 0, 28)).Children(func() {
					ui.Text(fmt.Sprint(row.Line)).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true))
					if pre, hit, post := splitHighlight(row.Text, row.Col, row.Len); hit != "" {
						if pre != "" {
							ui.Text(pre).Style(s.FontSize(13), s.TextColor(colChromeText), s.SingleLine(true))
						}
						ui.Text(hit).Style(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(s.Palette.Accent), s.SingleLine(true))
						if post != "" {
							ui.Text(post).Style(s.FontSize(13), s.TextColor(colChromeText), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
						}
					} else {
						ui.Text(row.Text).Style(s.FontSize(13), s.TextColor(colChromeText), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
					}
				})
			})
		list.Style(s.Grow(1), s.Width(s.Fill), s.Cursor(s.CursorPointer)).
			Select(a.searchSel).
			SelectionColor(colSelection).
			RowHeight(22).
			RowLabel(func(row searchRow) string { return row.Rel }).
			OnActivate(func(row searchRow) { a.activateSearchRow(row) })
		a.searchListEl = list.Element
		list.OnKey(func(k ui.KeyEvent) bool {
			if k.Key == ui.KeyEscape && k.Mods == 0 {
				a.focusSearchQuery()
				return true
			}
			return false
		})
		ui.Show(func() bool {
			return a.searchCapped.Get()
		}, func() {
			ui.Text(fmt.Sprintf("Showing the first %d matches. Narrow the search or add include/exclude filters.", searchMaxHits)).
				Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true))
		})
		ui.Show(func() bool {
			return a.searchQuery.Get() == "" && !a.searchRan.Get()
		}, func() {
			ui.Text("Type to search the project. Results appear as you type.").Style(mutedText, s.Padding(0, 4))
		})
	})
}

// activateSearchRow opens one result row (or folds a file group).
func (a *App) activateSearchRow(row searchRow) {
	if row.Header {
		a.searchCollapsed[row.Rel] = !a.searchCollapsed[row.Rel]
		a.searchFoldVer.Update(func(v int) int { return v + 1 })
		return
	}
	pos := editor.Pos{Line: row.Line - 1, Col: 0}
	a.openRel(row.Rel, &pos, false)
}

// focusSearchResults moves the selection to the first (last=false) or
// last match row — headers are skipped — and gives the results list
// the keyboard focus. No matches leaves the focus where it is.
func (a *App) focusSearchResults(last bool) {
	rows := a.searchRowsMemo.Peek()
	idx := -1
	for i := range rows {
		j := i
		if last {
			j = len(rows) - 1 - i
		}
		if !rows[j].Header {
			idx = j
			break
		}
	}
	if idx < 0 {
		return
	}
	a.searchSel.Set(rows[idx].ID)
	if a.searchListEl.Valid() {
		a.searchListEl.Focus()
	}
}

// focusSearchQuery returns the keyboard to the search input (Esc in
// the results list).
func (a *App) focusSearchQuery() {
	if a.searchInputEl.Valid() {
		a.searchInputEl.Focus()
	}
}

// stateHoverColor is the hover fill for a build-time-selected row
// (the settings rail's selected category, T-0043): an
// unconditional chrome hover would paint the selected row the same
// grey an unselected row shows on hover. Signal-driven toggles
// use s.Checked instead (state attributes are constants and a
// plain signal read here would be untracked); this helper serves
// the plain-bool case.
func stateHoverColor(on bool, onHover s.Color) s.Color {
	if on {
		return onHover
	}
	return colChromeHover
}

// searchToggle is one Aa/ab/.* option toggle button; active shows
// the accent, and toggling re-runs the search.
func (a *App) searchToggle(label string, sig *ui.Signal[bool], tip string) ui.Element {
	return ui.Button(label).Style(
		s.Height(24), s.Width(32), s.Padding(0), s.Radius(radiusControl), s.BorderWidth(0), s.FontSize(12), s.Cursor(s.CursorPointer),
		s.Background(func() s.Color {
			if sig.Get() {
				return s.Palette.Accent
			}
			return s.Transparent
		}),
		s.TextColor(func() s.Color {
			if sig.Get() {
				return s.Palette.AccentText
			}
			return colChromeMuted
		}),
		s.Hover(s.Background(colChromeHover)),
		// Checked merges over Hover, so hovering an ON toggle
		// keeps the accent instead of greying to the OFF hover
		// shade (T-0043).
		s.Checked(s.Background(s.Palette.Accent)),
	).Checked(func() bool { return sig.Get() }).Tooltip(tip).OnClick(func() {
		sig.Set(!sig.Peek())
		a.scheduleSearch()
	})
}

// gitView is the classic VS Code Source Control panel: branch row with
// fetch/pull/push, commit box, Staged / Changes / Untracked groups,
// actions for the selected file, and the COMMITS history.
func (a *App) gitView() {
	// Group predicates. Ignored paths never reach st.Files (gitsvc
	// keeps them in st.Ignored), so they cannot appear here.
	stagedOf := func() []string {
		st := a.gitStatus.Get()
		if st == nil || st.NotRepo {
			return nil
		}
		var out []string
		for p, f := range st.Files {
			if !f.Untracked && !f.Conflict && f.Staged != ' ' && f.Staged != '.' {
				out = append(out, p)
			}
		}
		sort.Strings(out)
		return out
	}
	conflictsOf := func() []string {
		st := a.gitStatus.Get()
		if st == nil || st.NotRepo {
			return nil
		}
		var out []string
		for p, f := range st.Files {
			if f.Conflict {
				out = append(out, p)
			}
		}
		sort.Strings(out)
		return out
	}
	changesOf := func() []string {
		st := a.gitStatus.Get()
		if st == nil || st.NotRepo {
			return nil
		}
		var out []string
		for p, f := range st.Files {
			// Untracked gets its own group; conflicts have their
			// own group above (priority: conflict > staged/worktree),
			// so a conflicted file is never double-counted here.
			if !f.Conflict && !f.Untracked && f.Worktree != ' ' && f.Worktree != '.' {
				out = append(out, p)
			}
		}
		sort.Strings(out)
		return out
	}
	untrackedOf := func() []string {
		st := a.gitStatus.Get()
		if st == nil || st.NotRepo {
			return nil
		}
		var out []string
		for p, f := range st.Files {
			if f.Untracked {
				out = append(out, p)
			}
		}
		sort.Strings(out)
		return out
	}

	ui.Column().Style(fill, s.Padding(8), s.Gap(8)).Children(func() {
		ui.Text("SOURCE CONTROL").Style(sectionHead)
		// Branch row: clickable name (branch panel) + ahead/behind. A
		// second row carries the sync actions, so a long branch name
		// truncates instead of pushing them off the sidebar.
		ui.Row().Style(s.Gap(4), s.Align(s.Center), s.Padding(0, 4)).Children(func() {
			ui.Icon(iconBranch).Style(s.Width(16), s.Height(16), s.TextColor(colChromeText))
			ui.Button(func() string {
				st := a.gitStatus.Get()
				if st == nil || st.NotRepo {
					return "Not a git repository"
				}
				return st.Branch
			}).Style(
				s.Grow(1), s.MinWidth(0), s.Height(22), s.Padding(0, 4), s.Radius(radiusControl), s.BorderWidth(0),
				s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
				s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(colChromeText),
				s.Justify(s.Start), s.SingleLine(true), s.Cursor(s.CursorPointer),
			).Tooltip("Switch branch…").
				Disabled(func() bool { return a.gitBusy.Get() != "" }).
				OnClick(func() { a.toggleBranchPanel() })
			ui.Text(func() string {
				st := a.gitStatus.Get()
				if st == nil || st.NotRepo || (st.Ahead == 0 && st.Behind == 0) {
					return ""
				}
				ab := ""
				if st.Ahead > 0 {
					ab += fmt.Sprintf("↑%d", st.Ahead)
				}
				if st.Behind > 0 {
					if ab != "" {
						ab += " "
					}
					ab += fmt.Sprintf("↓%d", st.Behind)
				}
				return ab
			}).Style(s.FontSize(11), s.TextColor(colChromeMuted), s.NoShrink(true))
		})
		ui.Row().Style(s.Gap(4), s.Align(s.Center), s.Padding(0, 4)).Children(func() {
			ui.Text(func() string {
				if b := a.gitBusy.Get(); b != "" {
					return b + "…"
				}
				return ""
			}).Style(s.Grow(1), s.MinWidth(0), s.FontSize(11), s.TextColor(colChromeMuted), s.SingleLine(true))
			a.scmAction("Fetch", "Fetch from all remotes", a.gitFetch)
			a.scmAction("Pull", "Pull (fast-forward only) from the upstream", a.gitPull)
			a.scmAction("Push", "Push the current branch to its upstream", a.gitPush)
		})
		ui.Show(func() bool { return a.branchPanel.Get() }, func() { a.branchList() })
		// Commit box (classic position, under the branch).
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			msg := ui.TextInput(a.commitMsg)
			msg.Placeholder("Message for staged changes")
			msg.Style(s.Grow(1), s.MinWidth(0), s.Height(26), s.Radius(radiusControl), s.BorderWidth(0), s.Background(colInputBG))
			msg.OnSubmit(func() { a.gitCommitMessage() })
			ui.Button("Commit").Style(styleBoxButton, s.Height(26)).OnClick(func() { a.gitCommitMessage() })
		})
		// The change groups and history scroll together: with three
		// groups plus COMMITS a tall repository overflows the sidebar,
		// while the commit box and actions stay put.
		ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
				ui.Show(func() bool { return len(conflictsOf()) > 0 }, func() {
					ui.Text(func() string {
						return fmt.Sprintf("Merge Conflicts (%d)", len(conflictsOf()))
					}).Style(s.FontWeight(s.Bold), s.FontSize(13), s.TextColor(colorDeleted), s.Padding(4, 4, 0))
					a.gitChangeList(conflictsOf, "conflicts", 132)
				})
				ui.Show(func() bool { return len(stagedOf()) > 0 }, func() {
					ui.Text(func() string {
						return fmt.Sprintf("Staged Changes (%d)", len(stagedOf()))
					}).Style(s.FontWeight(s.Bold), s.FontSize(13), s.TextColor(colChromeText), s.Padding(4, 4, 0))
					a.gitChangeList(stagedOf, "staged", 132)
				})
				ui.Text(func() string {
					return fmt.Sprintf("Changes (%d)", len(changesOf()))
				}).Style(s.FontWeight(s.Bold), s.FontSize(13), s.TextColor(colChromeText), s.Padding(4, 4, 0))
				a.gitChangeList(changesOf, "changes", 176)
				ui.Show(func() bool { return len(untrackedOf()) > 0 }, func() {
					ui.Text(func() string {
						return fmt.Sprintf("Untracked (%d)", len(untrackedOf()))
					}).Style(s.FontWeight(s.Bold), s.FontSize(13), s.TextColor(colChromeText), s.Padding(4, 4, 0))
					a.gitChangeList(untrackedOf, "untracked", 132)
				})
				ui.Show(func() bool {
					st := a.gitStatus.Get()
					return st != nil && !st.NotRepo && len(st.Files) == 0
				}, func() {
					ui.Text("No changes detected.").Style(mutedText, s.Padding(0, 4))
				})
				ui.Text("COMMITS").Style(s.FontSize(11), s.TextColor(colChromeMuted), s.Padding(8, 4, 2))
				a.gitCommitList()
			})
		})
		// Selected-file extras. Stage/Unstage/Discard live on the
		// file rows themselves (gitChangeList row actions, the
		// VS Code shape — the action sits on the file it acts
		// on); Blame stays here next to the selection label.
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Text(func() string {
				if rel := a.gitSel.Get(); rel != "" {
					return rel
				}
				return "No file selected"
			}).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
			ui.Button("Blame").Style(styleBoxButton, s.Height(24)).
				Tooltip("Blame the selected file (committed version)").Disabled(func() bool { return a.gitSel.Get() == "" }).
				OnClick(func() { a.blameFile(a.gitSel.Peek()) })
		})
		// Hunks of the selected file (unstaged only; untracked and
		// conflicted files never reach here — see loadFileHunks).
		ui.Show(func() bool { return len(a.fileHunks.Get()) > 0 }, func() {
			ui.Column().Style(s.Gap(2), s.Padding(0, 4)).Children(func() {
				ui.Text(func() string {
					return fmt.Sprintf("Hunks (%d)", len(a.fileHunks.Get()))
				}).Style(s.FontWeight(s.Bold), s.FontSize(12), s.TextColor(colChromeText), s.Padding(2, 0, 0))
				ui.Dynamic(func() {
					for _, h := range a.fileHunks.Get() {
						h := h
						ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
							ui.Text(fmt.Sprintf("%s  -%d,%d → +%d,%d", truncRunes(h.Header, 26), h.OldStart, h.OldLines, h.NewStart, h.NewLines)).
								Style(s.FontSize(11), s.TextColor(colChromeMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
							a.scmAction("Stage Hunk", "Stage this hunk only", func() { a.gitStageHunk(h) })
							a.scmAction("Revert Hunk", "Discard this hunk from the worktree", func() { a.gitRevertHunk(h) })
						})
					}
				})
			})
		})
		ui.Text("Click files for diffs · commits for stats.").Style(mutedText)
	})
}

// blamePanel is the VS Code-style bottom panel for git blame: header
// with a close button over one "Ln n  author  date  summary" row per
// committed line. A dirty file gets the muted committed-version note
// first; a failed fetch shows its error text as a row.
func (a *App) blamePanel() {
	ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.Background(colSidebarBG),
		s.Radius(radiusCard), s.Overflow(s.Clip)).Children(func() {
		ui.Row().Style(s.Height(28), s.Padding(0, 4, 0, 12), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text("BLAME").Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(colChromeText))
			ui.Text(func() string { return a.blameRel.Get() }).Style(s.FontSize(11), s.TextColor(colChromeMuted), s.SingleLine(true))
			ui.Box().Style(s.Grow(1))
			ui.Button("×").Style(s.Width(22), s.Height(22), s.Padding(0), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
				s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
				s.FontSize(13), s.TextColor(colChromeMuted)).FocusRing(false).
				Tooltip("Close Blame").
				OnClick(func() { a.showBlame.Set(false) })
		})
		ui.Show(func() bool { return a.blameDirty.Get() }, func() {
			ui.Text("Blame based on committed version").Style(mutedText, s.Padding(6, 12, 0))
		})
		ui.Show(func() bool { return a.blameErr.Get() != "" }, func() {
			ui.Text(func() string { return a.blameErr.Get() }).Style(s.FontSize(12), s.TextColor(colError), s.SingleLine(true), s.Padding(6, 12))
		})
		ui.Show(func() bool {
			return a.blameErr.Get() == "" && len(a.blameLines.Get()) == 0
		}, func() {
			ui.Text("No blame information").Style(mutedText, s.Padding(6, 12))
		})
		list := ui.List(a.blameLines,
			blameRowID,
			func(bl gitsvc.BlameLine, r ui.ListRow) {
				ui.Row().Style(s.Gap(8), s.Padding(0, 8), s.Align(s.Center)).Children(func() {
					ui.Text(fmt.Sprintf("Ln %d", bl.Line)).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true))
					ui.Text(bl.Author).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true))
					ui.Text(bl.Time.Format("2006-01-02")).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true))
					ui.Text(bl.Summary).Style(s.FontSize(13), s.TextColor(colChromeText), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
				})
			})
		list.Style(s.Grow(1), s.Width(s.Fill), s.Cursor(s.CursorPointer)).
			Select(a.blameSel).
			SelectionColor(colSelection).
			RowHeight(22).
			RowLabel(func(bl gitsvc.BlameLine) string {
				return fmt.Sprintf("Ln %d  %s  %s  %s", bl.Line, bl.Author, bl.Time.Format("2006-01-02"), bl.Summary)
			})
	})
}

// scmAction is a compact flat button in the SCM branch row; while a
// git operation runs every one of them is disabled.
func (a *App) scmAction(label, tip string, onClick func()) {
	ui.Button(label).Style(
		s.Height(20), s.Padding(0, 5), s.Radius(radiusControl), s.BorderWidth(0),
		s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
		s.FontSize(11), s.TextColor(colChromeMuted), s.Cursor(s.CursorPointer),
	).Tooltip(tip).
		Disabled(func() bool { return a.gitBusy.Get() != "" }).
		OnClick(onClick)
}

// scmRowAction is a compact per-row SCM button (+ stage, -
// unstage, discard): the verb sits on the file it acts on, with
// the full sentence as label/tooltip (assistive tech and tests
// find it by words, not glyph). Disabled while a git operation
// runs, like scmAction.
func (a *App) scmRowAction(glyph, tip string, onClick func()) {
	ui.Button(glyph).Style(
		s.Width(20), s.Height(18), s.Padding(0), s.Radius(radiusControl), s.BorderWidth(0),
		s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
		s.FontSize(12), s.TextColor(colChromeMuted), s.Cursor(s.CursorPointer), s.NoShrink(true),
	).Label(tip).Tooltip(tip).FocusRing(false).
		Disabled(func() bool { return a.gitBusy.Get() != "" }).
		OnClick(onClick)
}

// gitChangeList is one SCM group list (group: staged, changes,
// untracked or conflicts). Rows lead with the status letter badge
// (see statusBadge for the gitsvc code mapping), then the
// basename in its git color and the directory muted, so a long
// path can never push the filename out of view; the tooltip has
// the full path. Rows also carry their own actions (stage /
// unstage / discard by group; conflicts get none — they resolve
// in the editor).
func (a *App) gitChangeList(items func() []string, group string, cap int) {
	staged := group == "staged"
	list := ui.List(items,
		func(rel string) string { return rel },
		func(rel string, r ui.ListRow) {
			row := ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Padding(0, 8), s.Align(s.Center))
			row.Tooltip(rel)
			row.Children(func() {
				ui.Text(func() string {
					letter, _ := statusBadge(a.fileStatus(rel), staged)
					return letter
				}).Style(s.Width(20), s.FontSize(11), s.FontWeight(s.Bold),
					s.TextAlign(s.Center),
					s.TextColor(func() s.Color {
						_, ink := statusBadge(a.fileStatus(rel), staged)
						return ink
					}))
				ui.Text(path.Base(rel)).Style(s.FontSize(13), s.SingleLine(true), s.NoShrink(true),
					s.TextColor(colChromeText))
				ui.Text(func() string {
					d := path.Dir(rel)
					if d == "." || d == "/" {
						return ""
					}
					return d
				}).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true),
					s.Grow(1), s.MinWidth(0))
				switch group {
				case "staged":
					a.scmRowAction("-", "Unstage "+rel, func() { a.gitStageRel(rel, false) })
				case "changes", "untracked":
					a.scmRowAction("+", "Stage "+rel, func() { a.gitStageRel(rel, true) })
					a.scmRowAction("↩", "Discard "+rel, func() { a.gitDiscardRel(rel) })
				}
			})
		})
	list.Style(s.Width(s.Fill), s.Cursor(s.CursorPointer),
		s.Height(func() float32 { return listHeight(len(items()), 22, cap) })).
		Select(a.gitSel).
		SelectionColor(colSelection).
		RowHeight(22).
		RowLabel(func(rel string) string { return rel }).
		OnActivate(func(rel string) { a.openDiff(rel) })
}

// gitCommitList is the COMMITS section: short hash, subject, date.
func (a *App) gitCommitList() {
	ui.List(func() []gitsvc.LogCommit { return a.commits.Get() },
		func(c gitsvc.LogCommit) string { return c.Hash },
		func(c gitsvc.LogCommit, r ui.ListRow) {
			row := ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Padding(0, 8), s.Align(s.Center))
			row.Tooltip(c.Short + " · " + c.Author + " · " + c.Date + " · " + c.Subject)
			row.Children(func() {
				ui.Text(c.Short).Style(s.FontSize(11), s.TextColor(colChromeMuted), s.NoShrink(true))
				// No date column: same-day dates were pure noise
				// crowding the subject out of a narrow sidebar;
				// the tooltip carries short · author · date.
				ui.Text(c.Subject).Style(s.FontSize(12), s.TextColor(colChromeText), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
			})
		}).Style(s.Width(s.Fill), s.Cursor(s.CursorPointer),
		// All 20 history rows are listed; the panel's scroll view
		// moves them (only the change groups cap their own height).
		s.Height(func() float32 { return listHeight(len(a.commits.Get()), 24, 600) })).
		Select(a.commitSel).
		SelectionColor(colSelection).
		RowHeight(24).
		RowLabel(func(c gitsvc.LogCommit) string { return c.Short + " " + c.Subject }).
		OnActivate(func(c gitsvc.LogCommit) { a.showCommitStat(c.Hash) })
}

// branchList is the inline branch panel under the SCM branch row:
// local branches first (as git prints them), remote-tracking refs
// muted and labelled, the current one marked.
func (a *App) branchList() {
	ui.Column().Style(s.Width(s.Fill), s.Padding(4), s.Gap(1),
		s.Background(colInputBG), s.Radius(radiusControl)).Children(func() {
		ui.List(func() []gitsvc.Branch { return a.branches.Get() },
			func(b gitsvc.Branch) string { return b.Name },
			func(b gitsvc.Branch, r ui.ListRow) {
				ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Padding(0, 8), s.Align(s.Center)).Children(func() {
					ui.Text(b.Name).Style(s.FontSize(12), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
						s.TextColor(func() s.Color {
							if b.Remote {
								return colChromeMuted
							}
							return colChromeText
						}))
					if b.Current {
						ui.Text("current").Style(s.FontSize(10), s.TextColor(colorAdded), s.NoShrink(true))
					} else if b.Remote {
						ui.Text("remote").Style(s.FontSize(10), s.TextColor(colChromeMuted), s.NoShrink(true))
					}
				})
			}).Style(s.Width(s.Fill), s.Cursor(s.CursorPointer),
			s.Height(func() float32 { return listHeight(len(a.branches.Get()), 22, 176) })).
			Select(a.branchSel).
			RowHeight(22).
			RowLabel(func(b gitsvc.Branch) string { return b.Name }).
			OnActivate(func(b gitsvc.Branch) { a.selectBranch(b) })
		ui.Show(func() bool { return len(a.branches.Get()) == 0 }, func() {
			ui.Text("No branches (not a git repository?)").Style(s.FontSize(12), s.TextColor(colChromeMuted), s.Padding(0, 4))
		})
	})
}

// selectBranch checks out a local branch; a remote-tracking ref is
// only switched to through its same-named local branch (checking out
// "origin/main" directly would detach HEAD, which is not what a click
// in this list means).
func (a *App) selectBranch(b gitsvc.Branch) {
	if b.Current {
		a.branchPanel.Set(false)
		return
	}
	if !b.Remote {
		a.gitCheckout(b.Name)
		return
	}
	local := b.Name
	if i := strings.IndexByte(local, '/'); i >= 0 {
		local = local[i+1:]
	}
	for _, lb := range a.branches.Peek() {
		if !lb.Remote && lb.Name == local {
			a.gitCheckout(local)
			return
		}
	}
	a.toastMsg("Remote branch " + b.Name + " has no local branch; create one first.")
}

// listHeight sizes a list to its rows up to cap (22px rows, +2 breathing
// room), so a short group does not leave a tall empty box behind.
func listHeight(n, row, cap int) float32 {
	if n <= 0 {
		return 0
	}
	h := float32(n*row + 2)
	if h > float32(cap) {
		h = float32(cap)
	}
	return h
}

// truncRunes cuts s to n runes with an ellipsis tail.
func truncRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// fileStatus reads a path's SCM status (reactive when called inside a
// binding).
func (a *App) fileStatus(rel string) gitsvc.FileStatus {
	st := a.gitStatus.Get()
	if st == nil || st.NotRepo {
		return gitsvc.FileStatus{}
	}
	return st.Files[rel]
}

// statusBadge maps a gitsvc status to the one-letter SCM/tree badge and
// its semantic color. The mapping follows porcelain v2's XY codes
// (FileStatus): M modified, A added, D deleted, R renamed, C copied,
// T typechange (shown as M). Untracked is 'U' (gitsvc's '?', VS Code's
// letter) and a merge conflict is '!' (VS Code's marker). staged
// selects the index side (Staged Changes rows); worktree rows fall
// back to the index letter when the worktree side is clean, so a
// staged-only add still shows A in the tree.
func statusBadge(f gitsvc.FileStatus, staged bool) (string, s.Color) {
	if f.Conflict {
		a, b := f.Staged, f.Worktree
		if a >= 'A' && a <= 'Z' && b >= 'A' && b <= 'Z' {
			return string([]byte{a, b}), colorDeleted
		}
		return "!", colorDeleted
	}
	if f.Untracked {
		return "U", colorUntrack
	}
	code := f.Worktree
	if staged {
		code = f.Staged
	} else if code == ' ' || code == '.' || code == 0 {
		code = f.Staged
	}
	switch code {
	case 'M', 'T':
		return "M", colorModified
	case 'A':
		return "A", colorAdded
	case 'D':
		return "D", colorDeleted
	case 'R':
		return "R", colorRenamed
	case 'C':
		return "C", colorRenamed
	case '?':
		return "U", colorUntrack
	}
	return "", s.Palette.Text
}

// gitFileBadge is the tree's single-letter badge for a file.
func (a *App) gitFileBadge(rel string) string {
	letter, _ := statusBadge(a.fileStatus(rel), false)
	return letter
}

func (a *App) gitFileBadgeColor(rel string) s.Color {
	_, ink := statusBadge(a.fileStatus(rel), false)
	return ink
}

// dirDirty reports whether any changed file lives beneath rel.
func (a *App) dirDirty(rel string) bool {
	st := a.gitStatus.Get()
	if st == nil || st.NotRepo {
		return false
	}
	prefix := rel + "/"
	for p, f := range st.Files {
		if strings.HasPrefix(p, prefix) && f.Dirty() {
			return true
		}
	}
	return false
}

// ignoredAt reports whether rel is ignored, or lives under an ignored
// directory (gitsvc lists whole ignored directories without the
// trailing slash).
func (a *App) ignoredAt(rel string) bool {
	st := a.gitStatus.Get()
	if st == nil || len(st.Ignored) == 0 {
		return false
	}
	// Ancestor-chain lookup (exact path or an ignored directory above
	// it), O(depth): a big ignored tree must not make every tree row
	// scan the whole blacklist.
	for p := rel; ; {
		if st.Ignored[p] {
			return true
		}
		i := strings.LastIndexByte(p, '/')
		if i < 0 {
			return false
		}
		p = p[:i]
	}
}

// gitChangeCount is the SCM badge's source: every dirty file (the same
// count the status bar shows).
func gitChangeCount(st *gitsvc.Status) int {
	if st == nil || st.NotRepo {
		return 0
	}
	n := 0
	for _, f := range st.Files {
		if f.Dirty() {
			n++
		}
	}
	return n
}

func badgeCount(n int) string {
	if n > 99 {
		return "99+"
	}
	return fmt.Sprintf("%d", n)
}

// gitColor maps a rel path's git status to a label color.
func (a *App) gitColor(rel string) s.Color {
	st := a.gitStatus.Get()
	if st == nil || st.NotRepo {
		return s.Palette.Text
	}
	fs, ok := st.Files[rel]
	if !ok {
		// Directory rows: dirty when anything beneath them changed. A
		// file path cannot prefix another path with "/", so this loop is
		// a no-op for files.
		prefix := rel + "/"
		for p, f := range st.Files {
			if strings.HasPrefix(p, prefix) && f.Dirty() {
				return colorModified
			}
		}
		return s.Palette.Text
	}
	switch {
	case fs.Untracked:
		return colorUntrack
	case fs.Conflict:
		return s.RGB(0xc0, 0x39, 0x2b)
	case fs.Worktree == 'M' || fs.Worktree == 'A' || fs.Worktree == 'D':
		return colorModified
	case fs.Staged != ' ' && fs.Staged != '.':
		return colorAdded
	}
	return s.Palette.Text
}

func (a *App) mainArea() {
	// Side padding 8 is the frame air for everything in this
	// column (tab bar, panels, editor pane) — see editorPane for
	// why padding, not child margins, insets a Fill-width card.
	ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.Background(colFrameBG), s.Padding(0, 8, 0, 8)).Children(func() {
		a.tabBar()
		ui.Show(func() bool { return a.renameOpen.Get() }, func() {
			a.renamePanel()
		})
		ui.Show(func() bool { return a.promptOpen.Get() }, func() {
			a.promptPanel()
		})
		ui.Show(func() bool { return a.sshOpen.Get() }, func() {
			a.sshPanel()
		})
		// Remote folder browser (remote_open.go): same overlay
		// layer as the SSH panel / picker, above the editor.
		ui.Show(func() bool { return a.remoteBrowseOpen.Get() }, func() {
			a.remoteFolderBrowserView()
		})
		// Remote disconnect banner (T-0025): its own Show above the
		// editor, independent of the Problems slot at the bottom.
		ui.Show(func() bool { return a.remoteBannerVisible() }, func() {
			a.remoteBanner()
		})
		// The editor area as a closure so the bottom-panel split
		// below can mount it as its first pane (see the panel area).
		editorArea := func() {
			ui.Dynamic(func() {
				doc := a.activeDocBound()
				if a.commitDiff.Get() != "" && a.diffState != nil {
					ui.Column().Style(editorPane).Children(func() {
						ui.Row().Style(s.Padding(2, 8), s.Height(32), s.Align(s.Center), s.Gap(8), s.Background(colEditorBG)).Children(func() {
							flatButton("← Source Control", func() {
								a.commitDiff.Set("")
								a.setActivity("git")
							})
							ui.Text(func() string { return a.commitDiff.Get() }).Style(mutedText)
						})
						editor.DiffView(a.diffState).Style(s.Grow(1), s.Width(s.Fill), s.Cursor(s.CursorPointer))
					})
					return
				}
				if doc == nil {
					ui.Column().Style(editorPane, s.Align(s.Center), s.Justify(s.Center), s.Gap(16)).Children(func() {
						if src := appIconSource(); src != nil {
							img := ui.Image(func() ui.ImageSource { return src }).Fit(ui.Contain)
							img.Label("vsgo").Style(s.Width(96), s.Height(96))
						} else {
							ui.Text("vsgo").Style(s.FontSize(28), s.FontWeight(s.Bold), s.TextColor(colChromeMuted))
						}
						ui.Text("Open a folder to get started").Style(mutedText)
						ui.Row().Style(s.Gap(8)).Children(func() {
							ui.PrimaryButton("Open Folder…").Style(s.Height(30), s.Padding(0, 14), s.Radius(radiusControl), s.Cursor(s.CursorPointer)).OnClick(func() { a.openFolder() })
							ui.Button("Connect SSH…").Style(styleBoxButton, s.Height(30)).OnClick(func() { a.sshOpen.Set(true) })
						})
						ui.Text("Ctrl+P Quick Open  ·  Ctrl+Shift+P Command Palette  ·  Ctrl+, Settings").Style(s.FontSize(12), s.TextColor(colChromeMuted))
						if len(a.settings.Recent) > 0 {
							ui.Text("Recent").Style(s.FontWeight(s.Bold), s.FontSize(13), s.TextColor(colChromeText))
							for _, r := range a.settings.Recent {
								r := r
								ui.Button(r.Label()).Style(s.Width(460), s.Height(26), s.Padding(0, 10), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer), s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)), s.FontSize(13), s.TextColor(colChromeText), s.Justify(s.Start)).Tooltip(r.Label()).OnClick(func() {
									if r.Kind == "ssh" {
										a.openRecentSSH(r)
									} else {
										a.openProjectLocal(r.Path)
									}
								})
							}
						}
					})
					return
				}
				if a.diffRel.Get() == doc.Rel && a.diffState != nil {
					ui.Column().Style(editorPane).Children(func() {
						ui.Row().Style(s.Padding(2, 8), s.Height(32), s.Align(s.Center), s.Gap(8), s.Background(colEditorBG)).Children(func() {
							flatButton("← Editor", func() { a.diffRel.Set("") })
							ui.Text(doc.Rel).Style(mutedText)
						})
						editor.DiffView(a.diffState).Style(s.Grow(1), s.Width(s.Fill), s.Cursor(s.CursorPointer))
					})
					return
				}
				if doc.IsImage {
					_ = a.imageVer.Get()
					ui.Column().Style(editorPane).Children(func() {
						a.breadcrumbs(doc.Rel)
						ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Padding(16), s.Cursor(s.CursorDefault)).Children(func() {
							if src := a.imageSourceFor(doc); src != nil {
								img := ui.Image(func() ui.ImageSource { return src }).Fit(ui.Contain)
								img.Label("image-preview")
								img.Style(s.Width(s.Fill), s.Height(s.Fill))
							} else {
								ui.Text("Cannot display this image (unsupported format)").Style(s.FontSize(13), s.TextColor(colChromeMuted))
								ui.Text(doc.Rel).Style(mutedText)
							}
						})
					})
					return
				}
				if doc.IsBinary {
					ui.Column().Style(editorPane).Children(func() {
						a.breadcrumbs(doc.Rel)
						ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Padding(16), s.Cursor(s.CursorDefault), s.Gap(6)).Children(func() {
							ui.Text("Binary file").Style(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(colChromeText))
							ui.Text(doc.Rel).Style(mutedText)
							ui.Text(fmt.Sprintf("%s · preview not available for this format", formatBytes(doc.DiskSize))).Style(mutedText)
						})
					})
					return
				}
				if a.mdPreview.Get() && isMarkdownPath(doc.Rel) {
					ui.Column().Style(editorPane).Children(func() {
						a.breadcrumbs(doc.Rel)
						ui.Row().Style(s.Padding(2, 8), s.Height(32), s.Align(s.Center), s.Gap(8), s.Background(colEditorBG)).Children(func() {
							flatButton("← Editor", func() { a.mdPreview.Set(false) })
							ui.Text(doc.Rel + " (preview)").Style(mutedText)
						})
						ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
							ui.Column().Style(s.Width(s.Fill), s.Padding(16, 24, 24), s.Gap(14)).Children(func() {
								// Mermaid fences render as diagrams in
								// place (pele-go, mermaid.go); every
								// other segment keeps the stock
								// Markdown view. The Dynamic re-splits
								// on each edit (State.Version).
								ui.Dynamic(func() {
									_ = doc.State.Version()
									for _, chunk := range splitMermaidChunksFor(doc.Buffer.String(), a.effectivePreviewMermaid()) {
										chunk := chunk
										if chunk.diagram {
											a.mermaidDiagramView(chunk.text)
											continue
										}
										text := chunk.text
										markdown.View(func() string {
											_ = doc.State.Version()
											return text
										}, nil)
									}
								})
							})
						})
					})
					return
				}
				ui.Column().Style(editorPane).Children(func() {
					a.breadcrumbs(doc.Rel)
					// CursorPointer on the editor root: the editor's own
					// dynamic cursor still yields Text over the text and
					// Pointer over links, while its internal chrome
					// (Ctrl+F find bar buttons) inherits Pointer instead
					// of the root's Text cursor.
					el := editor.View(doc.State).Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.MarginTop(2), s.Cursor(s.CursorPointer))
					a.editorEl = el
					if pos, ok := a.pendingGoto[doc.Rel]; ok {
						delete(a.pendingGoto, doc.Rel)
						doc.State.GoTo(pos)
					}
					if line, ok := a.pendingScroll[doc.Rel]; ok {
						delete(a.pendingScroll, doc.Rel)
						// After GoTo on purpose: GoTo reveals the caret
						// centered, ScrollTo then drops that reveal and
						// puts the saved first line back on top.
						doc.State.ScrollTo(line)
					}
					// Preview tabs don't steal the keyboard: focus stays in
					// the tree/search that opened them (arrows keep moving
					// through previews, Enter pins). Permanent opens focus.
					if !doc.Transient {
						el.Focus()
					}
				})
			})
		}
		// Bottom panel area (Problems Ctrl+Shift+M, Errors, Blame;
		// T-0048): whichever panels are open share one resizable
		// height — the total lives in bottomPanelH and is dragged on
		// the horizontal divider above the area (SplitVertical with
		// Second(), so the signal measures the bottom pane; double-
		// click resets to the default). With several panels open
		// they split the area equally (each panel Grow(1)s inside
		// the area column); a single panel takes it all. The editor
		// area above is the split's first pane, so dragging lays out
		// without rebuilding it.
		ui.Show(func() bool { return a.anyBottomPanelOpen() }, func() {
			ui.SplitVertical(a.bottomPanelH, func() {
				editorArea()
			}, func() {
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(8), s.Padding(0, 0, 8)).Children(func() {
					ui.Show(func() bool { return a.showProblems.Get() }, func() {
						a.problemsPanel()
					})
					ui.Show(func() bool { return a.showErrors.Get() }, func() {
						a.errorsPanel()
					})
					ui.Show(func() bool { return a.showBlame.Get() }, func() {
						a.blamePanel()
					})
				})
			}).Second().Gap(0).Limits(ui.SplitLimits{FirstMin: 80, SecondMin: bottomPanelMinHeight, SecondMax: bottomPanelMaxHeight}).Reset(bottomPanelDefaultHeight).Style(s.Grow(1), s.Width(s.Fill))
		}, func() {
			editorArea()
		})
		// Splitter grip pills live in mainArea's layer, centered
		// in the frame seams between cards (the sidebar pill in
		// the 8px seam at the editor's left edge; the panel pill
		// on the editor/panel divider line), so neither card's
		// clipping can cut them. They are shown on hover over
		// the pill itself and drive their split through their
		// own OnPointer drags (press captures the pointer); the
		// framework grips keep working along the divider lines
		// themselves. Double-click resets to the default size.
		ui.Show(func() bool { return a.sidebarVisible.Get() }, func() {
			grip := ui.Box().Style(s.Position(s.Absolute), s.Left(1), s.Top(s.Percent(50)), s.MarginTop(-16),
				s.Width(6), s.Height(32), s.Radius(3), s.Background(s.Transparent),
				s.Hover(s.Background(colChromeMuted)), s.Pressed(s.Background(colChromePressed)))
			grip.Label("sidebar-grip").OnPointer(func(ev ui.PointerEvent) {
				switch ev.Kind {
				case ui.PointerPress:
					if ev.Clicks >= 2 {
						a.setSidebarWidth(sidebarDefaultWidth)
						return
					}
					a.gripSideOn = true
					a.gripSideStartX = ev.Window.X
					a.gripSideStartW = a.sidebarW.Peek()
				case ui.PointerMove:
					if a.gripSideOn {
						a.setSidebarWidth(a.gripSideStartW + (ev.Window.X - a.gripSideStartX))
					}
				case ui.PointerRelease:
					a.gripSideOn = false
				}
			})
		})
		ui.Show(func() bool { return a.anyBottomPanelOpen() }, func() {
			grip := ui.Box().Style(s.Position(s.Absolute), s.Left(s.Percent(50)), s.MarginLeft(-16),
				s.Dynamic(func() s.Attr { return s.Of(s.Bottom(a.bottomPanelH.Get() + 8 - 3)) }),
				s.Width(32), s.Height(6), s.Radius(3), s.Background(s.Transparent),
				s.Hover(s.Background(colChromeMuted)), s.Pressed(s.Background(colChromePressed)))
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
		// Commit summary card (parsed `git show --stat` from the
		// COMMITS list): subject, hash·author·date meta, the
		// totals line, then clickable files with status chips —
		// not the raw stat text dump, which duplicated every path
		// the file list below it already showed. Dismissed with ×
		// or Esc; not a tab, not a vanishing toast. Padded 36
		// like the picker so it clears the breadcrumb path row.
		ui.Show(func() bool { return a.commitStatVisible() }, func() {
			ui.Row().Style(s.Position(s.Absolute), s.Top(36), s.Left(0), s.Right(0), s.ZIndex(40),
				s.Padding(36, 24, 0), s.Justify(s.Center)).Children(func() {
				card := ui.Column().Style(s.Width(680), s.Padding(14, 16), s.Gap(8),
					s.Background(colOverlayBG), s.Radius(radiusCard), s.Cursor(s.CursorDefault),
					s.Shadow(s.BoxShadow{Y: 12, Blur: 32, Color: s.RGBA(0, 0, 0, 0.35)}),
					s.Height(func() float32 {
						h := 168 + float32(len(a.commitFiles.Get()))*24
						if h > 440 {
							h = 440
						}
						if h < 190 {
							h = 190
						}
						return h
					}))
				card.OverlayShortcut(0, ui.KeyEscape, func() { a.closeCommitStat() }).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
						ui.Text("Commit").Style(s.FontWeight(s.Bold), s.FontSize(13), s.TextColor(colChromeText))
						ui.Box().Style(s.Grow(1))
						ui.Button("×").Style(s.Width(22), s.Height(22), s.Padding(0), s.Radius(radiusControl),
							s.BorderWidth(0), s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
							s.FontSize(13), s.TextColor(colChromeMuted)).FocusRing(false).
							Tooltip("Close").OnClick(func() { a.closeCommitStat() })
					})
					ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
						ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
							ui.Text(func() string {
								return parseCommitStat(a.commitStat.Get()).Subject
							}).Style(s.FontSize(14), s.FontWeight(s.Bold), s.TextColor(colChromeText))
							ui.Text(func() string {
								info := parseCommitStat(a.commitStat.Get())
								var parts []string
								for _, p := range []string{info.Short, info.Author, info.Date} {
									if p != "" {
										parts = append(parts, p)
									}
								}
								return strings.Join(parts, " · ")
							}).Style(s.FontSize(11), s.TextColor(colChromeMuted))
							ui.Text(func() string {
								return parseCommitStat(a.commitStat.Get()).Summary
							}).Style(s.FontSize(12), s.TextColor(colChromeMuted))
							ui.Show(func() bool { return len(a.commitFiles.Get()) > 0 }, func() {
								ui.Text(func() string {
									return fmt.Sprintf("Files (%d)", len(a.commitFiles.Get()))
								}).Style(s.FontWeight(s.Bold), s.FontSize(12), s.TextColor(colChromeText), s.Padding(4, 0, 0))
							})
							hash := a.commitSel.Peek()
							ui.Dynamic(func() {
								for _, f := range a.commitFiles.Get() {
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
										})
									})
								}
							})
						})
					})
				})
			})
		})
		// Quick-pick last (paints on top) and absolutely positioned
		// in pickerPanel: overlays the editor instead of squeezing
		// it — VS Code's quick input floats, the editor stays put.
		ui.Show(func() bool { return a.pickerOpen.Get() }, func() {
			a.pickerPanel()
		})
		// Settings panel: mounted at the View root (see View) so it
		// centers on the whole window.
	})
}

// commitFileChip maps a commit file's name-status byte to its
// badge letter and ink (the statusBadge palette).
func commitFileChip(f gitsvc.CommitFile) (string, s.Color) {
	switch f.Status {
	case 'A':
		return "A", colorAdded
	case 'D':
		return "D", colorDeleted
	case 'R', 'C':
		return "R", colorRenamed
	default:
		return "M", colorModified
	}
}

// formatBytes is the short size label for binary previews
// ("1.2 MiB"). Sub-KiB sizes stay exact.
func formatBytes(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KiB", float64(n)/1024)
	default:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1024*1024))
	}
}

// breadcrumbs is the classic path strip under the tabs
// (src › sub › deep.go), on the editor background with no rule line.
func (a *App) breadcrumbs(rel string) {
	parts := strings.Split(rel, "/")
	ui.Row().Style(s.Height(22), s.Padding(0, 12), s.Gap(6), s.Align(s.Center), s.Background(colEditorBG), s.Cursor(s.CursorDefault)).Children(func() {
		for i, p := range parts {
			if i > 0 {
				ui.Text("›").Style(s.FontSize(13), s.TextColor(colChromeMuted))
			}
			ink := colChromeMuted
			if i == len(parts)-1 {
				ink = colChromeText
			}
			last := i == len(parts)-1
			seg := p
			ui.Button(seg).Style(s.Height(20), s.Padding(0, 4), s.Radius(radiusControl), s.BorderWidth(0),
				s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
				s.FontSize(13), s.TextColor(ink), s.Cursor(s.CursorPointer),
				s.Justify(s.Center), s.Align(s.Center)).FocusRing(false).
				Label("crumb:" + strings.Join(parts[:i+1], "/")).
				Tooltip(func() string {
					if last {
						return rel
					}
					return strings.Join(parts[:i+1], "/") + "/"
				}).
				OnClick(func() {
					if last {
						a.openSymbolsPicker()
						return
					}
					a.openFilesPickerAt(strings.Join(parts[:i+1], "/") + "/")
				})
		}
	})
}

// openFilesPickerAt opens the files picker prefilled with a directory
// prefix (a breadcrumb segment click, T-0022). A prefix starting with
// a picker mode sigil (>, @, :) cannot be prefilled — the picker's own
// query watch would switch modes — so it opens unprefilled instead.
func (a *App) openFilesPickerAt(prefix string) {
	a.openFilesPicker()
	if prefix == "" || strings.ContainsRune(">@:", rune(prefix[0])) {
		return
	}
	a.pickerQuery.Set(prefix)
	a.resetPickerSelection()
}

// openSymbolsPicker opens the picker's "@" symbols mode for the active
// document (a breadcrumb file-segment click, T-0022), reusing the
// batch-2 mode entry: mode + loadSymbols, same as typing "@".
func (a *App) openSymbolsPicker() {
	d := a.activeDoc()
	if d == nil {
		return
	}
	if d.IsImage {
		a.toastMsg("binary file, read-only preview")
		return
	}
	a.pickerMode.Set("symbols")
	a.pickerQuery.Set("")
	a.pickerOpen.Set(true)
	a.loadSymbols()
	a.resetPickerSelection()
	a.focusPickerInput()
}

// revealInExplorer shows the active file in the Explorer tree
// (workbench.action.revealInExplorer): sidebar visible, explorer
// view, every ancestor folder expanded, the file selected and the
// tree scrolled to its row. The treeSel watch is guarded so the
// selection does not re-open the active file as a preview.
func (a *App) revealInExplorer() {
	rel := a.activeRel.Peek()
	if rel == "" || a.proj == nil {
		a.toastMsg("No active file to reveal.")
		return
	}
	a.revealRel(rel)
}

// revealRel is revealInExplorer for an explicit tree path (the tree
// right-click menu): same expand/select/scroll, no active-file check.
func (a *App) revealRel(rel string) {
	if rel == "" || a.proj == nil {
		return
	}
	a.noteManualSidebar()
	a.sidebarVisible.Set(true)
	a.treeRootOpen.Set(true)
	parts := strings.Split(rel, "/")
	for i := 1; i < len(parts); i++ {
		a.treeOpen.Add(strings.Join(parts[:i], "/"))
	}
	a.setActivity("explorer")
	a.revealGuard = true
	a.treeSel.Set(rel)
	a.revealGuard = false
	a.saveSessionSoon()
	if a.treeEl != nil {
		if idx := a.visibleTreeIndex(rel); idx >= 0 {
			a.treeEl.ScrollTo(idx, s.Center)
		}
	}
}

// visibleTreeIndex is rel's row in the flattened visible tree (the
// roots with expanded folders opened), or -1 when not showing.
func (a *App) visibleTreeIndex(rel string) int {
	if a.proj == nil || !a.treeRootOpen.Peek() {
		return -1
	}
	idx := 0
	found := -1
	var walk func(nodes []workspace.Node)
	walk = func(nodes []workspace.Node) {
		for _, n := range nodes {
			if n.Rel == rel {
				found = idx
				return
			}
			idx++
			if n.IsDir && a.treeOpen.Has(n.Rel) {
				walk(a.proj.Children(n.Rel))
				if found >= 0 {
					return
				}
			}
		}
	}
	walk(a.proj.Roots())
	return found
}

// renamePanel is the F2 inline rename input (VS Code style).
func (a *App) renamePanel() {
	ui.Row().Style(s.Padding(6, 10), s.Gap(8), s.Align(s.Center), s.Background(colOverlayBG), s.Radius(radiusControl), s.Overflow(s.Clip), s.Cursor(s.CursorDefault)).Children(func() {
		ui.Text("Rename to:").Style(s.FontSize(13), s.TextColor(colChromeText))
		input := ui.TextInput(a.renameInput)
		input.Placeholder("new name").Style(s.Width(280), s.Height(26), s.Radius(radiusControl), s.BorderWidth(0), s.Background(colInputBG))
		input.Focus()
		input.OnSubmit(func() { a.ApplyRenamePanel() })
		input.OnKey(func(k ui.KeyEvent) bool {
			if k.Key == ui.KeyEscape {
				a.renameOpen.Set(false)
				return true
			}
			return false
		})
		ui.Button("OK").Style(styleBoxButton).OnClick(func() { a.ApplyRenamePanel() })
	})
}

func (a *App) tabBar() {
	// Padded strip with a gap between tabs: the tabs are soft
	// floating chips on it (radiusTab), not a flush tessellation.
	// Vertical padding is tight (4px — the old 6px + pane top
	// margin read as a big empty band under the tabs), and the
	// left padding 12 aligns the first chip's edge with the
	// breadcrumb text (main column padding 8 + 12 here = pane
	// left 8 + breadcrumb padding 12).
	ui.Row().Style(s.Background(colFrameBG), s.Padding(4, 8, 4, 12), s.Gap(6), s.Align(s.Center)).Children(func() {
		ui.For(a.tabs, func(d *buffers.Doc) string { return d.Rel }, func(d *buffers.Doc) {
			a.tab(d)
		})
	})
}

// tab is one editor tab: a 28px rounded chip (radiusTab) floating in
// the padded tab bar. The active chip takes the editor's own
// background; inactive chips are transparent over the bar. A dirty
// dot stands next to the close button.
func (a *App) tab(d *buffers.Doc) {
	active := func() bool { return a.activeRel.Get() == d.Rel }
	ui.Row().Style(s.Height(28), s.Padding(0, 6, 0, 12), s.Gap(4), s.Align(s.Center), s.Radius(radiusTab), s.Cursor(s.CursorPointer), s.Background(func() s.Color {
		if active() {
			return colEditorBG
		}
		return s.Transparent
	})).OnPointer(func(ev ui.PointerEvent) {
		// Middle-click closes the tab (VS Code behavior).
		if ev.Kind == ui.PointerPress && ev.Button == 2 {
			a.CloseDoc(d.Rel)
		}
	}).ContextMenu(func(m *ui.Menu) {
		m.Item("Close").OnClick(func() { a.CloseDoc(d.Rel) })
		m.Item("Close Others").OnClick(func() { a.closeOthers(d.Rel) })
		m.Item("Close All").OnClick(func() { a.closeAllDocs() })
		m.Separator()
		m.Item("Save").Shortcut(ui.Cmd, ui.KeyS).OnClick(func() { a.saveDoc(d) })
	}).Children(func() {
		a.fileIcon(d.Name())
		// A real Button (not clickable text): its press handling is the
		// framework's own, so activation is reliable. Flat styling
		// overrides the button's pill face; FocusRing off kills the
		// rounded focus outline that read as a border in screenshots.
		ui.Button(func() string {
			name := d.Name()
			_ = d.State.Version() // follow edits
			if d.Conflict {
				name += " ⚠"
			}
			return name
		}).Style(s.Height(28), s.Padding(0, 2), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
			s.Justify(s.Center), s.Align(s.Center),
			s.Background(s.Transparent), s.Hover(s.Background(s.Transparent)),
			s.Pressed(s.Background(s.Transparent)),
			// Preview (transient) tabs are italic until edited.
			s.Italic(func() bool {
				_ = a.activeRel.Get()
				_ = d.State.Version()
				return d.Transient && !d.Buffer.Modified()
			}),
			s.FontSize(13), s.TextColor(func() s.Color {
				if active() {
					return colTabActiveText
				}
				return colTabInactive
			})).FocusRing(false).Tooltip(d.Rel).OnClick(func() {
			a.activeRel.Set(d.Rel)
			a.diffRel.Set("")
			a.mdPreview.Set(false)
		}).OnPointer(func(ev ui.PointerEvent) {
			// Middle-click on the tab label closes it (the button
			// itself takes the press, so the handler lives here,
			// not on the row around it).
			if ev.Kind == ui.PointerPress && ev.Button == 2 {
				a.CloseDoc(d.Rel)
			}
		})
		ui.Show(func() bool {
			_ = d.State.Version() // follow edits
			return d.Buffer.Modified()
		}, func() {
			ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(colChromeMuted))
		})
		ui.Button("×").Style(s.Width(22), s.Height(22), s.Padding(0), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
			s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
			s.FontSize(13), s.TextColor(colChromeMuted)).OnClick(func() { a.CloseDoc(d.Rel) })
	})
}

// remoteBannerVisible reports whether the disconnect banner belongs
// above the editor: only an established remote session that lost its
// connection (or is retrying) has one.
func (a *App) remoteBannerVisible() bool {
	if a.remoteHost.Get() == "" {
		return false
	}
	st := a.remoteState.Get()
	return st == remoteStateDisconnected || st == remoteStateReconnecting
}

// remoteBanner is the in-flow strip above the editor: state + target
// host + Reconnect. It separates by background color only (no rule),
// like every other panel seam in this window.
func (a *App) remoteBanner() {
	ui.Row().Style(s.Width(s.Fill), s.Height(34), s.MarginBottom(4), s.Padding(0, 12), s.Gap(10),
		s.Align(s.Center), s.Background(colInputBG), s.Radius(radiusControl), s.Cursor(s.CursorDefault),
		s.Overflow(s.Clip)).Children(func() {
		ui.Text("⚠").Style(s.FontSize(13), s.TextColor(colError))
		ui.Text(func() string {
			host := a.remoteHost.Get()
			if a.remoteState.Get() == remoteStateReconnecting {
				return "Reconnecting to " + host + "…"
			}
			return "Disconnected from " + host
		}).Style(s.FontSize(12), s.TextColor(colChromeText))
		ui.Show(func() bool { return a.remoteState.Get() == remoteStateDisconnected }, func() {
			ui.PrimaryButton("Reconnect").Style(s.Height(24), s.Padding(0, 12), s.Radius(radiusControl), s.Cursor(s.CursorPointer)).OnClick(func() { a.remoteReconnect() })
		})
		ui.Text("Unsaved changes are kept; saving will fail until reconnected.").Style(s.FontSize(11), s.TextColor(colChromeMuted))
	})
}

// remoteChip is the persistent status-bar identity for an SSH project
// ("SSH user@host"). It reads remoteHost, not serverText, so an LSP
// status can never cover it; the state colors and tooltip explain the
// connection. Clicking opens the SSH panel.
func (a *App) remoteChip() {
	fg := s.TextColor(func() s.Color {
		switch a.remoteState.Get() {
		case remoteStateDisconnected:
			return colError
		case remoteStateConnecting, remoteStateReconnecting:
			return colWarning
		default:
			return colChromeText
		}
	})
	ui.Button(func() string {
		text := "SSH " + a.remoteHost.Get()
		if st := a.remoteState.Get(); st != "" && st != remoteStateConnected {
			text += " (" + st + ")"
		}
		return text
	}).Style(s.Height(18), s.Padding(0, 6), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
		s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
		s.FontSize(12), fg).
		Tooltip(func() string {
			st := a.remoteState.Get()
			if st == "" {
				return ""
			}
			return "SSH remote session: " + st + ". Click to open the SSH panel."
		}).
		OnClick(func() { a.sshOpen.Set(true) })
}

// openLinePicker opens the picker in ":" line mode (the same mode a
// leading ":" in the files picker switches to): typing a number and
// Enter on the row lands the caret there via choosePick. No active
// document, no picker.
func (a *App) openLinePicker() {
	if a.activeDoc() == nil {
		return
	}
	a.pickerMode.Set("line")
	a.pickerQuery.Set("")
	a.pickerOpen.Set(true)
	a.resetPickerSelection()
	a.focusPickerInput()
}

// lspStatus reports the active document's language-server state from
// the manager-fed lspStates (the OnServerState transitions wired in
// openProject): the first spec in the language's preference chain
// with a recorded transition wins. ok=false when there is no active
// document, its language has no server spec, or no transition has
// arrived yet — unknown is never dressed up as a status. The manager
// exposes no status query or restart API, so the click target is a
// real panel, never a guessed restart.
func (a *App) lspStatus() (text string, failed, ok bool) {
	d := a.activeDocPeek()
	if d == nil {
		return "", false, false
	}
	states := a.lspStates.Get()
	for _, spec := range lsp.SpecsForLanguage(d.LanguageID()) {
		switch states[spec.Name] {
		case "running":
			return spec.Name + " running", false, true
		case "failed":
			return spec.Name + " failed", true, true
		}
	}
	return "", false, false
}

// statusBar is the bottom bar as a floating card matching the
// editor pane and sidebar card: inset 8px on both sides and at the
// bottom, rounded corners, separated by color alone (no rule). It
// takes the sidebar card's neutral face instead of VS Code's accent
// blue — the saturated strip read as abrupt against the softened
// chrome; accents survive only in the branch/diagnostic glyphs.
func (a *App) statusBar() {
	bg := s.Background(colSidebarBG)
	fg := s.TextColor(colChromeText)
	small := s.Of(s.FontSize(12))
	ui.Row().Style(bg, s.Width(s.Fill), s.Height(24), s.Padding(0, 12), s.Gap(16), s.Align(s.Center),
		s.Radius(radiusTab), s.Overflow(s.Clip), s.Cursor(s.CursorDefault)).Children(func() {
		ui.Row().Style(s.Grow(1), s.Gap(16), s.Align(s.Center)).Children(func() {
			// Branch: click switches to the Source Control view
			// (Ctrl+Shift+G), like VS Code's status-bar branch item.
			branchText := func() string {
				st := a.gitStatus.Get()
				if st == nil || st.NotRepo {
					return "no git"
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
					text += fmt.Sprintf(" · %d changed", n)
				}
				return text
			}
			ui.Button("").
				Style(s.Height(18), s.Padding(0, 6), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
					s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
					s.FontSize(12), s.TextColor(colChromeText)).
				Children(func() {
					ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
						ui.Icon(iconBranch).Style(s.Width(14), s.Height(14), s.TextColor(s.Palette.Accent))
						ui.Text(branchText).Style(fg, small)
					})
				}).
				Label(branchText).
				Tooltip("Source Control (Ctrl+Shift+G)").
				OnClick(func() { a.setActivity("git") })
			ui.Button(func() string {
				if n := a.diagCount.Get(); n > 0 {
					return fmt.Sprintf("✗ %d", n)
				}
				return "✓ 0"
			}).Style(s.Height(18), s.Padding(0, 6), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
				s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
				s.FontSize(12), s.TextColor(func() s.Color {
					if a.diagCount.Get() > 0 {
						return colError
					}
					return colChromeMuted
				})).Tooltip("Problems (Ctrl+Shift+M)").
				OnClick(func() { a.toggleProblems() })
			ui.Show(func() bool { return len(a.errorEntries.Get()) > 0 }, func() {
				ui.Button(func() string {
					return fmt.Sprintf("Errors (%d)", len(a.errorEntries.Get()))
				}).Style(s.Height(18), s.Padding(0, 6), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
					s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
					s.FontSize(12), s.TextColor(colError)).
					Tooltip(func() string {
						return fmt.Sprintf("%d recorded errors. Click to show the Errors panel.", len(a.errorEntries.Get()))
					}).
					OnClick(func() { a.toggleErrors() })
			})
		})
		ui.Row().Style(s.Gap(16)).Children(func() {
			ui.Show(func() bool { return a.remoteHost.Get() != "" }, func() {
				a.remoteChip()
			})
			// Zoom indicator, only while zoomed (click resets, like
			// VS Code's status-bar zoom readout).
			ui.Show(func() bool { return ui.Current().Zoom() != 1 }, func() {
				ui.Button(func() string { return zoomPercent(ui.Current().Zoom()) }).
					Style(s.Height(18), s.Padding(0, 6), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
						s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
						s.FontSize(12), s.TextColor(colChromeText)).
					Tooltip("Reset Zoom (Ctrl+0)").
					OnClick(func() { a.resetZoom() })
			})
			// Ln/Col: click opens the picker's ":" line mode.
			ui.Show(func() bool { return a.activeDocPeek() != nil }, func() {
				ui.Button(func() string {
					d := a.activeDocPeek()
					if d == nil {
						return ""
					}
					p := d.State.CursorPos()
					return fmt.Sprintf("Ln %d, Col %d", p.Line+1, p.Col+1)
				}).Style(s.Height(18), s.Padding(0, 6), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
					s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
					s.FontSize(12), s.TextColor(colChromeText)).
					Tooltip("Go to Line/Column").
					OnClick(func() { a.openLinePicker() })
			})
			ui.Text("UTF-8").Style(fg, small)
			ui.Text(func() string {
				d := a.activeDocPeek()
				if d == nil {
					return ""
				}
				if lid := d.LanguageID(); lid != "" {
					return lid
				}
				return "plaintext"
			}).Style(fg, small)
			// Language-server state for the active document's
			// language, from the manager's own transitions only
			// (lspStatus); hidden while unknown. Click opens the
			// panel that explains it: Errors after a failure (the
			// failure was recorded there), Problems while running.
			ui.Show(func() bool { _, _, ok := a.lspStatus(); return ok }, func() {
				ui.Button(func() string {
					text, _, _ := a.lspStatus()
					return text
				}).Style(s.Height(18), s.Padding(0, 6), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
					s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
					s.FontSize(12), s.TextColor(func() s.Color {
						if _, failed, _ := a.lspStatus(); failed {
							return colError
						}
						return colChromeText
					})).
					Tooltip(func() string {
						text, failed, _ := a.lspStatus()
						if failed {
							return text + ". Click to show the Errors panel."
						}
						return text + ". Click to show the Problems panel."
					}).
					OnClick(func() {
						if _, failed, _ := a.lspStatus(); failed {
							a.toggleErrors()
						} else {
							a.toggleProblems()
						}
					})
			})
		})
	})
}

// activeDocPeek is activeDoc for bindings: reading activeRel inside the
// binding makes the binding follow tab switches.
func (a *App) activeDocPeek() *buffers.Doc {
	_ = a.activeRel.Get()
	return a.activeDoc()
}

// confirmAction asks a destructive-action question; true when the
// user picked the (destructive) confirm button.
func confirmAction(a *App, message, okLabel string) bool {
	res, err := mygo.Dialog.Message(mygo.MessageOptions{
		Type:               mygo.MessageWarning,
		Message:            message,
		Buttons:            []string{"Cancel", okLabel},
		DestructiveButtons: []int{1},
	})
	return err == nil && res.Button == 1
}

func confirmClose(a *App, d *buffers.Doc) (int, error) {
	res, err := mygo.Dialog.Message(mygo.MessageOptions{
		Type:               mygo.MessageWarning,
		Message:            d.Rel + " has unsaved changes.",
		Buttons:            []string{"Cancel", "Close without saving"},
		DestructiveButtons: []int{1},
	})
	if err != nil {
		return -1, err
	}
	return res.Button, nil
}

// quitNeedsExtraConfirm is the pure quit-confirm decision: an extra
// total confirmation is due only when the setting asks for it and
// there are no dirty documents (dirty docs always run the existing
// per-document confirmClose flow first, never both).
func quitNeedsExtraConfirm(confirmBeforeQuit bool, dirtyCount int) bool {
	return confirmBeforeQuit && dirtyCount == 0
}

// wireQuitConfirm registers the window-close veto once (from View,
// the only place a live window is reachable without main.go handing
// us its handle: mygo.Windows()). Window.OnClose is a true veto —
// PreventDefault keeps the window open — except on OS session end,
// where the framework ignores prevention by design.
func (a *App) wireQuitConfirm() {
	if a.quitWired {
		return
	}
	a.quitWired = true
	for _, w := range mygo.Windows() {
		w.OnClose(a.handleWindowClose)
	}
}

func (a *App) handleWindowClose(e *mygo.CloseEvent) {
	if !a.confirmQuit() {
		e.PreventDefault()
	}
}

// confirmQuit decides a window close: dirty documents run the
// existing per-document discard flow (any cancel aborts the quit,
// no second total confirm after they all pass); a clean tree asks
// once more only when confirmBeforeQuit asks.
func (a *App) confirmQuit() bool {
	var dirty []*buffers.Doc
	if a.bufs != nil {
		for _, d := range a.bufs.Docs() {
			if d.Buffer.Modified() {
				dirty = append(dirty, d)
			}
		}
	}
	if len(dirty) > 0 {
		for _, d := range dirty {
			if !a.confirmDiscardDoc(d) {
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

// confirmDiscardDoc is confirmClose for the quit path, honoring the
// confirmDialog test seam like confirmCloseRemote does.
func (a *App) confirmDiscardDoc(d *buffers.Doc) bool {
	if a.confirmDialog != nil {
		return a.confirmDialog(d.Rel+" has unsaved changes.", "Close without saving")
	}
	res, err := confirmClose(a, d)
	return err == nil && res == 1
}
