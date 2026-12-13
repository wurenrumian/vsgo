package app

import (
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"vsgo/internal/buffers"
)

// groupTabBar is one group's own tab strip (D-09/D-11).
func (a *App) groupTabBar(g *editorGroup) {
	ui.Dynamic(func() {
		_ = g.Ver.Get()
		// The strip stays neutral: focus is drawn on the editor card's
		// frame, so the bar must not restyle as the pointer moves.
		bar := ui.Row().Style(s.Background(s.Transparent), s.Padding(4, 8, 4, 12), s.Gap(6), s.Align(s.Center))
		bar.Role(ui.RoleTabList).Label("Open Editors")
		bar.Children(func() {
			if a.narrowGroups() {
				a.groupSwitchPill(g)
			}
			ui.ScrollView().Style(s.Overflow(s.ScrollX), s.Grow(1), s.MinWidth(0), s.Height(28)).Children(func() {
				if a.tabChips == nil {
					a.tabChips = map[int]map[string]ui.Element{}
				}
				if a.tabTitles == nil {
					a.tabTitles = map[int]map[string]ui.Element{}
				}
				a.tabChips[g.ID] = map[string]ui.Element{}
				a.tabTitles[g.ID] = map[string]ui.Element{}
				ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
					for _, t := range g.Tabs {
						a.groupTabChip(g, t)
					}
				})
			})
			if a.groupCount() > 1 {
				closeBtn := ui.Button("×").Style(
					s.Width(20), s.Height(20), s.Padding(0), s.BorderWidth(0),
					s.Radius(radiusControl), s.Background(s.Transparent),
					s.Hover(s.Background(colChromeHover)), s.Pressed(s.Background(colChromePressed)),
					s.TextColor(colChromeMuted), s.FontSize(14), s.Cursor(s.CursorPointer),
					s.Justify(s.Center), s.Align(s.Center)).FocusRing(false)
				closeBtn.Label("Close Group").Tooltip("Close Group").
					OnClick(func() { a.closeGroup(g) })
			}
		})
		bar.ContextMenu(func(m *ui.Menu) { a.groupBarMenu(m, g) })
		bar.OnPointer(func(ev ui.PointerEvent) {
			if ev.Kind == ui.PointerPress && ev.Button == 0 && ev.Clicks >= 2 && !a.pointOnGroupTabChip(g, ev.Window) {
				a.focusGroup(g)
				a.newUntitledFile()
			}
		})
		if a.groupTabBars == nil {
			a.groupTabBars = map[int]ui.Element{}
		}
		a.groupTabBars[g.ID] = bar
	})
}

func (a *App) pointOnGroupTabChip(g *editorGroup, pt ui.Point) bool {
	if g == nil {
		return false
	}
	for _, el := range a.tabChips[g.ID] {
		if el.Valid() && el.Bounds().Contains(pt) {
			return true
		}
	}
	return false
}

func (a *App) scrollActiveTabIntoView(g *editorGroup) {
	if g == nil {
		return
	}
	gid, tid := g.ID, g.Active.Peek()
	if tid == "" {
		return
	}
	a.postRun(func() {
		if el := a.tabChips[gid][tid]; el.Valid() {
			el.ScrollIntoView(ui.ScrollIntoViewOptions{})
		}
	})
}

func (a *App) narrowGroups() bool {
	return a.groupCount() > 1 && a.winSize != nil && a.winSize.Peek().Width < splitNarrowWidth
}

// groupSwitchPill cycles groups in narrow windows (D-09).
func (a *App) groupSwitchPill(g *editorGroup) {
	idx := groupIndex(a.layout, g.ID) + 1
	ui.Button(func() string {
		return groupPillLabel(idx, a.groupCount())
	}).Style(s.Height(22), s.Padding(0, 8), s.Radius(radiusControl), s.BorderWidth(0),
		s.Background(colInputBG), s.Hover(s.Background(colChromeHover)),
		s.FontSize(11), s.TextColor(colChromeMuted), s.Cursor(s.CursorPointer)).
		Label("Switch Editor Group (" + groupPillLabel(idx, a.groupCount()) + ")").
		FocusRing(false).Tooltip("Switch Editor Group").OnClick(func() { a.focusNextGroup() })
}

