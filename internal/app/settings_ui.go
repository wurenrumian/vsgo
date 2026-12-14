package app

import (
	"encoding/json"
	"os"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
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

// panelWriteScoped writes one key in a scope; failures toast (never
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

// panelUndoToast shows an action toast (framework ToastAction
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

// setSidebarVisible keeps its historical signature (manual sidebar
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
				if sig, ok := st.texts[id]; ok && st.editing != id {
					if want := decodeStringRaw(raw); sig.Peek() != want {
						sig.Set(want)
					}
				}
				if key == "editorFontFamily" {
					if sig, ok := st.enums[id]; ok {
						want := decodeStringRaw(raw)
						if want == "" {
							want = fontDefaultLabel()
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

func (a *App) settingsPanel() {
	ui.Row().Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Right(0), s.ZIndex(60),
		ui.Animate(motionFade),
		s.Enter(s.Opacity(0)),
		s.Exit(s.Opacity(0)),
		s.Justify(s.Center), s.Align(s.Center)).Children(func() {
		ui.Column().Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Right(0),
			s.Background(s.RGBA(0, 0, 0, 0.22))).AccessHidden(true).OnClick(func() { a.closeSettings() })
		a.settingsCard()
	})
}

func (a *App) settingsCard() {
	// Only the rows body lives in ui.Dynamic: mutating signals inside Dynamic is unsafe.
	st := a.panelState()
	ui.Watch(func() int { return st.scope.Get() }, func(_, _ int) {
		a.panelSyncSignals()
	})
	card := ui.Row().Style(
		s.Dynamic(func() s.Attr {
			return s.Of(s.Width(a.cardWidth(880, 32, 360)), s.Height(a.cardHeight(640, 32, 280)))
		}), s.Padding(10), s.Gap(10),
		s.Background(colOverlayBG), s.Radius(radiusCard), s.Cursor(s.CursorDefault),
		s.Shadow(s.BoxShadow{Y: 12, Blur: 32, Color: s.RGBA(0, 0, 0, 0.35)}))
	card.Role(ui.RoleDialog).Label(locales.SettingsPanelTitle())
	card.OverlayShortcut(0, ui.KeyEscape, func() { a.closeSettings() })
	card.OverlayShortcut(ui.Cmd, ui.KeyF, func() { a.focusSettingsSearch() })
	card.OnKey(func(k ui.KeyEvent) bool {
		if k.Key == ui.KeyEscape && k.Mods == 0 {
			a.closeSettings()
			return true
		}
		if k.Key == ui.KeySlash && k.Mods == 0 && a.panelState().editing == "" &&
			!a.settingsInputEl.Focused() {
			a.focusSettingsSearch()
			return true
		}
		return false
	})
	card.Children(func() {
		ui.DynamicOn(func() bool { return a.windowNarrow() }, func(narrow bool) {
			if narrow {
				a.settingsCardNarrowBody()
				return
			}
			a.panelRailEl()
			a.panelContentEl(st)
		})
	})
}

// panelRailEl is the wide layout's west rail: the panel title and
// the category nav. Search and the scope control live in the
// content header/search row; the footer carries the scope hint.
func (a *App) panelRailEl() {
	st := a.panelState()
	ui.Column().Style(s.Width(232), s.Height(s.Fill), s.Padding(12), s.Gap(8),
		s.Background(colEditorBG), s.Radius(radiusCard), s.Cursor(s.CursorDefault)).Children(func() {
		ui.Text(locales.SettingsPanelTitle()).Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(colChromeText))
		ui.Dynamic(func() {
			_ = st.ver.Get()
			cat := st.cat.Get()
			scope := a.panelScopeBound()
			searching := strings.TrimSpace(a.settingsQuery.Get()) != ""
			a.panelNavEl(scope, cat, searching)
		})
		ui.Column().Style(s.Grow(1))
	})
}

// panelSearchFieldEl is the panel's settings search box; grow gives it
// the remaining row width (narrow top row), otherwise it fills its column.
func (a *App) panelSearchFieldEl(grow bool) {
	field := ui.SearchField(a.settingsQuery)
	field.Placeholder(locales.SettingsSearchPlaceholder())
	field.Label(locales.SettingsSearchPlaceholder())
	field.Ref(&a.settingsInputEl)
	search := field.Style(s.Height(28), s.Radius(radiusControl),
		s.BorderWidth(0), s.Background(colInputBG))
	if grow {
		search.Style(s.Grow(1), s.MinWidth(0))
	} else {
		search.Style(s.Width(s.Fill))
	}
	search.Focus()
	search.OnKey(func(k ui.KeyEvent) bool {
		if k.Key == ui.KeyEscape {
			a.closeSettings()
			return true
		}
		return false
	})
}

// styleSettingsSegmented and styleSettingsSegmentChoice are the
// settings panel's shared segmented look: height 28, control radius,
// 13px text — the same metrics as the enum/box controls.
var styleSettingsSegmented = s.Of(
	s.Height(28), s.Padding(2), s.Gap(2), s.Radius(radiusControl),
	s.BorderWidth(0), s.Background(colButtonHover), s.Cursor(s.CursorDefault), s.NoShrink(true))

var styleSettingsSegmentChoice = s.Of(
	s.Radius(radiusControl), s.Padding(0, 10), s.BorderWidth(0),
	s.Background(s.Transparent), s.Cursor(s.CursorPointer),
	s.FontSize(13), s.TextColor(colChromeMuted),
	s.Hover(s.Background(colChromeHover)),
	s.Pressed(s.Background(colChromePressed)),
	s.Checked(s.Background(colEditorBG), s.TextColor(colChromeText),
		s.FontWeight(s.Semibold)))

// panelScopeControlEl is the User/Folder scope segmented control in
// the content header. Folder is disabled (with tooltip) when no
// project is open or the project is not trusted. w>0 pins its width.
func (a *App) panelScopeControlEl(st *settingsPanelState, w float32) {
	seg := ui.Segmented(st.scope, "User", "Folder")
	seg.Label("Settings scope")
	if w > 0 {
		seg.FillEqually()
	}
	styled := seg.Style(styleSettingsSegmented)
	if w > 0 {
		styled.Style(s.Width(w))
	}
	for i := range 2 {
		seg.Choice(i).Style(styleSettingsSegmentChoice)
	}
	if a.panelFolderScopeDisabled() {
		seg.Choice(1).Disabled(true).Tooltip(a.panelFolderScopeTooltip())
	}
}

// panelScopeHintEl is the scope explanation shown in the footer.
func (a *App) panelScopeHintEl(grow bool) {
	el := ui.Text(func() string {
		if a.panelScopeBound() == panelScopeFolder {
			if !a.activeTrusted() {
				return "Folder scope: locked — project not trusted, folder settings are not applied"
			}
			return "Folder scope: .vsgo/settings.json in this project"
		}
		return "User scope: your settings.json"
	}).Style(s.FontSize(11), s.TextColor(colChromeMuted), s.SingleLine(true), s.MinWidth(0))
	el.TooltipTruncated()
	if grow {
		el.Style(s.Grow(1))
	}
}

// settingsCardNarrowBody is the narrow layout: one column holding
// the same header (with scope control and close), search row,
// category chips, rows and footer as the wide content column.
func (a *App) settingsCardNarrowBody() {
	st := a.panelState()
	ui.Column().Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0), s.Gap(8)).Children(func() {
		a.panelContentHeaderEl(st)
		a.panelSearchRowEl()
		ui.Dynamic(func() {
			_ = st.ver.Get()
			cat := st.cat.Get()
			scope := a.panelScopeBound()
			searching := strings.TrimSpace(a.settingsQuery.Get()) != ""
			a.panelChipsEl(scope, cat, searching)
		})
		a.panelRowsScrollEl(st)
		a.panelContentFooterEl()
	})
}

