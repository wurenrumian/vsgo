package app

import (
	"sort"

	"vsgo/internal/bg"
	"vsgo/internal/transport"
)

// Project trust mode (T-0065, policy A, user ruling 2026-12-11):
//
//   - explicit local open (folder dialog, CLI/-project/VSGO_PROJECT,
//     second-instance handoff, recent list picking a local project)
//     -> trusted by default, mark written;
//   - startup restore (Last / OpenProjects cold activation) -> restricted;
//   - every remote (SSH) open (panel connect, recent SSH, remote
//     folder browser, restore-remote) -> restricted;
//   - a project with a persisted mark is trusted on any later open
//     or restore, without asking again.
//
// Restricted means three gates only: no LSP servers, folder settings
// (.vsgo/settings.json) not applied, git write commands blocked.
// Editing, saving, search and the file tree stay fully available —
// restricted is not a read-only browsing mode (out of scope here).
// The mark lives only in this machine's state.json under the
// projectKeyFor key; there is no remote-machine sync in this wave.

// trustIntent classifies how a bundle first came into being. The
// zero value is the safe one (restricted unless previously marked).
type trustIntent int

const (
	trustIntentRestore trustIntent = iota
	trustIntentExplicitLocal
	trustIntentExplicitRemote
)

// resolveTrust is the pure policy-A matrix: marked always wins;
// explicit local trusts; restore and explicit remote restrict.
func resolveTrust(intent trustIntent, marked bool) bool {
	if marked {
		return true
	}
	return intent == trustIntentExplicitLocal
}

// intentForTransport classifies a bare transport hand-off (the
// historical openProject/OpenProjectSoon entries): SSH transports
// are explicit remote, everything else explicit local.
func intentForTransport(t transport.Transport) trustIntent {
	if _, ok := t.(*transport.SSH); ok {
		return trustIntentExplicitRemote
	}
	return trustIntentExplicitLocal
}

// isProjectMarked reports whether the persisted trust mark exists
// for a project key.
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
// resolves policy A for the bundle's intent + persisted mark,
// persists the mark on an explicit-local trust, and arms the LSP
// gate to match. Rebuilds (remoteReconnect) keep the earlier
// decision because trustDecided is already set.
func (a *App) decideBundleTrust(b *projectBundle) {
	if !b.trustDecided {
		b.trustDecided = true
		b.trusted = resolveTrust(b.intent, a.isProjectMarked(b.key))
		if b.trusted && !a.isProjectMarked(b.key) {
			a.markProjectTrusted(b.key, true)
		}
	}
	// Arm every (re)materialized manager, rebuilds included: a
	// reconnected restricted project must not come back with a
	// live LSP gate wide open.
	if b.lspm != nil {
		b.lspm.SetDisabled(!b.trusted)
	}
}

// bundleTrustedOf reports a bundle's trust state (nil bundle: true,
// nothing to restrict).
func bundleTrustedOf(b *projectBundle) bool {
	return b == nil || b.trusted
}

// activeTrusted reports whether the active project is trusted (no
// active project counts as trusted: no gates apply).
func (a *App) activeTrusted() bool {
	return bundleTrustedOf(a.activeBundle)
}

// trustBundle flips a bundle to trusted: persists the mark, re-arms
// the LSP gate (tracked docs open on the sync loop's next pass),
// refreshes folder prefs from disk, and — for the active bundle —
// reapplies editor prefs and theme so folder settings take effect
// immediately.
func (a *App) trustBundle(b *projectBundle) {
	if b == nil || b.destroyed {
		return
	}
	b.trusted = true
	b.trustDecided = true
	a.markProjectTrusted(b.key, true)
	if b.lspm != nil {
		b.lspm.SetDisabled(false)
	}
	if b.t != nil {
		if _, isLocal := b.t.(*transport.Local); !isLocal {
			// Remote: loadFolderPrefs is SFTP I/O — keep it off
			// the UI thread, apply on landing if still alive.
			t := b.t
			bg.Go(func() {
				prefs := loadFolderPrefs(t)
				a.postRun(func() {
					if b.destroyed {
						return
					}
					b.folder = prefs
					if b == a.activeBundle {
						a.folder = prefs
						a.applyEditorPrefs()
						a.applyThemeNow()
					}
				})
			})
		} else {
			b.folder = loadFolderPrefs(b.t)
		}
	}
	if b == a.activeBundle {
		a.folder = b.folder
		a.applyEditorPrefs()
		a.applyThemeNow()
		// Breadcrumb symbols were fetched (and failed) while
		// restricted/no-server: refetch every open doc now that
		// the LSP gate is open.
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

// restrictBundle flips a bundle back to restricted: deletes the
// mark, stops its language servers for real (StopServers — the
// ruling is immediate, not "next activation"), and reapplies
// editor prefs/theme without the folder layer for the active
// bundle. Git writes and folder edits gate on the bundle flag.
func (a *App) restrictBundle(b *projectBundle) {
	if b == nil || b.destroyed {
		return
	}
	b.trusted = false
	b.trustDecided = true
	a.markProjectTrusted(b.key, false)
	if b.lspm != nil {
		b.lspm.SetDisabled(true)
		b.lspm.StopServers()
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
// active project is restricted it toasts the trust guidance and
// reports true so the caller returns before touching the (idle)
// language server.
func (a *App) lspBlocked() bool {
	if a.activeTrusted() {
		return false
	}
	a.toastWithAction("Project not trusted — trust it to use language features.", "Trust Project", func() { a.trustActiveProject() })
	return true
}

// gitWriteBlocked is the single git-write gate (T-0065): every
// mutating entry (stage/unstage/commit/push/pull/fetch/checkout/
// stash ops/discard/hunk ops) calls it first. When restricted it
// toasts and reports true. Read paths (status, diff, log, blame,
// branch list) never call it.
func (a *App) gitWriteBlocked() bool {
	if a.activeTrusted() {
		return false
	}
	a.toastWithAction("Project not trusted — trust it to run git write commands.", "Trust Project", func() { a.trustActiveProject() })
	return true
}

// folderEffective returns the folder prefs in force for the active
// project: the loaded folder layer when trusted, the empty layer
// when restricted (or no project). Every effective* reader goes
// through here so the folder gate is this one function.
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
