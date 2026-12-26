package app

import (
	"context"
	"fmt"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"vsgo/internal/bg"
	"vsgo/internal/gitsvc"
	"vsgo/internal/locales"
)

const (
	defaultGraphCommitsLimit = 100
	graphCommitsPageStep     = 100
)

var (
	colGitRefBranchBG = s.LightDark(s.RGBA(37, 99, 235, 0.14), s.RGBA(88, 166, 255, 0.18))
	colGitRefRemoteBG = s.LightDark(s.RGBA(100, 116, 139, 0.14), s.RGBA(139, 148, 158, 0.18))
	colGitRefTagBG    = s.LightDark(s.RGBA(191, 136, 3, 0.16), s.RGBA(230, 196, 25, 0.18))
)

// filterGraphCommits narrows commits by query across hash, subject, author, and refs.
func filterGraphCommits(commits []gitsvc.LogCommit, query string) []gitsvc.LogCommit {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return commits
	}
	out := make([]gitsvc.LogCommit, 0, len(commits))
	for _, c := range commits {
		if foldedCommitMatches(foldCommit(c), q) {
			out = append(out, c)
		}
	}
	return out
}

func (a *App) resetGitGraphState() {
	if a.gitState == nil {
		return
	}
	a.cancelGitGraphDetail()
	a.gitState.graphGen.Bump()
	a.gitState.graphDetailGen.Bump()
	a.gitState.graphLimit = 0
	a.gitState.graphLoaded = false
	a.gitState.graphStale = false
	a.gitState.graphHead = ""
	a.gitState.graphBranch = ""
	a.gitState.graphAhead = 0
	a.gitState.graphBehind = 0
	a.gitState.graphStatusKnown = false
	if a.gitState.graphCommits != nil {
		a.gitState.graphCommits.Set(nil)
	}
	if a.gitState.graphHasMore != nil {
		a.gitState.graphHasMore.Set(false)
	}
	if a.gitState.graphLoading != nil {
		a.gitState.graphLoading.Set(false)
	}
	if a.gitState.graphQuery != nil {
		a.gitState.graphQuery.Set("")
	}
	if a.gitState.graphSel != nil {
		a.gitState.graphSel.Set("")
	}
	if a.gitState.graphDetail != nil {
		a.gitState.graphDetail.Set("")
	}
	if a.gitState.graphDetailFiles != nil {
		a.gitState.graphDetailFiles.Set(nil)
	}
	if a.gitState.graphDetailNumstat != nil {
		a.gitState.graphDetailNumstat.Set(nil)
	}
	if a.gitState.graphDetailLoading != nil {
		a.gitState.graphDetailLoading.Set(false)
	}
	if a.gitState.graphDetailErr != nil {
		a.gitState.graphDetailErr.Set("")
	}
	if a.gitState.graphErr != nil {
		a.gitState.graphErr.Set("")
	}
}

func (a *App) cancelGitGraphDetail() {
	if a.gitState != nil && a.gitState.graphDetailCancel != nil {
		a.gitState.graphDetailCancel()
		a.gitState.graphDetailCancel = nil
	}
}

// openGitGraph opens or focuses the dedicated Git Graph tab in the focused
// editor group, reusing the cached log until a git status change marks it stale.
func (a *App) openGitGraph() {
	a.openTabInFocusedGroup(gitGraphGroupTab())
	if a.gitState == nil {
		return
	}
	if a.gitState.graphLoading != nil && a.gitState.graphLoading.Peek() {
		return
	}
	if a.gitState.graphLoaded && !a.gitState.graphStale {
		return
	}
	a.refreshGitGraph()
}

// markGitGraphStale forces the next Git Graph open to reload commits/refs.
func (a *App) markGitGraphStale() {
	if a.gitState != nil && a.gitState.graphLoaded {
		a.gitState.graphStale = true
	}
}

