package app

import (
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"vsgo/internal/gitsvc"
	"vsgo/internal/locales"
)

// gitView renders the Source Control sidebar panel.
func (a *App) gitView() {
	// one pass over st.Files fills all four groups and sorts each;
	var memoStatus *gitsvc.Status
	var memoOK bool
	var mConflicts, mStaged, mChanges, mUntracked []string
	groups := func() {
		st := a.gitState.status.Get()
		if memoOK && st == memoStatus {
			return
		}
		memoStatus, memoOK = st, true
		mConflicts, mStaged, mChanges, mUntracked = nil, nil, nil, nil
		if st == nil || st.NotRepo {
			return
		}
		for p, f := range st.Files {
			switch {
			case f.Conflict:
				// Priority: conflict > staged/worktree.
				mConflicts = append(mConflicts, p)
			case f.Untracked:
				mUntracked = append(mUntracked, p)
			default:
				if f.Staged != ' ' && f.Staged != '.' {
					mStaged = append(mStaged, p)
				}
				if f.Worktree != ' ' && f.Worktree != '.' {
					mChanges = append(mChanges, p)
				}
			}
		}
		sort.Strings(mConflicts)
		sort.Strings(mStaged)
		sort.Strings(mChanges)
		sort.Strings(mUntracked)
	}
	stagedOf := func() []string { groups(); return mStaged }
	conflictsOf := func() []string { groups(); return mConflicts }
	changesOf := func() []string { groups(); return mChanges }
	untrackedOf := func() []string { groups(); return mUntracked }
	repoReady := func() bool {
		st := a.gitState.status.Get()
		return st != nil && !st.NotRepo
	}
	gitLoading := func() bool {
		st := a.gitState.status.Get()
		return a.gitState.loading != nil && a.gitState.loading.Get() && (st == nil || st.NotRepo)
	}
	notRepo := func() bool {
		st := a.gitState.status.Get()
		return !(a.gitState.loading != nil && a.gitState.loading.Get()) && (st == nil || st.NotRepo)
	}

	ui.Column().Style(fill, s.Padding(8), s.Gap(8), styleViewSwitchMotion).Role(ui.RoleRegion).Label(locales.ActivitySourceControl()).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(4), s.Padding(8, 12, 4)).Children(func() {
			ui.Text(locales.PanelSourceControl()).Style(s.FontSize(11), s.TextColor(colChromeMuted), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
			ui.Show(repoReady, func() {
				a.scmIconAction(iconGitGraph, locales.ScmOpenGitGraph(), func() { a.openGitGraph() })
			})
			a.scmIconAction(iconRefresh, locales.ScmRefreshGitStatus(), func() { a.refreshGit() })
		})
		a.sidebarOfflineBanner()
		ui.Show(gitLoading, func() {
			ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				loadingLine(locales.GitLoadingStatus())
			})
		})
		ui.Show(notRepo, func() {
			ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(10), s.Padding(16)).Children(func() {
				ui.ZStack().Style(s.Width(40), s.Height(40)).Children(func() {
					ui.Icon(iconBranchOutline).Style(
						s.Width(34), s.Height(34), s.TextColor(colChromeMuted),
						s.JustifySelf(s.Center), s.AlignSelf(s.Center),
					)
					ui.Box().Role(ui.RoleAlert).Label("git-repo-error").Style(
						s.Width(18), s.Height(18), s.Radius(9), s.Padding(2),
						s.Background(colSidebarBG), s.Justify(s.Center), s.Align(s.Center),
						s.JustifySelf(s.End), s.AlignSelf(s.End),
					).Children(func() {
						ui.Box().Style(
							s.Width(s.Fill), s.Height(s.Fill), s.Radius(7),
							s.Background(colError), s.Justify(s.Center), s.Align(s.Center),
						).Children(func() {
							ui.Icon(iconAlertMark).Style(s.Width(10), s.Height(10), s.TextColor(s.Hex("#ffffff")))
						})
					})
				})
				ui.Text(locales.PanelNotGitRepo()).Style(s.FontSize(13), s.TextColor(colChromeMuted), s.TextAlign(s.Center))
			})
		})
		ui.Show(repoReady, func() {
			ui.Row().Style(s.Gap(4), s.Align(s.Center), s.Height(24), s.Padding(0, 4)).Children(func() {
				ui.Icon(iconBranch).Style(s.Width(16), s.Height(16), s.TextColor(colChromeText))
				ui.Button(func() string {
					st := a.gitState.status.Get()
					if st == nil || st.NotRepo {
						return ""
					}
					return st.Branch
				}).Style(
					s.Grow(1), s.MinWidth(0), s.Height(24), s.Padding(0, 4), s.Radius(radiusControl), s.BorderWidth(0),
					s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
					s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(colChromeText),
					s.Justify(s.Start), s.SingleLine(true), s.Cursor(s.CursorPointer), ui.Animate(motionMicro),
				).Disabled(func() bool { return a.gitState.busy.Get() != "" }).
					OnClick(func() { a.toggleBranchPanel() })
				ui.Text(func() string {
					st := a.gitState.status.Get()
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
			ui.Show(func() bool { return a.gitState.branchPanel.Get() }, func() { a.branchList() })
		})
		ui.Show(repoReady, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(6), s.Padding(8), s.Radius(radiusCard), s.Background(colInputBG), ui.Animate(motionTheme)).Children(func() {
				msg := ui.TextArea(a.gitState.msg).Lines(3, 4)
				msg.Label("Commit message")
				msg.Ref(&a.gitState.msgEl)
				msg.Placeholder(locales.ScmCommitMessagePlaceholder())
				msg.Style(s.Width(s.Fill), s.MinWidth(0), s.MinHeight(0), s.Radius(radiusControl), s.BorderWidth(0), s.Background(s.Transparent))
				msg.OnSubmit(func() { a.gitCommitMessage() })
				ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Width(s.Fill), s.Justify(s.SpaceBetween)).Children(func() {
					ui.Button(locales.ScmAmend()).Style(styleBoxButton, s.Height(26), s.NoShrink(true), s.Checked(s.Background(s.Palette.Accent), s.TextColor(s.Palette.AccentText))).
						Checked(func() bool { return a.gitState.amend.Get() }).
						Disabled(func() bool { return a.gitState.busy.Get() != "" }).
						OnClick(func() {
							next := !a.gitState.amend.Peek()
							a.gitState.amend.Set(next)
							if next && strings.TrimSpace(a.gitState.msg.Peek()) == "" {
								if cs := a.gitState.commits.Peek(); len(cs) > 0 {
									a.gitState.msg.Set(cs[0].Subject)
								}
							}
						})
					ui.PrimaryButton(func() string {
						n := len(stagedOf())
						if a.gitState.amend.Get() {
							return locales.ScmCommitAmend()
						}
						if n > 0 {
							return locales.ScmCommitCount(strconv.Itoa(n))
						}
						return locales.ScmCommit()
					}).Style(s.Height(26), s.Padding(0, 12), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer), s.NoShrink(true)).
						Disabled(func() bool { return a.gitState.busy.Get() != "" || (!a.gitState.amend.Get() && len(stagedOf()) == 0) }).
						OnClick(func() { a.gitCommitMessage() })
				})
			})
		})
		ui.Show(repoReady, func() {
			ui.Row().Style(s.Gap(4), s.Align(s.Center), s.Width(s.Fill), s.Padding(0, 4)).Children(func() {
				ui.Text(func() string {
					if b := a.gitState.busy.Get(); b != "" {
						return gitBusyLabel(b) + "…"
					}
					return ""
				}).Style(s.Grow(1), s.MinWidth(0), s.FontSize(11), s.TextColor(colChromeMuted), s.SingleLine(true))
				a.scmActionHeight(locales.ScmFetch(), a.gitFetch, 26)
				a.scmActionHeight(locales.ScmPull(), a.gitPull, 26)
				a.scmActionHeight(locales.ScmPush(), a.gitPush, 26)
			})
		})
		// The change groups and history scroll together: with three
		ui.Show(repoReady, func() {
			ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(2), s.Padding(0, 12, 0, 0)).Children(func() {
					ui.Show(func() bool { return len(conflictsOf()) > 0 }, func() {
						ui.Column().Style(styleCollapseVertMotion).Children(func() {
							a.scmGroupHeader(func() string {
								return locales.ScmMergeConflicts(strconv.Itoa(len(conflictsOf())))
							}, colorDeleted, "", "", nil)
							a.gitChangeList(conflictsOf, "conflicts", 132)
						})
					})
					ui.Show(func() bool { return len(stagedOf()) > 0 }, func() {
						ui.Column().Style(styleCollapseVertMotion).Children(func() {
							a.scmGroupHeader(func() string {
								return locales.ScmStagedChanges(strconv.Itoa(len(stagedOf())))
							}, colChromeText, "-", locales.ScmUnstageAll(), func() { a.gitUnstageAll() })
							a.gitChangeList(stagedOf, "staged", 132)
						})
					})
					a.scmGroupHeader(func() string {
						return locales.ScmChanges(strconv.Itoa(len(changesOf())))
					}, colChromeText, "+", locales.ScmStageAll(), func() { a.gitStageAll() })
					a.gitChangeList(changesOf, "changes", 176)
					ui.Show(func() bool { return len(untrackedOf()) > 0 }, func() {
						ui.Column().Style(styleCollapseVertMotion).Children(func() {
							a.scmGroupHeader(func() string {
								return locales.ScmUntracked(strconv.Itoa(len(untrackedOf())))
							}, colChromeText, "+", locales.ScmStageAll(), func() { a.gitStageAll() })
							a.gitChangeList(untrackedOf, "untracked", 132)
						})
					})
					ui.Show(func() bool {
						st := a.gitState.status.Get()
						return st != nil && !st.NotRepo && len(st.Files) == 0
					}, func() {
						emptyPane(locales.PanelNoChanges())
					})
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(8, 4, 2)).Children(func() {
						ui.Text(locales.PanelCommits()).Style(s.FontSize(11), s.TextColor(colChromeMuted), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
						a.scmIconAction(iconGitGraph, locales.ScmOpenGitGraph(), func() { a.openGitGraph() })
					})
					a.gitCommitList()
					ui.Show(func() bool { return len(a.submoduleItems()) > 0 }, func() {
						ui.Text(func() string {
							return locales.GitSubmodulesCount(fmt.Sprint(len(a.submoduleItems())))
						}).Style(s.FontSize(11), s.TextColor(colChromeMuted), s.Padding(8, 4, 2))
						a.gitSubmoduleList()
					})
					ui.Show(func() bool { return len(a.worktreeItems()) > 0 }, func() {
						ui.Text(func() string {
							return locales.GitWorktreesCount(fmt.Sprint(len(a.worktreeItems())))
						}).Style(s.FontSize(11), s.TextColor(colChromeMuted), s.Padding(8, 4, 2))
						a.gitWorktreeList()
					})
					// Hunks of the selected unstaged file.
					ui.Show(func() bool { return len(a.gitState.hunks.Get()) > 0 }, func() {
						ui.Column().Style(s.Gap(2), s.Padding(0, 4)).Children(func() {
							ui.Text(func() string {
								return locales.GitHunksCount(fmt.Sprint(len(a.gitState.hunks.Get())))
							}).Style(s.FontWeight(s.Bold), s.FontSize(12), s.TextColor(colChromeText), s.Padding(2, 0, 0))
							ui.Dynamic(func() {
								for _, h := range a.gitState.hunks.Get() {
									h := h
									ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
										ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Padding(2, 4), s.Radius(radiusControl),
											s.Cursor(s.CursorPointer), s.Hover(s.Background(colChromeHover)), ui.Animate(motionMicro)).
											Tooltip(locales.GitJumpHunkTooltip()).
											OnClick(func() { a.openDiffAtLine(a.gitState.sel.Peek(), h.NewStart) }).
											Children(func() {
												ui.Text(fmt.Sprintf("%s  -%d,%d → +%d,%d", truncRunes(h.Header, 26), h.OldStart, h.OldLines, h.NewStart, h.NewLines)).
													Style(s.FontSize(11), s.TextColor(colChromeMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
											})
										a.scmAction(locales.GitStageHunk(), func() { a.gitStageHunk(h) })
										a.scmAction(locales.GitRevertHunk(), func() { a.gitRevertHunk(h) })
									})
								}
							})
						})
					})
				})
			})
		})
		ui.Show(repoReady, func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Padding(0, 4)).Children(func() {
				ui.Text(func() string {
					if rel := a.gitState.sel.Get(); rel != "" {
						return rel
					}
					return locales.ScmNoFileSelected()
				}).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
				ui.Button(locales.ScmBlame()).Style(styleBoxButton, s.Height(24), s.NoShrink(true)).
					Disabled(func() bool { return a.gitState.sel.Get() == "" }).
					OnClick(func() { a.blameFile(a.gitState.sel.Peek()) })
			})
		})
	})
}

