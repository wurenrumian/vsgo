package app

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Settings panel: a floating card opened with Ctrl+, in the picker's
// visual register (absolute overlay, Esc closes). Rows are derived
// from settingsSchema (the single source of truth): the left rail
// lists categories with modified-count badges, the main area shows
// the selected category's rows (or cross-category search results),
// and every write goes through setUserPref / setFolderPref /
// clearFolderPref so applySettingsKey side effects stay in one place.
//
// Scopes: "User" edits settings.json; "Folder" (only with a project
// open) edits the project's .vsgo/settings.json through its
// Transport and shows only schema Folder=true keys. In the User
// scope a folder-overridden row shows the effective value with a
// "folder" badge and a disabled control, as before.
//
// Panel-local UI state (scope, category, control signals) lives in
// a per-App field rather than a package registry (T-0050 A4
// tranche 1; was a sync.Map keyed by *App, which retained every
// closed App forever): the struct field keeps every panel signal
// together with the panel that reads them, and a second App in the
// same process shares none of it. Lazy-initialized by panelState
// (App literals in tests bypass New).

const (
	panelScopeUser   = "user"
	panelScopeFolder = "folder"
)

// zoomRowKey is the synthetic (State, non-schema) row's match key.
const zoomRowKey = "zoom"

// kbRowKey is the synthetic (Window, non-schema) Keyboard
// Shortcuts row's match key (B3), beside the manual Zoom row.
const kbRowKey = "keyboardShortcuts"

// zoomRowHint renders the manual Zoom row's hint from the zoom
// commands' registered chords (no hand-written keybinding text).
func (a *App) zoomRowHint() string {
	return fmt.Sprintf("Window zoom level; %s / %s step, %s resets.",
		a.commandKeyText("workbench.action.zoomIn"),
		a.commandKeyText("workbench.action.zoomOut"),
		a.commandKeyText("workbench.action.zoomReset"))
}

// fontDefaultLabel is the editorFontFamily dropdown entry standing
// for the stored empty value (framework monospace generic).
const fontDefaultLabel = "Default (monospace generic)"

// panelCategoryOrder is the rail's preferred category order; any
// category the schema adds later slots in after these, in schema
// order, so the rail is fully derived from the schema.
var panelCategoryOrder = []string{
	settingsCategoryAppearance, "fonts", settingsCategoryEditor,
	"git", settingsCategoryWindow, "general",
}

// settingsPanelState is the panel's reactive state for one App.
type settingsPanelState struct {
	scope   *ui.Signal[int] // 0 = User, 1 = Folder
	cat     *ui.Signal[string]
	ver     *ui.Signal[int] // bumped after every panel write; rebuilds the card
	bools   map[string]*ui.Signal[bool]
	enums   map[string]*ui.Signal[string]
	texts   map[string]*ui.Signal[string]
	editing string // texts-map id of the text field being edited ("" = none)
}

func (a *App) panelState() *settingsPanelState {
	if a.panelSt == nil {
		a.panelSt = &settingsPanelState{
			scope: ui.NewSignal(0),
			cat:   ui.NewSignal(""),
			ver:   ui.NewSignal(0),
			bools: map[string]*ui.Signal[bool]{},
			enums: map[string]*ui.Signal[string]{},
			texts: map[string]*ui.Signal[string]{},
		}
	}
	return a.panelSt
}

// Control signal getters take the value to seed a just-created
// signal with: the panel owns these signals (not the App struct),
// and seeding at creation keeps view bodies free of signal writes.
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

// --- open/close (unchanged contract) ---