// noteGitGraphStatus invalidates the cached graph when HEAD, branch, or ahead/behind moves.
func (a *App) noteGitGraphStatus(st *gitsvc.Status) {
	if a.gitState == nil || st == nil || !a.gitState.graphLoaded {
		return
	}
	if a.gitState.graphStatusKnown {
		if st.Head != a.gitState.graphHead || st.Branch != a.gitState.graphBranch ||
			st.Ahead != a.gitState.graphAhead || st.Behind != a.gitState.graphBehind {
			a.gitState.graphStale = true
		}
		return
	}
	a.gitState.graphHead = st.Head
	a.gitState.graphBranch = st.Branch
	a.gitState.graphAhead = st.Ahead
	a.gitState.graphBehind = st.Behind
	a.gitState.graphStatusKnown = true
}

// refreshGitGraph loads commits for the dedicated Git Graph tab asynchronously.
func (a *App) refreshGitGraph() {
	if a.git == nil || a.gitState == nil {
		return
	}
	limit := a.gitState.graphLimit
	if limit <= 0 {
		limit = defaultGraphCommitsLimit
		a.gitState.graphLimit = limit
	}
	allBranches := true
	if a.gitState.graphAllBranches != nil {
		allBranches = a.gitState.graphAllBranches.Peek()
	}
	git := a.git
	bundle := a.activeBundle
	ctx := a.gitCtx()
	start := time.Now()
	ticket := a.gitState.graphGen.Next()
	if a.gitState.graphLoading != nil {
		a.gitState.graphLoading.Set(true)
	}
	if a.gitState.graphErr != nil {
		a.gitState.graphErr.Set("")
	}
	bg.Go(func() {
		cs, err := git.Log(ctx, limit+1, allBranches)
		a.postRun(func() {
			if !ticket.Current() || !a.bundleIsActive(bundle) {
				return
			}
			if a.gitState.graphLoading != nil {
				a.gitState.graphLoading.Set(false)
			}
			if err != nil {
				a.recordOpErrorLimited("git log", "exec", start, err)
				a.gitState.graphLoaded = len(a.gitState.graphCommits.Peek()) > 0
				a.gitState.graphStale = true
				if a.gitState.graphErr != nil {
					a.gitState.graphErr.Set(err.Error())
				}
				return
			}
			hasMore := len(cs) > limit
			if hasMore {
				cs = cs[:limit]
			}
			if a.gitState.graphCommits != nil {
				a.gitState.graphCommits.Set(cs)
			}
			if a.gitState.graphHasMore != nil {
				a.gitState.graphHasMore.Set(hasMore)
			}
			a.gitState.graphLoaded = true
			a.gitState.graphStale = false
			if st := a.gitState.status.Peek(); st != nil {
				a.gitState.graphHead = st.Head
				a.gitState.graphBranch = st.Branch
				a.gitState.graphAhead = st.Ahead
				a.gitState.graphBehind = st.Behind
				a.gitState.graphStatusKnown = true
			} else {
				a.gitState.graphStatusKnown = false
			}
		})
	})
}

func (a *App) loadMoreGitGraph() {
	if a.gitState == nil {
		return
	}
	if a.gitState.graphLimit <= 0 {
		a.gitState.graphLimit = defaultGraphCommitsLimit
	}
	a.gitState.graphLimit += graphCommitsPageStep
	a.refreshGitGraph()
}

func (a *App) selectGitGraphCommit(hash string) {
	if a.gitState == nil || a.gitState.graphSel == nil {
		return
	}
	if hash == "" {
		a.clearGitGraphSelection()
		return
	}
	a.gitState.graphSel.Set(hash)
	a.loadGitGraphCommitDetail(hash)
}

func (a *App) clearGitGraphSelection() {
	if a.gitState == nil {
		return
	}
	a.cancelGitGraphDetail()
	a.gitState.graphDetailGen.Bump()
	if a.gitState.graphSel != nil {
		a.gitState.graphSel.Set("")
	}
	if a.gitState.graphDetail != nil {
		a.gitState.graphDetail.Set("")
	}
	if a.gitState.graphDetailFiles != nil {
		a.gitState.graphDetailFiles.Set(nil)
	}
	if a.gitState.graphDetailNumstat != nil {
		a.gitState.graphDetailNumstat.Set(nil)
	}
	if a.gitState.graphDetailLoading != nil {
		a.gitState.graphDetailLoading.Set(false)
	}
	if a.gitState.graphDetailErr != nil {
		a.gitState.graphDetailErr.Set("")
	}
}

