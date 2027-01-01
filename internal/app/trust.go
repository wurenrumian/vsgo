package app

import (
	"maps"
	"sort"
	"sync/atomic"

	"vsgo/internal/bg"
	"vsgo/internal/locales"
	"vsgo/internal/transport"
)

// Restricted gates only: no LSP servers, no folder settings, no git writes. Editing/saving/search/tree stay available.

// trustIntent classifies how a bundle first came into being.
type trustIntent int

const (
	trustIntentRestore trustIntent = iota
	trustIntentExplicitLocal
	trustIntentExplicitRemote
)

// resolveTrust is the pure policy-A matrix: marked always wins
func resolveTrust(intent trustIntent, marked bool) bool {
	if marked {
		return true
	}
	return intent == trustIntentExplicitLocal
}

// intentForTransport classifies a bare transport hand-off (the
// historical openProject/OpenProjectSoon entries): remote transports
// never self-trust; local ones are an explicit user choice.
func intentForTransport(t transport.Transport) trustIntent {
	switch t.(type) {
	case *transport.SSH, *transport.WSL:
		return trustIntentExplicitRemote
	}
	return trustIntentExplicitLocal
}

// isProjectMarked reports whether the persisted trust mark exists
func (a *App) isProjectMarked(key string) bool {
	return key != "" && a.settings.TrustedProjects[key]
}

// markProjectTrusted writes (or, when trusted is false, deletes) the
// persisted mark for key and saves. Caller saves only via this helper.
func (a *App) markProjectTrusted(key string, trusted bool) {
	if key == "" {
		return
	}
	if trusted {
		if a.settings.TrustedProjects == nil {
			a.settings.TrustedProjects = map[string]bool{}
		}
		a.settings.TrustedProjects[key] = true
	} else {
		delete(a.settings.TrustedProjects, key)
	}
	a.saveSettingsSoon()
}

// decideBundleTrust runs once per bundle (first materialization):
// resolves policy A for the bundle's intent + persisted mark
func (a *App) decideBundleTrust(b *projectBundle) {
	if !b.trustDecided {
		b.trustDecided = true
		b.trusted = resolveTrust(b.intent, a.isProjectMarked(b.key))
		if b.trusted && !a.isProjectMarked(b.key) {
			a.markProjectTrusted(b.key, true)
		}
	}
	if b.lspm != nil {
		a.syncBundleLSPCommandOverride(b)
		applyBundleLSPDisabled(b)
	}
	a.refreshLSPBundleSnapshot(b)
	a.invalidateLSPFolderCache(b)
}

// testLSPEnabled lets the real-gopls integration tests opt back in:
// every other test runs with language servers disabled so fixture
// opens never spawn gopls/go list.
var testLSPEnabled atomic.Bool

// lspDisabledUnderTest reports whether the test default keeps servers off.
func lspDisabledUnderTest() bool {
	return runningUnderTest() && !testLSPEnabled.Load()
}

// applyBundleLSPDisabled derives the manager's disabled gate from the
// bundle's trust state and the test default, in one place so a trust
// flip cannot accidentally re-enable servers in ordinary tests.
func applyBundleLSPDisabled(b *projectBundle) {
	if b == nil || b.lspm == nil {
		return
	}
	b.lspm.SetDisabled(!b.trusted || lspDisabledUnderTest())
}

// bundleTrustedOf reports whether b is trusted (nil counts as trusted).
func bundleTrustedOf(b *projectBundle) bool {
	return b == nil || b.trusted
}

// activeTrusted reports whether the active project is trusted
func (a *App) activeTrusted() bool {
	return bundleTrustedOf(a.activeBundle)
}

