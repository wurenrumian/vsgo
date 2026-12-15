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

// gitView is the classic VS Code Source Control panel: branch row,
// commit box with a fetch/pull/push footer, then Staged / Changes /
// Untracked groups,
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
				// Priority: conflict > staged/worktree — a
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

	ui.Column().Style(fill, s.Padding(8), s.Gap(8)).Role(ui.RoleRegion).Label("Source Control").Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(4), s.Padding(8, 12, 4)).Children(func() {
			ui.Text(locales.PanelSourceControl()).Style(s.FontSize(11), s.TextColor(colChromeMuted), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
			a.scmIconAction(iconRefresh, locales.ScmRefreshGitStatus(), func() { a.refreshGit() })
		})
		a.sidebarOfflineBanner()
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
				s.Justify(s.Start), s.SingleLine(true), s.Cursor(s.CursorPointer),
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
		ui.Column().Style(s.Width(s.Fill), s.Gap(6), s.Padding(8), s.Radius(radiusCard), s.Background(colInputBG)).Children(func() {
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
		ui.Row().Style(s.Gap(4), s.Align(s.Center), s.Width(s.Fill), s.Padding(0, 4)).Children(func() {
			ui.Text(func() string {
				if b := a.gitState.busy.Get(); b != "" {
					return b + "…"
				}
				return ""
			}).Style(s.Grow(1), s.MinWidth(0), s.FontSize(11), s.TextColor(colChromeMuted), s.SingleLine(true))
			a.scmActionHeight(locales.ScmFetch(), a.gitFetch, 26)
			a.scmActionHeight(locales.ScmPull(), a.gitPull, 26)
			a.scmActionHeight(locales.ScmPush(), a.gitPush, 26)
		})
		// The change groups and history scroll together: with three
		ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
				ui.Show(func() bool {
					st := a.gitState.status.Get()
					return a.gitState.loading != nil && a.gitState.loading.Get() && (st == nil || st.NotRepo)
				}, func() { loadingPane("Loading git status…") })
				ui.Show(func() bool {
					st := a.gitState.status.Get()
					return !(a.gitState.loading != nil && a.gitState.loading.Get()) && (st == nil || st.NotRepo)
				}, func() { emptyPane(locales.PanelNotGitRepo()) })
				ui.Show(func() bool { return len(conflictsOf()) > 0 }, func() {
					a.scmGroupHeader(func() string {
						return locales.ScmMergeConflicts(strconv.Itoa(len(conflictsOf())))
					}, colorDeleted, "", "", nil)
					a.gitChangeList(conflictsOf, "conflicts", 132)
				})
				ui.Show(func() bool { return len(stagedOf()) > 0 }, func() {
					a.scmGroupHeader(func() string {
						return locales.ScmStagedChanges(strconv.Itoa(len(stagedOf())))
					}, colChromeText, "-", locales.ScmUnstageAll(), func() { a.gitUnstageAll() })
					a.gitChangeList(stagedOf, "staged", 132)
				})
				a.scmGroupHeader(func() string {
					return locales.ScmChanges(strconv.Itoa(len(changesOf())))
				}, colChromeText, "+", locales.ScmStageAll(), func() { a.gitStageAll() })
				a.gitChangeList(changesOf, "changes", 176)
				ui.Show(func() bool { return len(untrackedOf()) > 0 }, func() {
					a.scmGroupHeader(func() string {
						return locales.ScmUntracked(strconv.Itoa(len(untrackedOf())))
					}, colChromeText, "+", locales.ScmStageAll(), func() { a.gitStageAll() })
					a.gitChangeList(untrackedOf, "untracked", 132)
				})
				ui.Show(func() bool {
					st := a.gitState.status.Get()
					return st != nil && !st.NotRepo && len(st.Files) == 0
				}, func() {
					emptyPane(locales.PanelNoChanges())
				})
				ui.Text(locales.PanelCommits()).Style(s.FontSize(11), s.TextColor(colChromeMuted), s.Padding(8, 4, 2))
				a.gitCommitList()
				ui.Show(func() bool { return len(a.submoduleItems()) > 0 }, func() {
					ui.Text(func() string {
						return fmt.Sprintf("SUBMODULES (%d)", len(a.submoduleItems()))
					}).Style(s.FontSize(11), s.TextColor(colChromeMuted), s.Padding(8, 4, 2))
					a.gitSubmoduleList()
				})
				ui.Show(func() bool { return len(a.worktreeItems()) > 0 }, func() {
					ui.Text(func() string {
						return fmt.Sprintf("WORKTREES (%d)", len(a.worktreeItems()))
					}).Style(s.FontSize(11), s.TextColor(colChromeMuted), s.Padding(8, 4, 2))
					a.gitWorktreeList()
				})
				// Hunks of the selected file (unstaged only;
				// untracked and conflicted files never reach
				ui.Show(func() bool { return len(a.gitState.hunks.Get()) > 0 }, func() {
					ui.Column().Style(s.Gap(2), s.Padding(0, 4)).Children(func() {
						ui.Text(func() string {
							return fmt.Sprintf("Hunks (%d)", len(a.gitState.hunks.Get()))
						}).Style(s.FontWeight(s.Bold), s.FontSize(12), s.TextColor(colChromeText), s.Padding(2, 0, 0))
						ui.Dynamic(func() {
							for _, h := range a.gitState.hunks.Get() {
								h := h
								ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
									ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Padding(2, 4), s.Radius(radiusControl),
										s.Cursor(s.CursorPointer), s.Hover(s.Background(colChromeHover))).
										Tooltip("Jump to hunk in diff").
										OnClick(func() { a.openDiffAtLine(a.gitState.sel.Peek(), h.NewStart) }).
										Children(func() {
											ui.Text(fmt.Sprintf("%s  -%d,%d → +%d,%d", truncRunes(h.Header, 26), h.OldStart, h.OldLines, h.NewStart, h.NewLines)).
												Style(s.FontSize(11), s.TextColor(colChromeMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
										})
									a.scmAction("Stage Hunk", func() { a.gitStageHunk(h) })
									a.scmAction("Revert Hunk", func() { a.gitRevertHunk(h) })
								})
							}
						})
					})
				})
			})
		})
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
}

