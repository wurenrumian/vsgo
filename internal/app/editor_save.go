package app

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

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

type saveIntent uint8

const (
	saveIntentNone saveIntent = iota
	saveIntentCloseTab
	saveIntentQuit
)

type pendingSave struct {
	intent  saveIntent
	onAbort func()
}

type saveOptions struct {
	force      bool
	checkClean bool       // conflict-check even when !d.Buffer.Modified() (EOL-only save)
	skipChain  bool       // skip LSP format/organizeImports/fixAll steps
	intent     saveIntent // follow-up action after a successful clean save
	onAbort    func()     // rollback hook on error/cancel/saveAs (not reload or success)
}

// ensureDocSaveRev returns d's saved-revision signal, creating it outside reactive bindings.
func (a *App) ensureDocSaveRev(d *buffers.Doc) *ui.Signal[int] {
	if d == nil {
		return nil
	}
	if a.saveRevs == nil {
		a.saveRevs = map[*buffers.Doc]*ui.Signal[int]{}
	}
	sig := a.saveRevs[d]
	if sig == nil {
		sig = ui.NewSignal(0)
		a.saveRevs[d] = sig
	}
	return sig
}

// docSaveRev looks up d's saved-revision signal without allocating inside a binding.
func (a *App) docSaveRev(d *buffers.Doc) *ui.Signal[int] {
	if d == nil || a.saveRevs == nil {
		return nil
	}
	return a.saveRevs[d]
}

func (a *App) bumpDocSaveRev(d *buffers.Doc) {
	if d == nil || a.saveRevs == nil {
		return
	}
	if sig := a.saveRevs[d]; sig != nil {
		sig.Update(func(v int) int { return v + 1 })
	}
}

func (a *App) deleteDocSaveRev(d *buffers.Doc) {
	if d == nil || a.saveRevs == nil {
		return
	}
	delete(a.saveRevs, d)
}

func (a *App) pendingSaveIntent(d *buffers.Doc) saveIntent {
	if d == nil || a.pendingSaves == nil {
		return saveIntentNone
	}
	if ps := a.pendingSaves[d]; ps != nil {
		return ps.intent
	}
	return saveIntentNone
}

func (a *App) recordPendingSave(d *buffers.Doc, intent saveIntent, onAbort func()) {
	if d == nil || (intent == saveIntentNone && onAbort == nil) {
		return
	}
	if a.pendingSaves == nil {
		a.pendingSaves = map[*buffers.Doc]*pendingSave{}
	}
	ps := a.pendingSaves[d]
	if ps == nil {
		ps = &pendingSave{}
		a.pendingSaves[d] = ps
	}
	if intent > ps.intent {
		ps.intent = intent
	}
	if onAbort != nil {
		if ps.onAbort == nil {
			ps.onAbort = onAbort
		} else {
			prev := ps.onAbort
			ps.onAbort = func() {
				prev()
				onAbort()
			}
		}
	}
}

func (a *App) clearPendingSave(d *buffers.Doc, runAbort bool) {
	if d == nil || a.pendingSaves == nil {
		return
	}
	ps := a.pendingSaves[d]
	delete(a.pendingSaves, d)
	if ps == nil {
		return
	}
	if ps.intent == saveIntentQuit {
		a.pendingQuit = false
	}
	if runAbort && ps.onAbort != nil {
		ps.onAbort()
	}
}

func (a *App) settlePendingSave(bundle *projectBundle, owner *buffers.Manager, rel string, d *buffers.Doc, wroteOK bool) {
	if d == nil || a.pendingSaves == nil {
		return
	}
	ps := a.pendingSaves[d]
	delete(a.pendingSaves, d)
	if ps == nil {
		return
	}
	if !a.bundleIsActive(bundle) || !a.docStillOpen(owner, rel, d) {
		if ps.intent == saveIntentQuit {
			a.pendingQuit = false
		}
		return
	}
	if !wroteOK {
		if ps.intent == saveIntentQuit {
			a.pendingQuit = false
		}
		if ps.onAbort != nil {
			ps.onAbort()
		}
		return
	}
	if d.Buffer.Modified() {
		// Edits typed while the save was in flight keep the doc open and abort quit.
		if ps.intent == saveIntentQuit {
			a.pendingQuit = false
		}
		return
	}
	switch ps.intent {
	case saveIntentCloseTab:
		a.closeDocNow(d.Rel)
		a.pushClosed(d.Rel)
	case saveIntentQuit:
		if a.pendingQuit {
			a.continueQuitAfterSave()
		}
	}
}

