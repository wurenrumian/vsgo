package app

import (
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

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

// changedCount is the rail badge: modified rows in the category.
func (a *App) changedCount(cat, scope string) int {
	n := 0
	for _, r := range a.rowsForScope(scope) {
		if r.Category() == cat && a.panelRowModified(r, scope) {
			n++
		}
	}
	return n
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

func (a *App) panelControlEl(row settingsRow, scope string, overridden bool) {
	if row.ManualZoom {
		a.panelZoomControl()
		return
	}
	if row.ManualKeybindings {
		ui.Button(locales.SettingsOpenEllipsis()).Style(styleBoxButton).Label("Keyboard Shortcuts…").
			OnClick(func() { a.openKeybindingsPage() })
		return
	}
	if row.ManualUpdate {
		a.panelUpdateControl(row)
		return
	}
	if row.ManualSearchHistory {
		a.panelSearchHistoryControl()
		return
	}
	switch row.Field.Kind {
	case settingsKindBool:
		a.panelBoolControl(row, scope, overridden)
	case settingsKindEnum:
		if row.Key() == "themeMode" {
			a.panelThemeControl(row, scope, overridden)
		} else {
			a.panelEnumControl(row, scope, overridden)
		}
	case settingsKindNumber:
		a.panelNumberControl(row, scope, overridden)
	case settingsKindText:
		if row.Key() == "editorFontFamily" {
			a.panelFontFamilyControl(row, scope, overridden)
		} else {
			a.panelTextControl(row, scope, overridden)
		}
	case settingsKindList:
		a.panelListControl(row, scope, overridden)
	default:
		ui.Text(decodeStringRaw(a.panelScopeRaw(row.Key(), scope))).
			Style(s.FontSize(13), s.TextColor(colChromeText))
	}
}

func (a *App) panelUpdateControl(row settingsRow) {
	if row.Key() == updateLastCheckedRowKey {
		ui.Text(func() string { return a.lastCheckedText() }).
			Style(s.FontSize(13), s.TextColor(colChromeText))
		return
	}
	btn := ui.Button(func() string {
		if a.updateCheckingSig().Get() {
			return locales.SettingsUpdateChecking()
		}
		return locales.SettingsUpdateCheckNow()
	}).Style(styleBoxButton).Label(locales.SettingsUpdateCheckNow())
	if a.updateCheckingSig().Peek() {
		btn.Disabled(true)
	}
	btn.OnClick(func() { a.checkForUpdatesNow() })
}
func (a *App) panelSearchHistoryControl() {
	btn := ui.Button(locales.SettingsClearSearchHistory()).Style(styleBoxButton).
		Label(locales.SettingsRowSearchHistory())
	if len(a.settings.SearchHistory) == 0 {
		btn.Disabled(true)
	}
	btn.OnClick(func() {
		a.clearSearchHistory()
		a.panelBump()
	})
}

// panelBoolControl is the framework Switch bound to a persistent
func (a *App) panelBoolControl(row settingsRow, scope string, overridden bool) {
	key := row.Key()
	st := a.panelState()
	sig := st.boolSig(panelSignalID(scope, key), decodeBoolRaw(a.panelScopeRaw(key, scope), key))
	first := true
	ui.Watch(func() bool { return sig.Get() }, func(v, _ bool) {
		if first {
			first = false
			return
		}
		if overridden || (key == "updatesAutoDownload" && !a.settings.UpdatesAutoCheck) || v == decodeBoolRaw(a.panelScopeRaw(key, scope), key) {
			return
		}
		_ = a.panelWriteScoped(key, jsonBoolRaw(v), scope)
	})
	ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
		sw := ui.Switch(sig, "").Label(row.Title + " toggle")
		if overridden {
			sw.Disabled(true).Tooltip(locales.SettingsOverriddenTooltip())
		} else if key == "updatesAutoDownload" && !a.settings.UpdatesAutoCheck {
			sw.Disabled(true)
		}
		ui.Text(func() string {
			if key == "sidebarHidden" {
				return visibleLabel(!sig.Get())
			}
			return onOffLabel(sig.Get())
		}).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.Width(42))
	})
}

