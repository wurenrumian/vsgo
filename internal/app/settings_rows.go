package app

import (
	"encoding/json"
	"strconv"
	"strings"

	"vsgo/internal/locales"
)

// settingsRow is one panel line: a schema field plus its display
type settingsRow struct {
	Field               settingsField
	Title               string
	ManualZoom          bool
	ManualKeybindings   bool
	ManualUpdate        bool
	ManualSearchHistory bool
	manualHint          string
	manualHintEn        string
}

func (r settingsRow) Key() string { return r.Field.Key }
func (r settingsRow) Hint() string {
	if r.manualHint != "" {
		return r.manualHint
	}
	return settingsRowHint(r.Key())
}
func (r settingsRow) EnglishHint() string {
	if r.manualHintEn != "" {
		return r.manualHintEn
	}
	return settingsRowEnglishHint(r.Key())
}
func (r settingsRow) Category() string { return r.Field.Category }

// settingsRowTitle is the localized row title; unknown keys fall
// back to the camelCase humanization.
func settingsRowTitle(key string) string {
	switch key {
	case "themeMode":
		return locales.SettingsRowThemeMode()
	case "appIcon":
		return locales.SettingsRowAppIcon()
	case "locale":
		return locales.SettingsRowLocale()
	case "editorSoftWrap":
		return locales.SettingsRowEditorSoftWrap()
	case "editorTabSize":
		return locales.SettingsRowEditorTabSize()
	case "editorFontSize":
		return locales.SettingsRowEditorFontSize()
	case "uiFontSize":
		return locales.SettingsRowUiFontSize()
	case "uiFontFamily":
		return locales.SettingsRowUiFontFamily()
	case "uiDensity":
		return locales.SettingsRowUiDensity()
	case "sidebarHidden":
		return locales.SettingsRowSidebarHidden()
	case "editorFontFamily":
		return locales.SettingsRowEditorFontFamily()
	case "editorFontWeight":
		return locales.SettingsRowEditorFontWeight()
	case "editorLineHeight":
		return locales.SettingsRowEditorLineHeight()
	case "editorFontFeatures":
		return locales.SettingsRowEditorFontFeatures()
	case "columnGuides":
		return locales.SettingsRowColumnGuides()
	case "previewMermaid":
		return locales.SettingsRowPreviewMermaid()
	case "markdownPreviewMode":
		return locales.SettingsRowMarkdownPreviewMode()
	case "editorStickyScroll":
		return locales.SettingsRowEditorStickyScroll()
	case "editorStickyScrollDepth":
		return locales.SettingsRowEditorStickyScrollDepth()
	case "editorMinimap":
		return locales.SettingsRowEditorMinimap()
	case "formatOnSave":
		return locales.SettingsRowFormatOnSave()
	case "organizeImportsOnSave":
		return locales.SettingsRowOrganizeImportsOnSave()
	case "fixAllOnSave":
		return locales.SettingsRowFixAllOnSave()
	case "autoSave":
		return locales.SettingsRowAutoSave()
	case "searchOpenMode":
		return locales.SettingsRowSearchOpenMode()
	case "scmAllBranches":
		return locales.SettingsRowScmAllBranches()
	case "confirmBeforeQuit":
		return locales.SettingsRowConfirmBeforeQuit()
	case "restoreLastProject":
		return locales.SettingsRowRestoreLastProject()
	case "explorerAutoReveal":
		return locales.SettingsRowExplorerAutoReveal()
	case "updatesAutoCheck":
		return locales.SettingsRowUpdatesAutoCheck()
	case "updatesAutoDownload":
		return locales.SettingsRowUpdatesAutoDownload()
	case updateLastCheckedRowKey:
		return locales.SettingsRowUpdatesLastChecked()
	case updateCheckNowRowKey:
		return locales.SettingsRowUpdatesCheckNow()
	case zoomRowKey:
		return locales.SettingsRowZoom()
	case kbRowKey:
		return locales.SettingsRowKeyboardShortcuts()
	case "searchHistory":
		return locales.SettingsRowSearchHistory()
	default:
		return humanizeSettingsRowKey(key)
	}
}

