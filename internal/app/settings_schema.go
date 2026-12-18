package app

import (
	"reflect"
	"strings"
)

// settingsKind classifies a settings field's value shape. The settings
type settingsKind string

const (
	settingsKindBool   settingsKind = "bool"
	settingsKindEnum   settingsKind = "enum"
	settingsKindNumber settingsKind = "number"
	settingsKindText   settingsKind = "text"
	settingsKindAction settingsKind = "action"
	settingsKindList   settingsKind = "list"
)

// Settings categories. The Prefs fields span these; the panel groups
const (
	settingsCategoryAppearance = "appearance"
	settingsCategoryEditor     = "editor"
	settingsCategoryWindow     = "window"
	settingsCategoryFonts      = "fonts"
	settingsCategoryGit        = "git"
	settingsCategoryGeneral    = "general"
)

// settingsField is one row of the schema table: everything the app
type settingsField struct {
	Key      string       // JSON key in settings.json / .vsgo/settings.json
	Category string       // appearance | editor | window
	Kind     settingsKind // bool/enum/number/text/list
	Options  []string     // enum values (KindEnum only)
	Min      float64      // number range (KindNumber only); 0 = unset sentinel
	Max      float64
	Step     float64
	Folder   bool // a project folder's .vsgo/settings.json may override it
}

// settingsSchema is the complete Prefs key set. State keys
var settingsSchema = []settingsField{
	{
		Key: "themeMode", Category: settingsCategoryAppearance, Kind: settingsKindEnum,
		Options: []string{"system", "dark", "light"}, Folder: true,
	},
	{
		Key: "appIcon", Category: settingsCategoryAppearance, Kind: settingsKindEnum,
		Options: appIconIDs(), Folder: false,
	},
	{
		Key: "locale", Category: settingsCategoryAppearance, Kind: settingsKindEnum,
		Options: []string{"", "en", "zh-Hans"}, Folder: false,
	},
	{
		Key: "editorSoftWrap", Category: settingsCategoryEditor, Kind: settingsKindBool,
		Folder: true,
	},
	{
		Key: "editorTabSize", Category: settingsCategoryEditor, Kind: settingsKindNumber,
		Min: 0, Max: 32, Step: 1, Folder: true,
	},
	{
		Key: "editorFontSize", Category: settingsCategoryEditor, Kind: settingsKindNumber,
		Min: 9, Max: 24, Step: 1, Folder: false,
	},
	{
		Key: "uiFontSize", Category: settingsCategoryWindow, Kind: settingsKindNumber,
		Min: 11, Max: 16, Step: 1, Folder: false,
	},
	{
		Key: "uiFontFamily", Category: settingsCategoryWindow, Kind: settingsKindEnum,
		Options: uiFontFamilyOptions(), Folder: false,
	},
	{
		Key: "uiDensity", Category: settingsCategoryWindow, Kind: settingsKindEnum,
		Options: []string{"", "comfortable", "compact"}, Folder: false,
	},
	{
		Key: "sidebarHidden", Category: settingsCategoryWindow, Kind: settingsKindBool,
		Folder: false,
	},
	{
		Key: "updatesAutoCheck", Category: settingsCategoryWindow, Kind: settingsKindBool,
		Folder: false,
	},
	{
		Key: "updatesAutoDownload", Category: settingsCategoryWindow, Kind: settingsKindBool,
		Folder: false,
	},
	{
		Key: "editorFontFamily", Category: settingsCategoryFonts, Kind: settingsKindText,
		Folder: false,
	},
	{
		Key: "editorFontWeight", Category: settingsCategoryFonts, Kind: settingsKindNumber,
		Min: 100, Max: 900, Step: 100, Folder: false,
	},
	{
		Key: "editorLineHeight", Category: settingsCategoryFonts, Kind: settingsKindNumber,
		Min: 1, Max: 3, Step: 0.05, Folder: false,
	},
	{
		Key: "editorFontFeatures", Category: settingsCategoryFonts, Kind: settingsKindText,
		Folder: false,
	},
	{
		Key: "columnGuides", Category: settingsCategoryEditor, Kind: settingsKindList,
		Folder: true,
	},
	{
		Key: "previewMermaid", Category: settingsCategoryEditor, Kind: settingsKindBool,
		Folder: false,
	},
	{
		Key: "editorStickyScroll", Category: settingsCategoryEditor, Kind: settingsKindBool,
		Folder: true,
	},
	{
		Key: "editorStickyScrollDepth", Category: settingsCategoryEditor, Kind: settingsKindNumber,
		Min: 1, Max: 3, Step: 1, Folder: true,
	},
	{
		Key: "editorMinimap", Category: settingsCategoryEditor, Kind: settingsKindBool,
		Folder: false,
	},
	{
		Key: "formatOnSave", Category: settingsCategoryEditor, Kind: settingsKindBool,
		Folder: true,
	},
	{
		Key: "organizeImportsOnSave", Category: settingsCategoryEditor, Kind: settingsKindBool,
		Folder: true,
	},
	{
		Key: "fixAllOnSave", Category: settingsCategoryEditor, Kind: settingsKindBool,
		Folder: true,
	},
	{
		Key: "autoSave", Category: settingsCategoryEditor, Kind: settingsKindEnum,
		Options: []string{"off", "afterDelay", "onFocusChange"}, Folder: false,
	},
	{
		Key: "markdownPreviewMode", Category: settingsCategoryEditor, Kind: settingsKindEnum,
		Options: []string{"pane", "tab", "side"}, Folder: false,
	},
	{
		Key: "searchOpenMode", Category: settingsCategoryGeneral, Kind: settingsKindEnum,
		Options: []string{"side", "float"}, Folder: false,
	},
	{
		Key: "scmAllBranches", Category: settingsCategoryGit, Kind: settingsKindBool,
		Folder: false,
	},
	{
		Key: "confirmBeforeQuit", Category: settingsCategoryGeneral, Kind: settingsKindBool,
		Folder: false,
	},
	{
		Key: "restoreLastProject", Category: settingsCategoryGeneral, Kind: settingsKindBool,
		Folder: false,
	},
	{
		Key: "explorerAutoReveal", Category: settingsCategoryGeneral, Kind: settingsKindBool,
		Folder: false,
	},
	{
		Key: "searchHistory", Category: settingsCategoryGeneral, Kind: settingsKindAction,
		Folder: false,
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

// prefsKeys returns every Prefs JSON key, in schema order. These
func prefsKeys() []string {
	keys := make([]string, 0, len(settingsSchema))
	for _, f := range settingsSchema {
		keys = append(keys, f.Key)
	}
	return keys
}

// folderKeys returns the Prefs keys a project folder's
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

// stateSettingKeys returns every Settings JSON key that is neither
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

// settingsJSONKeys lists the JSON names of all Settings fields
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
