package app

import (
	"fmt"
	"path"
	"sort"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"vsgo/internal/gitsvc"
)

// gitView is the classic VS Code Source Control panel: branch row with
// fetch/pull/push, commit box, Staged / Changes / Untracked groups,
// actions for the selected file, and the COMMITS history.
func (a *App) gitView() {
	// Group predicates, memoized per status snapshot (batch34 W1):
	// one pass over st.Files fills all four groups and sorts each;
	// the result is cached by status pointer, so the Show
	// predicates, count texts and list heights that each call
	// these closures no longer re-scan/re-sort four times per
	// update. Every closure still reads status.Get() first, so
	// bindings keep their subscription. Ignored paths never reach
	// st.Files (gitsvc keeps them in st.Ignored).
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
				// conflicted file is never double-counted.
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

	ui.Column().Style(fill, s.Padding(8), s.Gap(8)).Children(func() {
		ui.Text("SOURCE CONTROL").Style(sectionHead)
		// Branch row: clickable name (branch panel) + ahead/behind. A
		// second row carries the sync actions, so a long branch name
		// truncates instead of pushing them off the sidebar.
		ui.Row().Style(s.Gap(4), s.Align(s.Center), s.Padding(0, 4)).Children(func() {
			ui.Icon(iconBranch).Style(s.Width(16), s.Height(16), s.TextColor(colChromeText))
			ui.Button(func() string {
				st := a.gitState.status.Get()
				if st == nil || st.NotRepo {
					return "Not a git repository"
				}
				return st.Branch
			}).Style(
				s.Grow(1), s.MinWidth(0), s.Height(22), s.Padding(0, 4), s.Radius(radiusControl), s.BorderWidth(0),
				s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
				s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(colChromeText),
				s.Justify(s.Start), s.SingleLine(true), s.Cursor(s.CursorPointer),
			).Tooltip("Switch branch…").
				Disabled(func() bool { return a.gitState.busy.Get() != "" }).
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
		ui.Row().Style(s.Gap(4), s.Align(s.Center), s.Padding(0, 4)).Children(func() {
			ui.Text(func() string {
				if b := a.gitState.busy.Get(); b != "" {
					return b + "…"
				}
				return ""
			}).Style(s.Grow(1), s.MinWidth(0), s.FontSize(11), s.TextColor(colChromeMuted), s.SingleLine(true))
			a.scmAction("Fetch", "Fetch from all remotes", a.gitFetch)
			a.scmAction("Pull", "Pull (fast-forward only) from the upstream", a.gitPull)
			a.scmAction("Push", "Push the current branch to its upstream", a.gitPush)
		})
		ui.Show(func() bool { return a.gitState.branchPanel.Get() }, func() { a.branchList() })
		// Commit box (classic position, under the branch). Multiline:
		// plain Enter starts a new line, Cmd/Ctrl+Enter (TextArea's
		// OnSubmit) commits, and the Commit button does the same.
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			msg := ui.TextArea(a.gitState.msg).Lines(2, 4)
			msg.Placeholder("Message for staged changes")
			msg.Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Radius(radiusControl), s.BorderWidth(0), s.Background(colInputBG))
			msg.OnSubmit(func() { a.gitCommitMessage() })
			ui.Button("Commit").Style(styleBoxButton, s.Height(26)).OnClick(func() { a.gitCommitMessage() })
		})
		// The change groups and history scroll together: with three
		// groups plus COMMITS a tall repository overflows the sidebar,
		// while the commit box and actions stay put.
		ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
				ui.Show(func() bool { return len(conflictsOf()) > 0 }, func() {
					ui.Text(func() string {
						return fmt.Sprintf("Merge Conflicts (%d)", len(conflictsOf()))
					}).Style(s.FontWeight(s.Bold), s.FontSize(13), s.TextColor(colorDeleted), s.Padding(4, 4, 0))
					a.gitChangeList(conflictsOf, "conflicts", 132)
				})
				ui.Show(func() bool { return len(stagedOf()) > 0 }, func() {
					ui.Row().Style(s.Gap(4), s.Align(s.Center), s.Padding(4, 4, 0)).Children(func() {
						ui.Text(func() string {
							return fmt.Sprintf("Staged Changes (%d)", len(stagedOf()))
						}).Style(s.FontWeight(s.Bold), s.FontSize(13), s.TextColor(colChromeText), s.Grow(1), s.MinWidth(0))
						a.scmRowAction("-", "Unstage All", func() { a.gitUnstageAll() })
					})
					a.gitChangeList(stagedOf, "staged", 132)
				})
				ui.Row().Style(s.Gap(4), s.Align(s.Center), s.Padding(4, 4, 0)).Children(func() {
					ui.Text(func() string {
						return fmt.Sprintf("Changes (%d)", len(changesOf()))
					}).Style(s.FontWeight(s.Bold), s.FontSize(13), s.TextColor(colChromeText), s.Grow(1), s.MinWidth(0))
					a.scmRowAction("+", "Stage All", func() { a.gitStageAll() })
				})
				a.gitChangeList(changesOf, "changes", 176)
				ui.Show(func() bool { return len(untrackedOf()) > 0 }, func() {
					ui.Text(func() string {
						return fmt.Sprintf("Untracked (%d)", len(untrackedOf()))
					}).Style(s.FontWeight(s.Bold), s.FontSize(13), s.TextColor(colChromeText), s.Padding(4, 4, 0))
					a.gitChangeList(untrackedOf, "untracked", 132)
				})
				ui.Show(func() bool {
					st := a.gitState.status.Get()
					return st != nil && !st.NotRepo && len(st.Files) == 0
				}, func() {
					ui.Text("No changes detected.").Style(mutedText, s.Padding(0, 4))
				})
				ui.Text("COMMITS").Style(s.FontSize(11), s.TextColor(colChromeMuted), s.Padding(8, 4, 2))
				a.gitCommitList()
				// Hunks of the selected file (unstaged only;
				// untracked and conflicted files never reach
				// here — see loadFileHunks). Inside the scroll
				// column (batch34 W1): a file with many hunks
				// scrolls with the groups instead of crushing
				// Staged/Changes/Commits to zero height.
				ui.Show(func() bool { return len(a.gitState.hunks.Get()) > 0 }, func() {
					ui.Column().Style(s.Gap(2), s.Padding(0, 4)).Children(func() {
						ui.Text(func() string {
							return fmt.Sprintf("Hunks (%d)", len(a.gitState.hunks.Get()))
						}).Style(s.FontWeight(s.Bold), s.FontSize(12), s.TextColor(colChromeText), s.Padding(2, 0, 0))
						ui.Dynamic(func() {
							for _, h := range a.gitState.hunks.Get() {
								h := h
								ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
									ui.Text(fmt.Sprintf("%s  -%d,%d → +%d,%d", truncRunes(h.Header, 26), h.OldStart, h.OldLines, h.NewStart, h.NewLines)).
										Style(s.FontSize(11), s.TextColor(colChromeMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
									a.scmAction("Stage Hunk", "Stage this hunk only", func() { a.gitStageHunk(h) })
									a.scmAction("Revert Hunk", "Discard this hunk from the worktree", func() { a.gitRevertHunk(h) })
								})
							}
						})
					})
				})
			})
		})
		// Selected-file extras. Stage/Unstage/Discard live on the
		// file rows themselves (gitChangeList row actions, the
		// VS Code shape — the action sits on the file it acts
		// on); Blame stays here next to the selection label.
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Text(func() string {
				if rel := a.gitState.sel.Get(); rel != "" {
					return rel
				}
				return "No file selected"
			}).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
			ui.Button("Blame").Style(styleBoxButton, s.Height(24)).
				Tooltip("Blame the selected file (committed version)").Disabled(func() bool { return a.gitState.sel.Get() == "" }).
				OnClick(func() { a.blameFile(a.gitState.sel.Peek()) })
		})
		ui.Text("Click files for diffs · commits for stats.").Style(mutedText)
	})
}

