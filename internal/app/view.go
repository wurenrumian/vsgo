package app

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"

	"vsgo/internal/buffers"
	"vsgo/internal/gitsvc"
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

// armRowReclick arms one ui.List/ui.Tree row for re-click activation
// (T-0073): the framework's row press only CHOOSES the row (Select),
// and the Select watches in View activate on a change — so a click
// on the already-selected row changed nothing and never entered.
// The row element's OnPointer runs BEFORE the list's own press
// handler (framework beforePointer), so its press snapshot of
// "already selected" is exact; the release OnClick then activates
// only in that case, and the first click stays solely with the
// watch's activation (exactly one activation per click).
//
// pinRel (may be nil for folder/header/commit/branch rows) arms the
// batch30-W1 press gesture on the same press: a second press within
// pressPinWindow pins pinRel()'s file synchronously at that press
// (presspin.go), before this release's reclick activation runs —
// the reclick entries (openPreviewRel/jump/openDiff) never demote a
// pinned doc, so the pin survives release2 on every surface. The
// list's OnActivate (framework Clicks==2) remains as the Enter /
// framework-double-click path; both land pinned and idempotent.
func (a *App) armRowReclick(el ui.Element, pinRel func() string, selected func() bool, activate func()) {
	was := false
	el.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && ev.Button == 0 {
			was = selected()
			if pinRel != nil {
				a.noteRowPress(pinRel())
			}
		}
	})
	el.OnClick(func() {
		if was {
			activate()
		}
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

// sidebarGrip is the sidebar divider's pill handle (T-0075, moved
// from mainArea): 6x32, transparent until hovered, centered on the
// split divider. Its Left is bound to sidebarW (divider x =
// activity column 2*inset+width + sidebarW, pill centered with
// -3), so it rides the divider whatever pane content swaps in —
// the framework Split keeps its own grip along the whole divider;
// this pill is the visible affordance and a second drag path over
// the same signal (never a second mount: exactly one instance).
// Press starts the drag, release ends it, double-click resets to
// the default width (the Split's Reset does the same on its grip).
// sidebarDrag is the shared pointer handler for the sidebar pill
// and the divider strip: press captures the start, move resizes
// through setSidebarWidth (clamped), double-click resets.
func (a *App) sidebarDrag(ev ui.PointerEvent) {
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
}

// sidebarPane is the sidebar at its signalled width plus the
// full-height divider drag strip on its right edge (replacing the
// removed framework Split divider, batch34 W1): the strip covers
// dividerX-3..+3 so drags starting just inside or outside the
// card edge both land, exactly one drag path besides the pill.
func (a *App) sidebarPane() {
	ui.Box().Style(
		s.Dynamic(func() s.Attr {
			return s.Of(s.Width(clampSidebarWidth(a.sidebarW.Get())))
		}),
		s.Height(s.Fill), s.Background(colFrameBG)).Children(func() {
		a.sidebar()
		strip := ui.Box().Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Width(6),
			s.Dynamic(func() s.Attr {
				return s.Of(s.Left(clampSidebarWidth(a.sidebarW.Get()) - 3))
			}),
			s.Background(s.Transparent), s.Cursor(s.CursorPointer))
		strip.OnPointer(func(ev ui.PointerEvent) { a.sidebarDrag(ev) })
	})
}

func (a *App) sidebarGrip() {
	grip := ui.Box().Style(s.Position(s.Absolute), s.Top(s.Percent(50)), s.MarginTop(-16),
		s.Dynamic(func() s.Attr {
			return s.Of(s.Left(2*activityCardInset + activityCardWidth + a.sidebarW.Get() - 3))
		}),
		s.Width(6), s.Height(32), s.Radius(3), s.Background(s.Transparent),
		s.Hover(s.Background(colChromeMuted)), s.Pressed(s.Background(colChromePressed)))
	grip.Label("sidebar-grip").OnPointer(func(ev ui.PointerEvent) { a.sidebarDrag(ev) })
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
			row.ContextMenu(func(m *ui.Menu) {
				a.fileContextMenu(m, n)
				if n.IsDir {
					m.Item("Find in Folder…").OnClick(func() { a.openSearchInFolder(n.Rel) })
				}
			})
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
			} else {
				// Re-clicking the already-selected file re-previews
				// it (T-0073; the watch above only fires on a change).
				// A pinned target stays pinned (openPreviewRel never
				// demotes), so a double-click's pin survives release.
				a.armRowReclick(r.Element(), func() string { return n.Rel }, func() bool { return a.treeSel.Peek() == n.Rel }, func() {
					a.openPreviewRel(n.Rel, nil)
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
		q := ui.SearchField(a.search.query)
		q.Ref(&a.search.inputEl)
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
		if a.search.focus {
			a.search.focus = false
			q.Focus()
		}
		// Options row (classic VS Code toggles) + state.
		ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
			a.searchToggle("Aa", a.search.matchCase, "Match Case")
			a.searchToggle("ab", a.search.word, "Whole Word")
			a.searchToggle(".*", a.search.regex, "Regex (search: rg/PCRE, replace: RE2; $1/${name} expand)")
			ui.Text(func() string {
				if a.search.running.Get() {
					return "Searching…"
				}
				hits := a.search.results.Get()
				if len(hits) == 0 {
					if a.search.ran.Get() {
						return "No results found"
					}
					return ""
				}
				files := map[string]bool{}
				for _, h := range hits {
					files[h.Rel] = true
				}
				n := fmt.Sprint(len(hits))
				if a.search.capped.Get() {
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
			inc := ui.TextInput(a.search.include)
			inc.Placeholder("files to include")
			inc.OnSubmit(func() { a.RunSearch() })
			inc.Style(s.Grow(1), s.MinWidth(0), s.Height(24), s.Radius(radiusControl), s.BorderWidth(0), s.Background(colInputBG))
			exc := ui.TextInput(a.search.exclude)
			exc.Placeholder("files to exclude")
			exc.OnSubmit(func() { a.RunSearch() })
			exc.Style(s.Grow(1), s.MinWidth(0), s.Height(24), s.Radius(radiusControl), s.BorderWidth(0), s.Background(colInputBG))
		})
		// Replace row (literal, or regex with $1/${name} expansion).
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			rep := ui.TextInput(a.search.replace)
			rep.Placeholder("Replace…")
			rep.Style(s.Grow(1), s.MinWidth(0), s.Height(26), s.Radius(radiusControl), s.BorderWidth(0), s.Background(colInputBG))
			rep.OnSubmit(func() { a.ReplaceAllInSearch() })
			ui.Button("Replace All").Style(styleBoxButton, s.Height(26)).Tooltip("Replace all matches; regex mode uses RE2 syntax and expands $1/${name}").OnClick(func() { a.ReplaceAllInSearch() })
		})
		list := ui.List(a.search.rowsMemo,
			func(row searchRow) string { return row.ID },
			func(row searchRow, r ui.ListRow) {
				// Re-click of the already-selected row (T-0073): same
				// entry the Select watch performs on a change —
				// header folds, result previews at its line.
				a.armRowReclick(r.Element(), func() string {
					if row.Header {
						return ""
					}
					return row.Rel
				}, func() bool { return a.search.sel.Peek() == row.ID }, func() {
					if row.Header {
						a.search.collapsed[row.Rel] = !a.search.collapsed[row.Rel]
						a.search.foldVer.Update(func(v int) int { return v + 1 })
						return
					}
					pos := editor.Pos{Line: row.Line - 1, Col: 0}
					a.openPreviewRel(row.Rel, &pos)
				})
				if row.Header {
					ui.Row().Style(s.Gap(6), s.Padding(0, 8), s.Align(s.Center)).Children(func() {
						if a.search.collapsed[row.Rel] {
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
						a.searchFileReplaceButton(row.Rel)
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
			Select(a.search.sel).
			SelectionColor(colSelection).
			RowHeight(22).
			RowLabel(func(row searchRow) string { return row.Rel }).
			OnActivate(func(row searchRow) { a.activateSearchRow(row) })
		a.search.listEl = list.Element
		list.OnKey(func(k ui.KeyEvent) bool {
			if k.Key == ui.KeyEscape && k.Mods == 0 {
				a.focusSearchQuery()
				return true
			}
			return false
		})
		ui.Show(func() bool {
			return a.search.capped.Get()
		}, func() {
			ui.Text(fmt.Sprintf("Showing the first %d matches. Narrow the search or add include/exclude filters.", searchMaxHits)).
				Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true))
		})
		ui.Show(func() bool {
			return a.search.query.Get() == "" && !a.search.ran.Get()
		}, func() {
			ui.Text("Type to search the project. Results appear as you type.").Style(mutedText, s.Padding(0, 4))
		})
	})
}

// activateSearchRow opens one result row (or folds a file group).
func (a *App) activateSearchRow(row searchRow) {
	if row.Header {
		a.search.collapsed[row.Rel] = !a.search.collapsed[row.Rel]
		a.search.foldVer.Update(func(v int) int { return v + 1 })
		return
	}
	pos := editor.Pos{Line: row.Line - 1, Col: 0}
	a.openRel(row.Rel, &pos, false)
}

// focusSearchResults moves the selection to the first (last=false) or
// last match row — headers are skipped — and gives the results list
// the keyboard focus. No matches leaves the focus where it is.
func (a *App) focusSearchResults(last bool) {
	rows := a.search.rowsMemo.Peek()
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
	a.search.sel.Set(rows[idx].ID)
	if a.search.listEl.Valid() {
		a.search.listEl.Focus()
	}
}

// focusSearchQuery returns the keyboard to the search input (Esc in
// the results list).
func (a *App) focusSearchQuery() {
	if a.search.inputEl.Valid() {
		a.search.inputEl.Focus()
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

// welcomeView is the no-doc left pane (pre-split behavior).
func (a *App) welcomeView() {
	ui.Column().Style(editorPane, s.Align(s.Center), s.Justify(s.Center), s.Gap(16)).Children(func() {
		if src := a.appIconSourcePeek(); src != nil {
			img := ui.Image(func() ui.ImageSource { return a.appIconSource() }).Fit(ui.Contain)
			img.Label("vsgo").Style(s.Width(96), s.Height(96))
		} else {
			ui.Text("vsgo").Style(s.FontSize(28), s.FontWeight(s.Bold), s.TextColor(colChromeMuted))
		}
		ui.Text("Open a folder to get started").Style(mutedText)
		ui.Row().Style(s.Gap(8)).Children(func() {
			ui.PrimaryButton("Open Folder…").Style(s.Height(30), s.Padding(0, 14), s.Radius(radiusControl), s.Cursor(s.CursorPointer)).OnClick(func() { a.openFolder() })
			ui.Button("Connect SSH…").Style(styleBoxButton, s.Height(30)).OnClick(func() { a.sshOpen.Set(true) })
		})
		ui.Text(fmt.Sprintf("%s Quick Open  ·  %s Command Palette  ·  %s Settings", a.commandKeyText("workbench.action.quickOpen"), a.commandKeyText("workbench.action.showCommands"), a.commandKeyText("workbench.action.openSettings"))).Style(s.FontSize(12), s.TextColor(colChromeMuted))
		if len(a.settings.Recent) > 0 {
			ui.Text("Recent").Style(s.FontWeight(s.Bold), s.FontSize(13), s.TextColor(colChromeText))
			// Bounded scroll region (batch34 W1): a long recents
			// list in the plain centered column pushed the welcome
			// card off small windows; cap width at the old 460 and
			// height so the card always fits the pane.
			ui.ScrollView().Style(s.MaxWidth(460), s.MaxHeight(220)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
					for _, r := range a.settings.Recent {
						r := r
						ui.Button(r.Label()).Style(s.Width(s.Fill), s.Height(26), s.Padding(0, 10), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer), s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)), s.FontSize(13), s.TextColor(colChromeText), s.Justify(s.Start)).Tooltip(r.Label()).OnClick(func() {
							if r.Kind == "ssh" {
								a.openRecentSSH(r)
							} else {
								a.openProjectLocal(r.Path)
							}
						})
					}
				})
			})
		}
	})
}