func (a *App) panelThemeControl(row settingsRow, scope string, overridden bool) {
	choices := []struct {
		mode  string
		label string
	}{
		{"system", locales.SettingsEnumFollowSystem()},
		{"dark", locales.SettingsThemeDark()},
		{"light", locales.SettingsThemeLight()},
	}
	cur := func() string {
		if scope == panelScopeFolder {
			if m := decodeStringRaw(a.panelScopeRaw(row.Key(), scope)); m != "" {
				return m
			}
			return "system"
		}
		if m := a.effectiveThemeModeBound(); m != "" {
			return m
		}
		return "system"
	}
	ui.Row().Style(s.Height(28), s.Padding(2), s.Gap(2), s.Radius(radiusControl), s.Background(colButtonHover), s.NoShrink(true)).Children(func() {
		for _, ch := range choices {
			ch := ch
			btn := ui.Button(ch.label).Style(
				s.Radius(radiusControl), s.Padding(0, 10), s.BorderWidth(0), s.Cursor(s.CursorPointer), s.FontSize(13),
				s.Dynamic(func() s.Attr {
					if cur() == ch.mode {
						return s.Of(s.Background(colEditorBG), s.TextColor(colChromeText), s.FontWeight(s.Semibold))
					}
					return s.Of(s.Background(s.Transparent), s.TextColor(colChromeMuted), s.Hover(s.Background(colChromeHover)))
				}),
			).Label(ch.label)
			if overridden {
				btn.Disabled(true).Tooltip(locales.SettingsOverriddenTooltip())
			}
			btn.OnClick(func() {
				if overridden || cur() == ch.mode {
					return
				}
				_ = a.panelWriteScoped(row.Key(), jsonStringRaw(ch.mode), scope)
			})
		}
	})
}

// settingsEnumLabel is the localized display label for an enum's raw
// value; unknown keys/values fall back to the raw value string.
func settingsEnumLabel(key, value string) string {
	switch key {
	case "locale":
		switch value {
		case "":
			return locales.SettingsEnumFollowSystem()
		case "en":
			return locales.SettingsEnumEnglish()
		case "zh-Hans":
			return locales.SettingsEnumZhHans()
		}
	case "uiFontFamily":
		if value == "" {
			return locales.SettingsEnumSystemDefault()
		}
		return value
	case "uiDensity":
		switch value {
		case "":
			return locales.SettingsEnumFollowSystem()
		case "comfortable":
			return locales.SettingsEnumComfortable()
		case "compact":
			return locales.SettingsEnumCompact()
		}
	case "autoSave":
		switch value {
		case "off":
			return locales.SettingsEnumOff()
		case "afterDelay":
			return locales.SettingsEnumAfterDelay()
		case "onFocusChange":
			return locales.SettingsEnumOnFocusChange()
		}
	case "markdownPreviewMode":
		switch value {
		case "pane":
			return locales.MarkdownPreviewInEditor()
		case "tab":
			return locales.MarkdownPreviewInNewTab()
		case "side":
			return locales.MarkdownPreviewToSide()
		}
	case "appIcon":
		switch value {
		case "a1":
			return locales.SettingsEnumAppiconA1()
		case "a2":
			return locales.SettingsEnumAppiconA2()
		case "a3":
			return locales.SettingsEnumAppiconA3()
		case "a4":
			return locales.SettingsEnumAppiconA4()
		case "a5":
			return locales.SettingsEnumAppiconA5()
		case "b1":
			return locales.SettingsEnumAppiconB1()
		case "b2":
			return locales.SettingsEnumAppiconB2()
		case "b3":
			return locales.SettingsEnumAppiconB3()
		case "b4":
			return locales.SettingsEnumAppiconB4()
		case "b5":
			return locales.SettingsEnumAppiconB5()
		case "steel-blue-code":
			return locales.SettingsEnumAppiconSteelBlueCode()
		}
	}
	return value
}