// blamePanel is the VS Code-style bottom panel for git blame: header
func (a *App) blamePanel() {
	ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.Background(colSidebarBG),
		s.Radius(radiusCard), s.Overflow(s.Clip), stylePanelFadeMotion).Role(ui.RoleRegion).Label(locales.BottomTabBlame()).Children(func() {
		ui.Row().Style(s.Height(28), s.Padding(0, 4, 0, 12), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text(locales.PanelBlame()).Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(colChromeText))
			ui.Text(func() string { return a.gitState.blameRel.Get() }).Style(s.FontSize(11), s.TextColor(colChromeMuted), s.SingleLine(true))
			ui.Box().Style(s.Grow(1))
			ui.Button("×").Style(s.Width(22), s.Height(22), s.Padding(0), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
				s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
				s.FontSize(13), s.TextColor(colChromeMuted), ui.Animate(motionMicro)).FocusRing(false).Label(locales.GitCloseBlame()).
				Tooltip(locales.MenuClose()).
				OnClick(func() { a.closeBlamePanel() })
		})
		ui.Show(func() bool { return a.gitState.blameDirty.Get() }, func() {
			ui.Text(locales.GitBlameCommittedNote()).Style(mutedText, s.Padding(6, 12, 0))
		})
		ui.Show(func() bool { return a.gitState.blameErr.Get() != "" }, func() {
			ui.Text(func() string { return a.gitState.blameErr.Get() }).Style(s.FontSize(12), s.TextColor(colError), s.SingleLine(true), s.Padding(6, 12))
		})
		ui.Show(func() bool {
			return a.gitState.blameErr.Get() == "" && len(a.gitState.blameLines.Get()) == 0
		}, func() {
			ui.Text(locales.PanelNoBlame()).Style(mutedText, s.Padding(6, 12))
		})
		list := ui.List(a.gitState.blameLines,
			blameRowID,
			func(bl gitsvc.BlameLine, r ui.ListRow) {
				a.armRowReclick(r.Element(), func() string { return a.gitState.blameRel.Peek() }, func() bool { return a.gitState.blameSel.Peek() == blameRowID(bl) }, func() { a.jumpToBlame(bl) })
				ui.Row().Style(s.Gap(8), s.Padding(0, 8), s.Align(s.Center)).Children(func() {
					ui.Text(locales.GitBlameLine(fmt.Sprint(bl.Line))).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true))
					ui.Text(bl.Author).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true))
					ui.Text(bl.Time.Format("2006-01-02")).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true))
					ui.Text(bl.Summary).Style(s.FontSize(13), s.TextColor(colChromeText), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
				})
			})
		list.Style(s.Grow(1), s.Width(s.Fill), s.Cursor(s.CursorPointer)).
			Select(a.gitState.blameSel).
			SelectionColor(colSelection).
			RowHeight(a.listRowHeight(22)).
			MoveAnimation(motionListMove).
			RowLabel(func(bl gitsvc.BlameLine) string {
				return fmt.Sprintf("Ln %d  %s  %s  %s", bl.Line, bl.Author, bl.Time.Format("2006-01-02"), bl.Summary)
			}).OnActivate(func(bl gitsvc.BlameLine) { a.jumpToBlame(bl) })
		list.OnKey(func(k ui.KeyEvent) bool {
			if k.Key == ui.KeyEscape && k.Mods == 0 {
				a.focusActiveEditor()
				return true
			}
			return false
		})
	})
}

