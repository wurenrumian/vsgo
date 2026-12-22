package app

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/locales"
)

// groupConflictView draws one three-way conflict tab: read-only Ours /
// Base / Theirs panes side by side, each scrolling on its own.
func (a *App) groupConflictView(g *editorGroup, t groupTab) {
	vs := g.Conflicts[t.ID]
	ui.Column().Style(editorPane, a.editorPaneFocus(g)).Children(func() {
		ui.Row().Style(s.Padding(2, 8), s.Height(32), s.Align(s.Center), s.Gap(8), s.Background(colEditorBG), ui.Animate(motionTheme)).Children(func() {
			flatButton(locales.BackToEditor(), func() {
				if ft, ok := g.fileTab(t.Rel); ok {
					a.activateTabInGroup(g, ft.ID)
					return
				}
				a.closeTabInGroup(g, t.ID)
			})
			ui.Text(locales.ConflictTabTitle(a.docNameForTab(t.Rel))).Style(mutedText)
		})
		if vs == nil {
			a.ensureConflictView(g, t)
		}
		ui.DynamicOn(func() bool {
			_ = g.Ver.Get()
			return g.Conflicts[t.ID] != nil
		}, func(ready bool) {
			if !ready {
				a.ensureConflictView(g, t)
				ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), stylePanelFadeMotion).Children(func() {
					loadingLine(locales.ConflictLoading())
				})
				return
			}
			cur := g.Conflicts[t.ID]
			if cur == nil {
				return
			}
			ui.Row().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.Gap(0), stylePanelFadeMotion).Children(func() {
				a.conflictPane(locales.ConflictPaneOurs(), cur.ours, locales.ConflictMissingOurs())
				a.conflictPane(locales.ConflictPaneBase(), cur.base, locales.ConflictMissingBase())
				a.conflictPane(locales.ConflictPaneTheirs(), cur.theirs, locales.ConflictMissingTheirs())
			})
		})
	})
}

func (a *App) conflictPane(title string, st *editor.State, missing string) {
	ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0)).Children(func() {
		ui.Text(title).Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(colChromeText),
			s.Background(colSidebarBG), ui.Animate(motionTheme), s.Padding(4, 8), s.Width(s.Fill), s.SingleLine(true))
		if st == nil {
			ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Padding(12, 8)).Children(func() {
				ui.Text(missing).Style(mutedText)
			})
			return
		}
		label := title
		el := editor.View(st).Style(s.Grow(1), s.Width(s.Fill), s.MinWidth(0), s.Cursor(s.CursorPointer))
		el.Label(label)
	})
}
