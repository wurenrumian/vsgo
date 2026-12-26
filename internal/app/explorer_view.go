package app

import (
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"vsgo/internal/buffers"
	"vsgo/internal/locales"
	"vsgo/internal/workspace"
)

// refreshExplorer re-reads the whole tree from disk and refreshes git
func (a *App) refreshExplorer() {
	a.invalidateTree()
	a.refreshGit()
}

// revealInExplorer shows the active file in the Explorer tree
func (a *App) revealInExplorer() {
	rel := a.focusedFileRel()
	if rel == "" || a.proj == nil {
		a.toastMsg(locales.ToastNoActiveFileToReveal())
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
	a.revealSkipRel = rel
	a.treeSel.Set(rel)
	a.seedTreeMulti(rel)
	a.revealGuard = false
	a.saveSessionSoon()
	if a.treeEl != nil {
		if idx := a.visibleTreeIndex(rel); idx >= 0 {
			a.treeEl.ScrollTo(idx, s.Center)
		}
	}
}

// autoRevealRel highlights rel in the Explorer when auto-reveal is on and
// the Explorer sidebar is already visible, without opening hidden chrome.
func (a *App) autoRevealRel(rel string) {
	if rel == "" || a.proj == nil || !a.explorerAutoRevealEnabled() {
		return
	}
	if buffers.IsExternalKey(rel) || buffers.IsUntitledKey(rel) {
		return
	}
	if a.sidebarVisible == nil || !a.sidebarVisible.Peek() {
		return
	}
	if a.activity == nil || a.activity.Peek() != "explorer" {
		return
	}
	if a.treeRootOpen == nil || !a.treeRootOpen.Peek() {
		return
	}
	parts := strings.Split(rel, "/")
	for i := 1; i < len(parts); i++ {
		a.treeOpen.Add(strings.Join(parts[:i], "/"))
	}
	a.revealGuard = true
	a.revealSkipRel = rel
	a.treeSel.Set(rel)
	a.seedTreeMulti(rel)
	a.revealGuard = false
	if a.treeEl != nil {
		if idx := a.visibleTreeIndex(rel); idx >= 0 {
			a.treeEl.ScrollTo(idx, s.Center)
		}
	}
}

// visibleTreeNodes is the flattened rows the tree shows now: compacted
// roots with expanded folders opened, in display order.
func (a *App) visibleTreeNodes() []workspace.Node {
	return a.visibleTreeNodesFor(a.treeOpen)
}

func (a *App) visibleTreeNodesFor(open *ui.Set[string]) []workspace.Node {
	if a.proj == nil || a.treeRootOpen == nil || !a.treeRootOpen.Peek() {
		return nil
	}
	var out []workspace.Node
	var walk func(nodes []workspace.Node)
	walk = func(nodes []workspace.Node) {
		for _, n := range compactTreeNodes(nodes, a.cachedTreeChildren) {
			out = append(out, n)
			if n.IsDir && open != nil && open.PeekHas(n.Rel) {
				walk(a.cachedTreeChildren(n.Rel))
			}
		}
	}
	walk(a.proj.Roots())
	return out
}

// treeViewNodeAt returns the node at ui.Tree row index idx, walking
// treeViewOpen so indices stay aligned while a folder plays its collapse.
func (a *App) treeViewNodeAt(idx int) (workspace.Node, bool) {
	if idx < 0 {
		return workspace.Node{}, false
	}
	nodes := a.visibleTreeNodesFor(a.treeViewOpen)
	if idx >= len(nodes) {
		return workspace.Node{}, false
	}
	return nodes[idx], true
}

// visibleTreeIndex is rel's row in visibleTreeNodes, or -1.
func (a *App) visibleTreeIndex(rel string) int {
	for i, n := range a.visibleTreeNodes() {
		if n.Rel == rel {
			return i
		}
	}
	return -1
}

// effectiveTreeAnchor is the row plain clicks anchor new gestures on:
// the last plain/toggle-clicked row while it stays selected, else the
// current row.
func (a *App) effectiveTreeAnchor() string {
	if a.treeAnchor != "" && (a.treeMulti == nil || a.treeMulti.PeekLen() == 0 || a.treeMulti.PeekHas(a.treeAnchor)) {
		return a.treeAnchor
	}
	if a.treeSel != nil {
		return a.treeSel.Peek()
	}
	return ""
}

// seedTreeMulti makes rel the only selected row.
func (a *App) seedTreeMulti(rel string) {
	a.treeAnchor = rel
	if a.treeMulti == nil {
		return
	}
	if rel == "" {
		a.treeMulti.Clear()
		return
	}
	a.treeMulti.Replace(rel)
}

func (a *App) treeMultiPeekKeys() []string {
	if a.treeMulti == nil {
		return nil
	}
	return a.treeMulti.PeekKeys()
}

// restoreTreeMulti pours a parked project's selection back, seeding
// from its current row when the snapshot predates multi-select.
func (a *App) restoreTreeMulti(list []string, anchor, sel string) {
	a.treeAnchor = anchor
	if a.treeMulti == nil {
		return
	}
	switch {
	case len(list) > 0:
		a.treeMulti.Replace(list...)
	case sel != "":
		a.treeMulti.Replace(sel)
		if a.treeAnchor == "" {
			a.treeAnchor = sel
		}
	default:
		a.treeMulti.Clear()
	}
}

// clearTreeMulti drops every multi-selected row and the anchor.
func (a *App) clearTreeMulti() {
	a.treeAnchor = ""
	if a.treeMulti != nil {
		a.treeMulti.Clear()
	}
}

// resetTreeMultiToSel collapses the selection to the current row.
func (a *App) resetTreeMultiToSel() {
	if a.treeMulti == nil {
		return
	}
	sel := ""
	if a.treeSel != nil {
		sel = a.treeSel.Peek()
	}
	if sel == "" {
		a.clearTreeMulti()
		return
	}
	a.treeMulti.Replace(sel)
	a.treeAnchor = sel
}

// pruneTreeMulti drops selected rows that are not showing (folded,
// deleted, or from another project).
func (a *App) pruneTreeMulti() {
	if a.treeAnchor == "" && (a.treeMulti == nil || a.treeMulti.PeekLen() == 0) {
		return
	}
	vis := map[string]bool{}
	for _, n := range a.visibleTreeNodes() {
		vis[n.Rel] = true
	}
	if a.treeMulti != nil {
		for _, rel := range a.treeMulti.PeekKeys() {
			if !vis[rel] {
				a.treeMulti.Delete(rel)
			}
		}
	}
	if a.treeAnchor != "" && !vis[a.treeAnchor] {
		a.treeAnchor = ""
	}
}

// treeSelectedNodes is the current selection in visible order,
// falling back to the current row when nothing is multi-selected.
func (a *App) treeSelectedNodes() []workspace.Node {
	if a.treeMulti != nil && a.treeMulti.PeekLen() > 0 {
		var out []workspace.Node
		for _, n := range a.visibleTreeNodes() {
			if a.treeMulti.PeekHas(n.Rel) {
				out = append(out, n)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	if a.proj != nil && a.treeSel != nil {
		if sel := a.treeSel.Peek(); sel != "" {
			if n, ok := a.proj.Find(sel); ok {
				return []workspace.Node{n}
			}
		}
	}
	return nil
}

func (a *App) explorerView() {
	ui.Column().Group().Style(fill, styleViewSwitchMotion).Role(ui.RoleRegion).Label("Explorer").Children(func() {
		ui.Text(locales.PanelExplorer()).Style(sectionHead)
		ui.Row().Style(s.Padding(2, 12, 6), s.Gap(4), s.Align(s.Center)).Children(func() {
			// The whole project row (chevron + name)
			toggle := ui.Button("").Style(
				s.Grow(1), s.MinWidth(0), s.Height(24), s.Padding(0, 4), s.Radius(radiusControl), s.BorderWidth(0),
				s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
				s.Cursor(s.CursorPointer), s.Justify(s.Start), s.Align(s.Center), ui.Animate(motionMicro),
			)
			toggle.Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
					ui.Icon(iconChevronRight).Style(
						ui.Animate(motionChevron),
						s.Width(12), s.Height(12), s.TextColor(colChromeMuted), s.NoShrink(true),
						s.Dynamic(func() s.Attr {
							if a.treeRootOpen.Get() {
								return s.Rotate(90)
							}
							return s.Rotate(0)
						}),
					)
					ui.Text(func() string {
						if p := a.projectName.Get(); p != "" {
							return filepath.Base(p)
						}
						return ""
					}).Style(s.FontWeight(s.Bold), s.FontSize(13), s.TextColor(colChromeText), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
				})
			})
			toggle.Label("Toggle Project Folders").Tooltip(locales.ExplorerToggleFoldersTip()).Expanded(func() bool { return a.treeRootOpen.Get() }).
				OnClick(func() {
					a.treeRootOpen.Set(!a.treeRootOpen.Peek())
					a.saveSessionSoon()
				})
			// (The project name rides inside the toggle button.)
			ui.Row().Style(s.Gap(2), s.Align(s.Center), s.NoShrink(true),
				s.Opacity(0),
				s.GroupHover(s.Opacity(1)),
				s.GroupFocusWithin(s.Opacity(1))).Children(func() {
				a.explorerIconAction(iconFilePlus, locales.ExplorerTipNewFile(), func() { a.promptNewFile(a.treeTargetDir()) })
				a.explorerIconAction(iconFolderPlus, locales.ExplorerTipNewFolder(), func() { a.promptNewFolder(a.treeTargetDir()) })
				a.explorerIconAction(iconRefresh, locales.ExplorerTipRefresh(), a.refreshExplorer)
				a.explorerIconAction(iconCollapseAll, locales.ExplorerTipCollapseAll(), a.collapseTree)
			})
		})
		a.sidebarOfflineBanner()
		ui.Show(func() bool {
			a.rootsVersion.Get()
			return a.treeLoading != nil && a.treeLoading.Get() && a.proj != nil && !a.proj.Cached(".")
		}, func() {
			if a.remoteHost.Peek() != "" {
				loadingPane(locales.ExplorerPreparingRemote())
			} else {
				loadingPane(locales.ExplorerLoadingFiles())
			}
		})
		a.fileTree()
		ui.Show(func() bool {
			a.rootsVersion.Get()
			if a.proj == nil || !a.treeRootOpen.Get() || (a.treeLoading != nil && a.treeLoading.Get()) {
				return false
			}
			return a.proj.Cached(".") && len(a.proj.Children(".")) == 0
		}, func() {
			emptyPane(locales.ExplorerEmptyFolder(),
				paneAction{Label: locales.ExplorerNewFile(), OnClick: func() { a.promptNewFile(a.treeTargetDir()) }},
				paneAction{Label: locales.ExplorerNewFolder(), OnClick: func() { a.promptNewFolder(a.treeTargetDir()) }})
		})
		a.treeDragOverlay()
	})
}

// explorerIconAction is one flat icon-only Explorer header button
func (a *App) explorerIconAction(icon *ui.SVG, tip string, onClick func()) {
	el := ui.Button("").Style(
		s.Width(22), s.Height(22), s.Padding(0), s.Radius(radiusControl), s.BorderWidth(0),
		s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
		s.Cursor(s.CursorPointer), s.Justify(s.Center), s.Align(s.Center), s.NoShrink(true),
		ui.Animate(motionMicro),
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
	a.syncTreeViewOpen(a.treeOpen.PeekKeys())
	ui.WatchFunc(func() []string {
		keys := a.treeOpen.Keys()
		slices.Sort(keys)
		return keys
	}, func(keys, _ []string) {
		a.syncTreeViewOpen(keys)
	}, slices.Equal)
	viewNodesMemo := ui.NewMemoFunc(func() []workspace.Node {
		_ = a.rootsVersion.Get()
		if a.treeRootOpen != nil {
			_ = a.treeRootOpen.Get()
		}
		if a.treeViewOpen != nil {
			_ = a.treeViewOpen.Keys()
		}
		if a.treeCollapseVer != nil {
			_ = a.treeCollapseVer.Get()
		}
		return a.visibleTreeNodesFor(a.treeViewOpen)
	}, func(x, y []workspace.Node) bool { return false })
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
			a.cacheTreeRowEl(n.Rel, r.Element())
			r.Element().Style(s.Dynamic(func() s.Attr {
				a.treeCollapseVer.Get()
				if a.treeRowCollapsing(n.Rel) {
					return styleTreeRowCollapsing
				}
				return styleTreeRowMotion
			}))
			// Attach the context menu to the full-width row container.
			row := ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.Padding(0, 4, 0, 0))
			row.ContextMenu(func(m *ui.Menu) {
				a.fileContextMenu(m, n)
				if n.IsDir {
					m.Item(locales.MenuFindInFolder()).OnClick(func() { a.openSearchInFolder(n.Rel) })
				}
			})
			row.Tooltip(n.Rel)
			// Press mods decide this click's kind: plain clicks keep
			// expand/preview semantics; Cmd/Ctrl and Shift clicks only
			// (multi-)select through the tree's own choice handling.
			pressMulti := false
			wasSel := false
			r.Element().OnPointer(func(ev ui.PointerEvent) {
				switch ev.Kind {
				case ui.PointerMove:
					a.moveTreeDrag(ev)
					return
				case ui.PointerRelease:
					a.endTreeDrag(ev)
					return
				case ui.PointerCancel:
					a.cancelTreeDrag()
					return
				case ui.PointerPress:
				default:
					return
				}
				if ev.Button != 0 {
					return
				}
				a.clearTreeDragState()
				pressMulti = ev.Mods&(ui.Cmd|ui.Shift) != 0
				// A click opens or closes once per click, so the second
				// press of a double click must not toggle through activate
				// on top of the two clicks.
				a.treeMouseActivate = true
				if ev.Mods&ui.Shift == 0 {
					a.treeAnchor = n.Rel
				}
				if !n.IsDir {
					wasSel = !pressMulti && a.treeSel.Peek() == n.Rel
					if !pressMulti {
						a.noteRowPress(n.Rel, ev)
					}
				}
				if !pressMulti {
					a.beginTreeDrag(n, ev)
				}
			})
			if n.IsDir {
				// Clear mouse-activate when clicking the row node.
				r.Element().OnClick(func() {
					a.treeMouseActivate = false
					if pressMulti {
						return
					}
					if a.treeDragConsumesClick() {
						return
					}
					if a.treeRenameRel != nil && a.treeRenameRel.Peek() == n.Rel {
						return
					}
					a.toggleTreeFolder(n.Rel)
				})
			} else {
				// Re-clicking the already-selected file re-previews
				r.Element().OnClick(func() {
					a.treeMouseActivate = false
					if !wasSel || pressMulti {
						return
					}
					if a.treeDragConsumesClick() {
						return
					}
					if a.treeRenameRel != nil && a.treeRenameRel.Peek() == n.Rel {
						return
					}
					a.openRelAsync(n.Rel, nil, true, false)
				})
			}
			row.Children(func() {
				renaming := func() bool {
					return a.treeRenameRel != nil && a.treeRenameRel.Get() == n.Rel
				}
				ui.Show(renaming, func() {
					input := ui.TextInput(a.treeRenameInput)
					input.Label(locales.ExplorerRenameLabel(n.Name))
					input.Style(s.Grow(1), s.MinWidth(0), s.Height(22), s.Padding(0, 4), s.Radius(radiusControl), s.BorderWidth(0), s.Background(colInputBG), ui.Animate(motionTheme), s.FontSize(13), s.TextColor(colChromeText))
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
					ui.Box().Style(s.Grow(1))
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
	tree.MoveAnimation(motionListMove)
	a.treeEl = tree
	tree.Style(s.Grow(1), s.Width(s.Fill), s.Padding(2, 6), s.Cursor(s.CursorPointer)).
		RowHeight(a.listRowHeight(26)).
		Select(a.treeSel).
		SelectMany(a.treeMulti).
		Expanded(a.treeViewOpen).
		Prefix(func(r ui.TreeRow) {
			depth := r.Depth()
			ui.Row().Style(s.NoShrink(true), s.Gap(2), s.Align(s.Center), s.Padding(0, 4, 0, 2)).Children(func() {
				if w := treeIndentWidth(depth); w > 0 {
					ui.Box().Style(s.Width(w), s.NoShrink(true))
				}
				if depth > treeMaxIndentDepth {
					ui.Text("↳").Style(s.FontSize(11), s.TextColor(colChromeMuted), s.NoShrink(true))
				}
				arrow := r.Arrow()
				if r.HasChildren() {
					// Last OnClick wins over the framework arrow toggle so the
					// tree side effects always run; each click toggles once.
					arrow.OnClick(func() {
						rel := ""
						if node, ok := a.treeViewNodeAt(r.Index()); ok {
							rel = node.Rel
						}
						a.toggleTreeFolder(rel)
					})
				}
				arrow.Style(s.Width(16), s.Height(16), s.NoShrink(true)).Children(func() {
					if !r.HasChildren() {
						ui.Box().Style(s.Width(16), s.Height(16))
						return
					}
					ui.Icon(iconChevronRight).Style(
						ui.Animate(motionChevron),
						s.Width(12), s.Height(12), s.TextColor(colChromeMuted),
						s.Dynamic(func() s.Attr {
							if r.Expanded() {
								nodes := viewNodesMemo.Get()
								if idx := r.Index(); idx >= 0 && idx < len(nodes) && a.treeOpen != nil && !a.treeOpen.Has(nodes[idx].Rel) {
									return s.Rotate(0)
								}
								return s.Rotate(90)
							}
							return s.Rotate(0)
						}),
					)
				})
			})
		}).
		RowLabel(func(n workspace.Node) string { return n.Name }).
		OnActivate(func(n workspace.Node) {
			if n.IsDir {
				// The row's own click already toggled this folder; activate
				// only matters for a keyboard Enter, which has no press.
				if a.treeMouseActivate {
					a.treeMouseActivate = false
					return
				}
				a.toggleTreeFolder(n.Rel)
				return
			}
			a.treeMouseActivate = false
			a.openRelAsync(n.Rel, nil, false, false)
		})
	// Prefix resets the row style, so apply the motion after it.
	tree.OnKey(func(k ui.KeyEvent) bool {
		switch k.Key {
		case ui.KeyC:
			if k.Mods == ui.Cmd {
				if a.treeRenameRel != nil && a.treeRenameRel.Peek() != "" {
					return false
				}
				return a.copyTreeSelection()
			}
		case ui.KeyV:
			if k.Mods == ui.Cmd {
				if a.treeRenameRel != nil && a.treeRenameRel.Peek() != "" {
					return false
				}
				return a.pasteTreeSelection()
			}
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
					return true
				}
			}
		case ui.KeyDelete:
			if a.treeRenameRel != nil && a.treeRenameRel.Peek() != "" {
				return true
			}
			if len(a.treeSelectedNodes()) > 0 {
				a.deleteSelected()
				return true
			}
		case ui.KeyLeft, ui.KeyRight:
			return a.treeArrowKey(k)
		case ui.KeyEscape:
			if a.treeDrag != nil && a.treeDrag.Active {
				a.cancelTreeDrag()
				return true
			}
			if a.treeRenameRel != nil && a.treeRenameRel.Peek() != "" {
				a.cancelTreeRename()
				return true
			}
			if a.treeMulti != nil && a.treeMulti.PeekLen() > 1 {
				a.resetTreeMultiToSel()
				return true
			}
		}
		return false
	})
}

// sidebarDrag drives the sidebar gutter drag strip: press starts a
// drag, double-click resets to the default width.
func (a *App) sidebarDrag(ev ui.PointerEvent) {
	setHot := func(v bool) {
		if a.gripSideHot != nil {
			a.gripSideHot.Set(v)
		}
	}
	switch ev.Kind {
	case ui.PointerPress:
		if ev.Clicks >= 2 {
			a.setSidebarWidth(sidebarDefaultWidth)
			return
		}
		a.gripSideOn = true
		a.gripSideStartX = ev.Window.X
		a.gripSideStartW = a.sidebarW.Peek()
		setHot(true)
	case ui.PointerMove:
		if a.gripSideOn {
			// Advance the anchor each move (rather than from the press) so
			// hitting a clamp does not make reversing feel stuck.
			a.setSidebarWidth(a.gripSideStartW + (ev.Window.X - a.gripSideStartX))
			a.gripSideStartX = ev.Window.X
			a.gripSideStartW = a.sidebarW.Peek()
		}
	case ui.PointerRelease, ui.PointerCancel:
		a.gripSideOn = false
		setHot(a.gripSideHovered)
	}
}

// sidebarPane is the sidebar at its signalled width plus the
// full-height gutter drag strip centered in the frame gap on its
// right edge (editorAreaInset wide, starting at the pane's right
// edge), so the strip matches the split-pane gutter geometry.
func (a *App) sidebarPane() {
	ui.Box().Style(
		ui.Animate(motionCollapse),
		s.Enter(s.Collapse(true), s.Opacity(0), s.X(-10)),
		s.Exit(s.Collapse(true), s.Opacity(0), s.X(-10)),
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
		strip.OnHover(func(in bool) {
			a.gripSideHovered = in
			if !a.gripSideOn && a.gripSideHot != nil {
				a.gripSideHot.Set(in)
			}
		})
		strip.Children(func() {
			ui.Show(func() bool { return a.gripSideHot != nil && a.gripSideHot.Get() }, func() {
				ui.Box().Style(
					s.Position(s.Absolute), s.Left((editorAreaInset-2)/2), s.Top(0), s.Bottom(0),
					s.Width(2), s.Radius(1), s.Background(s.Palette.Accent),
					ui.Animate(motionFade), s.Enter(s.Opacity(0)), s.Exit(s.Opacity(0)),
				).AccessHidden(true)
			})
		})
	})
}

func (a *App) sidebar() {
	ui.Column().Style(fill, s.Background(colSidebarBG), ui.Animate(motionTheme), s.MarginY(8), s.Radius(radiusCard), s.Overflow(s.Clip)).Role(ui.RoleComplementary).Label("Sidebar").Children(func() {
		ui.Show(func() bool { return !a.hasProject.Get() }, func() {
			ui.Text(locales.ExplorerNoProject()).Style(s.Padding(12))
			ui.Text(locales.ExplorerNoProjectHint()).Style(mutedText, s.Padding(0, 12))
		}, func() {
			ui.DynamicOn(func() string { return a.activity.Get() }, func(id string) {
				switch id {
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