func (a *App) continueQuitAfterSave() {
	if !a.pendingQuit {
		return
	}
	if len(a.dirtyDocs()) > 0 {
		if a.confirmQuit() {
			a.pendingQuit = false
			a.triggerWindowClose()
		}
		return
	}
	a.pendingQuit = false
	a.triggerWindowClose()
}

func (a *App) triggerWindowClose() {
	if a.quitTriggerFn != nil {
		a.quitTriggerFn()
		return
	}
	if a.orchestrator != nil {
		if e := a.orchestrator.entryForApp(a); e != nil && e.win != nil {
			e.win.Close()
			return
		}
	}
	if wins := mygo.Windows(); len(wins) == 1 {
		wins[0].Close()
	}
}

// saveDoc saves d through the guarded entry.
func (a *App) saveDoc(d *buffers.Doc) bool {
	return a.saveDocWithOptions(d, saveOptions{})
}

// saveDocMode is saveDoc with the guard optionally forced off:
// the Overwrite resolution and the Save-As-to-same-name landing.
func (a *App) saveDocMode(d *buffers.Doc, force bool) bool {
	return a.saveDocWithOptions(d, saveOptions{force: force})
}

func (a *App) saveDocWithOptions(d *buffers.Doc, opts saveOptions) bool {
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
	var steps []saveChainStep
	if !opts.skipChain {
		steps = a.saveChainSteps(d)
	}
	// Remote transports pay a network round trip for every Stat/Read/
	// Write: the whole save (conflict guard included) runs off the UI.
	if a.saveIsRemote() {
		return a.saveDocRemoteOpts(d, opts, steps)
	}
	if !opts.force && a.bufs != nil && (d.Buffer.Modified() || opts.checkClean) {
		if kind := a.bufs.CheckSaveConflict(d); kind != buffers.SaveOK {
			msg := locales.DialogSaveConflictChanged(d.DisplayPath())
			if kind == buffers.SaveGone {
				msg = locales.DialogSaveConflictGone(d.DisplayPath())
			}
			switch a.askSaveConflict(msg) {
			case saveConflictOverwrite:
				opts.force = true
				return a.saveDocWithOptions(d, opts)
			case saveConflictReload:
				if kind == buffers.SaveGone {
					// Nothing to reload: close the tab.
					a.clearPendingSave(d, false)
					a.closeDocNow(d.Rel)
					a.pushClosed(d.Rel)
					return true
				}
				if err := a.bufs.Reload(d); err != nil {
					a.toastError(locales.ToastSaveError(err.Error()))
					a.clearPendingSave(d, false)
					return false
				}
				a.clearPendingSave(d, false)
				a.bumpDocSaveRev(d)
				a.rootsVersion.Update(func(v int) int { return v + 1 })
				a.refreshGitSoon()
				return true
			case saveConflictSaveAs:
				a.clearPendingSave(d, true)
				if opts.onAbort != nil {
					opts.onAbort()
				}
				a.saveAsFor(d)
				return false // resolved elsewhere; a batch stops here
			default: // Cancel / Esc / dismissed: abort, stay dirty
				a.clearPendingSave(d, true)
				if opts.onAbort != nil {
					opts.onAbort()
				}
				return false
			}
		}
	}
	if len(steps) == 0 {
		ok := a.saveDocPlain(d)
		if !ok {
			a.clearPendingSave(d, true)
			if opts.onAbort != nil {
				opts.onAbort()
			}
			return false
		}
		return true
	}
	a.recordPendingSave(d, opts.intent, opts.onAbort)
	if a.saveChainInFlight[d] {
		return true
	}
	a.startSaveChain(a.activeBundle, d, steps, opts.force)
	return true
}