// settingsRowEnglishTitle is the source-language title regardless
// of UI locale, kept so search matches in both languages.
func settingsRowEnglishTitle(key string) string {
	en := locales.In("en")
	switch key {
	case "themeMode":
		return en.SettingsRowThemeMode()
	case "appIcon":
		return en.SettingsRowAppIcon()
	case "locale":
		return en.SettingsRowLocale()
	case "editorSoftWrap":
		return en.SettingsRowEditorSoftWrap()
	case "editorTabSize":
		return en.SettingsRowEditorTabSize()
	case "editorFontSize":
		return en.SettingsRowEditorFontSize()
	case "uiFontSize":
		return en.SettingsRowUiFontSize()
	case "uiFontFamily":
		return en.SettingsRowUiFontFamily()
	case "uiDensity":
		return en.SettingsRowUiDensity()
	case "sidebarHidden":
		return en.SettingsRowSidebarHidden()
	case "editorFontFamily":
		return en.SettingsRowEditorFontFamily()
	case "editorFontWeight":
		return en.SettingsRowEditorFontWeight()
	case "editorLineHeight":
		return en.SettingsRowEditorLineHeight()
	case "editorFontFeatures":
		return en.SettingsRowEditorFontFeatures()
	case "columnGuides":
		return en.SettingsRowColumnGuides()
	case "previewMermaid":
		return en.SettingsRowPreviewMermaid()
	case "markdownPreviewMode":
		return en.SettingsRowMarkdownPreviewMode()
	case "editorStickyScroll":
		return en.SettingsRowEditorStickyScroll()
	case "editorStickyScrollDepth":
		return en.SettingsRowEditorStickyScrollDepth()
	case "editorMinimap":
		return en.SettingsRowEditorMinimap()
	case "formatOnSave":
		return en.SettingsRowFormatOnSave()
	case "organizeImportsOnSave":
		return en.SettingsRowOrganizeImportsOnSave()
	case "fixAllOnSave":
		return en.SettingsRowFixAllOnSave()
	case "autoSave":
		return en.SettingsRowAutoSave()
	case "searchOpenMode":
		return en.SettingsRowSearchOpenMode()
	case "scmAllBranches":
		return en.SettingsRowScmAllBranches()
	case "confirmBeforeQuit":
		return en.SettingsRowConfirmBeforeQuit()
	case "restoreLastProject":
		return en.SettingsRowRestoreLastProject()
	case "explorerAutoReveal":
		return en.SettingsRowExplorerAutoReveal()
	case "updatesAutoCheck":
		return en.SettingsRowUpdatesAutoCheck()
	case "updatesAutoDownload":
		return en.SettingsRowUpdatesAutoDownload()
	case updateLastCheckedRowKey:
		return en.SettingsRowUpdatesLastChecked()
	case updateCheckNowRowKey:
		return en.SettingsRowUpdatesCheckNow()
	case zoomRowKey:
		return en.SettingsRowZoom()
	case kbRowKey:
		return en.SettingsRowKeyboardShortcuts()
	case "searchHistory":
		return en.SettingsRowSearchHistory()
	default:
		return humanizeSettingsRowKey(key)
	}
}

// settingsRowHint is the localized hint; the manual zoom row carries
// its hint on the row because it embeds live key texts.
func settingsRowHint(key string) string {
	switch key {
	case "themeMode":
		return locales.SettingsRowHintThemeMode()
	case "appIcon":
		return locales.SettingsRowHintAppIcon()
	case "locale":
		return locales.SettingsRowHintLocale()
	case "editorSoftWrap":
		return locales.SettingsRowHintEditorSoftWrap()
	case "editorTabSize":
		return locales.SettingsRowHintEditorTabSize()
	case "editorFontSize":
		return locales.SettingsRowHintEditorFontSize()
	case "uiFontSize":
		return locales.SettingsRowHintUiFontSize()
	case "uiFontFamily":
		return locales.SettingsRowHintUiFontFamily()
	case "uiDensity":
		return locales.SettingsRowHintUiDensity()
	case "sidebarHidden":
		return locales.SettingsRowHintSidebarHidden()
	case "editorFontFamily":
		return locales.SettingsRowHintEditorFontFamily()
	case "editorFontWeight":
		return locales.SettingsRowHintEditorFontWeight()
	case "editorLineHeight":
		return locales.SettingsRowHintEditorLineHeight()
	case "editorFontFeatures":
		return locales.SettingsRowHintEditorFontFeatures()
	case "columnGuides":
		return locales.SettingsRowHintColumnGuides()
	case "previewMermaid":
		return locales.SettingsRowHintPreviewMermaid()
	case "markdownPreviewMode":
		return locales.SettingsRowHintMarkdownPreviewMode()
	case "editorStickyScroll":
		return locales.SettingsRowHintEditorStickyScroll()
	case "editorStickyScrollDepth":
		return locales.SettingsRowHintEditorStickyScrollDepth()
	case "editorMinimap":
		return locales.SettingsRowHintEditorMinimap()
	case "formatOnSave":
		return locales.SettingsRowHintFormatOnSave()
	case "organizeImportsOnSave":
		return locales.SettingsRowHintOrganizeImportsOnSave()
	case "fixAllOnSave":
		return locales.SettingsRowHintFixAllOnSave()
	case "autoSave":
		return locales.SettingsRowHintAutoSave()
	case "searchOpenMode":
		return locales.SettingsRowHintSearchOpenMode()
	case "scmAllBranches":
		return locales.SettingsRowHintScmAllBranches()
	case "confirmBeforeQuit":
		return locales.SettingsRowHintConfirmBeforeQuit()
	case "restoreLastProject":
		return locales.SettingsRowHintRestoreLastProject()
	case "explorerAutoReveal":
		return locales.SettingsRowHintExplorerAutoReveal()
	case kbRowKey:
		return locales.SettingsRowHintKeyboardShortcuts()
	case "searchHistory":
		return locales.SettingsRowHintSearchHistory()
	case "updatesAutoCheck":
		return locales.SettingsRowHintUpdatesAutoCheck()
	case "updatesAutoDownload":
		return locales.SettingsRowHintUpdatesAutoDownload()
	case updateLastCheckedRowKey:
		return locales.SettingsRowHintUpdatesLastChecked()
	case updateCheckNowRowKey:
		return locales.SettingsRowHintUpdatesCheckNow()
	default:
		return ""
	}
}

