package app

import (
	"crypto/sha256"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"vsgo/internal/transport"
)

// lspConfigurationFunc builds the workspace/configuration answer
func (a *App) lspConfigurationFunc(b *projectBundle) func(section string) any {
	a.refreshLSPBundleSnapshot(b) // UI thread at materialize (project_bundle.go)
	return func(section string) any {
		return lookupConfigSection(a.effectiveConfigMap(b), section)
	}
}

// lookupConfigSection resolves an LSP configuration section from merged settings,
// supporting dotted section drill-down, VS Code-style flat dotted keys, and scalar values.
func lookupConfigSection(merged map[string]any, section string) any {
	if section == "" {
		return merged
	}
	if v, ok := merged[section]; ok {
		return v
	}
	parts := strings.Split(section, ".")
	var cur any = merged
	for i := 0; i < len(parts); i++ {
		m, ok := cur.(map[string]any)
		if !ok {
			return map[string]any{}
		}
		matched := false
		for j := len(parts); j > i; j-- {
			key := strings.Join(parts[i:j], ".")
			if next, exists := m[key]; exists {
				cur = next
				i = j - 1
				matched = true
				break
			}
		}
		if !matched {
			return map[string]any{}
		}
	}
	return cur
}

func isKnownVSGOSettingKey(k string) bool {
	if k == "schemaVersion" {
		return true
	}
	return slices.Contains(prefsKeys(), k) || slices.Contains(stateSettingKeys(), k)
}

func mergeConfigValue(base, overlay any) any {
	bm, bok := base.(map[string]any)
	om, ook := overlay.(map[string]any)
	if !bok || !ook {
		return overlay
	}
	merged := make(map[string]any, len(bm)+len(om))
	for k, v := range bm {
		merged[k] = v
	}
	for k, v := range om {
		if prev, exists := merged[k]; exists {
			merged[k] = mergeConfigValue(prev, v)
		} else {
			merged[k] = v
		}
	}
	return merged
}

// lspFolderCacheTTL bounds how long a folder settings read is
// reused across workspace/configuration requests. Folder edits made
const lspFolderCacheTTL = 500 * time.Millisecond

// lspBundleSnapshot is the UI-thread snapshot of one bundle's
type lspBundleSnapshot struct {
	trusted     bool
	folder      folderPrefs
	t           transport.Transport
	folderRaw   map[string]json.RawMessage
	folderRawAt time.Time
}

// refreshLSPBundleSnapshot records b's trusted/folder/transport for
// background readers. UI thread only (materialize, folder-pref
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
func prefsHash(s Settings) [sha256.Size]byte {
	prefs, _ := partitionSettingsMaps(s)
	data, _ := json.Marshal(prefs)
	return sha256.Sum256(data)
}

// refreshLSPUserSnapshot rebuilds the immutable user-settings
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
func (a *App) markPrefsNotified() {
	h := prefsHash(a.settings)
	a.settingsUserRawMu.Lock()
	a.lspLastPrefsHash = h
	a.settingsUserRawMu.Unlock()
}

// prefsChangedSinceNotified reports (and records) whether the
// current Prefs differ from the last notified hash. UI thread (reads
func (a *App) prefsChangedSinceNotified() bool {
	h := prefsHash(a.settings)
	a.settingsUserRawMu.Lock()
	defer a.settingsUserRawMu.Unlock()
	changed := h != a.lspLastPrefsHash
	a.lspLastPrefsHash = h
	return changed
}

// lspUserSnapshot returns the user raw/decoded snapshot maps. The
func (a *App) lspUserSnapshot() (map[string]json.RawMessage, map[string]any) {
	a.settingsUserRawMu.RLock()
	defer a.settingsUserRawMu.RUnlock()
	if a.lspUserConfig == nil {
		// Bare App literal (tests) that never refreshed: build from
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
func (a *App) effectiveConfigMap(b *projectBundle) map[string]any {
	_, userDecoded := a.lspUserSnapshot()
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
	applyFolderRaw := func(rawMap map[string]json.RawMessage) {
		for k, raw := range rawMap {
			if isKnownVSGOSettingKey(k) {
				continue
			}
			var v any
			if json.Unmarshal(raw, &v) == nil {
				if prev, exists := out[k]; exists {
					out[k] = mergeConfigValue(prev, v)
				} else {
					out[k] = v
				}
			}
		}
	}
	if snap != nil {
		a.settingsUserRawMu.RLock()
		trusted, fp = snap.trusted, snap.folder
		snapT := snap.t
		a.settingsUserRawMu.RUnlock()
		if trusted && snapT != nil {
			if rawMap := a.folderSettingsCached(snap, snapT); rawMap != nil {
				applyFolderRaw(rawMap)
			}
		}
	} else {
		// Fallback (bundle never registered via lspConfigurationFunc):
		trusted = bundleTrustedOf(b)
		fp = b.folder
		if a.activeBundle == b {
			fp = a.folder
		}
		if trusted && b.t != nil {
			if rawMap, err := readFolderSettingsMap(b.t); err == nil {
				applyFolderRaw(rawMap)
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
