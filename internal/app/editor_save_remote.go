package app

import (
	"context"

	"vsgo/internal/bg"
	"vsgo/internal/buffers"
	"vsgo/internal/locales"
	"vsgo/internal/transport"
)

// saveIsRemote reports whether the active project lives on a non-local
// transport, where every Stat/Read/Write is a network round trip.
func (a *App) saveIsRemote() bool {
	return a.proj != nil && a.proj.T != nil && !isLocalTransport(a.proj.T)
}

func isLocalTransport(t transport.Transport) bool {
	_, ok := t.(*transport.Local)
	return ok
}

// saveDocRemoteOpts runs one remote save off the UI thread: conflict guard,
// dialog resolution, optional on-save LSP steps and the final write.
// Returns true when the save was accepted (dialog resolution may still
// be pending, matching the async chain contract).
func (a *App) saveDocRemoteOpts(d *buffers.Doc, opts saveOptions, steps []saveChainStep) bool {
	a.recordPendingSave(d, opts.intent, opts.onAbort)
	if a.saveChainInFlight[d] {
		return true
	}
	if a.saveChainInFlight == nil {
		a.saveChainInFlight = map[*buffers.Doc]bool{}
	}
	a.saveChainInFlight[d] = true
	bundle := a.activeBundle
	owner := a.bufs
	rel := d.Rel
	ctx := a.gitCtx()
	force := opts.force
	checkClean := opts.checkClean
	bg.Go(func() {
		if owner == nil {
			a.finishRemoteSaveOutcome(bundle, owner, rel, d, false, true)
			return
		}
		if !force && (d.Buffer.Modified() || checkClean) {
			kind := owner.CheckSaveConflictContext(ctx, d)
			if ctx.Err() != nil {
				a.finishRemoteSaveOutcome(bundle, owner, rel, d, false, true)
				return
			}
			if kind != buffers.SaveOK {
				choice, ok := a.askSaveConflictAsync(ctx, bundle, owner, rel, d, kind)
				if !ok {
					a.finishRemoteSaveOutcome(bundle, owner, rel, d, false, true)
					return
				}
				switch choice {
				case saveConflictOverwrite:
					force = true
				case saveConflictReload:
					if kind == buffers.SaveGone {
						a.postRun(func() {
							delete(a.saveChainInFlight, d)
							a.clearPendingSave(d, false)
							if a.bundleIsActive(bundle) && a.docStillOpen(owner, rel, d) {
								a.closeDocNow(rel)
								a.pushClosed(rel)
							}
						})
						return
					}
					rf, err := owner.FetchReloadContext(ctx, d)
					a.postRun(func() {
						delete(a.saveChainInFlight, d)
						a.clearPendingSave(d, false)
						if err != nil {
							if a.bundleIsActive(bundle) {
								a.toastError(locales.ToastSaveError(err.Error()))
							}
							return
						}
						if a.bundleIsActive(bundle) && a.docStillOpen(owner, rel, d) {
							owner.ApplyReload(d, rf)
							a.bumpDocSaveRev(d)
							a.rootsVersion.Update(func(v int) int { return v + 1 })
							a.refreshGitSoon()
						}
					})
					return
				case saveConflictSaveAs:
					a.postRun(func() {
						delete(a.saveChainInFlight, d)
						a.clearPendingSave(d, true)
						if a.bundleIsActive(bundle) && a.docStillOpen(owner, rel, d) {
							a.saveAsFor(d)
						}
					})
					return
				default: // Cancel / Esc / dismissed
					a.finishRemoteSaveOutcome(bundle, owner, rel, d, false, true)
					return
				}
			}
		}
		if ctx.Err() != nil {
			a.finishRemoteSaveOutcome(bundle, owner, rel, d, false, true)
			return
		}
		if len(steps) > 0 {
			// The chain re-enters settleDocSave -> saveDocRemoteOpts(d, {force: true}, nil)
			// for the actual write; preserve pendingSaves across the handoff.
			a.postRun(func() {
				delete(a.saveChainInFlight, d)
				if !a.bundleIsActive(bundle) || !a.docStillOpen(owner, rel, d) {
					a.clearPendingSave(d, false)
					return
				}
				a.startSaveChain(bundle, d, steps, true)
			})
			return
		}
		sw, err := owner.WriteSaveContext(ctx, d)
		a.postRun(func() {
			delete(a.saveChainInFlight, d)
			if err != nil {
				if a.bundleIsActive(bundle) && a.docStillOpen(owner, rel, d) {
					a.toastError(locales.ToastSaveError(err.Error()))
				}
				a.settlePendingSave(bundle, owner, rel, d, false)
				return
			}
			if a.docStillOpen(owner, rel, d) {
				owner.FinishSave(d, sw)
			}
			if a.bundleIsActive(bundle) && a.docStillOpen(owner, rel, d) {
				a.afterSaveHooks(d)
			}
			a.settlePendingSave(bundle, owner, rel, d, true)
		})
	})
	return true
}

// askSaveConflictAsync asks the conflict dialog on the UI thread and
// blocks the worker until it answers (or the bundle context dies).
func (a *App) askSaveConflictAsync(ctx context.Context, bundle *projectBundle, owner *buffers.Manager, rel string, d *buffers.Doc, kind buffers.SaveConflict) (int, bool) {
	choice := make(chan int, 1)
	a.postRun(func() {
		if !a.bundleIsActive(bundle) || !a.docStillOpen(owner, rel, d) {
			choice <- saveConflictCancel
			return
		}
		msg := locales.DialogSaveConflictChanged(d.DisplayPath())
		if kind == buffers.SaveGone {
			msg = locales.DialogSaveConflictGone(d.DisplayPath())
		}
		choice <- a.askSaveConflict(msg)
	})
	select {
	case c := <-choice:
		return c, true
	case <-ctx.Done():
		return saveConflictCancel, false
	}
}

// docStillOpen reports whether owner still maps rel to d.
func (a *App) docStillOpen(owner *buffers.Manager, rel string, d *buffers.Doc) bool {
	if owner == nil {
		return false
	}
	cur, open := owner.Get(rel)
	return open && cur == d
}

// finishRemoteSaveOutcome clears the in-flight flag and pending save state on the UI thread.
func (a *App) finishRemoteSaveOutcome(bundle *projectBundle, owner *buffers.Manager, rel string, d *buffers.Doc, wroteOK, runAbort bool) {
	a.postRun(func() {
		delete(a.saveChainInFlight, d)
		if !wroteOK && !runAbort {
			a.clearPendingSave(d, false)
			return
		}
		a.settlePendingSave(bundle, owner, rel, d, wroteOK)
	})
}
