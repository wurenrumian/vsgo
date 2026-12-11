package app

import (
	"crypto/sha256"
	"encoding/json"
	"slices"
	"time"

	"vsgo/internal/transport"
)

// lspConfigurationFunc builds the workspace/configuration answer
// source for one bundle's LSP manager (T-0036). The section is a
// top-level JSON key of the merged effective settings object: a hit
// whose value is an object returns that object; a miss or a
// non-object value returns {}. An empty section returns the full
// merged object (so a server asking for everything gets the whole
// user configuration picture).
//
// Threading (batch33): this func runs on the LSP read goroutine
// (rpcClient.readLoopErr -> handleServerRequest), so it must never
// read a.settings, a.folder, a.activeBundle or b.folder/b.trusted
// directly. It reads only the lock-protected snapshots the UI thread
// maintains: the user settings snapshot (refreshLSPUserSnapshot) and
// the per-bundle snapshot (refreshLSPBundleSnapshot, taken when the
// func is built and refreshed on UI-thread folder/trust-affecting
// saves). A bundle with no snapshot (a hand-built App literal in a
// test) falls back to reading the bundle fields on the calling
// goroutine, matching the pre-snapshot behavior for that path.
//
// Merge order (folder wins, matching the effective rules):
//   - user settings snapshot — the complete configuration graph, NOT
//     saveSettingsFile's prefs/state partition (that split is a
//     storage detail);
//   - folder keys the Settings schema does not know (custom
//     sections a user put in .vsgo/settings.json), read through the
//     bundle transport via readFolderSettingsMap, cached for
//     lspFolderCacheTTL so a multi-section request hits the
//     transport (SFTP) once instead of once per section;
//   - folder-whitelisted keys the folder actually set, taken from
//     the bundle snapshot's folderPrefs.
//
// Known folder keys outside the whitelist do not override: the
// folder grammar for editor prefs stays the existing one.
func (a *App) lspConfigurationFunc(b *projectBundle) func(section string) any {
	a.refreshLSPBundleSnapshot(b) // UI thread at materialize (project_bundle.go)
	return func(section string) any {
		merged := a.effectiveConfigMap(b)
		if section == "" {
			return merged
		}
		if obj, ok := merged[section].(map[string]any); ok {
			return obj
		}
		return map[string]any{}
	}
}

// lspFolderCacheTTL bounds how long a folder settings read is
// reused across workspace/configuration requests. Folder edits made
// through the settings panel invalidate immediately
// (mutateFolderPref); hand edits land within one TTL window.
const lspFolderCacheTTL = 500 * time.Millisecond

// lspBundleSnapshot is the UI-thread snapshot of one bundle's
// configuration inputs, read by LSP goroutines under
// settingsUserRawMu. folderRaw is the cached decoded folder map
// (raw per-key values); folderRawAt is when it was read (zero =
// never / invalidated).
type lspBundleSnapshot struct {
	trusted     bool
	folder      folderPrefs
	t           transport.Transport
	folderRaw   map[string]json.RawMessage
	folderRawAt time.Time
}

// refreshLSPBundleSnapshot records b's trusted/folder/transport for
// background readers. UI thread only (materialize, folder-pref
// writes, saves after a trust flip). A nil bundle is a no-op. The
// folder slice is cloned so later UI mutation cannot alias the
// snapshot.
func (a *App) refreshLSPBundleSnapshot(b *projectBundle) {
	if b == nil {
		return
	}
	fp := b.folder
	if a.activeBundle == b {
		fp = a.folder
	}
	fp.ColumnGuides = slices.Clone(fp.ColumnGuides)
	a.settingsUserRawMu.Lock()
	if a.lspBundleSnaps == nil {
		a.lspBundleSnaps = map[*projectBundle]*lspBundleSnapshot{}
	}
	snap, ok := a.lspBundleSnaps[b]
	if !ok {
		snap = &lspBundleSnapshot{}
		a.lspBundleSnaps[b] = snap
	}
	snap.trusted = bundleTrustedOf(b)
	snap.folder = fp
	snap.t = b.t
	a.settingsUserRawMu.Unlock()
}

// invalidateLSPFolderCache drops the cached folder-settings read
// for b (folder-pref write path). UI thread.
func (a *App) invalidateLSPFolderCache(b *projectBundle) {
	if b == nil {
		return
	}
	a.settingsUserRawMu.Lock()
	if snap, ok := a.lspBundleSnaps[b]; ok {
		snap.folderRaw = nil
		snap.folderRawAt = time.Time{}
	}
	a.settingsUserRawMu.Unlock()
}

// prefsHash hashes the Prefs partition of s (canonical: Go maps
// marshal with sorted keys). Used to tell Prefs-only saves from
// State-only saves for didChangeConfiguration notification.
func prefsHash(s Settings) [sha256.Size]byte {
	prefs, _ := partitionSettingsMaps(s)
	data, _ := json.Marshal(prefs)
	return sha256.Sum256(data)
}

// refreshLSPUserSnapshot rebuilds the immutable user-settings
// snapshot (raw map + decoded map) from a.settings and records the
// current Prefs hash as the last-notified hash ONLY when
// markNotified is folded in by callers that apply external edits
// (see markPrefsNotified). Plain refreshes (New, setUserPref,
// saveSettings) keep the notified hash for saveSettings' own
// change detection. UI thread; safe to call on a bare App literal.
func (a *App) refreshLSPUserSnapshot() {
	raw := settingsJSONMap(a.settings)
	decoded := make(map[string]any, len(raw))
	for k, v := range raw {
		var val any
		if json.Unmarshal(v, &val) == nil {
			decoded[k] = val
		}
	}
	a.settingsUserRawMu.Lock()
	a.settingsUserRaw = raw
	a.lspUserConfig = decoded
	if a.lspLastPrefsHash == [sha256.Size]byte{} {
		a.lspLastPrefsHash = prefsHash(a.settings)
	}
	a.settingsUserRawMu.Unlock()
}

