package app

import (
	"path/filepath"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"vsgo/internal/workspace"
)

// collapseTree clears every expanded folder (Explorer "Collapse").
func (a *App) collapseTree() {
	a.treeOpen.Clear()
	a.saveSessionSoon()
}

// refreshExplorer re-reads the whole tree from disk and refreshes git
// decoration (the manual stand-in for a file watcher).
func (a *App) refreshExplorer() {
	a.invalidateTree()
	a.refreshGit()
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