func (a *App) openSettings() {
	// Re-read the user file first: an editor outside vsgo may have
	// changed it (fsnotify also applies external edits live; the
	// mtime path stays as the open-time fallback).
	a.reloadSettingsIfChanged()
	st := a.panelState()
	st.scope.Set(0)
	st.cat.Set(a.panelFirstCategory(panelScopeUser))
	st.editing = ""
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

// applyThemeNow re-applies the current effective theme. Called after a
// project opens (its folder settings may force a mode). It uses the
// window context captured by View, so calls that run outside a View
// build (a direct openProject in a test) still work; before the first
// View there is nothing to theme.
func (a *App) applyThemeNow() {
	if a.viewCtx == nil {
		return
	}
	a.applyTheme(a.viewCtx)
}

// reloadSettingsIfChanged reloads the user settings file when it was
// modified after our last load/save. Signals that mirror settings are
// refreshed and editor/theme preferences re-applied; the folder
// override (a separate project file) is untouched. The panel (when
// open) rebuilds via the ver bump; no extra toast is shown here.
func (a *App) reloadSettingsIfChanged() {
	if a.settingsFile == "" {
		return
	}
	info, err := os.Stat(a.settingsFile)
	if err != nil || !info.ModTime().After(a.settingsMod) {
		return
	}
	st := loadSettings(a.settingsFile)
	// Prefs-only merge (settings_watch.go): live State survives, and
	// the Prefs merge snapshot advances with the external edit so it
	// is never mistaken for local dirty keys on the next save.
	a.mergePrefsFromLoaded(st)
	a.settingsMod = info.ModTime()
	a.setSidebarWidth(a.settings.SidebarWidth)
	a.setBottomPanelHeight(a.settings.BottomPanelHeight)
	a.sidebarVisible.Set(!a.settings.SidebarHidden)
	a.themeMode.Set(a.settings.ThemeMode)
	a.applyEditorPrefs()
	a.applyThemeNow()
	a.applyAppIcon()
	a.panelSyncSignals()
	a.panelBump()
}

// --- row model, derived from the schema ---

// settingsRow is one panel line: a schema field plus its display
// title. The manual Zoom row carries a synthesized field (State,
// not a Prefs schema row) and ManualZoom=true.
type settingsRow struct {
	Field      settingsField
	Title      string
	ManualZoom bool
	// ManualKeybindings marks the synthetic Keyboard Shortcuts
	// row (B3): a plain button opening the keybindings page.
	ManualKeybindings bool
}

func (r settingsRow) Key() string      { return r.Field.Key }
func (r settingsRow) Hint() string     { return r.Field.Hint }
func (r settingsRow) Category() string { return r.Field.Category }

// settingsRowTitles overrides the camelCase humanization for keys
// whose display title is established UI copy.
var settingsRowTitles = map[string]string{
	"themeMode":             "Theme",
	"appIcon":               "App Icon",
	"editorSoftWrap":        "Word Wrap",
	"editorTabSize":         "Tab Size",
	"editorFontSize":        "Editor Font Size",
	"uiFontSize":            "UI Font Size",
	"sidebarHidden":         "Sidebar",
	"editorFontFamily":      "Editor Font Family",
	"editorFontWeight":      "Editor Font Weight",
	"editorLineHeight":      "Editor Line Height",
	"editorFontFeatures":    "Editor Font Features",
	"columnGuides":          "Column Guides",
	"previewMermaid":        "Mermaid Preview",
	"formatOnSave":          "Format on Save",
	"organizeImportsOnSave": "Organize Imports on Save",
	"fixAllOnSave":          "Fix All on Save",
	"scmAllBranches":        "All Branches (SCM)",
	"confirmBeforeQuit":     "Confirm Before Quit",
	"restoreLastProject":    "Restore Last Project",
	zoomRowKey:              "Window: Zoom",
	kbRowKey:                "Keyboard Shortcuts",
}

func settingsRowTitle(key string) string {
	if t, ok := settingsRowTitles[key]; ok {
		return t
	}
	// Humanize camelCase: "fooBar" -> "Foo Bar".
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

// allSettingsRows returns every row the panel can show: one per
// schema field (schema order), plus the manual Zoom row.
func (a *App) allSettingsRows() []settingsRow {
	rows := make([]settingsRow, 0, len(settingsSchema)+1)
	for _, f := range settingsSchema {
		rows = append(rows, settingsRow{Field: f, Title: settingsRowTitle(f.Key)})
	}
	rows = append(rows, settingsRow{
		Field: settingsField{
			Key: zoomRowKey, Category: settingsCategoryWindow,
			Kind: settingsKindNumber, Hint: a.zoomRowHint(),
		},
		Title:      settingsRowTitle(zoomRowKey),
		ManualZoom: true,
	})
	rows = append(rows, settingsRow{
		Field: settingsField{
			Key: kbRowKey, Category: settingsCategoryWindow,
			Kind: settingsKindText, Hint: "Open the Keyboard Shortcuts page: reassign, reset, and inspect conflicts.",
		},
		Title:             settingsRowTitle(kbRowKey),
		ManualKeybindings: true,
	})
	return rows
}

// panelCategories is the derived category list in rail order:
// the preferred order first, then any schema-added categories in
// first-seen (schema) order.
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
// only schema Folder=true rows (Zoom and the Keyboard Shortcuts
// button are window State, never folder — the ManualZoom rule).
func (a *App) rowsForScope(scope string) []settingsRow {
	var out []settingsRow
	for _, r := range a.allSettingsRows() {
		if scope == panelScopeFolder && (r.ManualZoom || r.ManualKeybindings || !r.Field.Folder) {
			continue
		}
		out = append(out, r)
	}
	return out
}

// categoriesForScope is panelCategories restricted to categories
// that have at least one row in the scope.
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

// changedCount is the rail badge: User scope counts keys diverged
// from their default; Folder scope counts keys the folder sets.
func (a *App) changedCount(cat, scope string) int {
	n := 0
	for _, r := range a.rowsForScope(scope) {
		if r.Category() != cat || r.ManualZoom {
			continue
		}
		if scope == panelScopeFolder {
			if a.folderHas(r.Key()) {
				n++
			}
		} else if !a.isPrefDefault(r.Key()) {
			n++
		}
	}
	return n
}

// --- effective/display values per scope ---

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
// when the folder sets it, else the user value), marshaled from the
// effective accessors for folder-capable keys so no folderprefs
// internals are needed.
func (a *App) panelEffectiveRaw(key string) json.RawMessage {
	switch key {
	case "themeMode":
		return jsonStringRaw(a.effectiveThemeMode())
	case "editorSoftWrap":
		return jsonBoolRaw(a.effectiveSoftWrapOn())
	case "editorTabSize":
		return json.RawMessage(strconv.Itoa(a.effectiveTabSize()))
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
	}
	return a.prefJSONValue(key)
}

// panelScopeRaw is the value a row displays in a scope: the folder
// scope shows the folder value when set, else the inherited user
// value; the user scope shows the effective value.
func (a *App) panelScopeRaw(key, scope string) json.RawMessage {
	if scope == panelScopeFolder && !a.folderHas(key) {
		return a.prefJSONValue(key)
	}
	return a.panelEffectiveRaw(key)
}

// panelBoolDefault is the display default for an absent (*bool-style)
// bool key: previewMermaid and restoreLastProject default on.
func panelBoolDefault(key string) bool {
	switch key {
	case "previewMermaid", "restoreLastProject":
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
// tokens are ignored, an empty result is an explicit empty list.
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

// --- writes: the only paths panel/bypass edits take ---

// panelWriteScoped writes one key in a scope; failures toast (never
// silent) and the caller-visible error is returned.
func (a *App) panelWriteScoped(key string, raw json.RawMessage, scope string) error {
	var err error
	if scope == panelScopeFolder {
		err = a.setFolderPref(key, raw)
	} else {
		err = a.setUserPref(key, raw)
	}
	if err != nil {
		a.toastError(fmt.Sprintf("Settings: %s: %v", key, err))
		a.panelSyncSignals()
		return err
	}
	a.panelBump()
	return nil
}

// panelReset restores a row's default (User: write null; Folder:
// delete the key so it inherits) and offers Undo via the framework
// toast action.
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
			a.toastError(fmt.Sprintf("Settings: %s: %v", key, err))
			return
		}
		undo = func() {
			if err := a.setFolderPref(key, prev); err != nil {
				a.toastError(fmt.Sprintf("Settings: %s: %v", key, err))
			}
			a.panelSyncSignals()
			a.panelBump()
		}
	} else {
		prev = a.prefJSONValue(key)
		if err := a.setUserPref(key, json.RawMessage("null")); err != nil {
			a.toastError(fmt.Sprintf("Settings: %s: %v", key, err))
			return
		}
		undo = func() {
			if err := a.setUserPref(key, prev); err != nil {
				a.toastError(fmt.Sprintf("Settings: %s: %v", key, err))
			}
			a.panelSyncSignals()
			a.panelBump()
		}
	}
	a.panelSyncSignals()
	a.panelBump()
	a.panelUndoToast(fmt.Sprintf("Reset %s (%s)", row.Title, key), undo)
}

// panelUndoToast shows an action toast (framework ToastAction
// carries an Undo button, 8s); without a window context it degrades
// to a plain toast.
func (a *App) panelUndoToast(msg string, undo func()) {
	if a.viewCtx != nil {
		a.viewCtx.ToastAction(msg, "Undo", undo)
		return
	}
	a.toastMsg(msg)
}

// nextThemeCycle is the panel/bypass theme cycle on the effective
// mode: system (-> dark) -> light -> system.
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
// overrides themeMode it writes the folder file (next step from the
// effective mode); otherwise it writes the user preference. This is
// the single writer behind the activity-bar theme button and bypass
// toggling; failures toast.
func (a *App) cycleThemeSetting() {
	next := nextThemeCycle(a.effectiveThemeMode())
	if a.folderHas("themeMode") {
		if err := a.setFolderPref("themeMode", jsonStringRaw(next)); err != nil {
			a.toastError(fmt.Sprintf("Settings: themeMode: %v", err))
			return
		}
	} else if err := a.setUserPref("themeMode", jsonStringRaw(next)); err != nil {
		a.toastError(fmt.Sprintf("Settings: themeMode: %v", err))
		return
	}
	a.panelBump()
}

// toggleWordWrapSetting flips word wrap. When the folder overrides
// editorSoftWrap it writes the negated effective value to the folder
// file; otherwise it takes the existing user-level path. Single
// writer behind Alt+Z and the palette wrap toggle's panel-side
// entry; failures toast.
func (a *App) toggleWordWrapSetting() {
	if a.folderHas("editorSoftWrap") {
		next := !a.effectiveSoftWrapOn()
		if err := a.setFolderPref("editorSoftWrap", jsonBoolRaw(next)); err != nil {
			a.toastError(fmt.Sprintf("Settings: editorSoftWrap: %v", err))
			return
		}
	} else {
		a.setWordWrapSetting(!a.effectiveSoftWrapOn())
	}
	a.panelBump()
}

// setSidebarVisible keeps its historical signature (manual sidebar
// toggle paths and tests call it); the write itself now goes
// through setUserPref like every other panel write.
func (a *App) setSidebarVisible(visible bool) {
	a.noteManualSidebar()
	if err := a.setUserPref("sidebarHidden", jsonBoolRaw(!visible)); err != nil {
		a.toastError(fmt.Sprintf("Settings: sidebarHidden: %v", err))
	}
}

// --- signal syncing (existing control signals follow the prefs) ---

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
// control signals (only ones already created by a build). A text
// field being edited keeps its draft.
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
				if sig, ok := st.texts[id]; ok && st.editing != id {
					if want := decodeStringRaw(raw); sig.Peek() != want {
						sig.Set(want)
					}
				}
				if key == "editorFontFamily" {
					if sig, ok := st.enums[id]; ok {
						want := decodeStringRaw(raw)
						if want == "" {
							want = fontDefaultLabel
						}
						if sig.Peek() != want {
							sig.Set(want)
						}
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

// --- search ---

// matchWords splits the query into lowercase words; empty = no filter.
func matchWords(query string) []string {
	return strings.Fields(strings.ToLower(query))
}

func settingsRowMatches(row settingsRow, words []string) bool {
	hay := strings.ToLower(row.Key() + " " + row.Title + " " + row.Hint() +
		" " + row.Category() + " " + panelCategoryLabel(row.Category()))
	for _, w := range words {
		if !strings.Contains(hay, w) {
			return false
		}
	}
	return true
}

// panelFilteredRows returns rows in scope matching every query word
// (multi-word AND over key/title/hint/category, lowercase substring).
func (a *App) panelFilteredRows(scope string) []settingsRow {
	words := matchWords(a.settingsQuery.Get())
	var out []settingsRow
	for _, r := range a.rowsForScope(scope) {
		if settingsRowMatches(r, words) {
			out = append(out, r)
		}
	}
	return out
}

// --- panel rendering ---

func (a *App) settingsPanel() {
	ui.Row().Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Right(0), s.ZIndex(60),
		s.Justify(s.Center), s.Align(s.Center)).Children(func() {
		// Modal scrim behind the card: a click outside the card
		// closes the panel. Absolute so it stays out of the
		// centering row's flow; the card paints (and hit-tests)
		// above it.
		ui.Column().Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Right(0),
			s.Background(s.RGBA(0, 0, 0, 0.22))).OnClick(func() { a.closeSettings() })
		a.settingsCard()
	})
}

func (a *App) settingsCard() {
	// The card chrome (header, search field, scope switch, footer)
	// is built ONCE here; only the rows body and the category rail
	// live in ui.Dynamic below. The old whole-card Dynamic rebuilt
	// the SearchField on every keystroke (killing cursor/IME) and
	// called panelSyncSignals() — signal mutation — inside the
	// Dynamic body. Sync now runs from explicit sites: openSettings,
	// this scope Watch, panelReset, and reloadSettingsIfChanged
	// (batch34 W1, T-0084A fix 3).
	st := a.panelState()
	ui.Watch(func() int { return st.scope.Get() }, func(_, _ int) {
		a.panelSyncSignals()
	})
	card := ui.Row().Style(
		s.Dynamic(func() s.Attr {
			return s.Of(s.Width(a.cardWidth(880, 32, 360)), s.Height(a.cardHeight(600, 32, 280)))
		}), s.Padding(10), s.Gap(10),
		s.Background(colOverlayBG), s.Radius(radiusCard), s.Cursor(s.CursorDefault),
		s.Shadow(s.BoxShadow{Y: 12, Blur: 32, Color: s.RGBA(0, 0, 0, 0.35)}))
	// Global Esc (T-0032②, same pattern as the picker): takes Esc
	// wherever the focus is after the search field's own OnKey,
	// so the panel closes even after focus leaves the field.
	card.OverlayShortcut(0, ui.KeyEscape, func() { a.closeSettings() })
	// Card-level OnKey Esc fallback (the keybindings card's T-0030
	// pattern): a focused regular button inside the card takes
	// Escape through this before any shadowed global registration,
	// so Esc closes the panel cleanly from anywhere in the card.
	card.OnKey(func(k ui.KeyEvent) bool {
		if k.Key == ui.KeyEscape && k.Mods == 0 {
			a.closeSettings()
			return true
		}
		return false
	})
	card.Children(func() {
		// Sidebar: title, search, category navigation, scope switch.
		// It is its own rounded pane on the card background — the
		// two panes separate by background color alone (no lines).
		ui.Column().Style(s.Width(232), s.Height(s.Fill), s.Padding(12), s.Gap(8),
			s.Background(colEditorBG), s.Radius(radiusCard), s.Cursor(s.CursorDefault)).Children(func() {
			ui.Text("Settings").Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(colChromeText))
			field := ui.SearchField(a.settingsQuery)
			field.Placeholder("Search settings")
			field.Ref(&a.settingsInputEl)
			search := field.Style(s.Width(s.Fill), s.Height(28), s.Radius(radiusControl),
				s.BorderWidth(0), s.Background(colInputBG))
			// Focused once at mount: the field now stays mounted
			// while typing (only the rows body rebuilds), so no
			// per-build refocus is needed or wanted.
			search.Focus()
			search.OnKey(func(k ui.KeyEvent) bool {
				if k.Key == ui.KeyEscape {
					a.closeSettings()
					return true
				}
				return false
			})
			// Category rail: small enough to rebuild on
			// ver/cat/scope/query changes; the SearchField above
			// is its stable sibling and never remounts.
			ui.Dynamic(func() {
				_ = st.ver.Get()
				cat := st.cat.Get()
				scope := a.panelScopeBound()
				searching := strings.TrimSpace(a.settingsQuery.Get()) != ""
				a.panelNavEl(scope, cat, searching)
			})
			ui.Column().Style(s.Grow(1))
			// Scope switch: User always; Folder only with a project.
			// One-pill look matching the steppers: the track is a
			// full-radius pill and the chosen segment a fill-radius
			// pill inside it. Track/segment colors are picked off the
			// sidebar pane (colEditorBG), NOT the search field's
			// colInputBG: light colInputBG and colEditorBG are both
			// white, so that pair would read white-on-white here;
			// colButtonHover (light #e5e5e5 / dark #505050) keeps a
			// step of separation from the pane in both themes, and
			// colEditorBG as the chosen fill keeps a step from the
			// track in both (white on the light grey, near-black on
			// the dark grey). The framework resolves Checked after
			// Hover/Pressed, so hovering the chosen segment never
			// washes its fill away (T-0042/T-0043).
			if a.proj != nil {
				seg := ui.Segmented(st.scope, "User", "Folder")
				seg.Label("Settings scope")
				seg.Tooltip("User: your settings.json. Folder: this project's .vsgo/settings.json")
				seg.FillEqually()
				seg.Style(s.Height(30), s.Padding(3), s.Gap(3), s.Radius(15),
					s.BorderWidth(0), s.Background(colButtonHover), s.Cursor(s.CursorDefault))
				for i := range 2 {
					seg.Choice(i).Style(s.Radius(12), s.Padding(0, 12), s.BorderWidth(0),
						s.Background(s.Transparent), s.Cursor(s.CursorPointer),
						s.FontSize(13), s.TextColor(colChromeMuted),
						s.Hover(s.Background(colChromeHover)),
						s.Pressed(s.Background(colChromePressed)),
						s.Checked(s.Background(colEditorBG), s.TextColor(colChromeText),
							s.FontWeight(s.Semibold)))
				}
			} else {
				ui.Text("User").Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(colChromeText),
					s.Background(colButtonBG), s.Padding(4, 10), s.Radius(radiusControl))
			}
			ui.Text(func() string {
				if a.panelScopeBound() == panelScopeFolder {
					if !a.activeTrusted() {
						return "Folder scope: locked — project not trusted, folder settings are not applied"
					}
					return "Folder scope: .vsgo/settings.json in this project"
				}
				return "User scope: your settings.json"
			}).Style(s.FontSize(11), s.TextColor(colChromeMuted))
		})
		// Main pane: current category (or search results) + rows.
		ui.Column().Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0), s.Padding(6, 6, 6, 2), s.Gap(8)).Children(func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text(func() string {
					if strings.TrimSpace(a.settingsQuery.Get()) != "" {
						return "Search Results"
					}
					cat := st.cat.Get()
					scope := a.panelScopeBound()
					rows := a.rowsForScope(scope)
					if cat == "" || !slices.ContainsFunc(rows, func(r settingsRow) bool { return r.Category() == cat }) {
						cat = a.panelFirstCategory(scope)
					}
					return panelCategoryLabel(cat)
				}).Style(s.FontSize(16), s.FontWeight(s.Bold), s.TextColor(colChromeText), s.Grow(1))
				ui.Text(func() string {
					return fmt.Sprintf("%d settings", len(a.panelFilteredRows(a.panelScopeBound())))
				}).Style(s.FontSize(12), s.TextColor(colChromeMuted))
				ui.Text(a.commandKeyText("workbench.action.openSettings")).Style(s.FontSize(12), s.TextColor(colChromeMuted))
				ui.Button("×").Style(s.Width(24), s.Height(24), s.Padding(0), s.Radius(radiusControl),
					s.BorderWidth(0), s.Cursor(s.CursorPointer), s.Background(s.Transparent),
					s.Hover(s.Background(colChromeHover)), s.FontSize(13), s.TextColor(colChromeMuted)).
					FocusRing(false).OnClick(func() { a.closeSettings() })
			})
			// Rows body: the ONLY region that rebuilds on
			// ver/cat/scope/query changes — header, search field
			// and footer above/below stay mounted.
			ui.ScrollView().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
					ui.Dynamic(func() {
						_ = st.ver.Get() // rebuild on every panel write
						cat := st.cat.Get()
						scope := a.panelScopeBound()
						query := strings.TrimSpace(a.settingsQuery.Get())
						filtered := a.panelFilteredRows(scope)
						if query != "" {
							a.panelSearchResultsEl(filtered)
						} else {
							a.panelCategoryRowsEl(scope, cat)
						}
						if len(filtered) == 0 {
							ui.Text("No matching settings").Style(mutedText, s.Padding(0, 10, 0, 4))
						}
					})
				})
			})
			ui.Text(func() string {
				if a.panelScopeBound() == panelScopeFolder {
					return "Changes save to this project's .vsgo/settings.json via its Transport (a remote project's file stays on the remote machine)."
				}
				return "Changes save to your user settings.json; a folder's .vsgo/settings.json can override Folder-enabled keys."
			}).Style(s.FontSize(11), s.TextColor(colChromeMuted))
		})
	})
}

