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

// saveDocRemote runs one remote save off the UI thread: conflict guard,
// dialog resolution, optional on-save LSP steps and the final write.
// Returns true when the save was accepted (dialog resolution may still
// be pending, matching the async chain contract).
func (a *App) saveDocRemote(d *buffers.Doc, force bool, steps []saveChainStep) bool {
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
	bg.Go(func() {
		if owner == nil {
			a.finishRemoteSave(d)
			return
		}
		if !force && d.Buffer.Modified() {
			kind := owner.CheckSaveConflictContext(ctx, d)
			if ctx.Err() != nil {
				a.finishRemoteSave(d)
				return
			}
			if kind != buffers.SaveOK {
				choice, ok := a.askSaveConflictAsync(ctx, bundle, owner, rel, d, kind)
				if !ok {
					a.finishRemoteSave(d)
					return
				}
				switch choice {
				case saveConflictOverwrite:
					force = true
				case saveConflictReload:
					if kind == buffers.SaveGone {
						a.postRun(func() {
							if a.bundleIsActive(bundle) && a.docStillOpen(owner, rel, d) {
								a.closeDocNow(rel)
								a.pushClosed(rel)
							}
						})
						a.finishRemoteSave(d)
						return
					}
					err := owner.ReloadContext(ctx, d)
					a.postRun(func() {
						if err != nil {
							if a.bundleIsActive(bundle) {
								a.toastError(locales.ToastSaveError(err.Error()))
							}
							return
						}
						if a.bundleIsActive(bundle) && a.docStillOpen(owner, rel, d) {
							a.rootsVersion.Update(func(v int) int { return v + 1 })
							a.refreshGitSoon()
						}
					})
					a.finishRemoteSave(d)
					return
				case saveConflictSaveAs:
					a.postRun(func() {
						if a.bundleIsActive(bundle) && a.docStillOpen(owner, rel, d) {
							a.saveAsFor(d)
						}
					})
					a.finishRemoteSave(d)
					return
				default: // Cancel / Esc / dismissed
					a.finishRemoteSave(d)
					return
				}
			}
		}
		if ctx.Err() != nil {
			a.finishRemoteSave(d)
			return
		}
		if len(steps) > 0 {
			// The chain re-enters settleDocSave -> saveDocRemote(d, true, nil)
			// for the actual write; force skips a duplicate guard.
			a.postRun(func() {
				delete(a.saveChainInFlight, d)
				if !a.bundleIsActive(bundle) || !a.docStillOpen(owner, rel, d) {
					return
				}
				a.startSaveChain(bundle, d, steps, true)
			})
			return
		}
		err := owner.SaveContext(ctx, d)
		a.postRun(func() {
			defer a.finishRemoteSave(d)
			if !a.bundleIsActive(bundle) || !a.docStillOpen(owner, rel, d) {
				return
			}
			if err != nil {
				a.toastError(locales.ToastSaveError(err.Error()))
				return
			}
			a.afterSaveHooks(d)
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

// finishRemoteSave clears the in-flight flag; runs on the UI thread.
func (a *App) finishRemoteSave(d *buffers.Doc) {
	a.postRun(func() { delete(a.saveChainInFlight, d) })
}