// markdownSurface renders doc's Markdown (whole-pane preview and
// preview-tab share it): Mermaid fences as diagrams in place, every
// other segment the stock Markdown view, re-split on each edit via
// State.Version. onBack returns to the editor surface.
func (a *App) markdownSurface(doc *buffers.Doc, onBack func()) {
	ui.Column().Style(editorPane).Children(func() {
		a.breadcrumbs(doc.Rel)
		ui.Row().Style(s.Padding(2, 8), s.Height(32), s.Align(s.Center), s.Gap(8), s.Background(colEditorBG)).Children(func() {
			flatButton("← Editor", onBack)
			ui.Text(doc.DisplayPath() + " (preview)").Style(mutedText)
		})
		ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(16, 24, 24), s.Gap(14)).Children(func() {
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
	// External docs (T-0032③): plain-text absolute-path segments, no
	// clicks (there is no project directory to pick from). This
	// entry branch returns before the project path rendering below
	// (W2's symbol segments live there and are unaffected).
	if buffers.IsExternalKey(rel) {
		abs := strings.TrimPrefix(rel, buffers.ExtKeyPrefix)
		if d, ok := a.bufs.Get(rel); ok && d.Abs != "" {
			abs = d.Abs
		}
		parts := strings.FieldsFunc(abs, func(r rune) bool { return r == '/' || r == '\\' })
		ui.Row().Style(s.Height(22), s.Padding(0, 12), s.Gap(6), s.Align(s.Center), s.Background(colEditorBG), s.Cursor(s.CursorDefault)).Children(func() {
			for i, p := range parts {
				if i > 0 {
					ui.Text("›").Style(s.FontSize(13), s.TextColor(colChromeMuted))
				}
				ink := colChromeMuted
				if i == len(parts)-1 {
					ink = colChromeText
				}
				ui.Text(p).Style(s.FontSize(13), s.TextColor(ink), s.Padding(0, 4))
			}
		})
		return
	}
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
		// Symbol segments (T-0063): the cached outline chain at the
		// caret, after the path segments. DynamicOn keyed on a
		// comparable chain signature (rel + symbol names/lines):
		// outline loads (docSymsVer) and caret moves re-evaluate
		// the key, but moving the caret WITHIN the same symbol
		// leaves the signature (and therefore the buttons) alone
		// instead of tearing them down on every keystroke.
		// Unknown rels / no cache degrade to the path strip alone.
		ui.DynamicOn(func() string {
			sig := rel + "|"
			if a.docSymsVer != nil {
				_ = a.docSymsVer.Get()
			}
			if a.bufs == nil {
				return sig
			}
			d, ok := a.bufs.Get(rel)
			if !ok || d.State == nil {
				return sig
			}
			_ = d.State.Version() // edits/caret moves re-evaluate the key
			chain := a.breadcrumbSymbolChain(rel)
			parts := make([]string, len(chain))
			for i, sy := range chain {
				parts[i] = fmt.Sprintf("%s@%d", sy.Name, sy.Line)
			}
			return sig + strings.Join(parts, ",")
		}, func(string) {
			// DynamicOn's fn runs untracked: breadcrumbSymbolChain
			// reads the caret (State.CursorPos -> editor track),
			// which would report as an untracked read here. The
			// key func above already tracked it; render untracked.
			ui.Untrack(func() struct{} {
				if a.bufs == nil {
					return struct{}{}
				}
				d, ok := a.bufs.Get(rel)
				if !ok {
					return struct{}{}
				}
				for _, sy := range a.breadcrumbSymbolChain(rel) {
					ui.Text("›").Style(s.FontSize(13), s.TextColor(colChromeMuted))
					seg := sy
					ui.Button(seg.Name).Style(s.Height(20), s.Padding(0, 4), s.Radius(radiusControl), s.BorderWidth(0),
						s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
						s.FontSize(13), s.TextColor(colChromeText), s.Cursor(s.CursorPointer),
						s.Justify(s.Center), s.Align(s.Center)).FocusRing(false).
						Label("crumbsym:" + seg.Name).
						OnClick(func() { a.jumpToSymbolSeg(d, seg) })
				}
				return struct{}{}
			})
		})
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
	// Vertical padding is tight (4px), and the left padding 12
	// aligns the first chip's edge with the breadcrumb text.
	// Batch25 W1: Markdown preview tabs (keyed by source rel) ride
	// directly after their source tab in this one shared bar.
	ui.Row().Style(s.Background(colFrameBG), s.Padding(4, 8, 4, 12), s.Gap(6), s.Align(s.Center)).Children(func() {
		// Horizontal scroll: many tabs stay reachable instead of
		// overflowing the editor header (Overflow ScrollX on the
		// ScrollView; chip height 28 + the strip's 4px padding
		// keeps the bar's previous height).
		ui.ScrollView().Style(s.Overflow(s.ScrollX), s.Grow(1), s.MinWidth(0), s.Height(28)).Children(func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Dynamic(func() {
					docs := a.tabs.Get()
					previews := a.mdPreviewTabs.Get()
					for _, d := range docs {
						a.tabChip(d, "")
						if idx := indexOfString(previews, d.Rel); idx >= 0 {
							a.tabChip(d, d.Rel)
						}
					}
				})
			})
		})
	})
}