// blamePanel is the VS Code-style bottom panel for git blame: header
// with a close button over one "Ln n  author  date  summary" row per
// committed line. A dirty file gets the muted committed-version note
// first; a failed fetch shows its error text as a row.
func (a *App) blamePanel() {
	ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.Background(colSidebarBG),
		s.Radius(radiusCard), s.Overflow(s.Clip)).Children(func() {
		ui.Row().Style(s.Height(28), s.Padding(0, 4, 0, 12), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text("BLAME").Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(colChromeText))
			ui.Text(func() string { return a.gitState.blameRel.Get() }).Style(s.FontSize(11), s.TextColor(colChromeMuted), s.SingleLine(true))
			ui.Box().Style(s.Grow(1))
			ui.Button("×").Style(s.Width(22), s.Height(22), s.Padding(0), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
				s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
				s.FontSize(13), s.TextColor(colChromeMuted)).FocusRing(false).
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
			ui.Text("No blame information").Style(mutedText, s.Padding(6, 12))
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
			RowHeight(22).
			RowLabel(func(bl gitsvc.BlameLine) string {
				return fmt.Sprintf("Ln %d  %s  %s  %s", bl.Line, bl.Author, bl.Time.Format("2006-01-02"), bl.Summary)
			}).OnActivate(func(bl gitsvc.BlameLine) { a.jumpToBlame(bl) })
	})
}

