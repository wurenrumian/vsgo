package app

import (
	"slices"
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"vsgo/internal/buffers"
	"vsgo/internal/locales"
)

// groupTabBar is one group's own tab strip (D-09/D-11).
func (a *App) groupTabBar(g *editorGroup) {
	// The strip stays neutral: focus is drawn on the editor card's
	// frame, so the bar must not restyle as the pointer moves.
	bar := ui.Row().Style(s.Background(s.Transparent), s.Padding(4, 8, 4, 12), s.Gap(6), s.Align(s.Center))
	bar.Role(ui.RoleTabList).Label("Open Editors")
	bar.Children(func() {
		if a.narrowGroups() {
			a.groupSwitchPill(g)
		}
		scroll := a.tabScrollFor(g)
		strip := ui.ScrollView().Style(s.Overflow(s.ScrollX), s.Grow(1), s.MinWidth(0), s.Height(28)).TrackScroll(scroll)
		// The wheel and the all-tabs menu move the strip; a bar drawn
		// over the tabs only gets in the way.
		strip.Scrollbars(false)
		strip.OnScroll(func(ev ui.ScrollEvent) bool { return a.tabStripScroll(scroll, ev) })
		strip.Children(func() {
			if a.tabChips == nil {
				a.tabChips = map[int]map[string]ui.Element{}
			}
			if a.tabTitles == nil {
				a.tabTitles = map[int]map[string]ui.Element{}
			}
			a.tabChips[g.ID] = map[string]ui.Element{}
			a.tabTitles[g.ID] = map[string]ui.Element{}
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.For(func() []groupTab {
					_ = g.tabVer.Get()
					return slices.Clone(g.Tabs)
				}, func(t groupTab) string { return t.ID }, func(t groupTab) {
					a.groupTabChip(g, t)
				})
			})
		})
		// Tabs that do not fit: the strip scrolls (wheel, drag) and
		// this lists them all, so none is reachable only by dragging.
		ui.Show(func() bool { return scroll.MaxX() > 0.5 }, func() {
			a.tabOverflowButton(g)
		})
		if a.groupCount() > 1 {
			closeBtn := ui.Button("×").Style(
				s.Width(20), s.Height(20), s.Padding(0), s.BorderWidth(0),
				s.Radius(radiusControl), s.Background(s.Transparent),
				s.Hover(s.Background(colChromeHover)), s.Pressed(s.Background(colChromePressed)),
				s.TextColor(colChromeMuted), s.FontSize(14), s.Cursor(s.CursorPointer),
				s.Justify(s.Center), s.Align(s.Center), ui.Animate(motionMicro)).FocusRing(false)
			closeBtn.Label(locales.MenuCloseGroup()).Tooltip(locales.MenuCloseGroup()).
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
}

// tabScrollFor returns the group's tab-strip scroll state, made on
// first use and kept so the strip stays where the user left it.
func (a *App) tabScrollFor(g *editorGroup) *ui.ScrollState {
	if a.tabScrolls == nil {
		a.tabScrolls = map[int]*ui.ScrollState{}
	}
	if a.tabScrolls[g.ID] == nil {
		a.tabScrolls[g.ID] = ui.NewScrollState()
	}
	return a.tabScrolls[g.ID]
}

// tabStripScroll scrolls the tab strip from the wheel: a vertical wheel
// or a horizontal one moves it sideways, as strips of tabs do. It
// reports whether the strip moved, so the wheel does not go on to the
// editor.
func (a *App) tabStripScroll(st *ui.ScrollState, ev ui.ScrollEvent) bool {
	dx, dy := ev.Distance()
	if dx == 0 {
		dx = dy
	}
	if dx == 0 {
		return false
	}
	from := st.X()
	to := max(0, min(from+dx, st.MaxX()))
	if to == from {
		return false
	}
	if ev.Precise {
		st.ScrollTo(to, st.Y())
	} else {
		st.ScrollTo(to, st.Y(), motionScrollAnim)
	}
	return true
}

// tabOverflowButton lists the group's open tabs when the strip cannot
// show them all: the tabs past its edge stay one click away.
func (a *App) tabOverflowButton(g *editorGroup) {
	ui.Button("").Style(s.Width(20), s.Height(20), s.Padding(0), s.NoShrink(true), s.Radius(radiusControl), s.BorderWidth(0),
		s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
		s.TextColor(colChromeMuted), s.Cursor(s.CursorPointer), s.Justify(s.Center), s.Align(s.Center), ui.Animate(motionMicro)).
		FocusRing(false).
		Label(locales.TabsShowOpenEditors()).
		Tooltip(locales.TabsShowOpenEditors()).
		Children(func() {
			ui.Icon(iconChevronDown).Style(s.Width(12), s.Height(12))
		}).
		PopoverMenuButton(func(m *ui.Menu) {
			active := g.Active.Peek()
			for _, t := range g.Tabs {
				id := t.ID
				m.Item(tabDisplayName(t, a.docNameForTab)).Checked(id == active).OnClick(func() {
					a.activateTabInGroup(g, id)
				})
			}
		}, ui.PopoverMenuButtonOptions{
			Placement: ui.Placement{Align: s.End},
			Panel: s.Of(s.Padding(4), s.Radius(radiusControl), s.Background(colOverlayBG), s.BorderWidth(0),
				s.Shadow(s.BoxShadow{Y: 10, Blur: 24, Color: s.RGBA(0, 0, 0, 0.22)}), stylePopoverMotion),
			Item:      s.Of(s.Padding(0, 10), s.MinHeight(26), s.FontSize(13), s.Radius(radiusControl)),
			Separator: s.Margin(3, 4),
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
			anim := motionScrollAnim
			el.ScrollIntoView(ui.ScrollIntoViewOptions{Animation: &anim})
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
		s.FontSize(11), s.TextColor(colChromeMuted), s.Cursor(s.CursorPointer), ui.Animate(motionMicro)).
		Label("Switch Editor Group (" + groupPillLabel(idx, a.groupCount()) + ")").
		FocusRing(false).Tooltip(locales.GroupSwitchTip()).OnClick(func() { a.focusNextGroup() })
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
	active := func() bool { return g.Active.Get() == t.ID }
	hover := ui.NewSignal(false)
	chipBG := func() s.Color {
		if active() {
			if a.groupCount() > 1 && a.focusedGroupID.Get() != g.ID {
				return colSidebarBG
			}
			return colEditorBG
		}
		if hover.Get() {
			return colChromeHover
		}
		return s.Transparent
	}
	closeEntry := func() { a.closeTabInGroup(g, t.ID) }
	chip := ui.Row().Style(s.Height(28), s.Padding(0, 6, 0, 12), s.Gap(4), s.Align(s.Center), s.Radius(radiusTab), s.Cursor(s.CursorPointer),
		s.Overflow(s.Clip),
		s.Background(chipBG),
		styleTabChipMotion)
	chip.OnHover(func(in bool) { hover.Set(in) })
	pointer := func(ev ui.PointerEvent) { a.tabChipPointer(g, t, ev) }
	chip.OnPointer(pointer)
	if t.Kind == tabFile && doc != nil {
		a.ensureDocSaveRev(doc)
	}
	var titleEl ui.Element
	chip.ContextMenu(func(m *ui.Menu) {
		a.groupTabMenu(m, g, t, doc)
	}).Children(func() {
		if t.Kind == tabFile || t.Kind == tabMDPreview {
			if doc != nil {
				a.fileIcon(doc.Name()).OnPointer(pointer)
			}
		} else if t.Kind == tabGitGraph {
			ui.Icon(iconGitGraph).Style(s.Width(14), s.Height(14), s.TextColor(s.Palette.Accent)).OnPointer(pointer)
		} else {
			ui.Text("±").Style(s.Width(14), s.FontSize(12), s.TextAlign(s.Center), s.TextColor(colChromeMuted))
		}
		title := ui.Button(func() string {
			_ = g.tabVer.Get()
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
				_ = g.tabVer.Get()
				if t.Kind == tabMDPreview {
					return true
				}
				if t.Kind == tabDiff || t.Kind == tabCommitDiff {
					return a.isPreviewDiffTab(t)
				}
				if t.Kind == tabFile && doc != nil {
					_ = doc.State.Version()
					if rev := a.docSaveRev(doc); rev != nil {
						_ = rev.Get()
					}
					return doc.Transient && !doc.Buffer.Modified()
				}
				return false
			}),
			s.FontSize(13), s.TextColor(func() s.Color {
				if active() && (a.groupCount() <= 1 || a.focusedGroupID.Get() == g.ID) {
					return colTabActiveText
				}
				return colTabInactive
			}), ui.Animate(motionSelected)).FocusRing(false).Role(ui.RoleTab).AccessSelected(active).Tooltip(func() string {
			_ = g.tabVer.Get()
			return a.groupTabTooltip(t, doc, isPreview)
		}).OnClick(func() {
			a.activateTabInGroup(g, t.ID)
		})
		title.OnPointer(pointer)
		titleEl = title
		if t.Kind == tabFile && doc != nil {
			ui.Show(func() bool {
				_ = doc.State.Version() // follow edits
				if rev := a.docSaveRev(doc); rev != nil {
					_ = rev.Get() // follow save/reload without bumping text version
				}
				return doc.Buffer.Modified()
			}, func() {
				ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(colChromeMuted),
					ui.Animate(motionPop),
					s.Enter(s.Opacity(0), s.Scale(0.4)),
					s.Exit(s.Opacity(0), s.Scale(0.4))).Label("Unsaved " + tabDisplayName(t, a.docNameForTab)).OnPointer(pointer)
			})
		}
		ui.Button("×").Style(s.Width(22), s.Height(22), s.Padding(0), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
			s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
			s.FontSize(13), s.TextColor(colChromeMuted), ui.Animate(motionMicro)).Label(locales.TabCloseNamed(tabDisplayName(t, a.docNameForTab))).Tooltip(locales.TabCloseNamed(tabDisplayName(t, a.docNameForTab))).OnClick(closeEntry).
			OnPointer(func(ev ui.PointerEvent) {
				if ev.Kind == ui.PointerPress && ev.Button == 2 {
					closeEntry()
				}
			})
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
	styleMenu(m)
	m.Item(locales.MenuFocusGroup()).OnClick(func() { a.focusGroup(g) })
	m.Item(locales.MenuSplitRight()).OnClick(func() {
		a.focusGroup(g)
		a.splitEditorRight()
	})
	m.Item(locales.MenuSplitDown()).OnClick(func() {
		a.focusGroup(g)
		a.splitEditorDown()
	})
	if a.groupCount() > 1 {
		m.Separator()
		m.Item(locales.MenuCloseGroup()).OnClick(func() { a.closeGroup(g) })
	}
}

func (a *App) groupTabMenu(m *ui.Menu, g *editorGroup, t groupTab, doc *buffers.Doc) {
	styleMenu(m)
	closeEntry := func() { a.closeTabInGroup(g, t.ID) }
	if t.Kind == tabFile && doc != nil {
		m.Item(locales.MenuOpenToSide()).OnClick(func() { a.openFileToSide(t.Rel) })
		if a.groupCount() > 1 {
			move := func(delta int, wrap bool) {
				a.activateTabInGroup(g, t.ID)
				if wrap {
					a.moveActiveTabByGroup(delta)
					return
				}
				a.moveActiveTabDirection(delta)
			}
			m.Item(locales.MenuMoveToNextGroup()).OnClick(func() { move(1, true) })
			m.Item(locales.MenuMoveToLeftGroup()).OnClick(func() { move(-1, false) })
			m.Item(locales.MenuMoveToRightGroup()).OnClick(func() { move(1, false) })
		}
		m.Item(locales.MenuMoveEditorToNewWindow()).OnClick(func() { a.detachTabToEditorWindow(g, t) })
		m.Item(locales.MenuReopenTabInWindow()).OnClick(func() { a.openMoveTabWindowPickerFor(g, t) })
		m.Separator()
	}
	if t.Kind == tabFile && doc != nil {
		if doc.Transient {
			m.Item(locales.MenuKeepOpen()).OnClick(func() { a.toggleTabPreview(doc.Rel) })
			m.Separator()
		} else if !doc.Buffer.Modified() {
			m.Item(locales.MenuMakePreview()).OnClick(func() { a.toggleTabPreview(doc.Rel) })
			m.Separator()
		}
	}
	if t.Kind == tabDiff || t.Kind == tabCommitDiff {
		if a.isPreviewDiffTab(t) {
			m.Item(locales.MenuKeepOpen()).OnClick(func() { a.pinDiffPreview(t.ID) })
			m.Separator()
		} else {
			m.Item(locales.MenuMakePreview()).OnClick(func() { a.floatDiffPreview(g, t.ID) })
			m.Separator()
		}
	}
	m.Item(locales.MenuClose()).OnClick(closeEntry)
	m.Item(locales.MenuCloseOthers()).OnClick(func() { a.closeOthersInGroup(g, t.ID) })
	m.Item(locales.MenuCloseToRight()).OnClick(func() { a.closeTabsToRightInGroup(g, t.ID) })
	m.Item(locales.MenuCloseSaved()).OnClick(func() { a.closeSavedInGroup(g) })
	m.Item(locales.MenuCloseAllInGroup()).OnClick(func() { a.closeAllInGroup(g) })
	m.Item(locales.MenuCloseAllEditors()).OnClick(func() { a.closeAllDocs() })
	if t.Kind == tabFile && doc != nil {
		m.Separator()
		saveCmd, _ := a.commandByID("workbench.action.files.save")
		m.Item(locales.MenuSave()).Shortcut(saveCmd.DefaultMods, saveCmd.DefaultKey).OnClick(func() { a.saveDoc(doc) })
	}
}

func (a *App) groupTabTooltip(t groupTab, doc *buffers.Doc, isPreview bool) string {
	diffHint := func(tip string) string {
		if a.isPreviewDiffTab(t) {
			return tip + locales.TabTooltipPinSuffix()
		}
		return tip + locales.TabTooltipPreviewSuffix()
	}
	switch t.Kind {
	case tabDiff:
		if t.Commit == "staged" {
			return diffHint(locales.TabStagedDiffTooltip(t.Rel))
		}
		return diffHint(locales.TabDiffTooltip(t.Rel))
	case tabCommitDiff:
		return diffHint(locales.TabCommitDiffTooltip(shortHash(t.Commit), t.Rel))
	case tabConflictDiff:
		return locales.TabConflictTooltip(t.Rel)
	case tabMDPreview:
		return locales.TabPreviewSuffix(t.Rel)
	case tabGitGraph:
		return locales.GitGraphTitle()
	default:
		if doc != nil {
			return tabTooltip(doc, isPreview)
		}
		return t.Rel
	}
}