// blamePanel is the VS Code-style bottom panel for git blame: header
func (a *App) blamePanel() {
	ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.Background(colSidebarBG),
		s.Radius(radiusCard), s.Overflow(s.Clip)).Role(ui.RoleRegion).Label("Blame").Children(func() {
		ui.Row().Style(s.Height(28), s.Padding(0, 4, 0, 12), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text(locales.PanelBlame()).Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(colChromeText))
			ui.Text(func() string { return a.gitState.blameRel.Get() }).Style(s.FontSize(11), s.TextColor(colChromeMuted), s.SingleLine(true))
			ui.Box().Style(s.Grow(1))
			ui.Button("×").Style(s.Width(22), s.Height(22), s.Padding(0), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
				s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
				s.FontSize(13), s.TextColor(colChromeMuted)).FocusRing(false).Label("Close Blame").
				Tooltip("Close Blame").
				OnClick(func() { a.closeBlamePanel() })
		})
		ui.Show(func() bool { return a.gitState.blameDirty.Get() }, func() {
			ui.Text("Blame based on committed version").Style(mutedText, s.Padding(6, 12, 0))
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
					ui.Text(fmt.Sprintf("Ln %d", bl.Line)).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true))
					ui.Text(bl.Author).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true))
					ui.Text(bl.Time.Format("2006-01-02")).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true))
					ui.Text(bl.Summary).Style(s.FontSize(13), s.TextColor(colChromeText), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
				})
			})
		list.Style(s.Grow(1), s.Width(s.Fill), s.Cursor(s.CursorPointer)).
			Select(a.gitState.blameSel).
			SelectionColor(colSelection).
			RowHeight(a.listRowHeight(22)).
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
		s.FontSize(11), s.TextColor(colChromeMuted), s.Cursor(s.CursorPointer), s.NoShrink(true),
	).Disabled(func() bool { return a.gitState.busy.Get() != "" }).
		OnClick(onClick)
}

// scmRowAction is a compact per-row SCM button (+ stage, -
// unstage, discard): the verb sits on the file it acts on, with
func (a *App) scmRowAction(glyph, tip string, onClick func()) {
	ui.Button(glyph).Style(
		s.Width(20), s.Height(18), s.Padding(0), s.Radius(radiusControl), s.BorderWidth(0),
		s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
		s.FontSize(12), s.TextColor(colChromeMuted), s.Cursor(s.CursorPointer), s.NoShrink(true),
	).Label(tip).Tooltip(tip).FocusRing(false).
		Disabled(func() bool { return a.gitState.busy.Get() != "" }).
		OnClick(onClick)
}