func (a *App) loadGitGraphCommitDetail(hash string) {
	if a.git == nil || a.gitState == nil || hash == "" {
		return
	}
	a.cancelGitGraphDetail()
	ticket := a.gitState.graphDetailGen.Next()
	git := a.git
	bundle := a.activeBundle
	start := time.Now()
	ctx, cancel := context.WithCancel(a.gitCtx())
	a.gitState.graphDetailCancel = cancel
	if a.gitState.graphDetail != nil {
		a.gitState.graphDetail.Set("")
	}
	if a.gitState.graphDetailFiles != nil {
		a.gitState.graphDetailFiles.Set(nil)
	}
	if a.gitState.graphDetailNumstat != nil {
		a.gitState.graphDetailNumstat.Set(nil)
	}
	if a.gitState.graphDetailErr != nil {
		a.gitState.graphDetailErr.Set("")
	}
	if a.gitState.graphDetailLoading != nil {
		a.gitState.graphDetailLoading.Set(true)
	}
	bg.Go(func() {
		defer cancel()
		var (
			text    string
			err     error
			files   []gitsvc.CommitFile
			ferr    error
			numstat map[string]gitsvc.DiffStat
			nerr    error
		)
		var wg sync.WaitGroup
		wg.Add(3)
		bg.Go(func() {
			defer wg.Done()
			text, err = git.ShowStat(ctx, hash)
		})
		bg.Go(func() {
			defer wg.Done()
			files, ferr = git.CommitFiles(ctx, hash)
		})
		bg.Go(func() {
			defer wg.Done()
			numstat, nerr = git.CommitNumstat(ctx, hash)
		})
		wg.Wait()
		if nerr != nil {
			numstat = map[string]gitsvc.DiffStat{}
		}
		a.postRun(func() {
			if !ticket.Current() || !a.bundleIsActive(bundle) {
				return
			}
			a.gitState.graphDetailCancel = nil
			if a.gitState.graphDetailLoading != nil {
				a.gitState.graphDetailLoading.Set(false)
			}
			if err != nil {
				a.recordOpErrorLimited("git show", "exec", start, err)
				if a.gitState.graphDetailErr != nil {
					a.gitState.graphDetailErr.Set(err.Error())
				}
				a.toastError(locales.ToastGitShowError(err.Error()))
				return
			}
			a.gitState.graphDetail.Set(text)
			if ferr != nil {
				a.gitState.graphDetailFiles.Set(nil)
				if a.gitState.graphDetailErr != nil {
					a.gitState.graphDetailErr.Set(ferr.Error())
				}
			} else {
				a.gitState.graphDetailFiles.Set(files)
			}
			a.gitState.graphDetailNumstat.Set(numstat)
		})
	})
}

func (a *App) gitGraphModel() commitListModel {
	if a.gitState != nil && a.gitState.graphMemo != nil {
		return a.gitState.graphMemo.Get()
	}
	return commitListModel{}
}

func (a *App) gitGraphModelPeek() commitListModel {
	if a.gitState != nil && a.gitState.graphMemo != nil {
		return a.gitState.graphMemo.Peek()
	}
	return commitListModel{}
}

// gitGraphFocusLine returns the lineage ID of the selected commit so the graph
// highlights its branch and softly dims unrelated lanes.
func gitGraphFocusLine(model commitListModel, selHash string) int {
	if selHash == "" {
		return 0
	}
	if i, ok := model.hashIndex[selHash]; ok && i >= 0 && i < len(model.graph) {
		return model.graph[i].Line
	}
	return 0
}

func gitGraphCommitByHash(model commitListModel, hash string) (gitsvc.LogCommit, bool) {
	i, ok := model.hashIndex[hash]
	if !ok || i < 0 || i >= len(model.commits) {
		return gitsvc.LogCommit{}, false
	}
	return model.commits[i], true
}