// panelNavEl is the left category rail with modified-count badges.
func (a *App) panelNavEl(scope, cat string, searching bool) {
	st := a.panelState()
	ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
		for _, c := range a.categoriesForScope(scope) {
			catName, n := c, a.changedCount(c, scope)
			selected := catName == cat && !searching
			btn := ui.Button("").Style(s.Width(s.Fill), s.Height(32), s.Padding(0, 10), s.Radius(radiusControl),
				s.BorderWidth(0), s.Cursor(s.CursorPointer), s.Justify(s.Start), s.Align(s.Center),
				s.Background(func() s.Color {
					if selected {
						return colButtonBG
					}
					return s.Transparent
				}), s.Hover(s.Background(stateHoverColor(selected, colButtonHover))))
			btn.Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
					lbl := ui.Text(panelCategoryLabel(catName)).Style(s.FontSize(13), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
					if selected {
						lbl.Style(s.TextColor(s.Palette.Accent), s.FontWeight(s.Bold))
					} else {
						lbl.Style(s.TextColor(colChromeText))
					}
					if n > 0 {
						ui.Text(strconv.Itoa(n)).Style(s.FontSize(11), s.TextColor(s.Palette.Accent),
							s.Background(colButtonBG), s.Padding(0, 6), s.Radius(radiusControl))
					}
				})
			})
			btn.Label(panelCategoryLabel(catName) + " category").
				OnClick(func() { st.cat.Set(catName) })
		}
	})
}

