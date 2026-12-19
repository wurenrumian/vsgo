package app

import (
	"encoding/json"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/locales"
)

const (
	panelScopeUser   = "user"
	panelScopeFolder = "folder"
)

// zoomRowKey is the synthetic (State, non-schema) row's match key.
const zoomRowKey = "zoom"

// kbRowKey is the synthetic (Window, non-schema) Keyboard
const kbRowKey = "keyboardShortcuts"
const updateLastCheckedRowKey = "updatesLastChecked"
const updateCheckNowRowKey = "updatesCheckNow"

// zoomRowHint renders the manual Zoom row's hint from the zoom
func (a *App) zoomRowHint() string {
	return locales.SettingsRowHintZoom(
		a.commandKeyText("workbench.action.zoomIn"),
		a.commandKeyText("workbench.action.zoomOut"),
		a.commandKeyText("workbench.action.zoomReset"))
}

func (a *App) zoomRowEnglishHint() string {
	en := locales.In("en")
	return en.SettingsRowHintZoom(
		a.commandKeyText("workbench.action.zoomIn"),
		a.commandKeyText("workbench.action.zoomOut"),
		a.commandKeyText("workbench.action.zoomReset"))
}

// fontDefaultLabel is the editorFontFamily dropdown entry standing
func fontDefaultLabel() string { return locales.SettingsFontFamilyDefault() }

// isFontDefaultLabel reports whether s is the font-family default
// entry in any shipped locale, so a locale switch cannot strand the
// persistent select signal on a stale display string.
func isFontDefaultLabel(s string) bool {
	return s == locales.In("en").SettingsFontFamilyDefault() ||
		s == locales.In("zh-Hans").SettingsFontFamilyDefault()
}

// panelCategoryOrder is the rail's preferred category order; any
var panelCategoryOrder = []string{
	settingsCategoryAppearance, "fonts", settingsCategoryEditor,
	"git", settingsCategoryWindow, "general",
}

// settingsCategoryTitle localizes a panel category label; unknown
// categories fall back to the capitalized raw name.
func settingsCategoryTitle(cat string) string {
	switch cat {
	case settingsCategoryAppearance:
		return locales.SettingsCategoryAppearance()
	case settingsCategoryEditor:
		return locales.SettingsCategoryEditor()
	case settingsCategoryWindow:
		return locales.SettingsCategoryWindow()
	case settingsCategoryFonts:
		return locales.SettingsCategoryFonts()
	case settingsCategoryGit:
		return locales.SettingsCategoryGit()
	case settingsCategoryGeneral:
		return locales.SettingsCategoryGeneral()
	default:
		return panelCategoryLabel(cat)
	}
}

// settingsCategoryDescription is the short localized blurb shown under
// the content title; unknown categories have none.
func settingsCategoryDescription(cat string) string {
	switch cat {
	case settingsCategoryAppearance:
		return locales.SettingsCategoryDescAppearance()
	case settingsCategoryEditor:
		return locales.SettingsCategoryDescEditor()
	case settingsCategoryWindow:
		return locales.SettingsCategoryDescWindow()
	case settingsCategoryFonts:
		return locales.SettingsCategoryDescFonts()
	case settingsCategoryGit:
		return locales.SettingsCategoryDescGit()
	case settingsCategoryGeneral:
		return locales.SettingsCategoryDescGeneral()
	default:
		return ""
	}
}

// settingsPanelState is the panel's reactive state for one App.
type settingsPanelState struct {
	scope        *ui.Signal[int] // 0 = User, 1 = Folder
	cat          *ui.Signal[string]
	ver          *ui.Signal[int] // bumped after every panel write; rebuilds the card
	modifiedOnly *ui.Signal[bool]
	bools        map[string]*ui.Signal[bool]
	enums        map[string]*ui.Signal[string]
	texts        map[string]*ui.Signal[string]
	editing      string // texts-map id of the text field being edited ("" = none)
}

func (a *App) panelState() *settingsPanelState {
	if a.panelSt == nil {
		a.panelSt = &settingsPanelState{
			scope:        ui.NewSignal(0),
			cat:          ui.NewSignal(""),
			ver:          ui.NewSignal(0),
			modifiedOnly: ui.NewSignal(false),
			bools:        map[string]*ui.Signal[bool]{},
			enums:        map[string]*ui.Signal[string]{},
			texts:        map[string]*ui.Signal[string]{},
		}
	}
	return a.panelSt
}

// Control signal getters take the value to seed a just-created
func (st *settingsPanelState) boolSig(id string, initial bool) *ui.Signal[bool] {
	if sig, ok := st.bools[id]; ok {
		return sig
	}
	sig := ui.NewSignal(initial)
	st.bools[id] = sig
	return sig
}