// scmAction is a compact flat SCM button; while a git operation runs
// every one of them is disabled.
func (a *App) scmAction(label string, onClick func()) {
	a.scmActionHeight(label, onClick, 22)
}

// scmActionHeight is scmAction at an explicit height (the commit
// card footer matches its 26px buttons).
func (a *App) scmActionHeight(label string, onClick func(), height float32) {
	ui.Button(label).Style(
		s.Height(height), s.Padding(0, 6), s.Radius(radiusControl), s.BorderWidth(0),
		s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
		s.FontSize(11), s.TextColor(colChromeMuted), s.Cursor(s.CursorPointer), s.NoShrink(true), ui.Animate(motionMicro),
	).Disabled(func() bool { return a.gitState.busy.Get() != "" }).
		OnClick(onClick)
}

// scmRowAction renders a compact per-row SCM action button.
func (a *App) scmRowAction(glyph, tip string, onClick func()) {
	ui.Button(glyph).Style(
		s.Width(20), s.Height(18), s.Padding(0), s.Radius(radiusControl), s.BorderWidth(0),
		s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
		s.FontSize(12), s.TextColor(colChromeMuted), s.Cursor(s.CursorPointer), s.NoShrink(true), ui.Animate(motionMicro),
	).Label(tip).Tooltip(tip).FocusRing(false).
		Disabled(func() bool { return a.gitState.busy.Get() != "" }).
		OnClick(onClick)
}