// settingsRowEnglishHint is the source-language hint regardless of
// UI locale, kept so search matches in both languages.
func settingsRowEnglishHint(key string) string {
	en := locales.In("en")
	switch key {
	case "themeMode":
		return en.SettingsRowHintThemeMode()
	case "appIcon":
		return en.SettingsRowHintAppIcon()
	case "locale":
		return en.SettingsRowHintLocale()
	case "editorSoftWrap":
		return en.SettingsRowHintEditorSoftWrap()
	case "editorTabSize":
		return en.SettingsRowHintEditorTabSize()
	case "editorFontSize":
		return en.SettingsRowHintEditorFontSize()
	case "uiFontSize":
		return en.SettingsRowHintUiFontSize()
	case "uiFontFamily":
		return en.SettingsRowHintUiFontFamily()
	case "uiDensity":
		return en.SettingsRowHintUiDensity()
	case "sidebarHidden":
		return en.SettingsRowHintSidebarHidden()
	case "editorFontFamily":
		return en.SettingsRowHintEditorFontFamily()
	case "editorFontWeight":
		return en.SettingsRowHintEditorFontWeight()
	case "editorLineHeight":
		return en.SettingsRowHintEditorLineHeight()
	case "editorFontFeatures":
		return en.SettingsRowHintEditorFontFeatures()
	case "columnGuides":
		return en.SettingsRowHintColumnGuides()
	case "previewMermaid":
		return en.SettingsRowHintPreviewMermaid()
	case "markdownPreviewMode":
		return en.SettingsRowHintMarkdownPreviewMode()
	case "editorStickyScroll":
		return en.SettingsRowHintEditorStickyScroll()
	case "editorStickyScrollDepth":
		return en.SettingsRowHintEditorStickyScrollDepth()
	case "editorMinimap":
		return en.SettingsRowHintEditorMinimap()
	case "formatOnSave":
		return en.SettingsRowHintFormatOnSave()
	case "organizeImportsOnSave":
		return en.SettingsRowHintOrganizeImportsOnSave()
	case "fixAllOnSave":
		return en.SettingsRowHintFixAllOnSave()
	case "autoSave":
		return en.SettingsRowHintAutoSave()
	case "searchOpenMode":
		return en.SettingsRowHintSearchOpenMode()
	case "scmAllBranches":
		return en.SettingsRowHintScmAllBranches()
	case "confirmBeforeQuit":
		return en.SettingsRowHintConfirmBeforeQuit()
	case "restoreLastProject":
		return en.SettingsRowHintRestoreLastProject()
	case "explorerAutoReveal":
		return en.SettingsRowHintExplorerAutoReveal()
	case kbRowKey:
		return en.SettingsRowHintKeyboardShortcuts()
	case "updatesAutoCheck":
		return en.SettingsRowHintUpdatesAutoCheck()
	case "searchHistory":
		return en.SettingsRowHintSearchHistory()
	case "updatesAutoDownload":
		return en.SettingsRowHintUpdatesAutoDownload()
	case updateLastCheckedRowKey:
		return en.SettingsRowHintUpdatesLastChecked()
	case updateCheckNowRowKey:
		return en.SettingsRowHintUpdatesCheckNow()
	default:
		return ""
	}
}