// scmAction is a compact flat button in the SCM branch row; while a
// git operation runs every one of them is disabled.
func (a *App) scmAction(label, tip string, onClick func()) {
	ui.Button(label).Style(
		s.Height(20), s.Padding(0, 5), s.Radius(radiusControl), s.BorderWidth(0),
		s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
		s.FontSize(11), s.TextColor(colChromeMuted), s.Cursor(s.CursorPointer),
	).Tooltip(tip).
		Disabled(func() bool { return a.gitState.busy.Get() != "" }).
		OnClick(onClick)
}

// scmRowAction is a compact per-row SCM button (+ stage, -
// unstage, discard): the verb sits on the file it acts on, with
// the full sentence as label/tooltip (assistive tech and tests
// find it by words, not glyph). Disabled while a git operation
// runs, like scmAction.
func (a *App) scmRowAction(glyph, tip string, onClick func()) {
	ui.Button(glyph).Style(
		s.Width(20), s.Height(18), s.Padding(0), s.Radius(radiusControl), s.BorderWidth(0),
		s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
		s.FontSize(12), s.TextColor(colChromeMuted), s.Cursor(s.CursorPointer), s.NoShrink(true),
	).Label(tip).Tooltip(tip).FocusRing(false).
		Disabled(func() bool { return a.gitState.busy.Get() != "" }).
		OnClick(onClick)
}

// gitChangeList is one SCM group list (group: staged, changes,
// untracked or conflicts). Rows lead with the status letter badge
// (see statusBadge for the gitsvc code mapping), then the
// basename in its git color and the directory muted, so a long
// path can never push the filename out of view; the tooltip has
// the full path. Rows also carry their own actions (stage /
// unstage / discard by group; conflicts get none — they resolve
// in the editor).
func (a *App) gitChangeList(items func() []string, group string, cap int) {
	staged := group == "staged"
	list := ui.List(items,
		func(rel string) string { return rel },
		func(rel string, r ui.ListRow) {
			a.armRowReclick(r.Element(), func() string { return rel }, func() bool { return a.gitState.sel.Peek() == rel }, func() {
				a.loadFileHunks(rel)
				a.openDiff(rel)
			})
			// Height(22) matches RowHeight below: without it the
			// row content is top-aligned in its 22px slot and the
			// texts sit (22-textH)/2 above center (T-0076).
			row := ui.Row().Style(s.Width(s.Fill), s.Height(22), s.Gap(6), s.Padding(0, 8), s.Align(s.Center))
			row.Tooltip(rel)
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
				ui.Text(path.Base(rel)).Style(s.FontSize(13), s.SingleLine(true), s.NoShrink(true),
					s.TextColor(colChromeText))
				ui.Text(func() string {
					d := path.Dir(rel)
					if d == "." || d == "/" {
						return ""
					}
					return d
				}).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true),
					s.Grow(1), s.MinWidth(0))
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
		s.Height(func() float32 { return listHeight(len(items()), 22, cap) })).
		Select(a.gitState.sel).
		SelectionColor(colSelection).
		RowHeight(22).
		RowLabel(func(rel string) string { return rel }).
		OnActivate(func(rel string) { a.openDiff(rel) })
}