// gitRefPill renders one Winc-style colored ref pill (HEAD, branch, remote, tag).
func gitRefPill(ref gitsvc.GitRef, compact bool) {
	var bg, fg s.Color
	label := ref.Name
	switch ref.Kind {
	case gitsvc.RefHead:
		bg, fg = s.Palette.Accent, s.Palette.AccentText
	case gitsvc.RefDetached:
		bg, fg = s.Palette.Accent, s.Palette.AccentText
		label = "HEAD"
	case gitsvc.RefBranch:
		bg, fg = colGitRefBranchBG, s.Palette.Accent
	case gitsvc.RefRemote:
		bg, fg = colGitRefRemoteBG, colChromeMuted
	case gitsvc.RefTag:
		bg, fg = colGitRefTagBG, colWarning
		label = "🏷 " + ref.Name
	}
	padX := float32(6)
	fontSize := float32(11)
	maxW := float32(140)
	if compact {
		padX = 4
		fontSize = 10
		maxW = 84
	}
	ui.Row().Style(
		s.Height(fontSize+6), s.Padding(0, padX), s.Radius(4),
		s.Background(bg), s.Align(s.Center), s.NoShrink(true),
	).Tooltip(ref.Name).Children(func() {
		ui.Text(label).Style(
			s.FontSize(fontSize), s.FontWeight(s.Semibold), s.TextColor(fg),
			s.SingleLine(true), s.MaxWidth(maxW),
		)
	})
}

// groupGitGraphView renders the dedicated full-width Git Graph editor tab.
func (a *App) groupGitGraphView(g *editorGroup) {
	ui.Column().Style(editorPane, a.editorPaneFocus(g), styleViewSwitchMotion).Role(ui.RoleRegion).Label(locales.GitGraphTitle()).Children(func() {
		a.gitGraphToolbar()
		a.gitGraphBody()
	})
}

func (a *App) gitGraphToolbar() {
	ui.Row().Style(
		s.Width(s.Fill), s.Height(36), s.Padding(0, 12), s.Gap(8),
		s.Align(s.Center), s.Background(colEditorBG), ui.Animate(motionTheme), s.Cursor(s.CursorDefault),
	).Children(func() {
		ui.Icon(iconGitGraph).Style(s.Width(16), s.Height(16), s.TextColor(s.Palette.Accent), s.NoShrink(true))
		ui.Text(locales.GitGraphTitle()).Style(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(colChromeText), s.NoShrink(true))

		search := ui.SearchField(a.gitState.graphQuery)
		search.Placeholder(locales.GitGraphFilterPlaceholder())
		search.Label(locales.GitGraphFilterLabel())
		search.Style(s.Width(240), s.MinWidth(120), s.Height(24), s.Radius(radiusControl), s.BorderWidth(0), s.Background(colInputBG), ui.Animate(motionTheme))
		search.OnKey(func(k ui.KeyEvent) bool {
			if k.Key == ui.KeyEscape && k.Mods == 0 {
				if a.gitState.graphQuery.Peek() != "" {
					a.gitState.graphQuery.Set("")
					return true
				}
				a.clearGitGraphSelection()
				return true
			}
			return false
		})

		// Scope toggle: All Branches vs Current Branch with animated pill.
		ui.Row().Style(s.Height(24), s.Padding(2), s.Gap(2), s.Radius(radiusControl), s.Background(colSidebarBG), ui.Animate(motionTheme), s.NoShrink(true)).Children(func() {
			scopeBtn := func(label string, all bool) {
				active := func() bool { return a.gitState.graphAllBranches.Get() == all }
				hover := ui.NewSignal(false)
				el := ui.Button("").Style(
					s.Height(20), s.Padding(0, 8), s.Radius(radiusControl-2), s.BorderWidth(0),
					s.Cursor(s.CursorPointer), s.Align(s.Center), s.Justify(s.Center),
					s.Background(func() s.Color {
						if active() {
							return colEditorBG
						}
						if hover.Get() {
							return colChromeHover
						}
						return s.Transparent
					}),
					ui.Animate(motionSelected),
				).FocusRing(false).Label(label).OnClick(func() {
					if a.gitState.graphAllBranches.Peek() != all {
						a.gitState.graphAllBranches.Set(all)
						a.refreshGitGraph()
					}
				})
				el.OnHover(func(in bool) { hover.Set(in) })
				el.Children(func() {
					ui.ZStack().Style(s.Height(s.Fill), s.Align(s.Center)).Children(func() {
						ui.Text(label).Style(s.FontSize(11), s.SingleLine(true), s.TextColor(func() s.Color {
							if active() {
								return colChromeText
							}
							return colChromeMuted
						}), ui.Animate(motionSelected))
					})
				})
			}
			scopeBtn(locales.GitGraphAllBranches(), true)
			scopeBtn(locales.GitGraphCurrentBranch(), false)
		})

		ui.Box().Style(s.Grow(1), s.MinWidth(0))

		ui.Text(func() string {
			m := a.gitGraphModel()
			if a.gitState.graphLoading != nil && a.gitState.graphLoading.Get() && len(m.commits) == 0 {
				return locales.PickerLoading()
			}
			return locales.GitGraphCommitCount(strconv.Itoa(len(m.commits)))
		}).Style(s.FontSize(11), s.TextColor(colChromeMuted), s.NoShrink(true), s.SingleLine(true)).
			ContentTransition(motionContentNumeric)

		a.scmIconAction(iconRefresh, locales.GitGraphRefresh(), func() { a.refreshGitGraph() })
	})
}

