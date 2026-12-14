package app

import (
	"errors"

	"vsgo/internal/bg"
	"vsgo/internal/buffers"
	"vsgo/internal/gitsvc"
	"vsgo/internal/locales"

	"github.com/egoist/mygo/ui/editor"
)

// conflictViewState is one loaded three-way view: read-only editor
// states per present stage, nil for a missing stage.
type conflictViewState struct {
	stages gitsvc.ConflictStages
	ours   *editor.State
	base   *editor.State
	theirs *editor.State
}

// openConflictDiff opens the read-only three-way conflict view of rel
// as a tab in the focused group. No doc is opened and nothing is
// written back; closing the tab discards the view.
func (a *App) openConflictDiff(rel string) {
	g := a.focusedGroupPeek()
	if g == nil {
		return
	}
	t := conflictGroupTab(rel)
	a.openTabInGroup(g, t)
	a.activateTabInGroup(g, t.ID)
	a.ensureConflictView(g, t)
}

// ensureConflictView fetches a conflict tab's stages once and stores
// the view on the owning group, mirroring ensureGroupDiff's guards.
func (a *App) ensureConflictView(g *editorGroup, t groupTab) {
	if g == nil || a.git == nil || t.Kind != tabConflictDiff {
		return
	}
	if g.Conflicts[t.ID] != nil || g.Loading[t.ID] {
		return
	}
	g.DiffGen[t.ID]++
	gen := g.DiffGen[t.ID]
	g.Loading[t.ID] = true
	git := a.git
	bundle := a.activeBundle
	ctx := a.gitCtx()
	bg.Go(func() {
		stages, err := git.ConflictStages(ctx, t.Rel)
		a.postRun(func() {
			if g.DiffGen[t.ID] != gen || !g.hasTab(t.ID) {
				return
			}
			delete(g.Loading, t.ID)
			if !a.bundleIsActive(bundle) {
				return
			}
			if err != nil {
				switch {
				case errors.Is(err, gitsvc.ErrBinaryFile):
					a.toastMsg(locales.ToastGitBinaryConflict(t.Rel))
				case errors.Is(err, gitsvc.ErrConflictTooLarge):
					a.toastMsg(locales.ToastGitThreeWayConflictError(err.Error()))
				default:
					a.toastMsg(locales.ToastGitConflictError(err.Error()))
				}
				g.removeTab(t.ID)
				a.groupTabsChanged()
				return
			}
			if !stages.Any() {
				a.toastMsg(locales.ToastGitNoConflictStages(t.Rel))
				g.removeTab(t.ID)
				a.groupTabsChanged()
				return
			}
			if g.Conflicts == nil {
				g.Conflicts = map[string]*conflictViewState{}
			}
			g.Conflicts[t.ID] = a.newConflictViewState(t.Rel, stages)
			g.bump()
			a.syncFocusedTabState()
		})
	})
}

func (a *App) newConflictViewState(rel string, stages gitsvc.ConflictStages) *conflictViewState {
	vs := &conflictViewState{stages: stages}
	vs.ours = a.conflictStageState(rel, "Ours", stages.Ours, stages.HasOurs)
	vs.base = a.conflictStageState(rel, "Base", stages.Base, stages.HasBase)
	vs.theirs = a.conflictStageState(rel, "Theirs", stages.Theirs, stages.HasTheirs)
	return vs
}

// conflictStageState builds a read-only, unwired editor state (no LSP,
// no save path) or nil when the stage is absent.
func (a *App) conflictStageState(rel, label string, data []byte, has bool) *editor.State {
	if !has {
		return nil
	}
	buf := editor.NewBuffer(string(data))
	buf.SetLanguage(buffers.SyntaxLanguageFor(rel))
	st := &editor.State{
		Buffer:   buf,
		ReadOnly: true,
		Label:    rel + " (" + label + ")",
	}
	st.Font.Size = float32(a.effectiveEditorFontSize())
	st.SoftWrap = a.effectiveSoftWrapOn()
	a.applyFontPrefsToState(st)
	return st
}