// gitCommitList is the COMMITS section: short hash, subject, date.
func (a *App) gitCommitList() {
	ui.List(func() []gitsvc.LogCommit { return a.gitState.commits.Get() },
		func(c gitsvc.LogCommit) string { return c.Hash },
		func(c gitsvc.LogCommit, r ui.ListRow) {
			a.armRowReclick(r.Element(), nil, func() bool { return a.gitState.commitSel.Peek() == c.Hash }, func() { a.showCommitStat(c.Hash) })
			// Height(24) matches RowHeight below: without it the
			// row content is top-aligned in its 24px slot and the
			// hash/subject sit (24-textH)/2 above center (T-0076,
			// user screenshot). Align(Center) already centers the
			// texts inside the row; the explicit height makes the
			// row itself fill the slot.
			row := ui.Row().Style(s.Width(s.Fill), s.Height(24), s.Gap(6), s.Padding(0, 8), s.Align(s.Center))
			row.Tooltip(c.Short + " · " + c.Author + " · " + c.Date + " · " + c.Subject)
			row.Children(func() {
				ui.Text(c.Short).Style(s.FontSize(11), s.TextColor(colChromeMuted), s.NoShrink(true))
				// No date column: same-day dates were pure noise
				// crowding the subject out of a narrow sidebar;
				// the tooltip carries short · author · date.
				ui.Text(c.Subject).Style(s.FontSize(12), s.TextColor(colChromeText), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
			})
		}).Style(s.Width(s.Fill), s.Cursor(s.CursorPointer),
		// All 20 history rows are listed; the panel's scroll view
		// moves them (only the change groups cap their own height).
		s.Height(func() float32 { return listHeight(len(a.gitState.commits.Get()), 24, 600) })).
		Select(a.gitState.commitSel).
		SelectionColor(colSelection).
		RowHeight(24).
		RowLabel(func(c gitsvc.LogCommit) string { return c.Short + " " + c.Subject }).
		OnActivate(func(c gitsvc.LogCommit) { a.showCommitStat(c.Hash) })
}

// branchList is the inline branch panel under the SCM branch row:
// local branches first (as git prints them), remote-tracking refs
// muted and labelled, the current one marked.
func (a *App) branchList() {
	ui.Column().Style(s.Width(s.Fill), s.Padding(4), s.Gap(1),
		s.Background(colInputBG), s.Radius(radiusControl)).Children(func() {
		ui.List(func() []gitsvc.Branch { return a.gitState.branches.Get() },
			func(b gitsvc.Branch) string { return b.Name },
			func(b gitsvc.Branch, r ui.ListRow) {
				a.armRowReclick(r.Element(), nil, func() bool { return a.gitState.branchSel.Peek() == b.Name }, func() { a.selectBranch(b) })
				ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Padding(0, 8), s.Align(s.Center)).Children(func() {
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
			s.Height(func() float32 { return listHeight(len(a.gitState.branches.Get()), 22, 176) })).
			Select(a.gitState.branchSel).
			RowHeight(22).
			RowLabel(func(b gitsvc.Branch) string { return b.Name }).
			OnActivate(func(b gitsvc.Branch) { a.selectBranch(b) })
		ui.Show(func() bool { return len(a.gitState.branches.Get()) == 0 }, func() {
			ui.Text("No branches (not a git repository?)").Style(s.FontSize(12), s.TextColor(colChromeMuted), s.Padding(0, 4))
		})
	})
}

// selectBranch checks out a local branch; a remote-tracking ref is
// only switched to through its same-named local branch (checking out
// "origin/main" directly would detach HEAD, which is not what a click
// in this list means).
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
	a.toastMsg("Remote branch " + b.Name + " has no local branch; create one first.")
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
// (FileStatus): M modified, A added, D deleted, R renamed, C copied,
// T typechange (shown as M). Untracked is 'U' (gitsvc's '?', VS Code's
// letter) and a merge conflict is '!' (VS Code's marker). staged
// selects the index side (Staged Changes rows); worktree rows fall
// back to the index letter when the worktree side is clean, so a
// staged-only add still shows A in the tree.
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
// plain > keeps the highest tier seen for a directory.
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
// file in st to its highest-priority tier, once per snapshot. This
// replaces the per-row full-map scans dirDirty/gitColor used to do
// for every Explorer folder row.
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
// directory (gitsvc lists whole ignored directories without the
// trailing slash).
func (a *App) ignoredAt(rel string) bool {
	st := a.gitState.status.Get()
	if st == nil || len(st.Ignored) == 0 {
		return false
	}
	// Ancestor-chain lookup (exact path or an ignored directory above
	// it), O(depth): a big ignored tree must not make every tree row
	// scan the whole blacklist.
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
		// Directory rows: dirty when anything beneath them changed
		// (the dirtyDirs index — O(1), no per-row scan). The color
		// stays colorModified for any dirty directory, matching the
		// pre-index behavior for every tier.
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