// scmIconAction is one flat icon-only SCM header button.
func (a *App) scmIconAction(icon *ui.SVG, tip string, onClick func()) {
	el := ui.Button("").Style(
		s.Width(22), s.Height(22), s.Padding(0), s.Radius(radiusControl), s.BorderWidth(0),
		s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
		s.Cursor(s.CursorPointer), s.Justify(s.Center), s.Align(s.Center), s.NoShrink(true),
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
			// Height(22) matches RowHeight below: without it the
			row := ui.Row().Style(s.Width(s.Fill), s.Height(a.listRowHeight(22)), s.Gap(6), s.Padding(0, 8), s.Align(s.Center))
			row.ContextMenu(func(m *ui.Menu) {
				m.Item("Open File").OnClick(func() { a.openRel(rel, nil, false) })
				if staged {
					m.Item("Open Staged Diff").OnClick(func() { a.openStagedDiff(rel) })
					m.Item("Open Working Diff").OnClick(func() { a.openDiff(rel) })
				} else {
					m.Item("Open Diff").OnClick(func() { a.openDiff(rel) })
				}
				if group == "conflicts" {
					m.Item("Show 3-Way Conflict").OnClick(func() { a.openConflictDiff(rel) })
				}
				m.Separator()
				m.Item("Copy Relative Path").OnClick(func() { a.copyText(rel) })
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
		RowLabel(func(rel string) string { return rel }).
		OnActivate(func(rel string) {
			if staged {
				a.openStagedDiff(rel)
			} else {
				a.openDiff(rel)
			}
		})
}

// gitCommitList is the COMMITS section: lane graph, short hash, subject.
func (a *App) gitCommitList() {
	// Dynamic: the graph rows are derived from the log, so the whole
	// section rebuilds when the log signal changes.
	ui.Dynamic(func() {
		commits := a.gitState.commits.Get()
		graph := gitGraphRows(commits)
		lanes := 1
		for _, g := range graph {
			if g.Lanes > lanes {
				lanes = g.Lanes
			}
		}
		if lanes > 6 {
			lanes = 6
		}
		ui.List(func() []gitsvc.LogCommit { return commits },
			func(c gitsvc.LogCommit) string { return c.Hash },
			func(c gitsvc.LogCommit, r ui.ListRow) {
				a.armRowReclick(r.Element(), nil, func() bool { return a.gitState.commitSel.Peek() == c.Hash }, func() { a.showCommitStat(c.Hash) })
				// Height(24) matches RowHeight below: without it the
				row := ui.Row().Style(s.Width(s.Fill), s.Height(a.listRowHeight(24)), s.Gap(6), s.Padding(0, 8), s.Align(s.Center))
				if r.Index() == 0 {
					row.ContextMenu(func(m *ui.Menu) {
						m.Item("Undo Last Commit (Soft)…").OnClick(func() { a.gitUndoLastCommit() })
					})
				}
				row.Children(func() {
					if i := r.Index(); i >= 0 && i < len(graph) {
						gitGraphCell(graph[i], lanes)
					}
					ui.Text(c.Short).Style(s.FontSize(11), s.TextColor(colChromeMuted), s.NoShrink(true))
					ui.Text(c.Subject).Style(s.FontSize(12), s.TextColor(colChromeText), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
				})
			}).Style(s.Width(s.Fill), s.Cursor(s.CursorPointer),
			s.Height(listHeight(len(commits), int(a.listRowHeight(24)), 600))).
			Select(a.gitState.commitSel).
			SelectionColor(colSelection).
			RowHeight(a.listRowHeight(24)).
			RowLabel(func(c gitsvc.LogCommit) string { return c.Short + " " + c.Subject }).
			OnActivate(func(c gitsvc.LogCommit) { a.showCommitStat(c.Hash) })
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
				m.Item("Update Submodule").OnClick(func() { a.gitUpdateSubmodule(sm.Path) })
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
				a.scmRowAction("↻", "Update Submodule "+sm.Path, func() { a.gitUpdateSubmodule(sm.Path) })
			})
		}).Style(s.Width(s.Fill), s.Cursor(s.CursorPointer),
		s.Height(func() float32 { return listHeight(len(a.submoduleItems()), int(a.listRowHeight(22)), 132) })).
		Select(a.gitState.submoduleSel).
		SelectionColor(colSelection).
		RowHeight(a.listRowHeight(22)).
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
		return "(bare)"
	}
	return "(detached)"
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
				m.Item("Copy Path").OnClick(func() { a.copyText(wt.Path) })
				if !wt.Main {
					m.Item("Remove Worktree…").OnClick(func() { a.gitRemoveWorktree(wt) })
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
					ui.Text("locked").Style(s.FontSize(10), s.TextColor(colChromeMuted), s.NoShrink(true))
				}
			})
		}).Style(s.Width(s.Fill), s.Cursor(s.CursorPointer),
		s.Height(func() float32 { return listHeight(len(a.worktreeItems()), int(a.listRowHeight(22)), 132) })).
		Select(a.gitState.worktreeSel).
		SelectionColor(colSelection).
		RowHeight(a.listRowHeight(22)).
		RowLabel(func(wt gitsvc.Worktree) string { return worktreeLabel(wt) + " " + wt.Path }).
		OnActivate(func(wt gitsvc.Worktree) { a.copyText(wt.Path) })
}

