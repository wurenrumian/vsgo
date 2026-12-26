package app

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
	"vsgo/internal/locales"
)

// renderSplit draws a split tree: leaves are groups, branches use the
// framework's percentage splits (D-09).
func (a *App) renderSplit(n *splitNode) {
	if n == nil {
		return
	}
	if n.Group != nil {
		a.groupView(n.Group)
		return
	}
	if n.retract != nil {
		a.renderRetractingSplit(n)
		return
	}
	ratio := n.Ratio
	if ratio == nil {
		ratio = ui.NewSignal[float32](50)
		n.Ratio = ratio
	}
	if n.entering {
		n.entering = false
		ratio = animateSplitOpen(ratio, n.enterFrom)
	}
	ui.Watch(func() float32 { return ratio.Get() }, func(pct, prev float32) {
		if pct != prev {
			a.saveSessionSoon()
		}
	})
	first := func() { a.renderSplit(n.First) }
	second := func() { a.renderSplit(n.Second) }
	if n.Axis == splitAxisColumn {
		ui.SplitVerticalPercent(ratio, first, second).Gap(editorGroupGap).
			Limits(ui.SplitLimits{FirstMin: 100, SecondMin: 100}).Reset(50).
			Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill))
		return
	}
	ui.SplitPercent(ratio, first, second).Gap(editorGroupGap).
		Limits(ui.SplitLimits{FirstMin: 240, SecondMin: 240}).Reset(50).
		Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill))
}

// editorPaneFocus rings the focused group's card. Single-group windows
// keep the old layout; split panes all take the same 1px border, so the
// ring never changes text metrics as focus moves.
func (a *App) editorPaneFocus(g *editorGroup) s.Attr {
	if a.groupCount() <= 1 {
		return s.Attr{}
	}
	return s.Of(
		s.BorderWidth(1),
		s.BorderColor(func() s.Color {
			if g != nil && a.focusedGroupID.Get() == g.ID {
				return s.Palette.Accent
			}
			return s.Transparent
		}),
		ui.Animate(motionMicro),
	)
}

// renderRetractingSplit lays a closing side pane out at an animated span
// shrinking to zero, then runs the deferred close once it settles.
func (a *App) renderRetractingSplit(n *splitNode) {
	ra := n.retract
	if ra.anim == nil {
		anim := ui.NewAnimated(ra.extent, motionSplitClose)
		ra.anim = anim
		ui.Watch(anim.Settled, func(rest, _ bool) {
			if !ra.started || !rest || n.retract != ra {
				return
			}
			n.retract = nil
			if ra.done != nil {
				a.postRun(ra.done)
			}
		})
		ra.started = true
		anim.Set(0)
		if anim.Peek() == 0 {
			n.retract = nil
			if ra.done != nil {
				a.postRun(ra.done)
			}
			return
		}
	}
	anim := ra.anim
	gap := float32(editorGroupGap)
	closing, survivor := n.First, n.Second
	if ra.second {
		closing, survivor = n.Second, n.First
	}
	sizeAttr := func(v float32) s.Attr {
		if n.Axis == splitAxisColumn {
			return s.Of(s.Height(v), s.NoShrink(true))
		}
		return s.Of(s.Width(v), s.NoShrink(true))
	}
	gapBox := func() {
		ui.Box().Style(s.Dynamic(func() s.Attr {
			v := anim.Get()
			return sizeAttr(min(gap, max(v, 0)))
		}))
	}
	closingBox := func() {
		ui.Box().Style(s.Overflow(s.Clip), s.MinWidth(0), s.MinHeight(0), s.Dynamic(func() s.Attr {
			v := anim.Get()
			return sizeAttr(max(v-gap, 0))
		})).Children(func() { a.renderSplit(closing) })
	}
	renderRow := func() {
		if n.Axis == splitAxisColumn {
			ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
				a.renderSplit(survivor)
				if ra.second {
					gapBox()
					closingBox()
				} else {
					closingBox()
					gapBox()
				}
			})
			return
		}
		ui.Row().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			if ra.second {
				a.renderSplit(survivor)
				gapBox()
				closingBox()
			} else {
				closingBox()
				gapBox()
				a.renderSplit(survivor)
			}
		})
	}
	renderRow()
}

// animateSplitOpen drives a freshly created branch's displayed share from
// its entry edge to the persisted ratio, then keeps the displayed signal
// mirrored to the persisted one so dragging and session saves stay in sync.
func animateSplitOpen(persist *ui.Signal[float32], from float32) *ui.Signal[float32] {
	target := persist.Peek()
	if from == target {
		return persist
	}
	display := ui.NewSignal(from)
	anim := ui.NewAnimated(from, motionSplitOpen)
	started := false
	ui.Watch(anim.Get, func(v, _ float32) { display.Set(v) })
	ui.Watch(display.Get, func(v, _ float32) {
		if started && anim.Settled() && persist.Peek() != v {
			persist.Set(v)
		}
	})
	ui.Watch(anim.Settled, func(rest, _ bool) {
		if started && rest && persist.Peek() != display.Peek() {
			persist.Set(display.Peek())
		}
	})
	started = true
	anim.Set(target)
	return display
}