func groupPillLabel(index, total int) string {
	return strconv.Itoa(index) + "/" + strconv.Itoa(total)
}

// groupTabChip draws one tab: file, diff, commit diff or Markdown preview.
func (a *App) groupTabChip(g *editorGroup, t groupTab) {
	if g == nil {
		return
	}
	var doc *buffers.Doc
	if a.bufs != nil {
		doc, _ = a.bufs.Get(t.Rel)
	}
	isPreview := t.Kind == tabMDPreview
	active := g.Active.Peek() == t.ID
	closeEntry := func() { a.closeTabInGroup(g, t.ID) }
	chip := ui.Row().Style(s.Height(28), s.Padding(0, 6, 0, 12), s.Gap(4), s.Align(s.Center), s.Radius(radiusTab), s.Cursor(s.CursorPointer), s.Background(func() s.Color {
		if !active {
			return s.Transparent
		}
		if a.groupCount() > 1 && a.focusedGroupID.Get() != g.ID {
			return colSidebarBG
		}
		return colEditorBG
	}))
	pointer := func(ev ui.PointerEvent) { a.tabChipPointer(g, t, ev) }
	chip.OnPointer(pointer)
	var titleEl ui.Element
	chip.ContextMenu(func(m *ui.Menu) {
		a.groupTabMenu(m, g, t, doc)
	}).Children(func() {
		if t.Kind == tabFile || t.Kind == tabMDPreview {
			if doc != nil {
				a.fileIcon(doc.Name()).OnPointer(pointer)
			}
		} else {
			ui.Text("±").Style(s.Width(14), s.FontSize(12), s.TextAlign(s.Center), s.TextColor(colChromeMuted))
		}
		title := ui.Button(func() string {
			_ = g.Ver.Get()
			name := tabDisplayName(t, a.docNameForTab)
			if t.Kind == tabFile && doc != nil {
				if doc.Conflict {
					name += " ⚠"
				}
			}
			return name
		}).Style(s.Height(28), s.Padding(0, 2), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
			s.Justify(s.Center), s.Align(s.Center),
			s.Background(s.Transparent), s.Hover(s.Background(s.Transparent)),
			s.Pressed(s.Background(s.Transparent)),
			s.Italic(func() bool {
				if t.Kind == tabMDPreview {
					return true
				}
				return t.Kind == tabFile && doc != nil && doc.Transient && !doc.Buffer.Modified()
			}),
			s.FontSize(13), s.TextColor(func() s.Color {
				if active && (a.groupCount() <= 1 || a.focusedGroupID.Get() == g.ID) {
					return colTabActiveText
				}
				return colTabInactive
			})).FocusRing(false).Role(ui.RoleTab).AccessSelected(func() bool { return g.Active.Get() == t.ID }).Tooltip(a.groupTabTooltip(t, doc, isPreview)).OnClick(func() {
			a.activateTabInGroup(g, t.ID)
		})
		title.OnPointer(pointer)
		titleEl = title
		if t.Kind == tabFile && doc != nil {
			ui.Show(func() bool {
				_ = doc.State.Version() // follow edits
				return doc.Buffer.Modified()
			}, func() {
				ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(colChromeMuted)).OnPointer(pointer)
			})
		}
		ui.Button("×").Style(s.Width(22), s.Height(22), s.Padding(0), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
			s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
			s.FontSize(13), s.TextColor(colChromeMuted)).Label("Close " + tabDisplayName(t, a.docNameForTab)).Tooltip("Close " + tabDisplayName(t, a.docNameForTab)).OnClick(closeEntry)
	})
	if a.tabChips == nil {
		a.tabChips = map[int]map[string]ui.Element{}
	}
	if a.tabChips[g.ID] == nil {
		a.tabChips[g.ID] = map[string]ui.Element{}
	}
	a.tabChips[g.ID][t.ID] = chip
	if a.tabTitles == nil {
		a.tabTitles = map[int]map[string]ui.Element{}
	}
	if a.tabTitles[g.ID] == nil {
		a.tabTitles[g.ID] = map[string]ui.Element{}
	}
	a.tabTitles[g.ID][t.ID] = titleEl
}