// scmIconAction is one flat icon-only SCM header button.
func (a *App) scmIconAction(icon *ui.SVG, tip string, onClick func()) {
	el := ui.Button("").Style(
		s.Width(22), s.Height(22), s.Padding(0), s.Radius(radiusControl), s.BorderWidth(0),
		s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
		s.Cursor(s.CursorPointer), s.Justify(s.Center), s.Align(s.Center), s.NoShrink(true), ui.Animate(motionMicro),
	)
	el.Children(func() {
		ui.Icon(icon).Style(s.Width(16), s.Height(16), s.TextColor(colChromeMuted))
	})
	el.Label(tip).Tooltip(tip).FocusRing(false).
		Disabled(func() bool { return a.gitState.busy.Get() != "" }).
		OnClick(onClick)
}

// scmGroupHeader is one SCM section title with its count and, when
// glyph is set, the group's bulk action.
func (a *App) scmGroupHeader(title func() string, ink s.Color, glyph, tip string, onClick func()) {
	ui.Row().Style(s.Gap(4), s.Align(s.Center), s.Padding(8, 4, 2)).Children(func() {
		ui.Text(title).Style(s.FontWeight(s.Bold), s.FontSize(13), s.TextColor(ink), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
		if glyph != "" {
			a.scmRowAction(glyph, tip, onClick)
		}
	})
}

// changeNumstat reads the cached per-file numstat for a row group
// (stagedNumstat for "staged", unstagedNumstat for "changes");
// reactive inside a binding. ok=false for other groups and paths
// with no entry (untracked, renamed). Binary entries are recorded
// 0/0 by gitsvc, so ok can be true with both counts zero — callers
// gate each side on >0.
func (a *App) changeNumstat(group, rel string) (gitsvc.DiffStat, bool) {
	if a.gitState == nil {
		return gitsvc.DiffStat{}, false
	}
	var sig *ui.Signal[map[string]gitsvc.DiffStat]
	switch group {
	case "staged":
		sig = a.gitState.stagedNumstat
	case "changes":
		sig = a.gitState.unstagedNumstat
	default:
		return gitsvc.DiffStat{}, false
	}
	if sig == nil {
		return gitsvc.DiffStat{}, false
	}
	st, ok := sig.Get()[rel]
	return st, ok
}

// scmNumstatCells renders a staged/changes row's +n/-n counts right
// before its row actions: green additions, red deletions, a zero
// side omitted. NoShrink keeps the counts whole in a narrow
// sidebar while the filename/path texts beside them truncate
// (MinWidth(0)). Reactive closures let a refresh that only changes
// counts repaint the row without a list rebuild.
func (a *App) scmNumstatCells(group, rel string) {
	if group != "staged" && group != "changes" {
		return
	}
	ui.Text(func() string {
		st, ok := a.changeNumstat(group, rel)
		if ok && st.Additions > 0 {
			return fmt.Sprintf("+%d", st.Additions)
		}
		return ""
	}).Style(s.FontSize(11), s.TextColor(colorAdded), s.NoShrink(true), s.SingleLine(true))
	ui.Text(func() string {
		st, ok := a.changeNumstat(group, rel)
		if ok && st.Deletions > 0 {
			return fmt.Sprintf("-%d", st.Deletions)
		}
		return ""
	}).Style(s.FontSize(11), s.TextColor(colorDeleted), s.NoShrink(true), s.SingleLine(true))
}

// gitChangeList is one SCM group list (group: staged, changes,
// untracked or conflicts). Rows lead with the status letter badge
func (a *App) gitChangeList(items func() []string, group string, cap int) {
	staged := group == "staged"
	list := ui.List(items,
		func(rel string) string { return rel },
		func(rel string, r ui.ListRow) {
			openRowDiff := func(rel string) {
				if staged {
					a.openStagedDiff(rel)
				} else {
					a.openDiff(rel)
				}
			}
			a.armRowReclick(r.Element(), func() string { return rel }, func() bool { return a.gitState.sel.Peek() == rel }, func() {
				a.loadFileHunks(rel)
				openRowDiff(rel)
			})
			// Height(22) matches the virtualized RowHeight below.
			row := ui.Row().Style(s.Width(s.Fill), s.Height(a.listRowHeight(22)), s.Gap(6), s.Padding(0, 8), s.Align(s.Center))
			row.ContextMenu(func(m *ui.Menu) {
				styleMenu(m)
				m.Item(locales.MenuOpenFile()).OnClick(func() { a.openRelAsync(rel, nil, false, false) })
				if staged {
					m.Item(locales.MenuOpenStagedDiff()).OnClick(func() { a.openStagedDiff(rel) })
					m.Item(locales.MenuOpenWorkingDiff()).OnClick(func() { a.openDiff(rel) })
				} else {
					m.Item(locales.MenuOpenDiff()).OnClick(func() { a.openDiff(rel) })
				}
				if group == "conflicts" {
					m.Item(locales.MenuShowConflict()).OnClick(func() { a.openConflictDiff(rel) })
				}
				m.Separator()
				m.Item(locales.MenuCopyRelativePath()).OnClick(func() { a.copyText(rel) })
			})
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
				ui.Text(path.Base(rel)).Style(s.FontSize(13), s.SingleLine(true), s.MinWidth(0),
					s.TextColor(colChromeText))
				ui.Text(func() string {
					d := path.Dir(rel)
					if d == "." || d == "/" {
						return ""
					}
					return d
				}).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true),
					s.Grow(1), s.MinWidth(0))
				a.scmNumstatCells(group, rel)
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
		s.Height(func() float32 { return listHeight(len(items()), int(a.listRowHeight(22)), cap) })).
		Select(a.gitState.sel).
		SelectionColor(colSelection).
		RowHeight(a.listRowHeight(22)).
		MoveAnimation(motionListMove).
		RowLabel(func(rel string) string { return rel }).
		OnActivate(func(rel string) {
			if staged {
				a.openStagedDiff(rel)
			} else {
				a.openDiff(rel)
			}
		})
}

