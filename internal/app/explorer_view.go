package app

import (
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"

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
func (a *App) refreshExplorer() {
	a.invalidateTree()
	a.refreshGit()
}

// revealInExplorer shows the active file in the Explorer tree
func (a *App) revealInExplorer() {
	rel := a.focusedFileRel()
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
		for _, n := range compactTreeNodes(nodes, a.cachedTreeChildren) {
			if n.Rel == rel {
				found = idx
				return
			}
			idx++
			if n.IsDir && a.treeOpen.Has(n.Rel) {
				walk(a.cachedTreeChildren(n.Rel))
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
	ui.Column().Group().Style(fill).Children(func() {
		ui.Text("EXPLORER").Style(sectionHead)
		ui.Row().Style(s.Padding(2, 12, 6), s.Gap(4), s.Align(s.Center)).Children(func() {
			// The whole project row (chevron + name)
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
		ui.Show(func() bool {
			a.rootsVersion.Get()
			return a.remoteHost.Get() != "" && a.treeLoading != nil && a.treeLoading.Get() && a.proj != nil && !a.proj.Cached(".")
		}, func() {
			ui.Text("Preparing remote files…").Style(mutedText, s.Padding(4, 12))
		})
		a.fileTree()
	})
}

// explorerIconAction is one flat icon-only Explorer header button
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

// treeRenameSelection is the initial editor selection (in runes) for
// an inline rename: the stem for files, the whole name for folders.
func treeRenameSelection(n workspace.Node) (int, int) {
	if n.IsDir {
		// A compact row's Name joins the chain; the rename editor
		// holds only the tail's base name.
		name := n.Name
		if b := path.Base(n.Rel); b != "." && b != "/" {
			name = b
		}
		return 0, utf8.RuneCountInString(name)
	}
	end := utf8.RuneCountInString(n.Name)
	if i := strings.LastIndex(n.Name, "."); i > 0 {
		return 0, utf8.RuneCountInString(n.Name[:i])
	}
	return 0, end
}

const (
	treeMaxIndentDepth     = 8
	treeIndentStep         = 14
	treeNameMaxRunes       = 36
	treeDeepNameMaxRunes   = 24
	treeParentHintMaxRunes = 18
)

// treeIndentWidth caps left indent at treeMaxIndentDepth levels so deep
// rows keep room for their name in the sidebar.
func treeIndentWidth(depth int) float32 {
	if depth <= 0 {
		return 0
	}
	if depth > treeMaxIndentDepth {
		depth = treeMaxIndentDepth
	}
	return float32(depth * treeIndentStep)
}

// middleEllipsis shortens name to maxRunes runes, keeping head and tail
// (the tail carries any extension) joined by one ellipsis rune.
func middleEllipsis(name string, maxRunes int) string {
	r := []rune(name)
	if maxRunes <= 0 || len(r) <= maxRunes {
		return name
	}
	if maxRunes < 4 {
		return string(r[:maxRunes])
	}
	tail := maxRunes / 3
	segStart := 0
	for i, ch := range r {
		if ch == '/' {
			segStart = i + 1
		}
	}
	for i := len(r) - 1; i >= segStart; i-- {
		if r[i] == '.' {
			if ext := len(r) - i; i > segStart && ext+1 < maxRunes && ext > tail {
				tail = ext
			}
			break
		}
	}
	head := maxRunes - 1 - tail
	if head < 1 {
		head, tail = 1, maxRunes-2
	}
	return string(r[:head]) + "…" + string(r[len(r)-tail:])
}

// treeParentHint is rel's last two parent segments, for deep rows whose
// own indent no longer shows where they sit.
func treeParentHint(rel string) string {
	parts := strings.Split(rel, "/")
	if len(parts) < 2 {
		return ""
	}
	parent := parts[:len(parts)-1]
	if len(parent) > 2 {
		parent = parent[len(parent)-2:]
	}
	return strings.Join(parent, "/")
}

// treeRowLabel is the displayed name and optional parent hint for a row
// at depth. Compact chain names already contain their parents, so they
// get no hint, and neither do shallow rows.
func treeRowLabel(n workspace.Node, depth int) (string, string) {
	budget := treeNameMaxRunes
	hint := ""
	if depth > treeMaxIndentDepth {
		budget = treeDeepNameMaxRunes
		if !strings.Contains(n.Name, "/") {
			hint = middleEllipsis(treeParentHint(n.Rel), treeParentHintMaxRunes)
		}
	}
	return middleEllipsis(n.Name, budget), hint
}

func (a *App) fileTree() {
	roots := func() []workspace.Node {
		a.rootsVersion.Get()
		if a.proj == nil || !a.treeRootOpen.Get() {
			return nil
		}
		if a.remoteHost.Get() != "" && a.treeLoading != nil && a.treeLoading.Get() && !a.proj.Cached(".") {
			return nil
		}
		return compactTreeNodes(a.proj.Roots(), a.cachedTreeChildren)
	}
	tree := ui.Tree(roots,
		func(n workspace.Node) string { return n.Rel },
		func(n workspace.Node) []workspace.Node {
			if !n.IsDir {
				return nil
			}
			if a.remoteHost.Peek() != "" && !a.proj.Cached(n.Rel) {
				a.prefetchDirAsync(n.Rel)
				return nil
			}
			return compactTreeNodes(a.proj.Children(n.Rel), a.cachedTreeChildren)
		},
		func(n workspace.Node, r ui.TreeRow) {
			// The menu hangs on a full-width row container (not the
			row := ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center))
			row.ContextMenu(func(m *ui.Menu) {
				a.fileContextMenu(m, n)
				if n.IsDir {
					m.Item("Find in Folder…").OnClick(func() { a.openSearchInFolder(n.Rel) })
				}
			})
			row.Tooltip(n.Rel)
			if n.IsDir {
				// the row lands on the list's row node (the
				r.Element().OnClick(func() {
					if a.treeRenameRel != nil && a.treeRenameRel.Peek() == n.Rel {
						return
					}
					a.treeOpen.Toggle(n.Rel)
					a.syncWatches() // watch the newly expanded dir (no-op remote)
					a.saveSessionSoon()
				})
			} else {
				// Re-clicking the already-selected file re-previews
				a.armRowReclick(r.Element(), func() string { return n.Rel }, func() bool { return a.treeSel.Peek() == n.Rel }, func() {
					if a.treeRenameRel != nil && a.treeRenameRel.Peek() == n.Rel {
						return
					}
					a.openPreviewRel(n.Rel, nil)
				})
			}
			row.Children(func() {
				renaming := func() bool {
					return a.treeRenameRel != nil && a.treeRenameRel.Get() == n.Rel
				}
				ui.Show(renaming, func() {
					input := ui.TextInput(a.treeRenameInput)
					input.Style(s.Grow(1), s.MinWidth(0), s.Height(22), s.Padding(0, 4), s.Radius(radiusControl), s.BorderWidth(0), s.Background(colInputBG), s.FontSize(13), s.TextColor(colChromeText))
					wasFocused := input.Focused()
					input.Focus()
					if !wasFocused {
						lo, hi := treeRenameSelection(n)
						input.SetTextSelection(lo, hi)
					}
					input.OnSubmit(func() { a.commitTreeRename() })
					input.OnKey(func(k ui.KeyEvent) bool {
						if k.Key == ui.KeyEscape {
							a.cancelTreeRename()
							return true
						}
						return false
					})
				})
				ui.Show(func() bool { return !renaming() }, func() {
					if n.IsDir {
						a.folderIcon(n.Rel)
					} else {
						a.fileIcon(n.Name)
					}
					label, hint := treeRowLabel(n, r.Depth())
					ui.Text(label).Style(s.FontSize(13), s.SingleLine(true), s.MinWidth(0), s.TextColor(func() s.Color {
						if a.ignoredAt(n.Rel) {
							return colChromeMuted
						}
						return a.gitColor(n.Rel)
					}))
					if hint != "" {
						ui.Text(hint).Style(s.FontSize(11), s.SingleLine(true), s.MinWidth(0), s.TextColor(colChromeMuted))
					}
					if n.IsDir {
						ui.Show(func() bool { return a.dirDirty(n.Rel) }, func() {
							ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(colorModified))
						})
					} else {
						ui.Show(func() bool { return a.gitFileBadge(n.Rel) != "" }, func() {
							ui.Text(func() string { return a.gitFileBadge(n.Rel) }).Style(
								s.FontSize(11), s.FontWeight(s.Bold), s.Padding(0, 2),
								s.TextColor(func() s.Color { return a.gitFileBadgeColor(n.Rel) }),
							)
						})
					}
				})
			})
		})
	tree.SelectionColor(colSelection)
	a.treeEl = tree
	tree.Style(s.Grow(1), s.Width(s.Fill), s.Padding(2, 6), s.Cursor(s.CursorPointer)).
		RowHeight(26).
		Select(a.treeSel).
		Expanded(a.treeOpen).
		Prefix(func(r ui.TreeRow) {
			depth := r.Depth()
			ui.Row().Style(s.NoShrink(true), s.Gap(2), s.Align(s.Center), s.Padding(0, 4, 0, 2)).Children(func() {
				if w := treeIndentWidth(depth); w > 0 {
					ui.Box().Style(s.Width(w), s.NoShrink(true))
				}
				if depth > treeMaxIndentDepth {
					ui.Text("↳").Style(s.FontSize(11), s.TextColor(colChromeMuted), s.NoShrink(true))
				}
				r.Arrow().Style(s.Width(16), s.Height(16), s.NoShrink(true)).Children(func() {
					ui.Text(func() string {
						if !r.HasChildren() {
							return ""
						}
						if r.Expanded() {
							return "▾"
						}
						return "▸"
					}).Style(s.FontSize(11), s.TextColor(colChromeMuted), s.Width(16), s.TextAlign(s.Center))
				})
			})
		}).
		RowLabel(func(n workspace.Node) string { return n.Name }).
		OnActivate(func(n workspace.Node) {
			if !n.IsDir {
				a.openRel(n.Rel, nil, false)
			}
		})
	tree.OnKey(func(k ui.KeyEvent) bool {
		switch k.Key {
		case ui.KeyEnter:
			if k.Mods&ui.Ctrl != 0 {
				a.openSelectedToSide()
				return true
			}
		case ui.KeyF2:
			if a.treeRenameRel != nil && a.treeRenameRel.Peek() != "" {
				return true
			}
			if a.proj != nil && a.treeSel != nil {
				if n, ok := a.proj.Find(a.treeSel.Peek()); ok {
					a.startTreeRename(n)
				}
			}
			return true
		case ui.KeyEscape:
			if a.treeRenameRel != nil && a.treeRenameRel.Peek() != "" {
				a.cancelTreeRename()
				return true
			}
		}
		return false
	})
}

// sidebarDrag drives the sidebar gutter drag strip: press starts a
// drag, double-click resets to the default width.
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
// full-height gutter drag strip centered in the frame gap on its
// right edge (editorAreaInset wide, starting at the pane's right
// edge), so the strip matches the split-pane gutter geometry.
func (a *App) sidebarPane() {
	ui.Box().Style(
		s.Dynamic(func() s.Attr {
			return s.Of(s.Width(clampSidebarWidth(a.sidebarW.Get())))
		}),
		s.Height(s.Fill), s.Background(colFrameBG)).Children(func() {
		a.sidebar()
		strip := ui.Box().Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Width(editorAreaInset),
			s.Dynamic(func() s.Attr {
				return s.Of(s.Left(clampSidebarWidth(a.sidebarW.Get())))
			}),
			s.Background(s.Transparent), s.Cursor(s.CursorResizeColumn))
		strip.Label("sidebar-grip").OnPointer(func(ev ui.PointerEvent) { a.sidebarDrag(ev) })
	})
}

func (a *App) sidebar() {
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