// panelAppIconThumb is the small icon thumbnail shown beside the
// App Icon enum's friendly label (never when undecodable).
func panelAppIconThumb(id string) {
	if src := decodedAppIcon(id); src != nil {
		ui.Image(func() ui.ImageSource { return src }).Fit(ui.Contain).
			Style(s.Width(18), s.Height(18), s.Radius(4), s.NoShrink(true), s.Margin(0, 6, 0, 0))
	}
}

// panelEnumControl shows localized enum labels over raw values via
// ui.SelectBase, styled after ui.Select.
func (a *App) panelEnumControl(row settingsRow, scope string, overridden bool) {
	key := row.Key()
	st := a.panelState()
	sig := st.enumSig(panelSignalID(scope, key), decodeStringRaw(a.panelScopeRaw(key, scope)))
	first := true
	ui.Watch(func() string { return sig.Get() }, func(v, _ string) {
		if first {
			first = false
			return
		}
		if overridden || v == decodeStringRaw(a.panelScopeRaw(key, scope)) {
			return
		}
		_ = a.panelWriteScoped(key, jsonStringRaw(v), scope)
	})
	sel := ui.SelectBase(sig)
	trigger := sel.Trigger.Label(row.Title + " select")
	if overridden {
		trigger = trigger.Disabled(true).Tooltip(locales.SettingsOverriddenTooltip())
	}
	trigger.Style(styleBoxButton, s.Width(220), s.Height(28), s.Radius(radiusControl), s.FontSize(13), s.Justify(s.SpaceBetween))
	trigger.Children(func() {
		if key == "appIcon" {
			panelAppIconThumb(normalizeAppIcon(sig.Peek()))
		}
		label := ui.Text(func() string { return settingsEnumLabel(key, sig.Get()) }).Style(s.SingleLine(true))
		if key == "appIcon" {
			label.Style(s.Grow(1), s.MinWidth(0))
		}
		ui.Icon(iconChevronDown).Style(s.Width(14), s.Height(14), s.TextColor(colChromeMuted))
	})
	sel.Popup(func(panel ui.Element) {
		panel.Style(s.Background(colOverlayBG), s.Radius(radiusControl), s.Padding(4), s.Cursor(s.CursorDefault),
			s.Shadow(s.BoxShadow{Y: 12, Blur: 32, Color: s.RGBA(0, 0, 0, 0.35)}))
		for _, opt := range row.Field.Options {
			label := settingsEnumLabel(key, opt)
			sel.Item(opt).Label(label).Style(s.Padding(0, 8), s.Height(28), s.Radius(radiusControl),
				s.Cursor(s.CursorPointer), s.FontSize(13), s.TextColor(colChromeText),
				s.Focused(s.Background(colChromeHover)), s.Checked(s.FontWeight(s.Semibold))).Children(func() {
				ui.Text(func() string {
					if sig.Get() == opt {
						return "✓"
					}
					return ""
				}).Style(s.Width(12), s.NoShrink(true))
				if key == "appIcon" {
					panelAppIconThumb(opt)
				}
				ui.Text(label)
			})
		}
	})
}

// panelNumberDefault is the framework default a 0-sentinel displays
func panelNumberDefault(key string, f settingsField) float64 {
	switch key {
	case "editorTabSize":
		return 4
	case "editorStickyScrollDepth":
		return 2
	case "editorFontSize", "uiFontSize":
		return 13
	case "editorFontWeight":
		return 400
	case "editorLineHeight":
		return 1.5
	}
	if f.Min > 0 {
		return f.Min
	}
	return 0
}

func formatNumberValue(v float64, f settingsField) string {
	if f.Step >= 1 || v == math.Trunc(v) {
		return strconv.FormatInt(int64(math.Round(v)), 10)
	}
	return strconv.FormatFloat(v, 'g', -1, 64)
}

// panelNumberControl is the "− N +" stepper (the established
var styleStepperButton = s.Of(
	s.Height(22), s.Padding(0), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
	s.Background(s.Transparent), s.FontSize(15), s.TextColor(colChromeText),
	s.Hover(s.Background(colChromeHover)), s.Pressed(s.Background(colChromePressed)),
)