func (a *App) gitCommitListModel() commitListModel {
	if a.gitState.commitMemo != nil {
		return a.gitState.commitMemo.Get()
	}
	return buildCommitListModel(a.gitState.commits.Peek())
}

// gitCommitList is the COMMITS section: lane graph, short hash, subject.
// The list stays mounted across Load More so appended pages keep the
// scroll position; the memo invalidates only when the log changes.
func (a *App) gitCommitList() {
	ui.List(func() []gitsvc.LogCommit { return a.gitCommitListModel().commits },
		func(c gitsvc.LogCommit) string { return c.Hash },
		func(c gitsvc.LogCommit, r ui.ListRow) {
			a.armRowReclick(r.Element(), nil, func() bool { return a.gitState.commitSel.Peek() == c.Hash }, func() { a.showCommitStat(c.Hash) })
			// Height(24) matches the virtualized RowHeight below.
			row := ui.Row().Style(s.Width(s.Fill), s.Height(a.listRowHeight(24)), s.Gap(6), s.Padding(0, 8), s.Align(s.Center))
			if r.Index() == 0 {
				row.ContextMenu(func(m *ui.Menu) {
					styleMenu(m)
					m.Item(locales.MenuUndoLastCommit()).OnClick(func() { a.gitUndoLastCommit() })
				})
			}
			row.Children(func() {
				model := a.gitCommitListModel()
				if i := r.Index(); i >= 0 && i < len(model.graph) {
					gitGraphCell(model.graph[i], model.lanes)
				}
				if len(c.Refs) > 0 {
					gitRefPill(c.Refs[0], true)
				}
				ui.Text(c.Short).Style(s.FontSize(11), s.TextColor(colChromeMuted), s.NoShrink(true))
				ui.Text(c.Subject).Style(s.FontSize(12), s.TextColor(colChromeText), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
			})
		}).Style(s.Width(s.Fill), s.Cursor(s.CursorPointer),
		s.Height(func() float32 {
			return listHeight(len(a.gitState.commits.Get()), int(a.listRowHeight(24)), 600)
		})).
		Select(a.gitState.commitSel).
		SelectionColor(colSelection).
		RowHeight(a.listRowHeight(24)).
		MoveAnimation(motionListMove).
		RowLabel(func(c gitsvc.LogCommit) string { return c.Short + " " + c.Subject }).
		OnActivate(func(c gitsvc.LogCommit) { a.showCommitStat(c.Hash) })
	ui.Show(func() bool { return a.gitState.commitsHasMore != nil && a.gitState.commitsHasMore.Get() }, func() {
		ui.Button(locales.GitLoadMore()).Style(
			s.Width(s.Fill), s.Height(24), s.Padding(0, 8), s.Radius(radiusControl),
			s.BorderWidth(0), s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
			s.FontSize(12), s.TextColor(colChromeMuted), s.Justify(s.Center), s.Cursor(s.CursorPointer), ui.Animate(motionMicro),
		).FocusRing(false).Label("commits-load-more").OnClick(func() { a.loadMoreCommits() })
	})
}

// submoduleItems is the visible subarray: nil before first load, and
// hidden while it still belongs to a parked bundle after a switch.
func (a *App) submoduleItems() []gitsvc.Submodule {
	if a.gitState == nil || a.gitState.submodules == nil {
		return nil
	}
	if b := a.gitState.submodulesBundle; b != nil && b != a.activeBundle {
		return nil
	}
	return a.gitState.submodules.Get()
}

func submoduleStateText(state byte) string {
	if state == ' ' || state == 0 {
		return " "
	}
	return string([]byte{state})
}

func submoduleShortHash(hash string) string {
	if len(hash) > 7 {
		return hash[:7]
	}
	return hash
}

// gitSubmoduleList is the SUBMODULES section: state, short hash, path.
// Activating a row reveals it in Explorer; the tail button updates it.
func (a *App) gitSubmoduleList() {
	ui.List(func() []gitsvc.Submodule { return a.submoduleItems() },
		func(sm gitsvc.Submodule) string { return sm.Path },
		func(sm gitsvc.Submodule, r ui.ListRow) {
			a.armRowReclick(r.Element(), nil, func() bool {
				return a.gitState.submoduleSel != nil && a.gitState.submoduleSel.Peek() == sm.Path
			}, func() { a.revealRel(sm.Path) })
			row := ui.Row().Style(s.Width(s.Fill), s.Height(a.listRowHeight(22)), s.Gap(6), s.Padding(0, 8), s.Align(s.Center))
			row.ContextMenu(func(m *ui.Menu) {
				styleMenu(m)
				m.Item(locales.MenuUpdateSubmodule()).OnClick(func() { a.gitUpdateSubmodule(sm.Path) })
			})
			row.Children(func() {
				ui.Text(submoduleStateText(sm.State)).Style(s.Width(20), s.FontSize(11), s.FontWeight(s.Bold),
					s.TextAlign(s.Center), s.NoShrink(true), s.TextColor(func() s.Color {
						switch sm.State {
						case 'U':
							return colorDeleted
						case '+':
							return colorModified
						default:
							return colChromeMuted
						}
					}))
				ui.Text(submoduleShortHash(sm.Hash)).Style(s.FontSize(11), s.TextColor(colChromeMuted), s.NoShrink(true))
				ui.Text(sm.Path).Style(s.FontSize(13), s.SingleLine(true), s.Grow(1), s.MinWidth(0), s.TextColor(colChromeText))
				if sm.Describe != "" {
					ui.Text("("+sm.Describe+")").Style(s.FontSize(11), s.TextColor(colChromeMuted), s.SingleLine(true), s.NoShrink(true))
				}
				a.scmRowAction("↻", locales.GitUpdateSubmoduleTooltip(sm.Path), func() { a.gitUpdateSubmodule(sm.Path) })
			})
		}).Style(s.Width(s.Fill), s.Cursor(s.CursorPointer),
		s.Height(func() float32 { return listHeight(len(a.submoduleItems()), int(a.listRowHeight(22)), 132) })).
		Select(a.gitState.submoduleSel).
		SelectionColor(colSelection).
		RowHeight(a.listRowHeight(22)).
		MoveAnimation(motionListMove).
		RowLabel(func(sm gitsvc.Submodule) string { return sm.Path }).
		OnActivate(func(sm gitsvc.Submodule) { a.revealRel(sm.Path) })
}

// worktreeItems is the visible subarray, hidden while it belongs to
// a parked bundle after a project switch (like submoduleItems).
func (a *App) worktreeItems() []gitsvc.Worktree {
	if a.gitState == nil || a.gitState.worktrees == nil {
		return nil
	}
	if b := a.gitState.worktreesBundle; b != nil && b != a.activeBundle {
		return nil
	}
	return a.gitState.worktrees.Get()
}

func worktreeLabel(wt gitsvc.Worktree) string {
	if wt.Branch != "" {
		return wt.Branch
	}
	if wt.Bare {
		return locales.GitWorktreeBare()
	}
	return locales.GitWorktreeDetached()
}

// gitWorktreeList is the WORKTREES section: main marker, branch, path.
// Activating a row copies its path; it never opens a project.
func (a *App) gitWorktreeList() {
	ui.List(func() []gitsvc.Worktree { return a.worktreeItems() },
		func(wt gitsvc.Worktree) string { return wt.Path },
		func(wt gitsvc.Worktree, r ui.ListRow) {
			a.armRowReclick(r.Element(), nil, func() bool {
				return a.gitState.worktreeSel != nil && a.gitState.worktreeSel.Peek() == wt.Path
			}, func() { a.copyText(wt.Path) })
			row := ui.Row().Style(s.Width(s.Fill), s.Height(a.listRowHeight(22)), s.Gap(6), s.Padding(0, 8), s.Align(s.Center))
			row.ContextMenu(func(m *ui.Menu) {
				styleMenu(m)
				m.Item(locales.MenuCopyPath()).OnClick(func() { a.copyText(wt.Path) })
				if !wt.Main {
					m.Item(locales.MenuRemoveWorktree()).OnClick(func() { a.gitRemoveWorktree(wt) })
				}
			})
			row.OnClick(func() { a.copyText(wt.Path) })
			row.Children(func() {
				marker := " "
				if wt.Main {
					marker = "*"
				}
				ui.Text(marker).Style(s.Width(12), s.FontSize(12), s.FontWeight(s.Bold),
					s.TextAlign(s.Center), s.NoShrink(true), s.TextColor(colChromeMuted))
				ui.Text(worktreeLabel(wt)).Style(s.FontSize(12), s.SingleLine(true), s.NoShrink(true), s.TextColor(colChromeText))
				ui.Text(wt.Path).Style(s.FontSize(12), s.SingleLine(true), s.Grow(1), s.MinWidth(0), s.TextColor(colChromeMuted))
				if wt.Locked {
					ui.Icon(iconLock).Style(s.Width(12), s.Height(12), s.TextColor(colChromeMuted), s.NoShrink(true))
					ui.Text(locales.GitBranchLocked()).Style(s.FontSize(10), s.TextColor(colChromeMuted), s.NoShrink(true))
				}
			})
		}).Style(s.Width(s.Fill), s.Cursor(s.CursorPointer),
		s.Height(func() float32 { return listHeight(len(a.worktreeItems()), int(a.listRowHeight(22)), 132) })).
		Select(a.gitState.worktreeSel).
		SelectionColor(colSelection).
		RowHeight(a.listRowHeight(22)).
		MoveAnimation(motionListMove).
		RowLabel(func(wt gitsvc.Worktree) string { return worktreeLabel(wt) + " " + wt.Path }).
		OnActivate(func(wt gitsvc.Worktree) { a.copyText(wt.Path) })
}

// branchList is the inline branch panel under the SCM branch row:
// local branches first (as git prints them), remote-tracking refs
func (a *App) branchList() {
	ui.Column().Style(s.Width(s.Fill), s.Padding(4), s.Gap(1),
		s.Background(colInputBG), s.Radius(radiusControl), styleCollapseVertMotion).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Center), s.Padding(0, 4)).Children(func() {
			ui.Text(locales.GitBranches()).Style(s.FontSize(11), s.TextColor(colChromeMuted), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
			a.scmAction(locales.ScmNewBranch(), func() { a.newBranch("") })
		})
		ui.List(func() []gitsvc.Branch { return a.gitState.branches.Get() },
			func(b gitsvc.Branch) string { return b.Name },
			func(b gitsvc.Branch, r ui.ListRow) {
				a.armRowReclick(r.Element(), nil, func() bool { return a.gitState.branchSel.Peek() == b.Name }, func() { a.selectBranch(b) })
				row := ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Padding(0, 8), s.Align(s.Center))
				row.ContextMenu(func(m *ui.Menu) {
					styleMenu(m)
					m.Item(locales.ScmNewBranchFrom(b.Name)).OnClick(func() { a.newBranch(b.Name) })
					if b.Remote {
						m.Item(locales.ScmDeleteRemoteBranch()).OnClick(func() { a.deleteBranch(b) })
					} else if !b.Current {
						m.Item(locales.ScmDeleteBranch()).OnClick(func() { a.deleteBranch(b) })
					}
				})
				row.Children(func() {
					ui.Text(b.Name).Style(s.FontSize(12), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
						s.TextColor(func() s.Color {
							if b.Remote {
								return colChromeMuted
							}
							return colChromeText
						}))
					if b.Current {
						ui.Text(locales.GitBranchCurrent()).Style(s.FontSize(10), s.TextColor(colorAdded), s.NoShrink(true))
					} else if b.Remote {
						ui.Text(locales.GitBranchRemote()).Style(s.FontSize(10), s.TextColor(colChromeMuted), s.NoShrink(true))
					}
				})
			}).Style(s.Width(s.Fill), s.Cursor(s.CursorPointer),
			s.Height(func() float32 { return listHeight(len(a.gitState.branches.Get()), int(a.listRowHeight(22)), 176) })).
			Select(a.gitState.branchSel).
			RowHeight(a.listRowHeight(22)).
			MoveAnimation(motionListMove).
			RowLabel(func(b gitsvc.Branch) string { return b.Name }).
			OnActivate(func(b gitsvc.Branch) { a.selectBranch(b) })
		ui.Show(func() bool { return len(a.gitState.branches.Get()) == 0 }, func() {
			ui.Text(locales.GitNoBranches()).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.Padding(0, 4))
		})
	})
}

