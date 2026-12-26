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
							ui.List(a.gitState.hunks,
								func(h gitsvc.Hunk) string {
									return fmt.Sprintf("%d:%d:%d:%d", h.OldStart, h.OldLines, h.NewStart, h.NewLines)
								},
								func(h gitsvc.Hunk, _ ui.ListRow) {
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
								}).Style(s.Width(s.Fill), s.Height(func() float32 {
								return min(float32(len(a.gitState.hunks.Get()))*24+4, 168)
							})).RowHeight(24)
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
