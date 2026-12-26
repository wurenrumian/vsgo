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

type settingsRowText struct {
	title   func() string
	enTitle func(locales.Messages) string
	hint    func() string
	enHint  func(locales.Messages) string
}

var settingsRowTexts = map[string]settingsRowText{
	"themeMode":               {locales.SettingsRowThemeMode, locales.Messages.SettingsRowThemeMode, locales.SettingsRowHintThemeMode, locales.Messages.SettingsRowHintThemeMode},
	"appIcon":                 {locales.SettingsRowAppIcon, locales.Messages.SettingsRowAppIcon, locales.SettingsRowHintAppIcon, locales.Messages.SettingsRowHintAppIcon},
	"locale":                  {locales.SettingsRowLocale, locales.Messages.SettingsRowLocale, locales.SettingsRowHintLocale, locales.Messages.SettingsRowHintLocale},
	"editorSoftWrap":          {locales.SettingsRowEditorSoftWrap, locales.Messages.SettingsRowEditorSoftWrap, locales.SettingsRowHintEditorSoftWrap, locales.Messages.SettingsRowHintEditorSoftWrap},
	"editorTabSize":           {locales.SettingsRowEditorTabSize, locales.Messages.SettingsRowEditorTabSize, locales.SettingsRowHintEditorTabSize, locales.Messages.SettingsRowHintEditorTabSize},
	"editorFontSize":          {locales.SettingsRowEditorFontSize, locales.Messages.SettingsRowEditorFontSize, locales.SettingsRowHintEditorFontSize, locales.Messages.SettingsRowHintEditorFontSize},
	"uiFontSize":              {locales.SettingsRowUiFontSize, locales.Messages.SettingsRowUiFontSize, locales.SettingsRowHintUiFontSize, locales.Messages.SettingsRowHintUiFontSize},
	"uiFontFamily":            {locales.SettingsRowUiFontFamily, locales.Messages.SettingsRowUiFontFamily, locales.SettingsRowHintUiFontFamily, locales.Messages.SettingsRowHintUiFontFamily},
	"uiDensity":               {locales.SettingsRowUiDensity, locales.Messages.SettingsRowUiDensity, locales.SettingsRowHintUiDensity, locales.Messages.SettingsRowHintUiDensity},
	"sidebarHidden":           {locales.SettingsRowSidebarHidden, locales.Messages.SettingsRowSidebarHidden, locales.SettingsRowHintSidebarHidden, locales.Messages.SettingsRowHintSidebarHidden},
	"editorFontFamily":        {locales.SettingsRowEditorFontFamily, locales.Messages.SettingsRowEditorFontFamily, locales.SettingsRowHintEditorFontFamily, locales.Messages.SettingsRowHintEditorFontFamily},
	"editorFontWeight":        {locales.SettingsRowEditorFontWeight, locales.Messages.SettingsRowEditorFontWeight, locales.SettingsRowHintEditorFontWeight, locales.Messages.SettingsRowHintEditorFontWeight},
	"editorLineHeight":        {locales.SettingsRowEditorLineHeight, locales.Messages.SettingsRowEditorLineHeight, locales.SettingsRowHintEditorLineHeight, locales.Messages.SettingsRowHintEditorLineHeight},
	"editorFontFeatures":      {locales.SettingsRowEditorFontFeatures, locales.Messages.SettingsRowEditorFontFeatures, locales.SettingsRowHintEditorFontFeatures, locales.Messages.SettingsRowHintEditorFontFeatures},
	"columnGuides":            {locales.SettingsRowColumnGuides, locales.Messages.SettingsRowColumnGuides, locales.SettingsRowHintColumnGuides, locales.Messages.SettingsRowHintColumnGuides},
	"previewMermaid":          {locales.SettingsRowPreviewMermaid, locales.Messages.SettingsRowPreviewMermaid, locales.SettingsRowHintPreviewMermaid, locales.Messages.SettingsRowHintPreviewMermaid},
	"markdownPreviewMode":     {locales.SettingsRowMarkdownPreviewMode, locales.Messages.SettingsRowMarkdownPreviewMode, locales.SettingsRowHintMarkdownPreviewMode, locales.Messages.SettingsRowHintMarkdownPreviewMode},
	"editorStickyScroll":      {locales.SettingsRowEditorStickyScroll, locales.Messages.SettingsRowEditorStickyScroll, locales.SettingsRowHintEditorStickyScroll, locales.Messages.SettingsRowHintEditorStickyScroll},
	"editorStickyScrollDepth": {locales.SettingsRowEditorStickyScrollDepth, locales.Messages.SettingsRowEditorStickyScrollDepth, locales.SettingsRowHintEditorStickyScrollDepth, locales.Messages.SettingsRowHintEditorStickyScrollDepth},
	"editorMinimap":           {locales.SettingsRowEditorMinimap, locales.Messages.SettingsRowEditorMinimap, locales.SettingsRowHintEditorMinimap, locales.Messages.SettingsRowHintEditorMinimap},
	"formatOnSave":            {locales.SettingsRowFormatOnSave, locales.Messages.SettingsRowFormatOnSave, locales.SettingsRowHintFormatOnSave, locales.Messages.SettingsRowHintFormatOnSave},
	"organizeImportsOnSave":   {locales.SettingsRowOrganizeImportsOnSave, locales.Messages.SettingsRowOrganizeImportsOnSave, locales.SettingsRowHintOrganizeImportsOnSave, locales.Messages.SettingsRowHintOrganizeImportsOnSave},
	"fixAllOnSave":            {locales.SettingsRowFixAllOnSave, locales.Messages.SettingsRowFixAllOnSave, locales.SettingsRowHintFixAllOnSave, locales.Messages.SettingsRowHintFixAllOnSave},
	"autoSave":                {locales.SettingsRowAutoSave, locales.Messages.SettingsRowAutoSave, locales.SettingsRowHintAutoSave, locales.Messages.SettingsRowHintAutoSave},
	"searchOpenMode":          {locales.SettingsRowSearchOpenMode, locales.Messages.SettingsRowSearchOpenMode, locales.SettingsRowHintSearchOpenMode, locales.Messages.SettingsRowHintSearchOpenMode},
	"scmAllBranches":          {locales.SettingsRowScmAllBranches, locales.Messages.SettingsRowScmAllBranches, locales.SettingsRowHintScmAllBranches, locales.Messages.SettingsRowHintScmAllBranches},
	"confirmBeforeQuit":       {locales.SettingsRowConfirmBeforeQuit, locales.Messages.SettingsRowConfirmBeforeQuit, locales.SettingsRowHintConfirmBeforeQuit, locales.Messages.SettingsRowHintConfirmBeforeQuit},
	"restoreLastProject":      {locales.SettingsRowRestoreLastProject, locales.Messages.SettingsRowRestoreLastProject, locales.SettingsRowHintRestoreLastProject, locales.Messages.SettingsRowHintRestoreLastProject},
	"explorerAutoReveal":      {locales.SettingsRowExplorerAutoReveal, locales.Messages.SettingsRowExplorerAutoReveal, locales.SettingsRowHintExplorerAutoReveal, locales.Messages.SettingsRowHintExplorerAutoReveal},
	"updatesAutoCheck":        {locales.SettingsRowUpdatesAutoCheck, locales.Messages.SettingsRowUpdatesAutoCheck, locales.SettingsRowHintUpdatesAutoCheck, locales.Messages.SettingsRowHintUpdatesAutoCheck},
	"updatesAutoDownload":     {locales.SettingsRowUpdatesAutoDownload, locales.Messages.SettingsRowUpdatesAutoDownload, locales.SettingsRowHintUpdatesAutoDownload, locales.Messages.SettingsRowHintUpdatesAutoDownload},
	updateLastCheckedRowKey:   {locales.SettingsRowUpdatesLastChecked, locales.Messages.SettingsRowUpdatesLastChecked, locales.SettingsRowHintUpdatesLastChecked, locales.Messages.SettingsRowHintUpdatesLastChecked},
	updateCheckNowRowKey:      {locales.SettingsRowUpdatesCheckNow, locales.Messages.SettingsRowUpdatesCheckNow, locales.SettingsRowHintUpdatesCheckNow, locales.Messages.SettingsRowHintUpdatesCheckNow},
	zoomRowKey:                {locales.SettingsRowZoom, locales.Messages.SettingsRowZoom, nil, nil},
	kbRowKey:                  {locales.SettingsRowKeyboardShortcuts, locales.Messages.SettingsRowKeyboardShortcuts, locales.SettingsRowHintKeyboardShortcuts, locales.Messages.SettingsRowHintKeyboardShortcuts},
	"searchHistory":           {locales.SettingsRowSearchHistory, locales.Messages.SettingsRowSearchHistory, locales.SettingsRowHintSearchHistory, locales.Messages.SettingsRowHintSearchHistory},
}

// settingsRowTitle is the localized row title; unknown keys fall
// back to the camelCase humanization.
func settingsRowTitle(key string) string {
	if t, ok := settingsRowTexts[key]; ok && t.title != nil {
		return t.title()
	}
	return humanizeSettingsRowKey(key)
}

// settingsRowEnglishTitle is the source-language title regardless
// of UI locale, kept so search matches in both languages.
func settingsRowEnglishTitle(key string) string {
	if t, ok := settingsRowTexts[key]; ok && t.enTitle != nil {
		return t.enTitle(locales.In("en"))
	}
	return humanizeSettingsRowKey(key)
}

// settingsRowHint is the localized hint; the manual zoom row carries
// its hint on the row because it embeds live key texts.
func settingsRowHint(key string) string {
	if t, ok := settingsRowTexts[key]; ok && t.hint != nil {
		return t.hint()
	}
	return ""
}

// settingsRowEnglishHint is the source-language hint regardless of
// UI locale, kept so search matches in both languages.
func settingsRowEnglishHint(key string) string {
	if t, ok := settingsRowTexts[key]; ok && t.enHint != nil {
		return t.enHint(locales.In("en"))
	}
	return ""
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

// panelEffectiveRaw returns the effective JSON encoding of key.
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