func (st *settingsPanelState) enumSig(id string, initial string) *ui.Signal[string] {
	if sig, ok := st.enums[id]; ok {
		return sig
	}
	sig := ui.NewSignal(initial)
	st.enums[id] = sig
	return sig
}

func (st *settingsPanelState) textSig(id string, initial string) *ui.Signal[string] {
	if sig, ok := st.texts[id]; ok {
		return sig
	}
	sig := ui.NewSignal(initial)
	st.texts[id] = sig
	return sig
}

func (a *App) panelBump() {
	a.panelState().ver.Set(a.panelState().ver.Peek() + 1)
}

func (a *App) openSettings() {
	a.reloadSettingsIfChanged()
	st := a.panelState()
	st.scope.Set(0)
	st.cat.Set(a.panelFirstCategory(panelScopeUser))
	st.editing = ""
	st.modifiedOnly.Set(false)
	a.panelSyncSignals()
	a.settingsQuery.Set("")
	a.settingsOpen.Set(true)
}

func (a *App) closeSettings() {
	a.settingsOpen.Set(false)
	a.focusActiveEditor()
}

func (a *App) toggleSettings() {
	if a.settingsOpen.Peek() {
		a.closeSettings()
		return
	}
	a.openSettings()
}

// applyThemeNow re-applies the current effective theme. Called after
func (a *App) applyThemeNow() {
	if a.viewCtx == nil {
		a.syncWindowButtonsTheme()
		return
	}
	a.applyTheme(a.viewCtx)
}

// reloadSettingsIfChanged reloads the user settings file
func (a *App) reloadSettingsIfChanged() {
	if a.settingsFile == "" {
		return
	}
	info, err := os.Stat(a.settingsFile)
	if err != nil || !info.ModTime().After(a.settingsMod) {
		return
	}
	st := loadSettings(a.settingsFile)
	if hub := a.hub; hub != nil {
		prefs, _ := partitionSettingsMaps(st)
		hub.mu.Lock()
		hub.snapPrefs = prefs
		hub.mu.Unlock()
	}
	a.mergePrefsFromLoaded(st)
	a.settingsMod = info.ModTime()
	a.themeMode.Set(a.settings.ThemeMode)
	a.applyEditorPrefs()
	a.applyThemeNow()
	a.applyAppIcon()
	a.panelSyncSignals()
	a.panelBump()
}

// panelWriteScoped persists one setting key in scope and toasts on failure.
func (a *App) panelWriteScoped(key string, raw json.RawMessage, scope string) error {
	var err error
	if scope == panelScopeFolder {
		err = a.setFolderPref(key, raw)
	} else {
		err = a.setUserPref(key, raw)
	}
	if err != nil {
		a.toastError(locales.ToastSettingsError(key, err.Error()))
		a.panelSyncSignals()
		return err
	}
	a.panelSyncSignals()
	a.panelBump()
	return nil
}

// panelReset restores a row's default (User: write null; Folder:
// delete the key so it inherits) and offers Undo via the framework
func (a *App) panelReset(row settingsRow, scope string) {
	if row.ManualZoom {
		a.resetZoom()
		a.panelBump()
		return
	}
	key := row.Key()
	var prev json.RawMessage
	var undo func()
	if scope == panelScopeFolder {
		prev = a.panelEffectiveRaw(key) // folder value while set
		if err := a.clearFolderPref(key); err != nil {
			a.toastError(locales.ToastSettingsError(key, err.Error()))
			return
		}
		undo = func() {
			if err := a.setFolderPref(key, prev); err != nil {
				a.toastError(locales.ToastSettingsError(key, err.Error()))
			}
			a.panelSyncSignals()
			a.panelBump()
		}
	} else {
		prev = a.prefJSONValue(key)
		if err := a.setUserPref(key, json.RawMessage("null")); err != nil {
			a.toastError(locales.ToastSettingsError(key, err.Error()))
			return
		}
		undo = func() {
			if err := a.setUserPref(key, prev); err != nil {
				a.toastError(locales.ToastSettingsError(key, err.Error()))
			}
			a.panelSyncSignals()
			a.panelBump()
		}
	}
	a.panelSyncSignals()
	a.panelBump()
	a.panelUndoToast(locales.ToastSettingsReset(row.Title, key), undo)
}

// panelUndoToast displays a toast with an undo action.
func (a *App) panelUndoToast(msg string, undo func()) {
	if a.viewCtx != nil {
		a.viewCtx.ToastAction(msg, locales.ToastUndo(), undo)
		return
	}
	a.toastMsg(msg)
}

