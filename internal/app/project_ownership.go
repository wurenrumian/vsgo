package app

import "vsgo/internal/locales"

// ownerAppForKey returns the App currently owning projectKey, if any.
func (a *App) ownerAppForKey(key string) *App {
	hub := a.ensureHub()
	owner, ok := hub.projectOwnerSlot(key)
	if !ok {
		return nil
	}
	if a.orchestrator != nil {
		if app := a.orchestrator.appForSlot(owner); app != nil {
			return app
		}
	}
	return hub.appForSlot(owner)
}

// focusProjectOwner routes an open to the owning window: focuses it
// and activates key's bundle there. Reports whether key is owned by
// another window (the caller must not open it locally).
func (a *App) focusProjectOwner(key string) bool {
	ownerApp := a.ownerAppForKey(key)
	if ownerApp == nil || ownerApp == a {
		return false
	}
	if a.orchestrator != nil {
		a.orchestrator.activateSlot(a.slotForOwner(ownerApp))
	}
	ownerApp.activateBundleByKey(key)
	ownerApp.toastMsg(locales.ToastProjectAlreadyOpenOtherWindow())
	return true
}

// slotForOwner returns the orchestrator slot owning ownerApp.
func (a *App) slotForOwner(ownerApp *App) string {
	if ownerApp.slot != "" {
		return ownerApp.slot
	}
	return ownerApp.ensureHub().slotFor(ownerApp)
}