// markPrefsNotified advances the last-notified Prefs hash to the
// current a.settings Prefs without notifying servers (external-edit
// apply paths: the next server pull already sees the snapshot).
func (a *App) markPrefsNotified() {
	h := prefsHash(a.settings)
	a.settingsUserRawMu.Lock()
	a.lspLastPrefsHash = h
	a.settingsUserRawMu.Unlock()
}

// prefsChangedSinceNotified reports (and records) whether the
// current Prefs differ from the last notified hash. UI thread (reads
// a.settings via prefsHash; the hash fields are locked).
func (a *App) prefsChangedSinceNotified() bool {
	h := prefsHash(a.settings)
	a.settingsUserRawMu.Lock()
	defer a.settingsUserRawMu.Unlock()
	changed := h != a.lspLastPrefsHash
	a.lspLastPrefsHash = h
	return changed
}

// lspUserSnapshot returns the user raw/decoded snapshot maps. The
// decoded nested values are shared but immutable (refresh replaces
// the whole map, never mutates in place), so concurrent readers on
// LSP goroutines are safe.
func (a *App) lspUserSnapshot() (map[string]json.RawMessage, map[string]any) {
	a.settingsUserRawMu.RLock()
	defer a.settingsUserRawMu.RUnlock()
	if a.lspUserConfig == nil {
		// Bare App literal (tests) that never refreshed: build from
		// a.settings on this goroutine as the historical fallback.
		raw := settingsJSONMap(a.settings)
		decoded := make(map[string]any, len(raw))
		for k, v := range raw {
			var val any
			if json.Unmarshal(v, &val) == nil {
				decoded[k] = val
			}
		}
		return raw, decoded
	}
	return a.settingsUserRaw, a.lspUserConfig
}

// folderSettingsCached returns the folder raw map for snap,
// re-reading through t (captured under settingsUserRawMu by the
// caller; snap.t itself is only written under that lock) only when
// the cache is stale. The transport read happens WITHOUT holding
// the lock; concurrent misses may duplicate one read, which the
// TTL then collapses.
func (a *App) folderSettingsCached(snap *lspBundleSnapshot, t transport.Transport) map[string]json.RawMessage {
	a.settingsUserRawMu.RLock()
	if snap.folderRaw != nil && time.Since(snap.folderRawAt) < lspFolderCacheTTL {
		raw := snap.folderRaw
		a.settingsUserRawMu.RUnlock()
		return raw
	}
	a.settingsUserRawMu.RUnlock()
	rawMap, err := readFolderSettingsMap(t)
	if err != nil {
		return nil
	}
	a.settingsUserRawMu.Lock()
	snap.folderRaw = rawMap
	snap.folderRawAt = time.Now()
	a.settingsUserRawMu.Unlock()
	return rawMap
}

// effectiveConfigMap is the merged settings object behind
// lspConfigurationFunc, decoded to plain JSON values. Safe on any
// goroutine: it reads only locked snapshots (plus the documented
// fallback for never-registered bundles).
func (a *App) effectiveConfigMap(b *projectBundle) map[string]any {
	userRaw, userDecoded := a.lspUserSnapshot()
	out := make(map[string]any, len(userDecoded))
	for k, v := range userDecoded {
		out[k] = v
	}
	if b == nil {
		return out
	}
	a.settingsUserRawMu.RLock()
	snap := a.lspBundleSnaps[b]
	a.settingsUserRawMu.RUnlock()
	trusted := false
	var fp folderPrefs
	if snap != nil {
		a.settingsUserRawMu.RLock()
		trusted, fp = snap.trusted, snap.folder
		snapT := snap.t
		a.settingsUserRawMu.RUnlock()
		if trusted && snapT != nil {
			if rawMap := a.folderSettingsCached(snap, snapT); rawMap != nil {
				for k, raw := range rawMap {
					if _, known := userRaw[k]; known {
						continue
					}
					var v any
					if json.Unmarshal(raw, &v) == nil {
						out[k] = v
					}
				}
			}
		}
	} else {
		// Fallback (bundle never registered via lspConfigurationFunc):
		// read the bundle fields directly, as before snapshots existed.
		trusted = bundleTrustedOf(b)
		fp = b.folder
		if a.activeBundle == b {
			fp = a.folder
		}
		if trusted && b.t != nil {
			if rawMap, err := readFolderSettingsMap(b.t); err == nil {
				for k, raw := range rawMap {
					if _, known := userRaw[k]; known {
						continue
					}
					var v any
					if json.Unmarshal(raw, &v) == nil {
						out[k] = v
					}
				}
			}
		}
	}
	if !trusted {
		fp = folderPrefs{}
	}
	if fp.hasTheme {
		out["themeMode"] = fp.ThemeMode
	}
	if fp.hasSoftWrap {
		out["editorSoftWrap"] = fp.SoftWrap
	}
	if fp.hasTabSize {
		out["editorTabSize"] = fp.TabSize
	}
	if fp.hasColumnGuides {
		out["columnGuides"] = slices.Clone(fp.ColumnGuides)
	}
	if fp.hasFormatOnSave {
		out["formatOnSave"] = fp.FormatOnSave
	}
	if fp.hasOrganizeImportsOnSave {
		out["organizeImportsOnSave"] = fp.OrganizeImportsOnSave
	}
	if fp.hasFixAllOnSave {
		out["fixAllOnSave"] = fp.FixAllOnSave
	}
	return out
}