func (a *App) panelNumberControl(row settingsRow, scope string, overridden bool) {
	key := row.Key()
	f := row.Field
	raw := decodeNumRaw(a.panelScopeRaw(key, scope))
	base := raw
	if raw == 0 {
		base = panelNumberDefault(key, f)
	}
	step := f.Step
	if step == 0 {
		step = 1
	}
	apply := func(delta int) {
		if overridden {
			return
		}
		n := math.Round((base+float64(delta)*step)/step) * step
		if f.Min != 0 && n < f.Min {
			n = f.Min
		}
		if f.Max != 0 && n > f.Max {
			n = f.Max
		}
		var rawJSON json.RawMessage
		if step >= 1 {
			rawJSON = json.RawMessage(strconv.Itoa(int(math.Round(n))))
		} else {
			rawJSON = json.RawMessage(strconv.FormatFloat(n, 'g', -1, 64))
		}
		_ = a.panelWriteScoped(key, rawJSON, scope)
	}
	label := locales.SettingsDefault()
	if raw != 0 {
		label = formatNumberValue(raw, f)
	}
	ui.Row().Style(s.Height(28), s.Padding(0, 4), s.Gap(2), s.Align(s.Center),
		s.Background(colInputBG), s.Radius(radiusControl)).Children(func() {
		dec := ui.Button("-").Style(styleStepperButton, s.Width(30)).
			Label(row.Title + " decrease").
			Tooltip("Decrease").OnClick(func() { apply(-1) })
		ui.Text(label).
			Style(s.FontSize(13), s.TextColor(colChromeText), s.Width(54), s.TextAlign(s.Center))
		inc := ui.Button("+").Style(styleStepperButton, s.Width(30)).
			Label(row.Title + " increase").
			Tooltip("Increase").OnClick(func() { apply(1) })
		if overridden {
			dec.Disabled(true)
			inc.Disabled(true)
		}
	})
}

// panelZoomControl is the manual Window: Zoom stepper over the
// existing zoom levels (zoom.go); the level text is live-bound.
func (a *App) panelZoomControl() {
	ui.Row().Style(s.Height(28), s.Padding(0, 4), s.Gap(2), s.Align(s.Center),
		s.Background(colInputBG), s.Radius(radiusControl)).Children(func() {
		ui.Button("-").Style(styleStepperButton, s.Width(30)).
			Label("Window: Zoom decrease").Tooltip("Zoom out").
			OnClick(func() { a.zoomBy(-1); a.panelBump() })
		ui.Text(func() string { return zoomPercent(ui.Current().Zoom()) }).
			Style(s.FontSize(13), s.TextColor(colChromeText), s.Width(54), s.TextAlign(s.Center))
		ui.Button("+").Style(styleStepperButton, s.Width(30)).
			Label("Window: Zoom increase").Tooltip("Zoom in").
			OnClick(func() { a.zoomBy(1); a.panelBump() })
	})
}

// panelTextControl is a text field committed on Enter or focus
func (a *App) panelTextControl(row settingsRow, scope string, overridden bool) {
	key := row.Key()
	st := a.panelState()
	id := panelSignalID(scope, key)
	sig := st.textSig(id, decodeStringRaw(a.panelScopeRaw(key, scope)))
	commit := func() {
		if overridden || st.editing != id && sig.Peek() == decodeStringRaw(a.panelScopeRaw(key, scope)) {
			return
		}
		v := sig.Peek()
		if scope == panelScopeFolder && v == "" {
			if err := a.clearFolderPref(key); err != nil {
				a.toastError(locales.ToastSettingsError(key, err.Error()))
				return
			}
			a.panelBump()
			return
		}
		_ = a.panelWriteScoped(key, jsonStringRaw(v), scope)
	}
	input := ui.TextInput(sig)
	input.Placeholder("Value").Label(row.Title + " value")
	input.OnSubmit(commit)
	input.OnFocus(func(on bool) {
		if on {
			st.editing = id
		} else if st.editing == id {
			st.editing = ""
		}
	})
	el := input.Style(s.Width(220), s.Height(28), s.Radius(radiusControl),
		s.BorderWidth(0), s.Background(colInputBG))
	el.OnFocusLeave(commit)
	if overridden {
		el.Disabled(true).Tooltip(locales.SettingsOverriddenTooltip())
	}
}