func indexOfString(list []string, s string) int {
	for i, v := range list {
		if v == s {
			return i
		}
	}
	return -1
}

// tabChip is one tab-bar chip: a source doc tab (previewOf "") or
// its Markdown preview tab (previewOf = source rel). Clicking the
// source activates it in the focused pane; clicking the preview
// shows the rendering in the focused pane. Each × closes only its
// own entry (source close cascades to its preview tab).
func (a *App) tabChip(d *buffers.Doc, previewOf string) {
	isPreview := previewOf != ""
	active := func() bool {
		if isPreview {
			return a.leftPreviewRel.Get() == previewOf || a.rightPreviewRel.Get() == previewOf
		}
		if a.activeRel.Get() == d.Rel && a.leftPreviewRel.Get() == "" {
			return true
		}
		return a.splitOpen.Get() && a.pane2Rel.Get() == d.Rel && a.rightPreviewRel.Get() == ""
	}
	closeEntry := func() {
		if isPreview {
			a.closeMarkdownPreviewTab(previewOf)
		} else {
			a.CloseDoc(d.Rel)
		}
	}
	ui.Row().Style(s.Height(28), s.Padding(0, 6, 0, 12), s.Gap(4), s.Align(s.Center), s.Radius(radiusTab), s.Cursor(s.CursorPointer), s.Background(func() s.Color {
		if active() {
			return colEditorBG
		}
		return s.Transparent
	})).OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && ev.Button == 2 {
			closeEntry()
		}
	}).ContextMenu(func(m *ui.Menu) {
		if isPreview {
			m.Item("Close Preview").OnClick(closeEntry)
			return
		}
		m.Item("Close").OnClick(func() { a.CloseDoc(d.Rel) })
		m.Item("Close Others").OnClick(func() { a.closeOthers(d.Rel) })
		m.Item("Close to the Right").OnClick(func() { a.closeEditorsToTheRight(d.Rel) })
		m.Item("Close Saved").OnClick(func() { a.closeSavedEditors() })
		m.Item("Close All").OnClick(func() { a.closeAllDocs() })
		m.Separator()
		saveCmd, _ := a.commandByID("workbench.action.files.save")
		m.Item("Save").Shortcut(saveCmd.DefaultMods, saveCmd.DefaultKey).OnClick(func() { a.saveDoc(d) })
	}).Children(func() {
		a.fileIcon(d.Name())
		// Tooltip is a live binding (batch34 W1): it reads tabs, so
		// the "double-click tab to pin" hint drops the moment the
		// doc pins (W2 bumps a.tabs in pinEditedPreview) instead
		// of sticking to a stale build-time Transient snapshot.
		tooltip := func() string {
			_ = a.tabs.Get()
			_ = d.State.Version()
			tip := d.DisplayPath()
			if isPreview {
				tip += " (preview)"
			} else if d.Transient {
				tip += " — double-click tab to pin"
			}
			return tip
		}
		ui.Button(func() string {
			name := d.Name()
			_ = a.tabs.Get()      // pin/conflict bumps rebuild the label
			_ = d.State.Version() // follow edits
			if d.Conflict {
				name += " ⚠"
			}
			if isPreview {
				name += " (Preview)"
			}
			return name
		}).Style(s.Height(28), s.Padding(0, 2), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
			s.Justify(s.Center), s.Align(s.Center),
			s.Background(s.Transparent), s.Hover(s.Background(s.Transparent)),
			s.Pressed(s.Background(s.Transparent)),
			s.Italic(func() bool {
				_ = a.tabs.Get()
				_ = a.activeRel.Get()
				_ = d.State.Version()
				return isPreview || (d.Transient && !d.Buffer.Modified())
			}),
			s.FontSize(13), s.TextColor(func() s.Color {
				if active() {
					return colTabActiveText
				}
				return colTabInactive
			})).FocusRing(false).Tooltip(tooltip).OnClick(func() {
			if isPreview {
				a.activateMarkdownPreviewTab(previewOf)
			} else {
				a.activateTab(d.Rel)
			}
		}).OnPointer(func(ev ui.PointerEvent) {
			if ev.Kind == ui.PointerPress && ev.Button == 2 {
				closeEntry()
			}
			// Batch30 W1 (a): double-press on the tab pins it at the
			// second press (presspin.go gesture — a single press
			// still only activates on release, T-0071 rule 3).
			if ev.Kind == ui.PointerPress && ev.Button == 0 && !isPreview {
				a.noteTabPress(d.Rel)
			}
		})
		if !isPreview {
			ui.Show(func() bool {
				_ = d.State.Version() // follow edits
				return d.Buffer.Modified()
			}, func() {
				ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(colChromeMuted))
			})
		}
		ui.Button("×").Style(s.Width(22), s.Height(22), s.Padding(0), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
			s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
			s.FontSize(13), s.TextColor(colChromeMuted)).OnClick(closeEntry)
	})
}

// closeEditorsToTheRight closes every tab after rel in tab order;
// dirty docs prompt via CloseDoc, exactly like closeOthers.
func (a *App) closeEditorsToTheRight(rel string) {
	if a.bufs == nil {
		return
	}
	docs := a.bufs.Docs()
	idx := -1
	for i, doc := range docs {
		if doc.Rel == rel {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	for _, doc := range docs[idx+1:] {
		a.CloseDoc(doc.Rel)
	}
}

// closeSavedEditors closes only unmodified tabs; dirty tabs stay.
func (a *App) closeSavedEditors() {
	if a.bufs == nil {
		return
	}
	for _, doc := range a.bufs.Docs() {
		if !doc.Buffer.Modified() {
			a.CloseDoc(doc.Rel)
		}
	}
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