// panelChipsEl is the narrow category switcher: chips in two rows so
// no row outgrows the card. Labels match the rail's for a11y/tests.
func (a *App) panelChipsEl(scope, cat string, searching bool) {
	st := a.panelState()
	cats := a.categoriesForScope(scope)
	if len(cats) == 0 {
		return
	}
	ui.Column().Style(s.Gap(4)).Children(func() {
		half := (len(cats) + 1) / 2
		for start := 0; start < len(cats); start += half {
			rowCats := cats[start:min(start+half, len(cats))]
			ui.Row().Style(s.Gap(4)).Children(func() {
				for _, c := range rowCats {
					catName, n := c, a.changedCount(c, scope)
					selected := catName == cat && !searching
					btn := ui.Button("").Style(s.Height(28), s.Padding(0, 10), s.Radius(14),
						s.BorderWidth(0), s.Cursor(s.CursorPointer), s.Align(s.Center),
						s.Background(func() s.Color {
							if selected {
								return colButtonBG
							}
							return colButtonHover
						}), s.Hover(s.Background(stateHoverColor(selected, colButtonHover))))
					btn.Children(func() {
						ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
							lbl := ui.Text(settingsCategoryTitle(catName)).Style(s.FontSize(12), s.SingleLine(true))
							if selected {
								lbl.Style(s.TextColor(s.Palette.Accent), s.FontWeight(s.Bold))
							} else {
								lbl.Style(s.TextColor(colChromeMuted))
							}
							if n > 0 {
								ui.Text(strconv.Itoa(n)).Style(s.FontSize(11), s.TextColor(s.Palette.Accent),
									s.Background(colButtonBG), s.Padding(0, 6), s.Radius(radiusControl))
							}
						})
					})
					btn.Label(settingsCategoryTitle(catName) + " category").AccessSelected(selected).
						OnClick(func() { st.cat.Set(catName) })
				}
			})
		}
	})
}