func (a *App) gitGraphBody() {
	ui.Row().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0)).Children(func() {
		// Left/Main graph commit list.
		ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0)).Children(func() {
			ui.Show(func() bool {
				st := a.gitState.status.Get()
				return st != nil && st.NotRepo
			}, func() {
				emptyPane(locales.PanelNotGitRepo())
			})
			ui.Show(func() bool {
				st := a.gitState.status.Get()
				if st != nil && st.NotRepo {
					return false
				}
				return a.gitState.graphLoading != nil && a.gitState.graphLoading.Get() && len(a.gitGraphModel().commits) == 0
			}, func() {
				loadingPane(locales.GitGraphLoadingCommits())
			})
			ui.Show(func() bool {
				st := a.gitState.status.Get()
				if st != nil && st.NotRepo {
					return false
				}
				if a.gitState.graphLoading != nil && a.gitState.graphLoading.Get() && len(a.gitGraphModel().commits) == 0 {
					return false
				}
				return len(a.gitGraphModel().commits) == 0 && a.gitState.graphErr.Get() != ""
			}, func() {
				ui.Dynamic(func() {
					emptyPane(locales.GitGraphLoadFailed(a.gitState.graphErr.Get()))
				})
			})
			ui.Show(func() bool {
				st := a.gitState.status.Get()
				if st != nil && st.NotRepo {
					return false
				}
				if a.gitState.graphLoading != nil && a.gitState.graphLoading.Get() && len(a.gitGraphModel().commits) == 0 {
					return false
				}
				return len(a.gitGraphModel().commits) == 0 && a.gitState.graphErr.Get() == ""
			}, func() {
				emptyPane(locales.GitGraphNoMatches())
			})
			rowH := a.listRowHeight(28)
			list := ui.List(func() []gitsvc.LogCommit { return a.gitGraphModel().commits },
				func(c gitsvc.LogCommit) string { return c.Hash },
				func(c gitsvc.LogCommit, r ui.ListRow) {
					hash := c.Hash
					row := ui.Row().Style(
						s.Width(s.Fill), s.Height(rowH), s.Gap(8), s.Padding(0, 12, 0, 8),
						s.Align(s.Center), s.Cursor(s.CursorPointer),
					)
					row.OnClick(func() { a.selectGitGraphCommit(hash) })
					row.ContextMenu(func(m *ui.Menu) {
						styleMenu(m)
						m.Item(locales.GitGraphCopyCommitHash()).OnClick(func() { a.copyText(c.Hash) })
						m.Item(locales.GitGraphCopyCommitSubject()).OnClick(func() { a.copyText(c.Subject) })
						m.Separator()
						m.Item(locales.ScmNewBranchFrom(c.Short)).OnClick(func() { a.newBranch(c.Hash) })
						for _, ref := range c.Refs {
							if ref.Kind == gitsvc.RefBranch {
								branch := ref.Name
								m.Item(locales.GitGraphCheckoutBranch(branch)).OnClick(func() { a.gitCheckout(branch) })
							}
						}
					})
					row.Children(func() {
						gitGraphWideCell(hash, rowH, a.gitState.graphSel, a.gitGraphModel, a.gitGraphModelPeek)
						maxRefs := min(len(c.Refs), 3)
						for _, ref := range c.Refs[:maxRefs] {
							gitRefPill(ref, false)
						}
						if len(c.Refs) > maxRefs {
							ui.Text(fmt.Sprintf("+%d", len(c.Refs)-maxRefs)).Style(
								s.FontSize(10), s.TextColor(colChromeMuted), s.Padding(0, 4),
								s.Background(colGitRefRemoteBG), s.Radius(4), s.NoShrink(true),
							)
						}
						ui.Text(c.Subject).Style(
							s.FontSize(13), s.TextColor(colChromeText), s.SingleLine(true),
							s.Grow(1), s.MinWidth(0),
						)
						ui.Text(c.Author).Style(
							s.FontSize(11), s.TextColor(colChromeMuted), s.SingleLine(true),
							s.MaxWidth(110), s.NoShrink(true),
						)
						ui.Text(c.Date).Style(
							s.FontSize(11), s.TextColor(colChromeMuted), s.SingleLine(true),
							s.Width(76), s.TextAlign(s.End), s.NoShrink(true),
						)
						ui.Text(c.Short).Style(
							s.FontSize(11), s.Font("monospace"), s.TextColor(colChromeMuted),
							s.SingleLine(true), s.Width(60), s.TextAlign(s.End), s.NoShrink(true),
						)
					})
				})
			list.Style(s.Grow(1), s.Width(s.Fill), s.Cursor(s.CursorPointer)).
				Select(a.gitState.graphSel).
				SelectionColor(colSelection).
				RowHeight(rowH).
				MoveAnimation(motionListMove).
				RowLabel(func(c gitsvc.LogCommit) string { return c.Short + " " + c.Subject }).
				OnActivate(func(c gitsvc.LogCommit) { a.selectGitGraphCommit(c.Hash) })

			ui.Show(func() bool {
				return a.gitState.graphHasMore != nil && a.gitState.graphHasMore.Get() &&
					strings.TrimSpace(a.gitState.graphQuery.Get()) == ""
			}, func() {
				ui.Row().Style(s.Width(s.Fill), s.Padding(4, 12), s.Justify(s.Center)).Children(func() {
					ui.Button(locales.GitGraphLoadMore()).Style(
						styleFlatButton, s.Height(26), s.Padding(0, 14),
						s.FontSize(12), s.TextColor(colChromeMuted),
					).FocusRing(false).Label("git-graph-load-more").OnClick(func() { a.loadMoreGitGraph() })
				})
			})
		})

		// Right Commit Details Inspector (smoothly collapses in/out when a commit is selected).
		ui.Show(func() bool {
			return a.gitState.graphSel != nil && a.gitState.graphSel.Get() != ""
		}, func() {
			a.gitGraphDetailInspector()
		})
	})
}

