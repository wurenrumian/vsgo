package app

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"vsgo/internal/gitsvc"
	"vsgo/internal/locales"
)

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
					statMemo := ui.NewMemo(func() commitInfo {
						return parseCommitStat(a.gitState.commitStat.Get())
					})
					type commitTotals struct{ add, del int }
					totalsMemo := ui.NewMemo(func() commitTotals {
						add, del := commitNumstatTotals(a.getCommitNumstat())
						return commitTotals{add: add, del: del}
					})
					ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
						ui.Text(func() string {
							return statMemo.Get().Subject
						}).Style(s.FontSize(14), s.FontWeight(s.Bold), s.TextColor(colChromeText))
						ui.Text(func() string {
							info := statMemo.Get()
							var parts []string
							for _, p := range []string{info.Short, info.Author, info.Date} {
								if p != "" {
									parts = append(parts, p)
								}
							}
							return strings.Join(parts, " · ")
						}).Style(s.FontSize(11), s.TextColor(colChromeMuted))
						ui.Show(func() bool { return statMemo.Get().Body != "" }, func() {
							ui.Text(func() string {
								return statMemo.Get().Body
							}).Style(s.FontSize(12), s.TextColor(colChromeText), s.Padding(4, 0))
						})
						ui.Text(func() string {
							return statMemo.Get().Summary
						}).Style(s.FontSize(12), s.TextColor(colChromeMuted))
						ui.Show(func() bool { return len(a.gitState.commitFiles.Get()) > 0 }, func() {
							ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
								ui.Text(func() string {
									return fmt.Sprintf("Files (%d)", len(a.gitState.commitFiles.Get()))
								}).Style(s.FontWeight(s.Bold), s.FontSize(12), s.TextColor(colChromeText))
								ui.Box().Style(s.Grow(1))
								ui.Text(func() string {
									add := totalsMemo.Get().add
									if add == 0 {
										return ""
									}
									return fmt.Sprintf("+%d", add)
								}).Style(s.FontSize(11), s.TextColor(colorAdded), s.NoShrink(true))
								ui.Text(func() string {
									del := totalsMemo.Get().del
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