// panelCategoryRowsEl renders the selected category's rows.
func (a *App) panelCategoryRowsEl(scope, cat string) {
	rows := a.rowsForScope(scope)
	if cat == "" || !slices.ContainsFunc(rows, func(r settingsRow) bool { return r.Category() == cat }) {
		cat = a.panelFirstCategory(scope)
	}
	for _, r := range rows {
		if r.Category() == cat {
			a.settingsRowEl(r, scope)
		}
	}
}

// panelSearchResultsEl renders cross-category matches grouped under
// category headers (no deep-jump/highlight, by design).
func (a *App) panelSearchResultsEl(filtered []settingsRow) {
	scope := a.panelScopeBound()
	for _, c := range a.panelCategories() {
		var inCat []settingsRow
		for _, r := range filtered {
			if r.Category() == c {
				inCat = append(inCat, r)
			}
		}
		if len(inCat) == 0 {
			continue
		}
		ui.Text(panelCategoryLabel(c)).Style(s.FontSize(11), s.FontWeight(s.Bold),
			s.TextColor(colChromeMuted), s.Padding(6, 8, 0))
		for _, r := range inCat {
			a.settingsRowEl(r, scope)
		}
	}
}

// settingsRowEl lays out one row: title, json key, hint and status
// on the left; the kind control plus Reset/Inherit on the right.
// In the User scope a folder-overridden control is disabled with a
// tooltip saying why.
func (a *App) settingsRowEl(row settingsRow, scope string) {
	overridden := scope == panelScopeUser && !row.ManualZoom && !row.ManualKeybindings && a.folderHas(row.Key())
	hint := row.Hint()
	if overridden {
		hint = "Overridden by folder. " + hint
	}
	ui.Row().Style(s.Width(s.Fill), s.Padding(6, 8), s.Gap(10), s.Align(s.Center),
		s.Radius(radiusControl), s.Hover(s.Background(colChromeHover))).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text(row.Title).Style(s.FontSize(13), s.TextColor(colChromeText),
					s.FontWeight(s.Medium), s.SingleLine(true))
				ui.Text(row.Key()).Style(s.FontSize(11), s.TextColor(colChromeMuted),
					s.Font("monospace"), s.SingleLine(true))
				if overridden {
					ui.Text("folder").Style(s.FontSize(11), s.TextColor(s.Palette.Accent)).
						Tooltip("Overridden by this folder's .vsgo/settings.json")
				}
			})
			if hint != "" {
				ui.Text(hint).Style(s.FontSize(11), s.TextColor(colChromeMuted))
			}
		})
		a.panelControlEl(row, scope, overridden)
		// Reset / Inherit, only when there is something to undo.
		switch {
		case row.ManualZoom && scope == panelScopeUser:
			ui.Button("Reset").Style(styleBoxButton).Label(row.Title + " reset").
				Tooltip("Reset zoom to 100%").OnClick(func() { a.panelReset(row, scope) })
		case scope == panelScopeFolder && a.folderHas(row.Key()):
			ui.Button("Inherit").Style(styleBoxButton).Label(row.Title + " inherit").
				Tooltip("Remove the folder value and inherit the user value").
				OnClick(func() { a.panelReset(row, scope) })
		case scope == panelScopeUser && !row.ManualKeybindings && !a.isPrefDefault(row.Key()):
			ui.Button("Reset").Style(styleBoxButton).Label(row.Title + " reset").
				Tooltip("Restore the default").OnClick(func() { a.panelReset(row, scope) })
		}
	})
}