// panelContentEl is the wide layout's right column.
func (a *App) panelContentEl(st *settingsPanelState) {
	ui.Column().Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0), s.Padding(6, 6, 6, 2), s.Gap(8)).Children(func() {
		a.panelContentHeaderEl(st)
		a.panelSearchRowEl()
		a.panelRowsScrollEl(st)
		a.panelContentFooterEl()
	})
}

// panelSearchRowEl is the full-width search row under the content
// header: the search field (framework clear button included), a
// Ctrl+F / shortcut hint while empty, and an explicit clear action
// while a query is present.
func (a *App) panelSearchRowEl() {
	ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Padding(0, 8)).Children(func() {
		a.panelSearchFieldEl(true)
		ui.Show(func() bool { return strings.TrimSpace(a.settingsQuery.Get()) != "" }, func() {
			ui.Button("×").Style(s.Width(24), s.Height(24), s.Padding(0), s.Radius(radiusControl),
				s.BorderWidth(0), s.Cursor(s.CursorPointer), s.Background(s.Transparent),
				s.Hover(s.Background(colChromeHover)), s.FontSize(13), s.TextColor(colChromeMuted)).
				FocusRing(false).Label("Clear settings search").Tooltip(locales.SettingsClearSearch()).
				OnClick(func() {
					a.settingsQuery.Set("")
					a.focusSettingsSearch()
				})
		})
	})
}