// trustBundle flips a bundle to trusted: persists the mark, re-arms
func (a *App) trustBundle(b *projectBundle) {
	if b == nil || b.destroyed {
		return
	}
	b.trusted = true
	b.trustDecided = true
	a.markProjectTrusted(b.key, true)
	a.refreshLSPBundleSnapshot(b)
	a.invalidateLSPFolderCache(b)
	if b.t != nil {
		if _, isLocal := b.t.(*transport.Local); !isLocal {
			t := b.t
			ctx := b.ctx
			if ctx == nil {
				ctx = a.rootContext()
			}
			bg.Go(func() {
				prefs := loadFolderPrefsCtx(ctx, t)
				a.postRun(func() {
					if b.destroyed || !b.trusted || b.t != t || ctx.Err() != nil {
						return
					}
					changedOverrides := !maps.Equal(b.folder.ServerOverrides, prefs.ServerOverrides)
					b.folder = prefs
					a.refreshLSPBundleSnapshot(b)
					a.invalidateLSPFolderCache(b)
					if b.lspm != nil {
						a.syncBundleLSPCommandOverride(b)
						applyBundleLSPDisabled(b)
						if changedOverrides {
							lspm := b.lspm
							bg.Go(func() { lspm.StopServers() })
						}
					}
					if b == a.activeBundle {
						a.folder = prefs
						a.applyEditorPrefs()
						a.applyThemeNow()
					}
				})
			})
		} else {
			b.folder = loadFolderPrefs(b.t)
			a.refreshLSPBundleSnapshot(b)
			a.invalidateLSPFolderCache(b)
			if b.lspm != nil {
				a.syncBundleLSPCommandOverride(b)
				applyBundleLSPDisabled(b)
			}
		}
	} else if b.lspm != nil {
		a.syncBundleLSPCommandOverride(b)
		applyBundleLSPDisabled(b)
	}
	if b == a.activeBundle {
		a.folder = b.folder
		a.applyEditorPrefs()
		a.applyThemeNow()
		if b.bufs != nil {
			for _, d := range b.bufs.Docs() {
				a.evictDocSymbols(d.Rel)
				a.fetchDocSymbols(d)
			}
		}
	}
	a.bumpBundlesVer()
	a.saveSettingsSoon()
}

// restrictBundle marks b restricted and stops its language servers.
func (a *App) restrictBundle(b *projectBundle) {
	if b == nil || b.destroyed {
		return
	}
	b.trusted = false
	b.trustDecided = true
	a.markProjectTrusted(b.key, false)
	a.refreshLSPBundleSnapshot(b)
	a.invalidateLSPFolderCache(b)
	if b.lspm != nil {
		lspm := b.lspm
		lspm.SetDisabled(true)
		a.syncBundleLSPCommandOverride(b)
		bg.Go(func() { lspm.StopServers() })
	}
	if b == a.activeBundle {
		a.applyEditorPrefs()
		a.applyThemeNow()
	}
	a.bumpBundlesVer()
	a.saveSettingsSoon()
}

// trustActiveProject is the Trust button / trustProject command.
func (a *App) trustActiveProject() {
	if a.activeBundle != nil && !a.activeBundle.trusted {
		a.trustBundle(a.activeBundle)
	}
}

// restrictActiveProject is the restrictProject command.
func (a *App) restrictActiveProject() {
	if a.activeBundle != nil && a.activeBundle.trusted {
		a.restrictBundle(a.activeBundle)
	}
}

// trustToastBlocked is the shared LSP-command guard: when the
// active project is restricted it toasts the trust guidance
func (a *App) lspBlocked() bool {
	if a.activeTrusted() {
		return false
	}
	a.toastWithAction(locales.ToastProjectNotTrustedLanguage(), locales.CommandWorkbenchActionTrustProject(), func() { a.trustActiveProject() })
	return true
}

// gitWriteBlocked is the single git-write gate: every
func (a *App) gitWriteBlocked() bool {
	if a.activeTrusted() {
		return false
	}
	a.toastWithAction(locales.ToastProjectNotTrustedGit(), locales.CommandWorkbenchActionTrustProject(), func() { a.trustActiveProject() })
	return true
}

// folderEffective returns the folder prefs in force for the active
func (a *App) folderEffective() folderPrefs {
	if !a.activeTrusted() {
		return folderPrefs{}
	}
	return a.folder
}

// trustedProjectKeys is the sorted persisted mark list (tests and
// diagnostics).
func (a *App) trustedProjectKeys() []string {
	keys := make([]string, 0, len(a.settings.TrustedProjects))
	for k, v := range a.settings.TrustedProjects {
		if v {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys
}