// branchList is the inline branch panel under the SCM branch row:
// local branches first (as git prints them), remote-tracking refs
func (a *App) branchList() {
	ui.Column().Style(s.Width(s.Fill), s.Padding(4), s.Gap(1),
		s.Background(colInputBG), s.Radius(radiusControl)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Center), s.Padding(0, 4)).Children(func() {
			ui.Text("Branches").Style(s.FontSize(11), s.TextColor(colChromeMuted), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
			a.scmAction(locales.ScmNewBranch(), func() { a.newBranch("") })
		})
		ui.List(func() []gitsvc.Branch { return a.gitState.branches.Get() },
			func(b gitsvc.Branch) string { return b.Name },
			func(b gitsvc.Branch, r ui.ListRow) {
				a.armRowReclick(r.Element(), nil, func() bool { return a.gitState.branchSel.Peek() == b.Name }, func() { a.selectBranch(b) })
				row := ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Padding(0, 8), s.Align(s.Center))
				row.ContextMenu(func(m *ui.Menu) {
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
						ui.Text("current").Style(s.FontSize(10), s.TextColor(colorAdded), s.NoShrink(true))
					} else if b.Remote {
						ui.Text("remote").Style(s.FontSize(10), s.TextColor(colChromeMuted), s.NoShrink(true))
					}
				})
			}).Style(s.Width(s.Fill), s.Cursor(s.CursorPointer),
			s.Height(func() float32 { return listHeight(len(a.gitState.branches.Get()), int(a.listRowHeight(22)), 176) })).
			Select(a.gitState.branchSel).
			RowHeight(a.listRowHeight(22)).
			RowLabel(func(b gitsvc.Branch) string { return b.Name }).
			OnActivate(func(b gitsvc.Branch) { a.selectBranch(b) })
		ui.Show(func() bool { return len(a.gitState.branches.Get()) == 0 }, func() {
			ui.Text("No branches (not a git repository?)").Style(s.FontSize(12), s.TextColor(colChromeMuted), s.Padding(0, 4))
		})
	})
}

// selectBranch checks out a local branch; a remote-tracking ref is
// only switched to through its same-named local branch (checking out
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

// listHeight sizes a list to its rows up to cap (22px rows, +2 breathing
// room), so a short group does not leave a tall empty box behind.
func listHeight(n, row, cap int) float32 {
	if n <= 0 {
		return 0
	}
	h := float32(n*row + 2)
	if h > float32(cap) {
		h = float32(cap)
	}
	return h
}

// truncRunes cuts s to n runes with an ellipsis tail.
func truncRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// fileStatus reads a path's SCM status (reactive when called inside a
// binding).
func (a *App) fileStatus(rel string) gitsvc.FileStatus {
	st := a.gitState.status.Get()
	if st == nil || st.NotRepo {
		return gitsvc.FileStatus{}
	}
	return st.Files[rel]
}

// statusBadge maps a gitsvc status to the one-letter SCM/tree badge and
// its semantic color. The mapping follows porcelain v2's XY codes
func statusBadge(f gitsvc.FileStatus, staged bool) (string, s.Color) {
	if f.Conflict {
		a, b := f.Staged, f.Worktree
		if a >= 'A' && a <= 'Z' && b >= 'A' && b <= 'Z' {
			return string([]byte{a, b}), colorDeleted
		}
		return "!", colorDeleted
	}
	if f.Untracked {
		return "U", colorUntrack
	}
	code := f.Worktree
	if staged {
		code = f.Staged
	} else if code == ' ' || code == '.' || code == 0 {
		code = f.Staged
	}
	switch code {
	case 'M', 'T':
		return "M", colorModified
	case 'A':
		return "A", colorAdded
	case 'D':
		return "D", colorDeleted
	case 'R':
		return "R", colorRenamed
	case 'C':
		return "C", colorRenamed
	case '?':
		return "U", colorUntrack
	}
	return "", s.Palette.Text
}