// panelContentHeaderEl is the content header: the existing
// title/subtitle logic, the User/Folder scope segmented control,
// the Modified filter toggle and the close button (top-right).
func (a *App) panelContentHeaderEl(st *settingsPanelState) {
	ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Padding(0, 8)).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			title := ui.Text(func() string {
				_ = st.ver.Get()
				return a.panelHeaderTitle()
			}).Style(s.FontSize(16), s.FontWeight(s.Bold), s.TextColor(colChromeText),
				s.SingleLine(true), s.MinWidth(0))
			title.TooltipTruncated()
			sub := ui.Text(func() string {
				_ = st.ver.Get()
				return a.panelHeaderSubtitle()
			}).Style(s.FontSize(11), s.TextColor(colChromeMuted),
				s.SingleLine(true), s.MinWidth(0))
			sub.TooltipTruncated()
		})
		a.panelScopeControlEl(st, 0)
		ui.Button(locales.SettingsModified()).Style(s.Height(28), s.Padding(0, 10),
			s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
			s.NoShrink(true), s.FontSize(12), s.Background(colButtonHover),
			s.TextColor(colChromeMuted), s.Hover(s.Background(colChromeHover)),
			s.Checked(s.Background(s.Palette.Accent), s.TextColor(s.Palette.AccentText),
				s.FontWeight(s.Semibold))).
			Checked(func() bool { return a.panelModifiedOnly() }).
			Label(locales.SettingsModified()).Tooltip(locales.SettingsModifiedTooltip()).
			OnClick(func() { st.modifiedOnly.Set(!st.modifiedOnly.Peek()) })
		ui.Button("×").Style(s.Width(28), s.Height(28), s.Padding(0), s.Radius(radiusControl),
			s.BorderWidth(0), s.Cursor(s.CursorPointer), s.Background(s.Transparent),
			s.Hover(s.Background(colChromeHover)), s.FontSize(13), s.TextColor(colChromeMuted)).
			FocusRing(false).Label("Close Settings").Tooltip("Close Settings").OnClick(func() { a.closeSettings() })
	})
}

// panelRowsScrollEl is the scrolling rows area shared by both layouts.
func (a *App) panelRowsScrollEl(st *settingsPanelState) {
	ui.ScrollView().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(2), s.Padding(0, 12, 0, 0)).Children(func() {
			ui.Dynamic(func() {
				_ = st.ver.Get() // rebuild on every panel write
				cat := st.cat.Get()
				scope := a.panelScopeBound()
				query := strings.TrimSpace(a.settingsQuery.Get())
				filtered := a.panelFilteredRows(scope)
				if query != "" {
					a.panelSearchResultsEl(filtered)
					if len(filtered) == 0 {
						a.panelEmptyStateEl(locales.SettingsNoMatching()+": \""+query+"\"", true)
					}
				} else if a.panelModifiedOnly() && len(a.panelCategoryVisibleRows(scope, a.panelDisplayCategory(scope))) == 0 {
					a.panelEmptyStateEl(locales.SettingsNoModified(), false)
				} else {
					a.panelCategoryRowsEl(scope, cat)
				}
			})
		})
	})
}

// panelEmptyStateEl is the rows-area empty state; searching adds a
// Clear Search action back to the current category.
func (a *App) panelEmptyStateEl(msg string, clearSearch bool) {
	ui.Column().Style(s.Gap(10), s.Padding(28, 10), s.Align(s.Start)).Children(func() {
		ui.Text(msg).Style(s.FontSize(13), s.TextColor(colChromeMuted))
		if clearSearch {
			ui.Button(locales.SettingsClearSearch()).Style(styleBoxButton).
				Label(locales.SettingsClearSearch()).
				OnClick(func() {
					a.settingsQuery.Set("")
					a.focusSettingsSearch()
				})
		}
	})
}

// panelContentFooterEl is the panel footer: the scope explanation
// plus the Open settings.json action (full save explanation tooltip).
func (a *App) panelContentFooterEl() {
	tooltip := func() string {
		scope := a.panelScopeBound()
		if a.panelOpenSettingsDisabled(scope) {
			return locales.SettingsSaveUnavailableTooltip()
		}
		if scope == panelScopeFolder {
			return locales.SettingsSaveFolderTooltip()
		}
		return locales.SettingsSaveUserTooltip()
	}
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		a.panelScopeHintEl(true)
		ui.Button(locales.SettingsOpenJson()).Style(styleBoxButton, s.Height(28), s.Radius(radiusControl), s.NoShrink(true)).
			Label(locales.SettingsOpenJson()).Tooltip(tooltip).
			Disabled(func() bool { return a.panelOpenSettingsDisabled(a.panelScopeBound()) }).
			OnClick(func() { a.openPanelSettingsFile() })
	})
}