// selectBranch checks out a local branch (or warns for remote-tracking refs).
func (a *App) selectBranch(b gitsvc.Branch) {
	if b.Current {
		a.gitState.branchPanel.Set(false)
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
	for _, lb := range a.gitState.branches.Peek() {
		if !lb.Remote && lb.Name == local {
			a.gitCheckout(local)
			return
		}
	}
	a.toastMsg(locales.ToastGitRemoteBranchNoLocal(b.Name))
}

func (a *App) commitStatOverlay() {
	ui.Show(func() bool { return a.commitStatVisible() }, func() {
		ui.Row().Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Right(0), s.ZIndex(40),
			styleBackdropMotion,
			s.Padding(72, 24, 0), s.Justify(s.Center)).Children(func() {
			ui.Column().Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Right(0),
				styleModalScrim).OnClick(func() { a.closeCommitStat() })
			card := ui.Column().Style(
				s.Dynamic(func() s.Attr {
					return s.Of(s.Width(a.cardWidth(680, 48, 320)))
				}), s.Padding(14, 16), s.Gap(8),
				s.Background(colOverlayBG), s.Radius(radiusCard), s.Cursor(s.CursorDefault),
				s.Shadow(s.BoxShadow{Y: 12, Blur: 32, Color: s.RGBA(0, 0, 0, 0.35)}),
				styleDialogCardHeightMotion,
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
					ui.Text(locales.ScmCommit()).Style(s.FontWeight(s.Bold), s.FontSize(13), s.TextColor(colChromeText))
					ui.Box().Style(s.Grow(1))
					ui.Button("×").Style(s.Width(22), s.Height(22), s.Padding(0), s.Radius(radiusControl),
						s.BorderWidth(0), s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
						s.FontSize(13), s.TextColor(colChromeMuted), ui.Animate(motionMicro)).FocusRing(false).Label("Close Commit").
						Tooltip("Close").OnClick(func() { a.closeCommitStat() })
				})
				ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
					ui.Show(func() bool {
						return a.gitState.commitStatLoading != nil && a.gitState.commitStatLoading.Get() &&
							a.gitState.commitStat.Get() == ""
					}, func() {
						loadingLine(locales.ScmCommitLoading())
					})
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
						ui.Show(func() bool { return parseCommitStat(a.gitState.commitStat.Get()).Body != "" }, func() {
							ui.Text(func() string {
								return parseCommitStat(a.gitState.commitStat.Get()).Body
							}).Style(s.FontSize(12), s.TextColor(colChromeText), s.Padding(4, 0))
						})
						ui.Text(func() string {
							return parseCommitStat(a.gitState.commitStat.Get()).Summary
						}).Style(s.FontSize(12), s.TextColor(colChromeMuted))
						ui.Show(func() bool { return len(a.gitState.commitFiles.Get()) > 0 }, func() {
							ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
								ui.Text(func() string {
									return fmt.Sprintf("Files (%d)", len(a.gitState.commitFiles.Get()))
								}).Style(s.FontWeight(s.Bold), s.FontSize(12), s.TextColor(colChromeText))
								ui.Box().Style(s.Grow(1))
								ui.Text(func() string {
									add, _ := commitNumstatTotals(a.getCommitNumstat())
									if add == 0 {
										return ""
									}
									return fmt.Sprintf("+%d", add)
								}).Style(s.FontSize(11), s.TextColor(colorAdded), s.NoShrink(true))
								ui.Text(func() string {
									_, del := commitNumstatTotals(a.getCommitNumstat())
									if del == 0 {
										return ""
									}
									return fmt.Sprintf("-%d", del)
								}).Style(s.FontSize(11), s.TextColor(colorDeleted), s.NoShrink(true))
							})
						})
						ui.List(func() []gitsvc.CommitFile {
							_ = a.gitState.commitStatLoading.Get()
							return a.gitState.commitFiles.Get()
						},
							func(f gitsvc.CommitFile) string {
								return a.gitState.commitStatHash + "\x00" + f.Path + "\x00" + string(f.Status)
							},
							func(f gitsvc.CommitFile, _ ui.ListRow) {
								letter, ink := commitFileChip(f)
								btn := ui.Button("").Style(s.Width(s.Fill), s.Height(22), s.Padding(0, 6), s.Radius(radiusControl),
									s.BorderWidth(0), s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
									s.Justify(s.Start), s.Cursor(s.CursorPointer), ui.Animate(motionMicro))
								btn.FocusRing(false).Label(f.Path).Tooltip(f.Path).
									OnClick(func() { a.openCommitDiff(a.gitState.commitStatHash, f.Path) })
								btn.Children(func() {
									ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
										ui.Text(letter).Style(s.Width(14), s.FontSize(11), s.FontWeight(s.Bold), s.TextAlign(s.Center), s.TextColor(ink), s.NoShrink(true))
										ui.Text(f.Path).Style(s.FontSize(12), s.TextColor(colChromeText), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
										ui.Text(func() string {
											if st, ok := a.getCommitNumstat()[f.Path]; ok && st.Additions > 0 {
												return fmt.Sprintf("+%d", st.Additions)
											}
											return ""
										}).Style(s.FontSize(11), s.TextColor(colorAdded), s.NoShrink(true))
										ui.Text(func() string {
											if st, ok := a.getCommitNumstat()[f.Path]; ok && st.Deletions > 0 {
												return fmt.Sprintf("-%d", st.Deletions)
											}
											return ""
										}).Style(s.FontSize(11), s.TextColor(colorDeleted), s.NoShrink(true))
									})
								})
							}).Style(s.Width(s.Fill)).RowHeight(a.listRowHeight(22))
					})
				})
			})
		})
	})
}
