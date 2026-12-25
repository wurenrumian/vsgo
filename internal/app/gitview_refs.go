package app

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"vsgo/internal/gitsvc"
	"vsgo/internal/locales"
)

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