// panelNavEl is the left category rail: visible-row counts (following
// the search/Modified filter), modified badges, and Up/Down + Enter
// keyboard navigation between categories.
func (a *App) panelNavEl(scope, cat string, searching bool) {
	st := a.panelState()
	cats := a.categoriesForScope(scope)
	btns := make([]ui.Element, len(cats))
	ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
		for i, c := range cats {
			catName, n := c, a.changedCount(c, scope)
			count := a.panelCategoryCount(catName, scope)
			selected := catName == cat && !searching
			btn := ui.Button("").Style(s.Width(s.Fill), s.Height(32), s.Padding(0, 10), s.Radius(radiusControl),
				s.BorderWidth(0), s.Cursor(s.CursorPointer), s.Justify(s.Start), s.Align(s.Center),
				s.Background(func() s.Color {
					if selected {
						return colButtonBG
					}
					return s.Transparent
				}), s.Hover(s.Background(stateHoverColor(selected, colButtonHover))))
			btns[i] = btn
			btn.Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
					lbl := ui.Text(settingsCategoryTitle(catName)).Style(s.FontSize(13), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
					if selected {
						lbl.Style(s.TextColor(s.Palette.Accent), s.FontWeight(s.Bold))
					} else {
						lbl.Style(s.TextColor(colChromeText))
					}
					if n > 0 {
						ui.Text(strconv.Itoa(n)).Style(s.FontSize(11), s.TextColor(s.Palette.Accent),
							s.Background(colButtonBG), s.Padding(0, 6), s.Radius(radiusControl))
					}
					ui.Text(strconv.Itoa(count)).Style(s.FontSize(11), s.TextColor(colChromeMuted), s.NoShrink(true)).
						Label(settingsCategoryTitle(catName) + " visible count")
				})
			})
			btn.Label(settingsCategoryTitle(catName) + " category").AccessSelected(selected).
				OnClick(func() { st.cat.Set(catName) })
			idx := i
			btn.OnKey(func(k ui.KeyEvent) bool {
				move := func(delta int) bool {
					next := idx + delta
					if next < 0 || next >= len(cats) {
						return true
					}
					st.cat.Set(cats[next])
					if next < len(btns) {
						btns[next].Focus()
					}
					return true
				}
				switch k.Key {
				case ui.KeyDown:
					return move(1)
				case ui.KeyUp:
					return move(-1)
				case ui.KeyEnter:
					st.cat.Set(cats[idx])
					return true
				}
				return false
			})
		}
	})
}

// panelCategoryRowsEl renders the selected category's rows.
func (a *App) panelCategoryRowsEl(scope, cat string) {
	rows := a.rowsForScope(scope)
	if cat == "" || !slices.ContainsFunc(rows, func(r settingsRow) bool { return r.Category() == cat }) {
		cat = a.panelFirstCategory(scope)
	}
	for _, r := range a.panelCategoryVisibleRows(scope, cat) {
		a.settingsRowEl(r, scope)
	}
}

// panelSearchResultsEl renders cross-category matches grouped under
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
		ui.Text(settingsCategoryTitle(c)+" · "+locales.SettingsCount(strconv.Itoa(len(inCat)))).Style(
			s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(colChromeMuted), s.Padding(10, 8, 2))
		for _, r := range inCat {
			a.settingsRowEl(r, scope)
		}
	}
}