// nextThemeCycle is the panel/bypass theme cycle on the effective
func nextThemeCycle(mode string) string {
	switch mode {
	case "dark":
		return "light"
	case "light":
		return "system"
	default: // "", "system"
		return "dark"
	}
}

// cycleThemeSetting advances the theme by one step. When the folder
func (a *App) cycleThemeSetting() {
	next := nextThemeCycle(a.effectiveThemeMode())
	if a.folderHas("themeMode") {
		if err := a.setFolderPref("themeMode", jsonStringRaw(next)); err != nil {
			a.toastError(locales.ToastSettingsError("themeMode", err.Error()))
			return
		}
	} else if err := a.setUserPref("themeMode", jsonStringRaw(next)); err != nil {
		a.toastError(locales.ToastSettingsError("themeMode", err.Error()))
		return
	}
	a.panelBump()
}

// toggleWordWrapSetting flips word wrap. When the folder overrides
func (a *App) toggleWordWrapSetting() {
	if a.folderHas("editorSoftWrap") {
		next := !a.effectiveSoftWrapOn()
		if err := a.setFolderPref("editorSoftWrap", jsonBoolRaw(next)); err != nil {
			a.toastError(locales.ToastSettingsError("editorSoftWrap", err.Error()))
			return
		}
	} else {
		a.setWordWrapSetting(!a.effectiveSoftWrapOn())
	}
	a.panelBump()
}

// setSidebarVisible updates sidebar visibility as a manual toggle.
func (a *App) setSidebarVisible(visible bool) {
	a.noteManualSidebar()
	if err := a.setUserPref("sidebarHidden", jsonBoolRaw(!visible)); err != nil {
		a.toastError(locales.ToastSettingsError("sidebarHidden", err.Error()))
	}
}

// panelScopeBound reports the current scope for builds (tracked read).
func (a *App) panelScopeBound() string {
	if a.proj == nil {
		return panelScopeUser
	}
	if a.panelState().scope.Get() == 1 {
		return panelScopeFolder
	}
	return panelScopeUser
}

func panelSignalID(scope, key string) string { return scope + ":" + key }

// panelSyncSignals pushes current scope values into the persistent
func (a *App) panelSyncSignals() {
	st := a.panelState()
	for _, scope := range []string{panelScopeUser, panelScopeFolder} {
		for _, row := range a.allSettingsRows() {
			if row.ManualZoom {
				continue
			}
			key := row.Key()
			id := panelSignalID(scope, key)
			raw := a.panelScopeRaw(key, scope)
			switch row.Field.Kind {
			case settingsKindBool:
				if sig, ok := st.bools[id]; ok {
					if want := decodeBoolRaw(raw, key); sig.Peek() != want {
						sig.Set(want)
					}
				}
			case settingsKindEnum:
				if key != "themeMode" {
					if sig, ok := st.enums[id]; ok {
						if want := decodeStringRaw(raw); sig.Peek() != want {
							sig.Set(want)
						}
					}
				}
			case settingsKindText:
				if key == "editorFontFamily" {
					primary, fallback := splitFontStack(decodeStringRaw(raw))
					if sig, ok := st.enums[id]; ok {
						want := primary
						if want == "" {
							want = fontDefaultLabel()
						}
						if sig.Peek() != want {
							sig.Set(want)
						}
					}
					if sig, ok := st.texts[id]; ok && st.editing != id {
						if sig.Peek() != fallback {
							sig.Set(fallback)
						}
					}
					continue
				}
				if sig, ok := st.texts[id]; ok && st.editing != id {
					if want := decodeStringRaw(raw); sig.Peek() != want {
						sig.Set(want)
					}
				}
			case settingsKindList:
				if sig, ok := st.texts[id]; ok && st.editing != id {
					if want := formatGuidesText(decodeListRaw(raw)); sig.Peek() != want {
						sig.Set(want)
					}
				}
			}
		}
	}
}

// matchWords splits the query into lowercase words; empty = no filter.
func matchWords(query string) []string {
	return strings.Fields(strings.ToLower(query))
}

// settingsRowMatches indexes the key, both titles, both hints and
// both category labels so search works in English and the UI language.
func settingsRowMatches(row settingsRow, words []string) bool {
	hay := strings.ToLower(row.Key() + " " + row.Title + " " +
		settingsRowEnglishTitle(row.Key()) + " " + row.Hint() + " " +
		row.EnglishHint() +
		" " + row.Category() + " " + panelCategoryLabel(row.Category()) +
		" " + settingsCategoryTitle(row.Category()))
	for _, w := range words {
		if !strings.Contains(hay, w) {
			return false
		}
	}
	return true
}