// gitFileBadge is the tree's single-letter badge for a file.
func (a *App) gitFileBadge(rel string) string {
	letter, _ := statusBadge(a.fileStatus(rel), false)
	return letter
}

func (a *App) gitFileBadgeColor(rel string) s.Color {
	_, ink := statusBadge(a.fileStatus(rel), false)
	return ink
}

// Dirty-directory badge priorities for buildDirtyDirs: conflict
// beats modified beats added/untracked. The byte is the tier, so a
const (
	dirtyAdded    byte = 1
	dirtyModified byte = 2
	dirtyConflict byte = 3
)

// dirtyRank tiers one dirty file for buildDirtyDirs.
func dirtyRank(f gitsvc.FileStatus) byte {
	switch {
	case f.Conflict:
		return dirtyConflict
	case f.Untracked:
		return dirtyAdded
	case f.Worktree != ' ' && f.Worktree != '.' && f.Worktree != 0:
		return dirtyModified
	case f.Staged == 'M' || f.Staged == 'T' || f.Staged == 'D' || f.Staged == 'R' || f.Staged == 'C':
		return dirtyModified
	default:
		return dirtyAdded
	}
}

// buildDirtyDirs indexes every ancestor directory of every dirty
func buildDirtyDirs(st *gitsvc.Status) map[string]byte {
	dirs := map[string]byte{}
	if st == nil {
		return dirs
	}
	for p, f := range st.Files {
		if !f.Dirty() {
			continue
		}
		rank := dirtyRank(f)
		for d := path.Dir(p); d != "." && d != "/" && d != ""; d = path.Dir(d) {
			if dirs[d] < rank {
				dirs[d] = rank
			}
		}
	}
	return dirs
}

// dirtyDirsFor returns the index for st, rebuilding it only when the
// status snapshot pointer changes (cached on gitState).
func (a *App) dirtyDirsFor(st *gitsvc.Status) map[string]byte {
	if a.gitState.dirtySt == st && a.gitState.dirtyDirs != nil {
		return a.gitState.dirtyDirs
	}
	dirs := buildDirtyDirs(st)
	a.gitState.dirtySt = st
	a.gitState.dirtyDirs = dirs
	return dirs
}

// dirDirty reports whether any changed file lives beneath rel.
func (a *App) dirDirty(rel string) bool {
	st := a.gitState.status.Get()
	if st == nil || st.NotRepo {
		return false
	}
	_, ok := a.dirtyDirsFor(st)[rel]
	return ok
}

// ignoredAt reports whether rel is ignored, or lives under an ignored
func (a *App) ignoredAt(rel string) bool {
	st := a.gitState.status.Get()
	if st == nil || len(st.Ignored) == 0 {
		return false
	}
	// Ancestor-chain lookup (exact path or an ignored directory above
	// it), O(depth): a big ignored tree must not make every tree row
	for p := rel; ; {
		if st.Ignored[p] {
			return true
		}
		i := strings.LastIndexByte(p, '/')
		if i < 0 {
			return false
		}
		p = p[:i]
	}
}

// gitChangeCount is the SCM badge's source: every dirty file (the same
// count the status bar shows).
func gitChangeCount(st *gitsvc.Status) int {
	if st == nil || st.NotRepo {
		return 0
	}
	n := 0
	for _, f := range st.Files {
		if f.Dirty() {
			n++
		}
	}
	return n
}

func badgeCount(n int) string {
	if n > 99 {
		return "99+"
	}
	return fmt.Sprintf("%d", n)
}

// gitColor maps a rel path's git status to a label color.
func (a *App) gitColor(rel string) s.Color {
	st := a.gitState.status.Get()
	if st == nil || st.NotRepo {
		return s.Palette.Text
	}
	fs, ok := st.Files[rel]
	if !ok {
		if _, dirty := a.dirtyDirsFor(st)[rel]; dirty {
			return colorModified
		}
		return s.Palette.Text
	}
	switch {
	case fs.Untracked:
		return colorUntrack
	case fs.Conflict:
		return s.RGB(0xc0, 0x39, 0x2b)
	case fs.Worktree == 'M' || fs.Worktree == 'A' || fs.Worktree == 'D':
		return colorModified
	case fs.Staged != ' ' && fs.Staged != '.':
		return colorAdded
	}
	return s.Palette.Text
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