// settingsRowEl lays out one row: a flexible text column (title, key,
// hint, modified dot) and a fixed 220-wide control column. Narrow
// windows stack the control under the text. The Reset/Inherit action
// (panelReset) is reserved beside the control and revealed on row hover.
func (a *App) settingsRowEl(row settingsRow, scope string) {
	overridden := scope == panelScopeUser && !row.ManualZoom && !row.ManualKeybindings && !row.ManualUpdate && a.folderHas(row.Key())
	hint := row.Hint()
	if overridden {
		hint = locales.SettingsOverriddenByFolder() + hint
	}
	modified := a.panelRowModified(row, scope)
	hoverSig := ui.NewSignal(false)
	reveal := s.Dynamic(func() s.Attr {
		if hoverSig.Get() {
			return s.Of(s.Opacity(1))
		}
		return s.Of(s.Opacity(0))
	})
	textCol := func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				if modified {
					ui.Box().Style(s.Width(7), s.Height(7), s.Radius(4), s.Background(s.Palette.Accent), s.NoShrink(true))
				}
				ui.Text(row.Title).Style(s.FontSize(13), s.TextColor(colChromeText),
					s.FontWeight(s.Semibold), s.SingleLine(true), s.MinWidth(0))
				ui.Text(row.Key()).Style(s.FontSize(11), s.TextColor(colChromeMuted),
					s.Font("monospace"), s.SingleLine(true), s.MinWidth(0))
				if overridden {
					ui.Text(locales.SettingsFolderBadge()).Style(s.FontSize(11), s.TextColor(s.Palette.Accent)).
						Tooltip(locales.SettingsOverriddenTooltip())
				}
			})
			if hint != "" {
				ui.Text(hint).Style(s.FontSize(12), s.TextColor(colChromeMuted))
			}
		})
	}
	controls := func(colWidth float32) {
		ui.Row().Style(s.Gap(8), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			ui.Column().Style(s.Width(colWidth), s.Align(s.End)).Children(func() {
				a.panelControlEl(row, scope, overridden)
			})
			switch {
			case row.ManualZoom && scope == panelScopeUser:
				ui.Button(locales.SettingsReset()).Style(styleBoxButton, s.Height(28), s.Radius(radiusControl), reveal).Label(row.Title + " reset").
					Tooltip(locales.SettingsResetZoomTooltip()).OnClick(func() { a.panelReset(row, scope) })
			case scope == panelScopeFolder && a.folderHas(row.Key()):
				ui.Button(locales.SettingsInherit()).Style(styleBoxButton, s.Height(28), s.Radius(radiusControl), reveal).Label(row.Title + " inherit").
					Tooltip(locales.SettingsInheritTooltip()).
					OnClick(func() { a.panelReset(row, scope) })
			case scope == panelScopeUser && !row.ManualKeybindings && !row.ManualUpdate && !a.isPrefDefault(row.Key()):
				ui.Button(locales.SettingsReset()).Style(styleBoxButton, s.Height(28), s.Radius(radiusControl), reveal).Label(row.Title + " reset").
					Tooltip(locales.SettingsResetTooltip()).OnClick(func() { a.panelReset(row, scope) })
			}
		})
	}
	if a.windowNarrow() {
		rowEl := ui.Column().Style(s.Width(s.Fill), s.Padding(6, 8), s.Gap(6),
			s.Radius(radiusControl), s.Hover(s.Background(colChromeHover)))
		rowEl.OnHover(func(in bool) { hoverSig.Set(in) })
		rowEl.Children(func() {
			textCol()
			controls(220)
		})
		return
	}
	rowEl := ui.Row().Style(s.Width(s.Fill), s.Padding(6, 8), s.Gap(10), s.Align(s.Center),
		s.Radius(radiusControl), s.Hover(s.Background(colChromeHover)))
	rowEl.OnHover(func(in bool) { hoverSig.Set(in) })
	rowEl.Children(func() {
		textCol()
		controls(220)
	})
}