func (a *App) gitGraphDetailInspector() {
	ui.Column().Style(
		s.Width(340), s.Height(s.Fill), s.Padding(12), s.Gap(8),
		s.Background(colSidebarBG), s.NoShrink(true), s.Overflow(s.Clip),
		ui.Animate(motionCollapse),
		s.Enter(s.Collapse(true), s.Opacity(0), s.X(12)),
		s.Exit(s.Collapse(true), s.Opacity(0), s.X(12)),
	).Role(ui.RoleRegion).Label(locales.GitGraphDetails()).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Text(locales.GitGraphDetails()).Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(colChromeText), s.Grow(1))
			ui.Button(locales.GitGraphCopyHash()).Style(styleFlatButton, s.Height(22), s.Padding(0, 6), s.FontSize(11), s.TextColor(colChromeMuted)).
				FocusRing(false).OnClick(func() {
				if h := a.gitState.graphSel.Peek(); h != "" {
					a.copyText(h)
				}
			})
			ui.Button("×").Style(
				s.Width(22), s.Height(22), s.Padding(0), s.Radius(radiusControl), s.BorderWidth(0),
				s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
				s.FontSize(13), s.TextColor(colChromeMuted), s.Cursor(s.CursorPointer),
				ui.Animate(motionMicro),
			).FocusRing(false).Label(locales.GitGraphCloseDetails()).Tooltip(locales.MenuClose()).
				OnClick(func() { a.clearGitGraphSelection() })
		})

		ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
			ui.DynamicOn(func() string { return a.gitState.graphSel.Get() }, func(sel string) {
				ui.Column().Style(s.Width(s.Fill), s.Gap(8), stylePaneContentSwitchMotion).Children(func() {
					ui.Dynamic(func() {
						commits := a.gitState.graphCommits.Get()
						info := parseCommitStat(a.gitState.graphDetail.Get())
						var sourceModel commitListModel
						if a.gitState.graphSourceMemo != nil {
							sourceModel = a.gitState.graphSourceMemo.Get()
						}
						c, hasCommit := gitGraphCommitByHash(sourceModel, sel)
						if !hasCommit {
							for _, cand := range commits {
								if cand.Hash == sel {
									c, hasCommit = cand, true
									break
								}
							}
						}

						subj := info.Subject
						if subj == "" && hasCommit {
							subj = c.Subject
						}
						if subj != "" {
							ui.Text(subj).Style(s.FontSize(14), s.FontWeight(s.Bold), s.TextColor(colChromeText))
						}

						if hasCommit && len(c.Refs) > 0 {
							ui.Row().Style(s.Gap(4), s.Wrap(true), s.Align(s.Center)).Children(func() {
								for _, ref := range c.Refs {
									gitRefPill(ref, false)
								}
							})
						}

						author, date := info.Author, info.Date
						if hasCommit {
							if author == "" {
								author = c.Author
							}
							if date == "" {
								date = c.Date
							}
						}
						var meta []string
						if author != "" {
							meta = append(meta, author)
						}
						if date != "" {
							meta = append(meta, date)
						}
						if len(meta) > 0 {
							ui.Text(strings.Join(meta, " · ")).Style(s.FontSize(11), s.TextColor(colChromeMuted))
						}
						if sel != "" {
							ui.Text(sel).Style(s.FontSize(11), s.Font("monospace"), s.TextColor(colChromeMuted), s.SingleLine(true))
						}

						if hasCommit && len(c.Parents) > 0 {
							ui.Row().Style(s.Gap(4), s.Align(s.Center), s.Wrap(true)).Children(func() {
								ui.Text(locales.GitGraphParents()).Style(s.FontSize(11), s.TextColor(colChromeMuted))
								for _, ph := range c.Parents {
									parentHash := ph
									ui.Button(shortHash(parentHash)).Style(
										styleFlatButton, s.Height(20), s.Padding(0, 6),
										s.Font("monospace"), s.FontSize(11), s.TextColor(s.Palette.Accent),
									).FocusRing(false).Tooltip(locales.GitGraphJumpParent(parentHash)).
										OnClick(func() { a.selectGitGraphCommit(parentHash) })
								}
							})
						}

						if info.Body != "" {
							ui.Text(info.Body).Style(s.FontSize(12), s.TextColor(colChromeText), s.Padding(4, 0))
						}
						if info.Summary != "" {
							ui.Text(info.Summary).Style(s.FontSize(11), s.TextColor(colChromeMuted))
						}
						if a.gitState.graphDetailErr.Get() != "" {
							ui.Text(locales.GitGraphDetailFailed(a.gitState.graphDetailErr.Get())).Style(s.FontSize(12), s.TextColor(colChromeText))
						}
					})

					ui.Show(func() bool {
						return a.gitState.graphDetailLoading != nil && a.gitState.graphDetailLoading.Get()
					}, func() {
						loadingLine(locales.GitGraphLoadingFiles())
					})

					ui.Show(func() bool { return len(a.gitState.graphDetailFiles.Get()) > 0 }, func() {
						type diffTotals struct{ add, del int }
						totalsMemo := ui.NewMemo(func() diffTotals {
							add, del := commitNumstatTotals(a.gitState.graphDetailNumstat.Get())
							return diffTotals{add: add, del: del}
						})
						ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
							ui.Text(func() string {
								return locales.GitGraphFilesCount(strconv.Itoa(len(a.gitState.graphDetailFiles.Get())))
							}).Style(s.FontWeight(s.Bold), s.FontSize(12), s.TextColor(colChromeText))
							ui.Box().Style(s.Grow(1))
							ui.Text(func() string {
								add := totalsMemo.Get().add
								if add == 0 {
									return ""
								}
								return fmt.Sprintf("+%d", add)
							}).Style(s.FontSize(11), s.TextColor(colorAdded), s.NoShrink(true)).ContentTransition(motionContentNumeric)
							ui.Text(func() string {
								del := totalsMemo.Get().del
								if del == 0 {
									return ""
								}
								return fmt.Sprintf("-%d", del)
							}).Style(s.FontSize(11), s.TextColor(colorDeleted), s.NoShrink(true)).ContentTransition(motionContentNumeric)
						})
					})

					ui.List(func() []gitsvc.CommitFile {
						_ = a.gitState.graphSel.Get()
						return a.gitState.graphDetailFiles.Get()
					},
						func(f gitsvc.CommitFile) string {
							return a.gitState.graphSel.Peek() + "\x00" + f.Path + "\x00" + string(f.Status)
						},
						func(f gitsvc.CommitFile, _ ui.ListRow) {
							letter, ink := commitFileChip(f)
							btn := ui.Button("").Style(
								s.Width(s.Fill), s.Height(24), s.Padding(0, 6), s.Radius(radiusControl),
								s.BorderWidth(0), s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
								s.Justify(s.Start), s.Cursor(s.CursorPointer), ui.Animate(motionMicro),
							)
							btn.FocusRing(false).Label("graph-file:" + f.Path).Tooltip(f.Path).
								OnClick(func() { a.openCommitDiff(a.gitState.graphSel.Peek(), f.Path) })
							btn.Children(func() {
								ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
									ui.Text(letter).Style(s.Width(14), s.FontSize(11), s.FontWeight(s.Bold), s.TextAlign(s.Center), s.TextColor(ink), s.NoShrink(true))
									ui.Text(path.Base(f.Path)).Style(s.FontSize(12), s.TextColor(colChromeText), s.SingleLine(true), s.MinWidth(0))
									dir := path.Dir(f.Path)
									if dir == "." || dir == "/" {
										dir = ""
									}
									ui.Text(dir).Style(s.FontSize(11), s.TextColor(colChromeMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
									ui.Text(func() string {
										if st, ok := a.gitState.graphDetailNumstat.Get()[f.Path]; ok && st.Additions > 0 {
											return fmt.Sprintf("+%d", st.Additions)
										}
										return ""
									}).Style(s.FontSize(11), s.TextColor(colorAdded), s.NoShrink(true))
									ui.Text(func() string {
										if st, ok := a.gitState.graphDetailNumstat.Get()[f.Path]; ok && st.Deletions > 0 {
											return fmt.Sprintf("-%d", st.Deletions)
										}
										return ""
									}).Style(s.FontSize(11), s.TextColor(colorDeleted), s.NoShrink(true))
								})
							})
						}).Style(s.Width(s.Fill), s.Height(func() float32 {
						return listHeight(len(a.gitState.graphDetailFiles.Get()), int(a.listRowHeight(24)), 360)
					})).RowHeight(a.listRowHeight(24))
				})
			})
		})
	})
}