func humanizeSettingsRowKey(key string) string {
	var b strings.Builder
	for i, r := range key {
		if r >= 'A' && r <= 'Z' {
			if i > 0 {
				b.WriteByte(' ')
			}
			r = r - 'A' + 'a'
		}
		b.WriteRune(r)
	}
	out := b.String()
	if out == "" {
		return key
	}
	return strings.ToUpper(out[:1]) + out[1:]
}

// allSettingsRows returns every row the panel can show: one
func (a *App) allSettingsRows() []settingsRow {
	rows := make([]settingsRow, 0, len(settingsSchema)+1)
	for _, f := range settingsSchema {
		if f.Key == "searchHistory" {
			continue // shown as the manual Clear action row below
		}
		rows = append(rows, settingsRow{Field: f, Title: settingsRowTitle(f.Key)})
	}
	rows = append(rows, settingsRow{
		Field: settingsField{
			Key: zoomRowKey, Category: settingsCategoryWindow,
			Kind: settingsKindNumber,
		},
		Title:        settingsRowTitle(zoomRowKey),
		ManualZoom:   true,
		manualHint:   a.zoomRowHint(),
		manualHintEn: a.zoomRowEnglishHint(),
	})
	rows = append(rows, settingsRow{
		Field: settingsField{
			Key: kbRowKey, Category: settingsCategoryWindow,
			Kind: settingsKindText,
		},
		Title:             settingsRowTitle(kbRowKey),
		ManualKeybindings: true,
	})
	rows = append(rows, settingsRow{
		Field: settingsField{
			Key: updateLastCheckedRowKey, Category: settingsCategoryWindow,
			Kind: settingsKindText,
		},
		Title:        settingsRowTitle(updateLastCheckedRowKey),
		ManualUpdate: true,
	})
	rows = append(rows, settingsRow{
		Field: settingsField{
			Key: updateCheckNowRowKey, Category: settingsCategoryWindow,
			Kind: settingsKindText,
		},
		Title:        settingsRowTitle(updateCheckNowRowKey),
		ManualUpdate: true,
	})
	rows = append(rows, settingsRow{
		Field: settingsField{
			Key: "searchHistory", Category: settingsCategoryGeneral,
			Kind: settingsKindAction,
		},
		Title:               settingsRowTitle("searchHistory"),
		ManualSearchHistory: true,
	})
	return rows
}

// panelCategories is the derived category list in rail order:
// the preferred order first, then any schema-added categories
func (a *App) panelCategories() []string {
	seen := map[string]bool{}
	var firstSeen []string
	for _, r := range a.allSettingsRows() {
		if c := r.Category(); !seen[c] {
			seen[c] = true
			firstSeen = append(firstSeen, c)
		}
	}
	out := make([]string, 0, len(firstSeen))
	for _, c := range panelCategoryOrder {
		if seen[c] {
			out = append(out, c)
			delete(seen, c)
		}
	}
	for _, c := range firstSeen {
		if seen[c] {
			out = append(out, c)
		}
	}
	return out
}

func panelCategoryLabel(cat string) string {
	if cat == "" {
		return cat
	}
	return strings.ToUpper(cat[:1]) + cat[1:]
}

// rowsForScope filters rows the scope may edit/show: Folder shows
func (a *App) rowsForScope(scope string) []settingsRow {
	var out []settingsRow
	for _, r := range a.allSettingsRows() {
		if scope == panelScopeFolder && (r.ManualZoom || r.ManualKeybindings || r.ManualUpdate || r.ManualSearchHistory || !r.Field.Folder) {
			continue
		}
		out = append(out, r)
	}
	return out
}

// categoriesForScope is panelCategories restricted to categories
func (a *App) categoriesForScope(scope string) []string {
	have := map[string]bool{}
	for _, r := range a.rowsForScope(scope) {
		have[r.Category()] = true
	}
	var out []string
	for _, c := range a.panelCategories() {
		if have[c] {
			out = append(out, c)
		}
	}
	return out
}

func (a *App) panelFirstCategory(scope string) string {
	cats := a.categoriesForScope(scope)
	if len(cats) == 0 {
		return ""
	}
	return cats[0]
}