// panelListControl edits an int list as one text line ("80, 100"):
// invalid tokens are ignored, empty commits an explicit [].
func (a *App) panelListControl(row settingsRow, scope string, overridden bool) {
	key := row.Key()
	st := a.panelState()
	id := panelSignalID(scope, key)
	sig := st.textSig(id, formatGuidesText(decodeListRaw(a.panelScopeRaw(key, scope))))
	commit := func() {
		if overridden {
			return
		}
		guides := parseGuidesText(sig.Peek())
		cur := decodeListRaw(a.panelScopeRaw(key, scope))
		if slices.Equal(guides, cur) {
			return
		}
		b, _ := json.Marshal(guides)
		_ = a.panelWriteScoped(key, b, scope)
	}
	input := ui.TextInput(sig)
	input.Placeholder("80, 100").Label(row.Title + " value")
	input.OnSubmit(commit)
	input.OnFocus(func(on bool) {
		if on {
			st.editing = id
		} else if st.editing == id {
			st.editing = ""
		}
	})
	el := input.Style(s.Width(220), s.Height(28), s.Radius(radiusControl),
		s.BorderWidth(0), s.Background(colInputBG))
	el.OnFocusLeave(commit)
	if overridden {
		el.Disabled(true).Tooltip(locales.SettingsOverriddenTooltip())
	}
}

// panelFontFamilyControl is the editorFontFamily specialization:
// a ui.Select over the framework's font families (monospaced
func (a *App) panelFontFamilyControl(row settingsRow, scope string, overridden bool) {
	key := row.Key()
	st := a.panelState()
	id := panelSignalID(scope, key)
	cur := decodeStringRaw(a.panelScopeRaw(key, scope))
	display := cur
	if display == "" {
		display = fontDefaultLabel()
	}
	sig := st.enumSig(id, display)
	textSig := st.textSig(id, cur)
	options := []string{}
	if cur != "" {
		options = append(options, cur)
	}
	for _, fam := range ui.FontFamilies() {
		if fam.Monospaced && !slices.Contains(options, fam.Name) {
			options = append(options, fam.Name)
		}
	}
	options = append(options, fontDefaultLabel())

	first := true
	ui.Watch(func() string { return sig.Get() }, func(v, _ string) {
		if first {
			first = false
			return
		}
		if overridden {
			return
		}
		stored := v
		if isFontDefaultLabel(v) {
			stored = ""
		}
		if stored == decodeStringRaw(a.panelScopeRaw(key, scope)) {
			return
		}
		_ = a.panelWriteScoped(key, jsonStringRaw(stored), scope)
	})
	commitText := func() {
		if overridden {
			return
		}
		v := textSig.Peek()
		if v == decodeStringRaw(a.panelScopeRaw(key, scope)) {
			return
		}
		_ = a.panelWriteScoped(key, jsonStringRaw(v), scope)
	}

	ui.Column().Style(s.Gap(6), s.Align(s.End)).Children(func() {
		sel := ui.Select(sig, options).Label(row.Title + " select")
		if overridden {
			sel.Disabled(true).Tooltip(locales.SettingsOverriddenTooltip())
		}
		sel.Style(s.Width(220), s.Height(28), s.Radius(radiusControl))
		input := ui.TextInput(textSig)
		input.Placeholder("Custom…").Label(row.Title + " custom value")
		input.OnSubmit(commitText)
		input.OnFocus(func(on bool) {
			if on {
				st.editing = id
			} else if st.editing == id {
				st.editing = ""
			}
		})
		el := input.Style(s.Width(220), s.Height(28), s.Radius(radiusControl),
			s.BorderWidth(0), s.Background(colInputBG))
		el.OnFocusLeave(commitText)
		if overridden {
			el.Disabled(true)
		}
	})
}

func onOffLabel(on bool) string {
	if on {
		return locales.SettingsOn()
	}
	return locales.SettingsOff()
}

func visibleLabel(visible bool) string {
	if visible {
		return locales.SettingsVisible()
	}
	return locales.SettingsHidden()
}