func (a *App) panelControlEl(row settingsRow, scope string, overridden bool) {
	if row.ManualZoom {
		a.panelZoomControl()
		return
	}
	if row.ManualKeybindings {
		ui.Button("Open…").Style(styleBoxButton).Label("Keyboard Shortcuts…").
			Tooltip("Open the Keyboard Shortcuts page").
			OnClick(func() { a.openKeybindingsPage() })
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

// panelBoolControl is the framework Switch bound to a persistent
// signal; a Watch commit (first/echo runs skipped) writes the pref.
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
		if overridden || v == decodeBoolRaw(a.panelScopeRaw(key, scope), key) {
			return
		}
		_ = a.panelWriteScoped(key, jsonBoolRaw(v), scope)
	})
	ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
		sw := ui.Switch(sig, "").Label(row.Title + " toggle")
		if overridden {
			sw.Disabled(true).Tooltip("Overridden by this folder's .vsgo/settings.json")
		}
		ui.Text(func() string {
			if key == "sidebarHidden" {
				return visibleLabel(!sig.Get())
			}
			return onOffLabel(sig.Get())
		}).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.Width(42))
	})
}

// panelThemeControl keeps the cycle-button precedent: it shows the
// effective value; folder scope cycles from the displayed value
// into the folder file, user scope cycles the user preference
// (disabled while the folder overrides).
func (a *App) panelThemeControl(row settingsRow, scope string, overridden bool) {
	display := func() string { return decodeStringRaw(a.panelScopeRaw(row.Key(), scope)) }
	btn := ui.Button(func() string { return themeModeLabel(display()) }).
		Style(styleBoxButton).
		Tooltip("Cycle: follow system → dark → light").
		Label(row.Title + " cycle")
	if overridden {
		btn.Disabled(true).Tooltip("Overridden by this folder's .vsgo/settings.json")
	}
	btn.OnClick(func() {
		if overridden {
			return
		}
		if scope == panelScopeFolder {
			next := nextThemeCycle(display())
			_ = a.panelWriteScoped(row.Key(), jsonStringRaw(next), scope)
			return
		}
		a.cycleThemeSetting()
	})
}