// panelRowModified reports whether a row diverges from its default in
// scope: Folder uses folderHas, User uses !isPrefDefault; the manual
// Zoom (stored zoom != 100%) and Keybindings (any keybindings.json
// row) rows follow the same rule in User scope.
func (a *App) panelRowModified(row settingsRow, scope string) bool {
	if row.ManualZoom {
		return scope == panelScopeUser && a.settings.Zoom != 0 && a.settings.Zoom != 1
	}
	if row.ManualKeybindings {
		return scope == panelScopeUser && len(a.kbModel.Rows) > 0
	}
	if row.ManualUpdate {
		return false
	}
	if row.ManualSearchHistory {
		return scope == panelScopeUser && len(a.settings.SearchHistory) > 0
	}
	if scope == panelScopeFolder {
		return a.folderHas(row.Key())
	}
	return !a.isPrefDefault(row.Key())
}

func jsonStringRaw(v string) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

func jsonBoolRaw(v bool) json.RawMessage {
	if v {
		return json.RawMessage("true")
	}
	return json.RawMessage("false")
}

// panelEffectiveRaw is the in-force encoding of a key (folder value
func (a *App) panelEffectiveRaw(key string) json.RawMessage {
	switch key {
	case "themeMode":
		return jsonStringRaw(a.effectiveThemeMode())
	case "editorSoftWrap":
		return jsonBoolRaw(a.effectiveSoftWrapOn())
	case "editorTabSize":
		return json.RawMessage(strconv.Itoa(a.effectiveTabSize()))
	case "editorStickyScrollDepth":
		return json.RawMessage(strconv.Itoa(a.effectiveEditorStickyScrollDepth()))
	case "uiFontSize":
		return json.RawMessage(strconv.Itoa(a.effectiveUiFontSize()))
	case "appIcon":
		return jsonStringRaw(a.effectiveAppIcon())
	case "columnGuides":
		b, _ := json.Marshal(a.effectiveColumnGuides())
		return b
	case "formatOnSave":
		return jsonBoolRaw(a.effectiveFormatOnSave())
	case "organizeImportsOnSave":
		return jsonBoolRaw(a.effectiveOrganizeImportsOnSave())
	case "fixAllOnSave":
		return jsonBoolRaw(a.effectiveFixAllOnSave())
	case "autoSave":
		return jsonStringRaw(a.effectiveAutoSave())
	case "searchOpenMode":
		return jsonStringRaw(a.effectiveSearchOpenMode())
	case "markdownPreviewMode":
		return jsonStringRaw(a.effectiveMarkdownPreviewMode())
	}
	return a.prefJSONValue(key)
}

// panelScopeRaw is the value a row displays in a scope: the folder
func (a *App) panelScopeRaw(key, scope string) json.RawMessage {
	if scope == panelScopeFolder && !a.folderHas(key) {
		return a.prefJSONValue(key)
	}
	return a.panelEffectiveRaw(key)
}

// panelBoolDefault is the display default for an absent (*bool-style)
func panelBoolDefault(key string) bool {
	switch key {
	case "previewMermaid", "restoreLastProject", "editorStickyScroll":
		return true
	}
	return false
}

func decodeBoolRaw(raw json.RawMessage, key string) bool {
	if len(raw) == 0 || string(raw) == "null" {
		return panelBoolDefault(key)
	}
	var v bool
	if err := json.Unmarshal(raw, &v); err != nil {
		return panelBoolDefault(key)
	}
	return v
}

func decodeNumRaw(raw json.RawMessage) float64 {
	if len(raw) == 0 || string(raw) == "null" {
		return 0
	}
	var v float64
	if err := json.Unmarshal(raw, &v); err != nil {
		return 0
	}
	return v
}

func decodeStringRaw(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var v string
	if err := json.Unmarshal(raw, &v); err != nil {
		return ""
	}
	return v
}

func decodeListRaw(raw json.RawMessage) []int {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var v []int
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil
	}
	return v
}

func formatGuidesText(guides []int) string {
	parts := make([]string, len(guides))
	for i, g := range guides {
		parts[i] = strconv.Itoa(g)
	}
	return strings.Join(parts, ", ")
}

// parseGuidesText parses "80, 100" (comma/space separated); invalid
func parseGuidesText(s string) []int {
	out := []int{}
	for _, tok := range strings.FieldsFunc(s, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t'
	}) {
		if n, err := strconv.Atoi(tok); err == nil {
			out = append(out, n)
		}
	}
	return out
}
