package app

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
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

// cardWidth/cardHeight clamp an overlay card's size to the window:
// min(maxW, max(minW, win-margin)). Read inside style bindings, so
// they subscribe to winSize and cards re-clamp on window resize
// without rebuilding (batch34 W1, T-0084A fix 4). Before the first
// View assigns winSize they report the unconstrained max.
func (a *App) cardWidth(maxW, margin, minW float32) float32 {
	w := maxW
	if a.winSize != nil {
		w = a.winSize.Get().Width
	}
	return min(maxW, max(minW, w-margin))
}

func (a *App) cardHeight(maxH, margin, minH float32) float32 {
	h := maxH
	if a.winSize != nil {
		h = a.winSize.Get().Height
	}
	return min(maxH, max(minH, h-margin))
}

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
	a.toastAction = c.ToastAction
	a.viewCtx = c
	// Startup icon (T-0031): push the persisted candidate to the
	// live window/Dock icons (no-op under ui.Tester).
	a.applyAppIcon()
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
	ui.Watch(func() string { return a.search.query.Get() }, func(q, prev string) {
		a.scheduleSearch()
	})
	ui.Watch(func() string { return a.search.include.Get() }, func(v, prev string) {
		a.scheduleSearch()
	})
	ui.Watch(func() string { return a.search.exclude.Get() }, func(v, prev string) {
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
	a.winSize = winSize
	// Persist the split divider ratio with the project session
	// (batch25 W1): dragging writes splitPct; the snapshot rides
	// saveSessionSoon like the other session fields.
	ui.Watch(func() float32 { return a.splitPct.Get() }, func(pct, prev float32) {
		if pct != prev && a.splitOpen.Peek() {
			a.saveSessionSoon()
		}
	})
	ui.WatchFunc(func() int { return int(winSize.Get().Width) }, func(w, prev int) {
		a.applyNarrowSidebar(w)
	}, func(x, y int) bool { return narrowBand(x) == narrowBand(y) })

	// Reopen last session's project unless one was handed to us.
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

	// VS Code keybindings: the command registry is the single
	// source for default chords (B1). Every entry with a default
	// key registers here through its Run, except EditorHandled
	// entries (framework-editor-native chords such as F12, see
	// commands.go). The component-level Escape bindings stay
	// hand-driven from escShortcutOccupancy (settings panel,
	// keyboard shortcuts page, markdown preview — component
	// semantics, not commands), in table order so the
	// later-registered markdown close still wins a shared
	// Escape exactly as before.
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
	// keybindings.json (VS Code format) on top of the defaults:
	// registered last, so its rows win a shared chord (commands.go).
	a.registerKeybindings()

	// Single-click activation for the Search and Source Control lists,
	// via their Select signals (same reliable channel as the tree):
	// VS Code opens the hit/diff on the first click, not the second.
	ui.Watch(func() string { return a.gitState.sel.Get() }, func(rel, prev string) {
		if rel == "" || rel == prev {
			return
		}
		a.loadFileHunks(rel)
		a.openDiff(rel)
	})
	// Branch panel choice (same Select channel as the SCM file lists:
	// clicking a row's text must still select the row).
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
	// A single click on a COMMITS row opens its `git show --stat` card
	// (the list's OnActivate needs a double click / Enter).
	ui.Watch(func() string { return a.gitState.commitSel.Get() }, func(hash, prev string) {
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
			// mainArea is mounted ONCE as a stable sibling of the
			// sidebar Show: branching both Show arms around it (the
			// old Split vs folded Row) destroyed and recreated every
			// overlay/editor widget on each Ctrl+B toggle or 900px
			// crossing. The sidebar pane carries its own drag strip
			// (see sidebarPane) so divider resizing survives without
			// the framework Split (batch34 W1, T-0084A fix 2).
			ui.Show(func() bool { return a.sidebarVisible.Get() }, func() {
				a.sidebarPane()
			})
			a.mainArea()
			// Sidebar grip pill (T-0075): mounted once on this
			// shared row — the one container every activity view
			// (Explorer/Search/Source Control) renders beside —
			// instead of inside mainArea, so its hit rect is
			// view-independent by construction. It tracks the
			// split divider through the sidebarW binding.
			ui.Show(func() bool { return a.sidebarVisible.Get() }, func() {
				a.sidebarGrip()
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
		ui.Show(func() bool { return a.kbPageOpen.Get() }, func() {
			a.keybindingsPanel()
		})
	})
}

// Activity-bar card geometry, shared with the title-bar logo cell
// (T-0068): the card sits 8px inside the frame air and is 48px
// wide, so its icon column spans absolute x 8..56 — the title-bar
// logo centers on the same span (see logoCellWidth in titlebar.go).
const (
	activityCardInset = 8
	activityCardWidth = 48
)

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
	ui.Column().Style(s.Height(s.Fill), s.Padding(activityCardInset)).Children(func() {
		ui.Column().Style(s.Width(activityCardWidth), s.Height(s.Fill), s.Background(colActivityBG),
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
				ui.Show(func() bool { return gitChangeCount(a.gitState.status.Get()) > 0 }, func() {
					ui.Text(func() string { return badgeCount(gitChangeCount(a.gitState.status.Get())) }).Style(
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
		ui.Show(func() bool { return a.remoteBrowse.open.Get() }, func() {
			a.remoteFolderBrowserView()
		})
		// Remote disconnect banner (T-0025): its own Show above the
		// editor, independent of the Problems slot at the bottom.
		ui.Show(func() bool { return a.remoteBannerVisible() }, func() {
			a.remoteBanner()
		})
		// The editor area as a closure mounted ONCE above the
		// bottom-panel slot. DynamicOn keyed on the comparable
		// {twoPanes, displayedPane} pair only: the old ui.Dynamic
		// read winSize through splitTwoPanes, so EVERY pixel of a
		// window resize while splitOpen destroyed and remounted
		// the SplitPercent and both editor.Views. Pixel drags that
		// do not flip twoPanes (or the displayed pane in narrow
		// single-pane mode) now rebuild nothing (batch34 W1).
		editorArea := func() {
			type editorAreaKey struct {
				twoPanes bool
				pane     int
			}
			ui.DynamicOn(func() editorAreaKey {
				open := a.splitOpen.Get()
				focus := a.paneFocus.Get()
				narrow := a.winSize != nil && a.winSize.Get().Width < splitNarrowWidth
				k := editorAreaKey{twoPanes: open && !narrow}
				if open && !k.twoPanes {
					k.pane = focus
				}
				return k
			}, func(k editorAreaKey) {
				if k.twoPanes {
					ui.SplitPercent(a.splitPct, func() { a.paneView(0) }, func() { a.paneView(1) }).
						Gap(0).Limits(ui.SplitLimits{FirstMin: 240, SecondMin: 240}).Reset(50).
						Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill))
					return
				}
				a.paneView(k.pane)
			})
		}
		// Bottom panel area (Problems Ctrl+Shift+M, Errors, Blame;
		// T-0048): editorArea() is a stable sibling mounted once;
		// the panel slot below it shows/hides without remounting
		// the editor (the old two-branch Show around a
		// SplitVertical recreated the editor View on every toggle).
		// The slot's height binds bottomPanelH directly (clamped);
		// the grip pill below still drags it, double-click resets.
		// With several panels open they split the slot equally
		// (each panel Grow(1)s inside); a single panel takes it all.
		ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			editorArea()
			ui.Show(func() bool { return a.anyBottomPanelOpen() }, func() {
				ui.Column().Style(s.Width(s.Fill),
					s.Dynamic(func() s.Attr {
						return s.Of(s.Height(clampBottomPanelHeight(a.bottomPanelH.Get())))
					}),
					s.Gap(8), s.Padding(0, 0, 8)).Children(func() {
					ui.Show(func() bool { return a.showProblems.Get() }, func() {
						a.problemsPanel()
					})
					ui.Show(func() bool { return a.showErrors.Get() }, func() {
						a.errorsPanel()
					})
					ui.Show(func() bool { return a.gitState.blameOpen.Get() }, func() {
						a.blamePanel()
					})
				})
			})
		})
		// The bottom-panel grip pill lives in mainArea's layer,
		// centered on the editor/panel divider line, so neither
		// card's clipping can cut it. It shows on hover over the
		// pill itself and drives its split through its own
		// OnPointer drag (press captures the pointer); the
		// framework grips keep working along the divider lines
		// themselves. Double-click resets to the default size.
		// (The sidebar pill lives on the View root row instead —
		// see sidebarGrip, T-0075.)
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
		// the file list below it already showed. Dismissed with ×,
		// Esc, leaving Source Control, or a click outside the
		// card (T-0069); not a tab, not a vanishing toast.
		// path row: the wrapper now spans the whole mainArea
		// (Top/Bottom 0), so its top padding is the old
		// Top(36)+Padding(36) combined — card position unchanged.
		ui.Show(func() bool { return a.commitStatVisible() }, func() {
			ui.Row().Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Right(0), s.ZIndex(40),
				s.Padding(72, 24, 0), s.Justify(s.Center)).Children(func() {
				// Click-outside scrim (T-0069, the picker's
				// T-0055 pattern): a transparent full-area layer
				// under the card. Like the picker/settings
				// scrims it CONSUMES the outside click — the
				// card closes and the click does not penetrate
				// to the editor/tab bar underneath. The card
				// hit-tests above it, so clicks inside (file
				// rows into diffs) are unchanged.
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
							s.FontSize(13), s.TextColor(colChromeMuted)).FocusRing(false).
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
								ui.Text(func() string {
									return fmt.Sprintf("Files (%d)", len(a.gitState.commitFiles.Get()))
								}).Style(s.FontWeight(s.Bold), s.FontSize(12), s.TextColor(colChromeText), s.Padding(4, 0, 0))
							})
							ui.Dynamic(func() {
								// Tracked read inside the Dynamic: the
								// file rows rebuild when the selected
								// commit changes, instead of capturing
								// a stale Peek() hash at build time.
								hash := a.gitState.commitSel.Get()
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
		// Narrow-window project list card (T-0061), same overlay
		// slot as the quick-pick. DynamicOn on (open, bundlesVer):
		// a Show(open) bool never flips when a project closes
		// while 3+ remain, leaving a dead row; the ver key forces
		// the row list to rebuild on every bundle change.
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
		// Settings panel: mounted at the View root (see View) so it
		// centers on the whole window.
	})
}

// paneView renders one editor pane (0 left, 1 right; batch25 W1).
// Its surface follows the pane's effective doc: a Markdown preview
// tab shown in the pane wins, then the whole-pane surfaces
// (commit diff on the focused pane, per-doc diff, image, binary,
// whole-pane Markdown preview), then the editor itself.
func (a *App) paneView(pane int) {
	wrap := ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill)).
		OnPointer(func(ev ui.PointerEvent) {
			if ev.Kind == ui.PointerPress {
				a.paneFocus.Set(pane)
			}
		})
	wrap.Children(func() {
		ui.Dynamic(func() {
			previewRel := a.panePreviewSig(pane).Get()
			docRel := a.paneDocRel(pane)
			effRel := docRel
			if previewRel != "" {
				effRel = previewRel
			}
			focused := a.focusedPanePeek() == pane
			if a.gitState.commitDiff.Peek() != "" {
				// Reactive focus read for commit-diff visibility:
				// while a commit diff is open, paneFocus flips
				// rerun this pane so the diff surface follows the
				// focused pane (batch34 W1). Scoped to the diff
				// branch so ordinary focus flips do not rebuild
				// (and remount) both editors.
				focusedPane := 0
				if a.splitOpen.Get() && a.paneFocus.Get() == 1 {
					focusedPane = 1
				}
				focused = focusedPane == pane
			}
			if focused && a.gitState.commitDiff.Get() != "" && a.diffState != nil {
				ui.Column().Style(editorPane).Children(func() {
					ui.Row().Style(s.Padding(2, 8), s.Height(32), s.Align(s.Center), s.Gap(8), s.Background(colEditorBG)).Children(func() {
						flatButton("← Source Control", func() {
							a.gitState.commitDiff.Set("")
							a.setActivity("git")
						})
						ui.Text(func() string { return a.gitState.commitDiff.Get() }).Style(mutedText)
					})
					editor.DiffView(a.diffState).Style(s.Grow(1), s.Width(s.Fill), s.Cursor(s.CursorPointer))
				})
				return
			}
			var doc *buffers.Doc
			if effRel != "" && a.bufs != nil {
				doc, _ = a.bufs.Get(effRel)
			}
			if doc == nil {
				if pane == 0 && !a.splitOpen.Peek() {
					a.welcomeView()
				} else {
					ui.Column().Style(editorPane, s.Align(s.Center), s.Justify(s.Center)).Children(func() {
						ui.Text("No file selected in this pane.").Style(mutedText)
					})
				}
				return
			}
			if previewRel != "" {
				a.markdownSurface(doc, func() { a.panePreviewSig(pane).Set("") })
				return
			}
			if a.gitState.diffRel.Get() == doc.Rel && a.diffState != nil {
				ui.Column().Style(editorPane).Children(func() {
					ui.Row().Style(s.Padding(2, 8), s.Height(32), s.Align(s.Center), s.Gap(8), s.Background(colEditorBG)).Children(func() {
						flatButton("← Editor", func() { a.gitState.diffRel.Set("") })
						ui.Text(doc.DisplayPath()).Style(mutedText)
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
							ui.Text(doc.DisplayPath()).Style(mutedText)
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
						ui.Text(doc.DisplayPath()).Style(mutedText)
						ui.Text(fmt.Sprintf("%s · preview not available for this format", formatBytes(doc.DiskSize))).Style(mutedText)
					})
				})
				return
			}
			if a.mdPreview.Get() && isMarkdownPath(doc.Rel) {
				a.markdownSurface(doc, func() { a.mdPreview.Set(false) })
				return
			}
			ui.Column().Style(editorPane).Children(func() {
				a.breadcrumbs(doc.Rel)
				el := editor.View(doc.State).Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.MarginTop(2), s.Cursor(s.CursorPointer))
				if pane == 1 {
					a.editorEl2 = el
				} else {
					a.editorEl = el
				}
				if pos, ok := a.pendingGoto[doc.Rel]; ok {
					delete(a.pendingGoto, doc.Rel)
					doc.State.GoTo(pos)
				}
				if line, ok := a.pendingScroll[doc.Rel]; ok {
					delete(a.pendingScroll, doc.Rel)
					doc.State.ScrollTo(line)
				}
				// Preview tabs don't steal the keyboard: focus stays in
				// the tree/search that opened them (arrows keep moving
				// through previews, Enter pins). Permanent opens focus
				// the editor of the FOCUSED pane only — in a split the
				// other pane's editor must not steal it on mount.
				if !doc.Transient && (focused || !a.splitOpen.Peek()) {
					el.Focus()
				}
			})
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
		Buttons:            []string{"Cancel", okLabel},
		DestructiveButtons: []int{1},
	})
	return err == nil && res.Button == 1
}

func confirmClose(a *App, d *buffers.Doc) (int, error) {
	if a.confirmDialog != nil {
		if a.confirmDialog(d.DisplayPath()+" has unsaved changes.", "Close without saving") {
			return 1, nil
		}
		return 0, nil
	}
	res, err := mygo.Dialog.Message(mygo.MessageOptions{
		Type:               mygo.MessageWarning,
		Message:            d.DisplayPath() + " has unsaved changes.",
		Buttons:            []string{"Cancel", "Close without saving"},
		DestructiveButtons: []int{1},
	})
	if err != nil {
		return -1, err
	}
	return res.Button, nil
}

// Save-conflict dialog button indexes (A3/T-0080): the production
// layout is Cancel / Overwrite / Reload / Save As, with Cancel as
// both the default (Enter) and escape button — Esc aborts the save.
const (
	saveConflictCancel    = 0
	saveConflictOverwrite = 1
	saveConflictReload    = 2
	saveConflictSaveAs    = 3
)

// askSaveConflict confirms a save whose on-disk file changed (or
// vanished) since the doc's snapshot. Native message dialog in
// production (mygo.Dialog.Message, the confirmClose pattern);
// saveConflictDialog seam in tests. Returns a saveConflict* index.
func (a *App) askSaveConflict(message string) int {
	if a.saveConflictDialog != nil {
		return a.saveConflictDialog(message)
	}
	res, err := mygo.Dialog.Message(mygo.MessageOptions{
		Type:               mygo.MessageWarning,
		Message:            message,
		Buttons:            []string{"Cancel", "Overwrite", "Reload", "Save As"},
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
//
// Multi-window (T-0050 A4 tranche 1): every New()-built App owns an
// orchestrator, and this funnels through its wired-window set so a
// window never carries two quit handlers (View's pass and
// AttachWindow/openWindow's pass are the same registration). The
// handler itself is the orchestrator's per-window verdict
// (confirmCloseFor); Apps bypassing New keep the legacy direct
// registration on every live window.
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
// (active mirrored in a.bufs plus every parked bundle), deduplicated
// by Doc pointer so the active bundle's docs are not listed twice.
// The quit paths' shared scan; the orchestrator's confirmAllQuit
// aggregates it across windows. Scanning only a.bufs would silently
// destroy a parked project's unsaved edits on window close.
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

// confirmQuit decides a window close: dirty documents run the
// existing per-document discard flow (any cancel aborts the quit,
// no second total confirm after they all pass); a clean tree asks
// once more only when confirmBeforeQuit asks.
func (a *App) confirmQuit() bool {
	dirty := a.dirtyDocs()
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
		return a.confirmDialog(d.DisplayPath()+" has unsaved changes.", "Close without saving")
	}
	res, err := confirmClose(a, d)
	return err == nil && res == 1
}
