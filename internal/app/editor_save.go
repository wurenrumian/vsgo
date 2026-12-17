package app

import (
	"context"
	"sync/atomic"
	"time"

	"vsgo/internal/bg"
	"vsgo/internal/buffers"
	"vsgo/internal/locales"
	"vsgo/internal/lsp"
)

// SaveActive writes the active doc.
func (a *App) SaveActive() {
	d := a.activeDoc()
	if d == nil {
		return
	}
	a.saveDoc(d)
}

// saveStepTimeout bounds one save-chain step (forced sync +
// request + apply handoff). A var so tests can shrink it
var saveStepTimeout = 5 * time.Second

// saveChainStep is one save-chain action: a display name for
// failure toasts and the code-action kind ("" means format).
type saveChainStep struct {
	name string
	kind string
}

// saveDoc saves d through the guarded entry: a dirty doc whose
func (a *App) saveDoc(d *buffers.Doc) bool {
	return a.saveDocMode(d, false)
}

// saveDocMode is saveDoc with the guard optionally forced off:
// the Overwrite resolution and the Save-As-to-same-name landing
func (a *App) saveDocMode(d *buffers.Doc, force bool) bool {
	if d.External() {
		a.toastMsg(locales.ToastExternalFileReadonly())
		return false
	}
	if d.Untitled() {
		a.saveAsFor(d)
		return false
	}
	if d.IsImage || d.IsBinary {
		a.toastMsg(locales.ToastBinaryReadonlyPreview())
		return false
	}
	if d.Truncated {
		a.toastMsg(locales.ToastTruncatedReadonly())
		return false
	}
	steps := a.saveChainSteps(d)
	// Remote transports pay a network round trip for every Stat/Read/
	// Write: the whole save (conflict guard included) runs off the UI.
	if a.saveIsRemote() {
		return a.saveDocRemote(d, force, steps)
	}
	if !force && a.bufs != nil && d.Buffer.Modified() {
		if kind := a.bufs.CheckSaveConflict(d); kind != buffers.SaveOK {
			msg := locales.DialogSaveConflictChanged(d.DisplayPath())
			if kind == buffers.SaveGone {
				msg = locales.DialogSaveConflictGone(d.DisplayPath())
			}
			switch a.askSaveConflict(msg) {
			case saveConflictOverwrite:
				return a.saveDocMode(d, true)
			case saveConflictReload:
				if kind == buffers.SaveGone {
					// Nothing to reload: close the tab
					// LSP untrack, tabs/session refresh).
					a.closeDocNow(d.Rel)
					a.pushClosed(d.Rel)
					return true
				}
				if err := a.bufs.Reload(d); err != nil {
					a.toastError(locales.ToastSaveError(err.Error()))
					return false
				}
				a.rootsVersion.Update(func(v int) int { return v + 1 })
				a.refreshGitSoon()
				return true
			case saveConflictSaveAs:
				a.saveAsFor(d)
				return false // resolved elsewhere; a batch stops here
			default: // Cancel / Esc / dismissed: abort, stay dirty
				return false
			}
		}
	}
	if len(steps) == 0 {
		return a.saveDocPlain(d)
	}
	if a.saveChainInFlight[d] {
		return true
	}
	a.startSaveChain(a.activeBundle, d, steps, force)
	return true
}

// saveChainSteps lists the LSP on-save steps configured for d.
func (a *App) saveChainSteps(d *buffers.Doc) []saveChainStep {
	var steps []saveChainStep
	if a.effectiveOrganizeImportsOnSave() {
		steps = append(steps, saveChainStep{"Organize Imports", "source.organizeImports"})
	}
	if a.effectiveFixAllOnSave() {
		steps = append(steps, saveChainStep{"Fix All", "source.fixAll"})
	}
	if a.effectiveFormatOnSave() {
		steps = append(steps, saveChainStep{"Format Document", ""})
	}
	if a.lspm == nil || !a.activeTrusted() || len(lsp.SpecsForLanguage(d.LanguageID())) == 0 {
		return nil
	}
	return steps
}