// groupView draws one leaf: its own tab bar plus the active tab's content.
func (a *App) groupView(g *editorGroup) {
	if g == nil {
		return
	}
	wrap := ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill)).
		OnPointer(func(ev ui.PointerEvent) {
			if ev.Kind == ui.PointerPress && a.focusedGroupPeek().ID != g.ID {
				a.focusGroup(g)
			}
		})
	if g.enterPending {
		dx, dy := g.enterDX, g.enterDY
		g.enterPending = false
		wrap.Style(paneEnterMotion(dx, dy))
	}
	wrap.Children(func() {
		a.groupTabBar(g)
		content := ui.Box().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0))
		content.Children(func() {
			type groupViewKey struct {
				ver       int
				imgVer    int
				mdPreview bool
			}
			ui.DynamicOn(func() groupViewKey {
				k := groupViewKey{ver: g.Ver.Get()}
				if t, ok := g.activeTab(); ok && a.bufs != nil {
					if doc, ok := a.bufs.Get(t.Rel); ok && doc != nil {
						if doc.IsImage {
							k.imgVer = a.imageVer.Get()
						}
						if t.Kind == tabFile && isMarkdownPath(doc.Rel) {
							k.mdPreview = a.mdPreview.Get() && (a.mdPreviewGroup == 0 || a.mdPreviewGroup == g.ID)
						}
					}
				}
				return k
			}, func(groupViewKey) {
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1)).Children(func() {
					a.groupContent(g)
				})
			})
		})
		if a.groupContents == nil {
			a.groupContents = map[int]ui.Element{}
		}
		a.groupContents[g.ID] = content
	})
}

func (a *App) groupContent(g *editorGroup) {
	t, ok := g.activeTab()
	if !ok {
		g.shownRel = ""
		if a.groupCount() == 1 {
			a.welcomeView()
			return
		}
		ui.Column().Style(editorPane, a.editorPaneFocus(g), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Text(locales.PaneNoFileSelected()).Style(mutedText)
		})
		return
	}
	if t.Kind != tabFile {
		g.shownRel = ""
	}
	var doc *buffers.Doc
	if a.bufs != nil {
		doc, _ = a.bufs.Get(t.Rel)
	}
	switch t.Kind {
	case tabMDPreview:
		if doc == nil {
			a.groupEmptyPlaceholder(g)
			return
		}
		// Preview tabs have no "← Editor" back affordance: closing
		// the tab (or its group prune) leaves no blank pane behind.
		a.markdownSurface(g, doc, nil)
	case tabDiff, tabCommitDiff:
		a.groupDiffView(g, t)
	case tabConflictDiff:
		a.groupConflictView(g, t)
	case tabGitGraph:
		a.groupGitGraphView(g)
	default:
		if doc == nil {
			a.groupEmptyPlaceholder(g)
			return
		}
		a.groupFileView(g, doc)
	}
}

func (a *App) groupEmptyPlaceholder(g *editorGroup) {
	ui.Column().Style(editorPane, a.editorPaneFocus(g), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		ui.Text(locales.PaneNoFileSelected()).Style(mutedText)
	})
}