// panelModifiedOnly reports the Modified filter (local UI state).
func (a *App) panelModifiedOnly() bool {
	st := a.panelState()
	return st.modifiedOnly != nil && st.modifiedOnly.Get()
}

// panelFilteredRows returns rows in scope matching every query word
// and, when the Modified filter is on, modified in that scope.
func (a *App) panelFilteredRows(scope string) []settingsRow {
	words := matchWords(a.settingsQuery.Get())
	modifiedOnly := a.panelModifiedOnly()
	var out []settingsRow
	for _, r := range a.rowsForScope(scope) {
		if modifiedOnly && !a.panelRowModified(r, scope) {
			continue
		}
		if settingsRowMatches(r, words) {
			out = append(out, r)
		}
	}
	return out
}

// panelDisplayCategory is the selected category, falling back to the
// scope's first category when the selection is stale or absent.
func (a *App) panelDisplayCategory(scope string) string {
	cat := a.panelState().cat.Get()
	rows := a.rowsForScope(scope)
	if cat == "" || !slices.ContainsFunc(rows, func(r settingsRow) bool { return r.Category() == cat }) {
		return a.panelFirstCategory(scope)
	}
	return cat
}

// panelCategoryVisibleRows is one category's rows after the Modified
// filter (query filtering lives in panelFilteredRows).
func (a *App) panelCategoryVisibleRows(scope, cat string) []settingsRow {
	var out []settingsRow
	for _, r := range a.rowsForScope(scope) {
		if r.Category() != cat {
			continue
		}
		if a.panelModifiedOnly() && !a.panelRowModified(r, scope) {
			continue
		}
		out = append(out, r)
	}
	return out
}

// panelCategoryCount is the rail's visible-row count for a category:
// rows surviving the current search query and Modified filter.
func (a *App) panelCategoryCount(cat, scope string) int {
	n := 0
	for _, r := range a.panelFilteredRows(scope) {
		if r.Category() == cat {
			n++
		}
	}
	return n
}

// panelFolderScopeDisabled reports whether Folder scope is unavailable
// (no project, or the project is not trusted).
func (a *App) panelFolderScopeDisabled() bool {
	return a.proj == nil || !a.activeTrusted()
}

func (a *App) panelFolderScopeTooltip() string {
	if a.proj == nil {
		return "Folder scope: open a project to edit folder settings"
	}
	return "Folder scope: locked — project not trusted, folder settings are not applied"
}

// panelHeaderTitle is the content column's title: search wins, then
// the Modified filter, then the selected category.
func (a *App) panelHeaderTitle() string {
	if strings.TrimSpace(a.settingsQuery.Get()) != "" {
		return locales.SettingsSearchResults()
	}
	if a.panelModifiedOnly() {
		return locales.SettingsModified()
	}
	return settingsCategoryTitle(a.panelDisplayCategory(a.panelScopeBound()))
}

// panelHeaderSubtitle is the line under the title: hit count while
// searching or filtering, else the category blurb plus its row count.
func (a *App) panelHeaderSubtitle() string {
	scope := a.panelScopeBound()
	if strings.TrimSpace(a.settingsQuery.Get()) != "" {
		return locales.SettingsCount(strconv.Itoa(len(a.panelFilteredRows(scope))))
	}
	if a.panelModifiedOnly() {
		return locales.SettingsCount(strconv.Itoa(len(a.panelCategoryVisibleRows(scope, a.panelDisplayCategory(scope)))))
	}
	cat := a.panelDisplayCategory(scope)
	n := len(a.panelCategoryVisibleRows(scope, cat))
	if desc := settingsCategoryDescription(cat); desc != "" {
		return desc + " · " + locales.SettingsCount(strconv.Itoa(n))
	}
	return locales.SettingsCount(strconv.Itoa(n))
}

// focusSettingsSearch moves keyboard focus to the panel search box.
func (a *App) focusSettingsSearch() { a.settingsInputEl.Focus() }

// panelOpenSettingsDisabled reports whether Open settings.json is
// unavailable in scope (no user file path, or no/untrusted project).
func (a *App) panelOpenSettingsDisabled(scope string) bool {
	if scope == panelScopeFolder {
		return a.proj == nil || a.bufs == nil || !a.activeTrusted()
	}
	return a.settingsFile == ""
}

// openPanelSettingsFile opens the current scope's settings file.
func (a *App) openPanelSettingsFile() {
	if a.panelScopeBound() == panelScopeFolder {
		a.openFolderSettings()
		return
	}
	a.openUserSettingsFile()
}