// startSaveChain runs the on-save LSP steps off the UI thread and
// hands the final write to settleDocSave.
func (a *App) startSaveChain(bundle *projectBundle, d *buffers.Doc, steps []saveChainStep, force bool) {
	if a.saveChainInFlight[d] {
		return
	}
	if a.saveChainInFlight == nil {
		a.saveChainInFlight = map[*buffers.Doc]bool{}
	}
	a.saveChainInFlight[d] = true
	mgr := a.lspm
	ctx := a.gitCtx()
	uri := d.URI()
	tabSize := docTabSize(d)
	bg.Go(func() {
		// finish lands the save exactly once on every exit path:
		// bundle's UI state must not be touched for a doc that no
		var aborted atomic.Bool
		finish := func(stepName string, stepErr error) {
			a.postRun(func() {
				delete(a.saveChainInFlight, d)
				if stepErr != nil {
					a.toastRateLimited(locales.ToastSaveStepFailed(stepName, stepErr.Error()))
				}
				owner := a.bufs
				if bundle != nil && !a.bundleIsActive(bundle) {
					owner = bundle.bufs
				}
				if owner == nil {
					return
				}
				// Closed mid-chain: never write a doc that is no
				if cur, open := owner.Get(d.Rel); !open || cur != d {
					return
				}
				a.settleDocSave(bundle, owner, d, force)
			})
		}
		for _, step := range steps {
			if err := ctx.Err(); err != nil {
				finish(step.name, err)
				return
			}
			snap := d.Snapshot()
			ver := snap.Version()
			rng := wholeDocRange(d)
			stepCtx, cancel := context.WithTimeout(ctx, saveStepTimeout)
			mgr.RequestSync(uri)
			if !mgr.WaitSynced(stepCtx, uri, ver) {
				err := stepCtx.Err()
				cancel()
				if err == nil {
					err = context.DeadlineExceeded
				}
				finish(step.name, err)
				return
			}
			var edits []lsp.Edit
			var err error
			if step.kind == "" {
				edits, err = mgr.Format(stepCtx, uri, tabSize, true)
			} else {
				var actions []lsp.CodeAction
				actions, err = mgr.CodeActions(stepCtx, uri, rng, []string{step.kind})
				edits = firstActionEdits(actions)
			}
			cancel()
			if err != nil {
				finish(step.name, err)
				return
			}
			if len(edits) == 0 {
				continue
			}
			// Apply on the UI thread and wait for it before the
			done := make(chan bool, 1)
			a.postRun(func() {
				if aborted.Load() || !a.bundleIsActive(bundle) || d.Buffer.Version() != ver {
					done <- false
					return
				}
				a.applyEdits(edits)
				done <- true
			})
			select {
			case ok := <-done:
				if !ok {
					finish("", nil)
					return
				}
			case <-time.After(saveStepTimeout):
				aborted.Store(true)
				finish(step.name, context.DeadlineExceeded)
				return
			}
		}
		finish("", nil)
	})
}

// settleDocSave is the UI-thread handoff after the chain steps: re-check
// the guard (disk may have moved while formatting), then write. On
// remote transports the guard+write is delegated back off the UI thread.
func (a *App) settleDocSave(bundle *projectBundle, owner *buffers.Manager, d *buffers.Doc, force bool) {
	if a.bundleIsActive(bundle) && a.saveIsRemote() {
		a.saveDocRemote(d, force, nil)
		return
	}
	if !force && a.bundleIsActive(bundle) && d.Buffer.Modified() {
		if kind := owner.CheckSaveConflict(d); kind != buffers.SaveOK {
			msg := locales.DialogSaveConflictChanged(d.DisplayPath())
			if kind == buffers.SaveGone {
				msg = locales.DialogSaveConflictGone(d.DisplayPath())
			}
			switch a.askSaveConflict(msg) {
			case saveConflictOverwrite:
			case saveConflictReload:
				if kind == buffers.SaveGone {
					a.closeDocNow(d.Rel)
					a.pushClosed(d.Rel)
					return
				}
				if err := owner.Reload(d); err != nil {
					a.toastError(locales.ToastSaveError(err.Error()))
					return
				}
				a.rootsVersion.Update(func(v int) int { return v + 1 })
				a.refreshGitSoon()
				return
			case saveConflictSaveAs:
				a.saveAsFor(d)
				return
			default: // Cancel: stay dirty, write nothing
				return
			}
		}
	}
	if a.bundleIsActive(bundle) {
		a.saveDocPlain(d)
	} else {
		a.saveDocBundlePlain(bundle, d)
	}
}

// afterSaveHooks runs the post-write UI refresh shared by local and
// remote saves (LSP DidSave, symbols, git and search).
func (a *App) afterSaveHooks(d *buffers.Doc) {
	if a.lspm != nil {
		a.lspm.DidSave(d.URI())
	}
	a.evictDocSymbols(d.Rel)
	a.fetchDocSymbols(d)
	a.refreshGitSoon()
	if a.search.ran.Peek() {
		a.scheduleSearch()
	}
}

// saveDocPlain is the historical synchronous save: write the
// buffer, tell the server, refresh symbols/git/search. Must run
func (a *App) saveDocPlain(d *buffers.Doc) bool {
	if err := a.bufs.Save(d); err != nil {
		a.toastError(locales.ToastSaveError(err.Error()))
		return false
	}
	a.afterSaveHooks(d)
	return true
}

// saveDocBundlePlain is the inactive-bundle fallback: write the
// doc through its own bundle's buffers/transport and notify its
func (a *App) saveDocBundlePlain(b *projectBundle, d *buffers.Doc) {
	if b == nil || b.destroyed || b.bufs == nil || d == nil {
		return
	}
	if cur, open := b.bufs.Get(d.Rel); !open || cur != d {
		return // closed mid-chain: never write
	}
	if err := b.bufs.Save(d); err != nil {
		name := b.desc.Label()
		if name == "" {
			name = b.key
		}
		a.toastError(locales.ToastSaveBundleError(name, err.Error()))
		return
	}
	if b.lspm != nil {
		b.lspm.DidSave(d.URI())
	}
}