func (a *App) groupFileView(g *editorGroup, doc *buffers.Doc) {
	first := g.shownRel != doc.Rel
	g.shownRel = doc.Rel
	if doc.IsImage {
		_ = a.imageVer.Peek()
		ui.Column().Style(editorPane, a.editorPaneFocus(g)).Children(func() {
			a.breadcrumbs(doc.Rel)
			ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Padding(16), s.Cursor(s.CursorDefault)).Children(func() {
				if src := a.imageSourceFor(doc); src != nil {
					img := ui.Image(func() ui.ImageSource { return src }).Fit(ui.Contain)
					img.Label("image-preview")
					img.Style(s.Width(s.Fill), s.Height(s.Fill))
				} else {
					ui.Text(locales.PaneImageUnsupported()).Style(s.FontSize(13), s.TextColor(colChromeMuted))
					ui.Text(doc.DisplayPath()).Style(mutedText)
				}
			})
		})
		return
	}
	if doc.IsBinary {
		ui.Column().Style(editorPane, a.editorPaneFocus(g)).Children(func() {
			a.breadcrumbs(doc.Rel)
			ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Padding(16), s.Cursor(s.CursorDefault), s.Gap(6)).Children(func() {
				ui.Text(locales.PaneBinaryFile()).Style(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(colChromeText))
				ui.Text(doc.DisplayPath()).Style(mutedText)
				ui.Text(locales.PaneBinaryPreviewUnavailable(formatBytes(doc.DiskSize))).Style(mutedText)
			})
		})
		return
	}
	if a.mdPreview.Peek() && (a.mdPreviewGroup == 0 || a.mdPreviewGroup == g.ID) && isMarkdownPath(doc.Rel) {
		a.markdownSurface(g, doc, func() { a.clearMarkdownPreviewInGroup(g.ID) })
		return
	}
	ui.Column().Style(editorPane, a.editorPaneFocus(g)).Children(func() {
		body := func() {
			a.breadcrumbs(doc.Rel)
			if doc.Truncated {
				ui.Row().Style(s.Width(s.Fill), s.Height(24), s.Padding(0, 12), s.Gap(8),
					s.Align(s.Center), s.Background(colChromeHover)).Children(func() {
					ui.Text(fmt.Sprintf("Read-only preview · file truncated (%s on disk)", formatBytes(doc.DiskSize))).
						Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true)).
						Label("truncated-banner")
				})
			}
			st := a.stateForTab(g, fileGroupTab(doc.Rel))
			if st == nil {
				st = doc.State
			}
			ctrl := a.stickyFor(g.ID)
			ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				var el ui.Element
				mount := func() {
					el = editor.View(st).Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.MarginTop(2), s.Cursor(s.CursorPointer))
					attachEditorSmoothScroll(el, st, a.zoomBy, func() { ctrl.publish(a); a.repaintMinimapForState(st) })
					a.editorEls[g.ID] = el
					switch groupIndex(a.layout, g.ID) {
					case 0:
						a.editorEl = el
					case 1:
						a.editorEl2 = el
					}
				}
				minimapShown := func(on bool) bool {
					return on && doc.Buffer != nil && minimapBuildVisible(doc.Buffer.LineCount(), a.minimapStateFor(g).lastHeight)
				}
				// While the strip shows it carries the scrollbar at its
				// right edge, so the editor's native bars (which would sit
				// between editor and strip) are hidden; restored otherwise.
				// Sync defers its Refresh frame-post and dedupes repeats,
				// so this build never feeds back through st.Refresh().
				a.syncMinimapNoScrollbars(g, st, minimapShown(a.minimapOn != nil && a.minimapOn.Peek()))
				// The sticky overlay is absolute inside the editor's own
				// column: spanning the row would paint its opaque rows
				// over the minimap's top, flickering it while scrolling.
				editorColumn := func() {
					a.bindStickyTopBarGuards(st)
					ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
						mount()
						a.stickyOverlay(ctrl, st, doc)
					})
				}
				ui.Row().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.Gap(4)).Children(func() {
					editorColumn()
					ui.Show(func() bool { return minimapShown(a.minimapOn != nil && a.minimapOn.Get()) }, func() {
						var editorW float32
						if el0, ok := a.editorEls[g.ID]; ok {
							editorW = el0.Bounds().W
						}
						a.minimapStateFor(g).width = minimapWidthForEditor(editorW)
						a.minimapView(g, doc, st)
					})
				})
				if pos, selLen, ok := a.takePendingGotoSelect(g, doc.Rel); ok {
					a.applyPendingGoto(st, doc, pos, selLen, false)
				}
				if a.pendingScroll != nil {
					if line, ok := a.pendingScroll[doc.Rel]; ok {
						delete(a.pendingScroll, doc.Rel)
						st.ScrollTo(line)
					}
				}
				if first || g.focusPending {
					if !doc.Transient && a.focusedGroupPeek().ID == g.ID {
						el.Focus()
					}
					g.focusPending = false
				}
			})
		}
		if a.searchPreviewGroupID != 0 && g.ID == a.searchPreviewGroupID {
			ui.DynamicOn(func() string { return doc.Rel }, func(string) {
				ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), stylePaneContentSwitchMotion).Children(body)
			})
			return
		}
		body()
	})
}

