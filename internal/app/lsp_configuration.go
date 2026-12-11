package app

import (
	"encoding/json"
	"slices"
)

// lspConfigurationFunc builds the workspace/configuration answer
// source for one bundle's LSP manager (T-0036). The section is a
// top-level JSON key of the merged effective settings object: a hit
// whose value is an object returns that object; a miss or a
// non-object value returns {}. An empty section returns the full
// merged object (so a server asking for everything gets the whole
// user configuration picture).
//
// Merge order (folder wins, matching the effective rules):
//   - user settings, marshaled whole via settingsJSONMap — the
//     complete configuration graph, NOT saveSettingsFile's
//     prefs/state partition (that split is a storage detail);
//   - folder keys the Settings schema does not know (custom
//     sections a user put in .vsgo/settings.json), read fresh
//     through the bundle transport via readFolderSettingsMap;
//   - folder-whitelisted keys the folder actually set, taken from
//     the bundle's folderPrefs (the active bundle reads a.folder,
//     which the settings panel keeps current).
//
// Known folder keys outside the whitelist do not override: the
// folder grammar for editor prefs stays the existing one.
func (a *App) lspConfigurationFunc(b *projectBundle) func(section string) any {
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

// effectiveConfigMap is the merged settings object behind
// lspConfigurationFunc, decoded to plain JSON values.
func (a *App) effectiveConfigMap(b *projectBundle) map[string]any {
	userRaw := settingsJSONMap(a.settings)
	out := make(map[string]any, len(userRaw))
	for k, raw := range userRaw {
		var v any
		if json.Unmarshal(raw, &v) == nil {
			out[k] = v
		}
	}
	if b == nil {
		return out
	}
	if b.t != nil && bundleTrustedOf(b) {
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
	fp := b.folder
	if a.activeBundle == b {
		fp = a.folder
	}
	if !bundleTrustedOf(b) {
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