// saveChainSteps lists the LSP on-save steps configured for d.
func (a *App) saveChainSteps(d *buffers.Doc) []saveChainStep {
	var steps []saveChainStep
	if a.effectiveOrganizeImportsOnSave() {
		steps = append(steps, saveChainStep{locales.CommandEditorActionOrganizeImports(), "source.organizeImports"})
	}
	if a.effectiveFixAllOnSave() {
		steps = append(steps, saveChainStep{locales.CommandEditorActionFixAll(), "source.fixAll"})
	}
	if a.effectiveFormatOnSave() {
		steps = append(steps, saveChainStep{locales.CommandEditorActionFormatDocument(), ""})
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
				if bundle != nil && bundle.destroyed {
					a.clearPendingSave(d, false)
					return
				}
				if stepErr != nil && !errors.Is(stepErr, context.Canceled) {
					a.toastRateLimited(locales.ToastSaveStepFailed(stepName, stepErr.Error()))
				}
				owner := a.bufs
				if bundle != nil && !a.bundleIsActive(bundle) {
					owner = bundle.bufs
				}
				if owner == nil {
					a.clearPendingSave(d, false)
					return
				}
				// Closed mid-chain: never write a doc that is no longer open.
				if cur, open := owner.Get(d.Rel); !open || cur != d {
					a.clearPendingSave(d, false)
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
			// Apply on the UI thread and wait before returning.
			done := make(chan bool, 1)
			a.postRun(func() {
				stillValid := func() bool {
					return !aborted.Load() && d.Buffer.Version() == ver
				}
				if !a.bundleIsActive(bundle) || !stillValid() {
					done <- false
					return
				}
				a.applyEditsThenGuard(edits, stillValid, func() { done <- true })
			})
			stepTimer := time.NewTimer(saveStepTimeout)
			select {
			case ok := <-done:
				stepTimer.Stop()
				if !ok {
					finish("", nil)
					return
				}
			case <-ctx.Done():
				stepTimer.Stop()
				aborted.Store(true)
				finish(step.name, ctx.Err())
				return
			case <-stepTimer.C:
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
		a.saveDocRemoteOpts(d, saveOptions{force: true}, nil)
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
					a.clearPendingSave(d, false)
					a.closeDocNow(d.Rel)
					a.pushClosed(d.Rel)
					return
				}
				if err := owner.Reload(d); err != nil {
					a.toastError(locales.ToastSaveError(err.Error()))
					a.clearPendingSave(d, false)
					return
				}
				a.clearPendingSave(d, false)
				a.bumpDocSaveRev(d)
				a.rootsVersion.Update(func(v int) int { return v + 1 })
				a.refreshGitSoon()
				return
			case saveConflictSaveAs:
				a.clearPendingSave(d, true)
				a.saveAsFor(d)
				return
			default: // Cancel: stay dirty, write nothing
				a.clearPendingSave(d, true)
				return
			}
		}
	}
	if a.bundleIsActive(bundle) {
		ok := a.saveDocPlain(d)
		a.settlePendingSave(bundle, owner, d.Rel, d, ok)
	} else {
		a.clearPendingSave(d, false)
		a.saveDocBundlePlain(bundle, d)
	}
}

// afterSaveHooks runs the post-write UI refresh shared by local and
// remote saves (save-rev signal, LSP DidSave, symbols, git and search).
func (a *App) afterSaveHooks(d *buffers.Doc) {
	a.bumpDocSaveRev(d)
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
	if b.t != nil && !isLocalTransport(b.t) {
		bufs := b.bufs
		lspm := b.lspm
		rel := d.Rel
		uri := d.URI()
		ctx := b.ctx
		if ctx == nil {
			ctx = a.rootContext()
		}
		bg.Go(func() {
			sw, err := bufs.WriteSaveContext(ctx, d)
			a.postRun(func() {
				if b.destroyed {
					return
				}
				if err != nil {
					name := b.desc.Label()
					if name == "" {
						name = b.key
					}
					a.toastError(locales.ToastSaveBundleError(name, err.Error()))
					return
				}
				if cur, open := bufs.Get(rel); open && cur == d {
					bufs.FinishSave(d, sw)
				}
				if lspm != nil {
					lspm.DidSave(uri)
				}
			})
		})
		return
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