func (a *App) groupBarMenu(m *ui.Menu, g *editorGroup) {
	if g == nil {
		return
	}
	m.Item("Focus Group").OnClick(func() { a.focusGroup(g) })
	m.Item("Split Right").OnClick(func() {
		a.focusGroup(g)
		a.splitEditorRight()
	})
	m.Item("Split Down").OnClick(func() {
		a.focusGroup(g)
		a.splitEditorDown()
	})
	if a.groupCount() > 1 {
		m.Separator()
		m.Item("Close Group").OnClick(func() { a.closeGroup(g) })
	}
}

func (a *App) groupTabMenu(m *ui.Menu, g *editorGroup, t groupTab, doc *buffers.Doc) {
	closeEntry := func() { a.closeTabInGroup(g, t.ID) }
	if t.Kind == tabFile && doc != nil {
		m.Item("Open to the Side").OnClick(func() { a.openFileToSide(t.Rel) })
		if a.groupCount() > 1 {
			move := func(delta int, wrap bool) {
				a.activateTabInGroup(g, t.ID)
				if wrap {
					a.moveActiveTabByGroup(delta)
					return
				}
				a.moveActiveTabDirection(delta)
			}
			m.Item("Move to Next Group").OnClick(func() { move(1, true) })
			m.Item("Move to Left Group").OnClick(func() { move(-1, false) })
			m.Item("Move to Right Group").OnClick(func() { move(1, false) })
		}
		m.Item("Move Editor to New Window").OnClick(func() { a.detachTabToEditorWindow(g, t) })
		m.Item("Reopen Tab in Window…").OnClick(func() { a.openMoveTabWindowPickerFor(g, t) })
		m.Separator()
	}
	if t.Kind == tabFile && doc != nil {
		if doc.Transient {
			m.Item("Keep Open").OnClick(func() { a.toggleTabPreview(doc.Rel) })
			m.Separator()
		} else if !doc.Buffer.Modified() {
			m.Item("Make Preview").OnClick(func() { a.toggleTabPreview(doc.Rel) })
			m.Separator()
		}
	}
	m.Item("Close").OnClick(closeEntry)
	m.Item("Close Others").OnClick(func() { a.closeOthersInGroup(g, t.ID) })
	m.Item("Close to the Right").OnClick(func() { a.closeTabsToRightInGroup(g, t.ID) })
	m.Item("Close Saved").OnClick(func() { a.closeSavedInGroup(g) })
	m.Item("Close All in Group").OnClick(func() { a.closeAllInGroup(g) })
	m.Item("Close All Editors").OnClick(func() { a.closeAllDocs() })
	if t.Kind == tabFile && doc != nil {
		m.Separator()
		saveCmd, _ := a.commandByID("workbench.action.files.save")
		m.Item("Save").Shortcut(saveCmd.DefaultMods, saveCmd.DefaultKey).OnClick(func() { a.saveDoc(doc) })
	}
}

func (a *App) groupTabTooltip(t groupTab, doc *buffers.Doc, isPreview bool) string {
	switch t.Kind {
	case tabDiff:
		return "Diff: " + t.Rel
	case tabCommitDiff:
		return "Commit diff: " + shortHash(t.Commit) + " " + t.Rel
	case tabConflictDiff:
		return "3-way conflict: " + t.Rel
	case tabMDPreview:
		return t.Rel + " (preview)"
	default:
		if doc != nil {
			return tabTooltip(doc, isPreview)
		}
		return t.Rel
	}
}