func (a *App) groupDiffView(g *editorGroup, t groupTab) {
	ds := g.Diffs[t.ID]
	ui.Column().Style(editorPane, a.editorPaneFocus(g)).Children(func() {
		ui.Row().Style(s.Padding(2, 8), s.Height(32), s.Align(s.Center), s.Gap(6), s.Background(colEditorBG), ui.Animate(motionTheme)).Children(func() {
			flatButton(locales.BackToEditor(), func() {
				if ft, ok := g.fileTab(t.Rel); ok {
					a.activateTabInGroup(g, ft.ID)
					return
				}
				a.closeTabInGroup(g, t.ID)
			})
			label := a.docNameForTab(t.Rel)
			switch {
			case t.Kind == tabCommitDiff && t.Commit != "":
				label += " (" + shortHash(t.Commit) + ")"
			case t.Kind == tabDiff && t.Commit == "staged":
				label += " (staged)"
			default:
				label += " (diff)"
			}
			ui.Text(label).Style(mutedText, s.SingleLine(true), s.MinWidth(0))
			if ds != nil {
				ui.Text(func() string {
					add, _ := ds.Stats()
					if add == 0 {
						return ""
					}
					return fmt.Sprintf("+%d", add)
				}).Style(s.FontSize(11), s.TextColor(colorAdded), s.NoShrink(true)).ContentTransition(motionContentNumeric)
				ui.Text(func() string {
					_, del := ds.Stats()
					if del == 0 {
						return ""
					}
					return fmt.Sprintf("-%d", del)
				}).Style(s.FontSize(11), s.TextColor(colorDeleted), s.NoShrink(true)).ContentTransition(motionContentNumeric)
			}
			ui.Box().Style(s.Grow(1))
			if ds != nil {
				diffToolBtn := func(text, tip string, active bool, fn func()) {
					bgCol := s.Transparent
					fgCol := colChromeMuted
					if active {
						bgCol = colChromeHover
						fgCol = colChromeText
					}
					ui.Button(text).Style(
						s.Height(22), s.Padding(0, 6), s.Radius(radiusControl), s.BorderWidth(0),
						s.Cursor(s.CursorPointer), s.Background(bgCol), s.Hover(s.Background(colChromeHover)),
						s.FontSize(11), s.TextColor(fgCol), s.NoShrink(true),
					).FocusRing(false).Tooltip(tip).OnClick(fn)
				}
				ui.Show(func() bool { return len(ds.Hunks()) > 0 }, func() {
					diffToolBtn("↑", locales.DiffPreviousChange(), false, func() { a.stepDiffHunk(g, t.ID, ds, -1) })
					ui.Text(func() string {
						n := len(ds.Hunks())
						if idx, ok := g.DiffHunkIdx[t.ID]; ok && idx >= 0 && idx < n {
							return fmt.Sprintf("%d/%d", idx+1, n)
						}
						return fmt.Sprintf("%d", n)
					}).Style(s.FontSize(11), s.TextColor(colChromeMuted), s.NoShrink(true))
					diffToolBtn("↓", locales.DiffNextChange(), false, func() { a.stepDiffHunk(g, t.ID, ds, 1) })
				})
				layoutLabel := locales.DiffLayoutUnified()
				if ds.Layout == editor.DiffUnified {
					layoutLabel = locales.DiffLayoutSplit()
				}
				diffToolBtn(layoutLabel, locales.DiffToggleLayoutTip(), ds.Layout == editor.DiffUnified, func() {
					if ds.Layout == editor.DiffUnified {
						ds.Layout = editor.DiffSplit
					} else {
						ds.Layout = editor.DiffUnified
					}
					g.bump()
				})
				ctxLabel := locales.DiffExpand()
				if ds.ExpandUnchanged {
					ctxLabel = locales.DiffCollapse()
				}
				diffToolBtn(ctxLabel, locales.DiffToggleContextTip(), ds.ExpandUnchanged, func() {
					if ds.ExpandUnchanged {
						ds.CollapseAll()
					} else {
						ds.ExpandAll()
					}
					g.bump()
				})
				diffToolBtn(locales.DiffWrap(), locales.DiffWrapTip(), ds.Wrap, func() {
					ds.Wrap = !ds.Wrap
					g.bump()
				})
				diffToolBtn(locales.DiffIgnoreWhitespace(), locales.DiffIgnoreWhitespaceTip(), ds.IgnoreWhitespace, func() {
					ds.IgnoreWhitespace = !ds.IgnoreWhitespace
					g.bump()
				})
			}
		})
		if ds == nil {
			a.ensureGroupDiff(g, t)
		}
		ui.DynamicOn(func() bool {
			_ = g.Ver.Get()
			return g.Diffs[t.ID] != nil
		}, func(ready bool) {
			if !ready {
				a.ensureGroupDiff(g, t)
				ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), stylePanelFadeMotion).Children(func() {
					ui.Text(locales.PaneLoadingDiff()).Style(mutedText)
				})
				return
			}
			cur := g.Diffs[t.ID]
			if cur == nil {
				return
			}
			a.bindDiffTopBars(cur)
			// Wrap DiffView in a non-virtual container so OnScroll runs before
			// the inner side editors' Placer scroll handlers (mygo beta.16+).
			wrap := ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0), stylePanelFadeMotion)
			wrap.Children(func() {
				editor.DiffView(cur).Style(s.Grow(1), s.Width(s.Fill), s.Cursor(s.CursorPointer))
			})
			attachDiffSmoothScroll(wrap, cur, a.zoomBy)
		})
	})
}