// panelEnumControl is ui.Select for generic enums.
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
	sel := ui.Select(sig, slices.Clone(row.Field.Options)).
		Label(row.Title + " select")
	if overridden {
		sel.Disabled(true).Tooltip("Overridden by this folder's .vsgo/settings.json")
	}
	sel.Style(s.Width(180), s.Height(28))
}

// panelNumberDefault is the framework default a 0-sentinel displays
// (and steps from) when the schema names none explicitly.
func panelNumberDefault(key string, f settingsField) float64 {
	switch key {
	case "editorTabSize":
		return 4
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
// pattern): range/step from the schema, 0 displays as "Default".
// styleStepperButton is the transparent inner button of the joined
// pill stepper (panelNumberControl/panelZoomControl): the pill
// container carries the input background, the −/+ buttons only
// show hover/pressed washes, so the control reads as one field
// instead of two small squares.
var styleStepperButton = s.Of(
	s.Height(22), s.Padding(0), s.Radius(11), s.BorderWidth(0), s.Cursor(s.CursorPointer),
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
	label := "Default"
	if raw != 0 {
		label = formatNumberValue(raw, f)
	}
	ui.Row().Style(s.Height(30), s.Padding(0, 4), s.Gap(2), s.Align(s.Center),
		s.Background(colInputBG), s.Radius(15)).Children(func() {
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
	ui.Row().Style(s.Height(30), s.Padding(0, 4), s.Gap(2), s.Align(s.Center),
		s.Background(colInputBG), s.Radius(15)).Children(func() {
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
// leave (never per keystroke); saveSettingsSoon inside setUserPref
// debounces the write.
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
				a.toastError(fmt.Sprintf("Settings: %s: %v", key, err))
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
	el := input.Style(s.Width(190), s.Height(28), s.Radius(radiusControl),
		s.BorderWidth(0), s.Background(colInputBG))
	el.OnFocusLeave(commit)
	if overridden {
		el.Disabled(true).Tooltip("Overridden by this folder's .vsgo/settings.json")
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
	el := input.Style(s.Width(150), s.Height(28), s.Radius(radiusControl),
		s.BorderWidth(0), s.Background(colInputBG))
	el.OnFocusLeave(commit)
	if overridden {
		el.Disabled(true).Tooltip("Overridden by this folder's .vsgo/settings.json")
	}
}

// panelFontFamilyControl is the editorFontFamily specialization:
// a ui.Select over the framework's font families (monospaced
// first), the current custom value pinned on top when it is not a
// listed family, the generic-default entry last — plus a compact
// text field beside it as the custom-value fallback (comma lists
// included). The Default entry maps to the stored empty string.
func (a *App) panelFontFamilyControl(row settingsRow, scope string, overridden bool) {
	key := row.Key()
	st := a.panelState()
	id := panelSignalID(scope, key)
	cur := decodeStringRaw(a.panelScopeRaw(key, scope))
	display := cur
	if display == "" {
		display = fontDefaultLabel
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
	options = append(options, fontDefaultLabel)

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
		if v == fontDefaultLabel {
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

	ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
		sel := ui.Select(sig, options).Label(row.Title + " select")
		if overridden {
			sel.Disabled(true).Tooltip("Overridden by this folder's .vsgo/settings.json")
		}
		sel.Style(s.Width(200), s.Height(28))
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
		el := input.Style(s.Width(130), s.Height(28), s.Radius(radiusControl),
			s.BorderWidth(0), s.Background(colInputBG))
		el.OnFocusLeave(commitText)
		if overridden {
			el.Disabled(true)
		}
	})
}

// --- labels ---

func themeModeLabel(mode string) string {
	switch mode {
	case "dark":
		return "Dark"
	case "light":
		return "Light"
	default:
		return "Follow System"
	}
}

func onOffLabel(on bool) string {
	if on {
		return "On"
	}
	return "Off"
}

func visibleLabel(visible bool) string {
	if visible {
		return "Visible"
	}
	return "Hidden"
}
