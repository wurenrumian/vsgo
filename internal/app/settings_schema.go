package app

import (
	"reflect"
	"strings"
)

// settingsKind classifies a settings field's value shape. The settings
// panel (a later batch) renders controls from these kinds; the schema
// here is the single source of truth those controls, the folder
// whitelist and the Prefs/State file split all read from.
type settingsKind string

const (
	settingsKindBool   settingsKind = "bool"
	settingsKindEnum   settingsKind = "enum"
	settingsKindNumber settingsKind = "number"
	settingsKindText   settingsKind = "text"
	settingsKindList   settingsKind = "list"
)

// Settings categories. The Prefs fields span these; the panel groups
// rows by category once it is rebuilt on the schema.
const (
	settingsCategoryAppearance = "appearance"
	settingsCategoryEditor     = "editor"
	settingsCategoryWindow     = "window"
	settingsCategoryFonts      = "fonts"
	settingsCategoryGit        = "git"
	settingsCategoryGeneral    = "general"
)

// settingsField is one row of the schema table: everything the app
// needs to know about a single persisted Prefs key without hardcoding
// the key in a second place (panel row, folder whitelist, file split).
//
// Min/Max/Step only apply to KindNumber. For number fields 0 is the
// "unset" sentinel outside the Min..Max range (see Hint): loadSettings
// normalizes an out-of-range nonzero value back to 0, so a stored 0
// always means "framework default", never a literal choice.
type settingsField struct {
	Key      string       // JSON key in settings.json / .vsgo/settings.json
	Category string       // appearance | editor | window
	Kind     settingsKind // bool/enum/number/text/list
	Options  []string     // enum values (KindEnum only)
	Min      float64      // number range (KindNumber only); 0 = unset sentinel
	Max      float64
	Step     float64
	Folder   bool   // a project folder's .vsgo/settings.json may override it
	Hint     string // one-line explanation; names the 0-sentinel where one exists
}

// settingsSchema is the complete Prefs key set. State keys
// (sidebarWidth, zoom, recents, sessions, ...) deliberately have no
// rows: they are window bookkeeping, not user preferences, and the
// file split derives them as "every other Settings JSON key"
// (stateSettingKeys). A test asserts this table covers exactly the
// Prefs group of Settings — no missing, no unknown, no duplicates.
var settingsSchema = []settingsField{
	{
		Key: "themeMode", Category: settingsCategoryAppearance, Kind: settingsKindEnum,
		Options: []string{"system", "dark", "light"}, Folder: true,
		Hint: "system follows the OS appearance; dark/light force a mode.",
	},
	{
		Key: "appIcon", Category: settingsCategoryAppearance, Kind: settingsKindEnum,
		Options: appIconIDs(), Folder: false,
		Hint: "Application icon, applied immediately to the window/Dock/taskbar icon and the in-app brand spots. The installed executable/desktop icon stays the default A3 (build-time resource). User-level only, no folder override; a3 is the default.",
	},
	{
		Key: "editorSoftWrap", Category: settingsCategoryEditor, Kind: settingsKindBool,
		Folder: true,
		Hint:   "Wrap long lines; absent means the framework default (off).",
	},
	{
		Key: "editorTabSize", Category: settingsCategoryEditor, Kind: settingsKindNumber,
		Min: 0, Max: 32, Step: 1, Folder: true,
		Hint: "Tab width 0-32; 0 = unset sentinel, the editor's per-language/auto default applies.",
	},
	{
		Key: "editorFontSize", Category: settingsCategoryEditor, Kind: settingsKindNumber,
		Min: 9, Max: 24, Step: 1, Folder: false,
		Hint: "Editor font size 9-24; 0 = unset sentinel, the framework default (13) applies. User-level only.",
	},
	{
		Key: "uiFontSize", Category: settingsCategoryWindow, Kind: settingsKindNumber,
		Min: 11, Max: 16, Step: 1, Folder: false,
		Hint: "Window UI font size 11-16; 0 = unset sentinel, the framework default (13) applies. Window-level, no folder override.",
	},
	{
		Key: "sidebarHidden", Category: settingsCategoryWindow, Kind: settingsKindBool,
		Folder: false,
		Hint:   "Activity-bar sidebar folded away. Window-level, no folder override.",
	},
	{
		Key: "editorFontFamily", Category: settingsCategoryFonts, Kind: settingsKindText,
		Folder: false,
		Hint:   "Code font family (comma list allowed); empty = framework default (monospace generic). Stored verbatim; a monospace generic tail is added at apply time.",
	},
	{
		Key: "editorFontWeight", Category: settingsCategoryFonts, Kind: settingsKindNumber,
		Min: 100, Max: 900, Step: 100, Folder: false,
		Hint: "0 = unset (400).",
	},
	{
		Key: "editorLineHeight", Category: settingsCategoryFonts, Kind: settingsKindNumber,
		Min: 1, Max: 3, Step: 0.05, Folder: false,
		Hint: "0 = unset sentinel, framework default 1.5 applies.",
	},
	{
		Key: "editorFontFeatures", Category: settingsCategoryFonts, Kind: settingsKindText,
		Folder: false,
		Hint:   "Comma-separated OpenType features, e.g. calt=0, liga=0; empty disables features.",
	},
	{
		Key: "columnGuides", Category: settingsCategoryEditor, Kind: settingsKindList,
		Folder: true,
		Hint:   "Column ruler positions (e.g. 80, 100); empty hides. Folder [] explicitly hides the user value.",
	},
	{
		Key: "previewMermaid", Category: settingsCategoryEditor, Kind: settingsKindBool,
		Folder: false,
		Hint:   "Render Mermaid diagrams in Markdown preview; off shows the fence source.",
	},
	{
		Key: "formatOnSave", Category: settingsCategoryEditor, Kind: settingsKindBool,
		Folder: true,
		Hint:   "Run Format Document as part of saving a file; absent means off.",
	},
	{
		Key: "organizeImportsOnSave", Category: settingsCategoryEditor, Kind: settingsKindBool,
		Folder: true,
		Hint:   "Run Organize Imports as part of saving a file; absent means off.",
	},
	{
		Key: "fixAllOnSave", Category: settingsCategoryEditor, Kind: settingsKindBool,
		Folder: true,
		Hint:   "Run Fix All (source.fixAll) as part of saving a file; absent means off.",
	},
	{
		Key: "scmAllBranches", Category: settingsCategoryGit, Kind: settingsKindBool,
		Folder: false,
		Hint:   "Source Control history includes commits from all branches and tags.",
	},
	{
		Key: "confirmBeforeQuit", Category: settingsCategoryGeneral, Kind: settingsKindBool,
		Folder: false,
		Hint:   "Ask before quitting the app.",
	},
	{
		Key: "restoreLastProject", Category: settingsCategoryGeneral, Kind: settingsKindBool,
		Folder: false,
		Hint:   "Reopen the last project on startup; absent = on.",
	},
}

// fieldOf returns the schema row for a JSON key, if it is a Prefs key.
func fieldOf(key string) (settingsField, bool) {
	for _, f := range settingsSchema {
		if f.Key == key {
			return f, true
		}
	}
	return settingsField{}, false
}

// prefsKeys returns every Prefs JSON key, in schema order. These are
// exactly the keys settings.json carries (plus schemaVersion).
func prefsKeys() []string {
	keys := make([]string, 0, len(settingsSchema))
	for _, f := range settingsSchema {
		keys = append(keys, f.Key)
	}
	return keys
}

// folderKeys returns the Prefs keys a project folder's
// .vsgo/settings.json may override (the folderPrefs whitelist).
func folderKeys() []string {
	var keys []string
	for _, f := range settingsSchema {
		if f.Folder {
			keys = append(keys, f.Key)
		}
	}
	return keys
}

// isFolderKey reports whether key may come from a folder settings file.
func isFolderKey(key string) bool {
	f, ok := fieldOf(key)
	return ok && f.Folder
}

// prefsKeySet is prefsKeys as a set, for partition lookups.
func prefsKeySet() map[string]bool {
	set := make(map[string]bool, len(settingsSchema))
	for _, f := range settingsSchema {
		set[f.Key] = true
	}
	return set
}

// stateSettingKeys returns every Settings JSON key that is neither a
// Prefs key nor schemaVersion: the State group state.json carries.
// Deriving it from the struct keeps the split data-driven — a new
// State field goes to state.json with no schema change, and a new
// Prefs field goes to settings.json by adding one schema row.
func stateSettingKeys() []string {
	prefs := prefsKeySet()
	var keys []string
	for _, key := range settingsJSONKeys() {
		if key == "schemaVersion" || prefs[key] {
			continue
		}
		keys = append(keys, key)
	}
	return keys
}

// settingsJSONKeys lists the JSON names of all Settings fields, in
// struct order, skipping tagless/"-" fields.
func settingsJSONKeys() []string {
	t := reflect.TypeOf(Settings{})
	keys := make([]string, 0, t.NumField())
	for i := range t.NumField() {
		tag := t.Field(i).Tag.Get("json")
		if tag == "" || tag == "-" {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		if name != "" {
			keys = append(keys, name)
		}
	}
	return keys
}
