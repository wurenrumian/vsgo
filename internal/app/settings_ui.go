package app

import (
	"encoding/json"
	"fmt"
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

// panelFilteredRows returns rows in scope matching every query word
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

func (a *App) settingsPanel() {
	ui.Row().Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Right(0), s.ZIndex(60),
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
			return s.Of(s.Width(a.cardWidth(880, 32, 360)), s.Height(a.cardHeight(600, 32, 280)))
		}), s.Padding(10), s.Gap(10),
		s.Background(colOverlayBG), s.Radius(radiusCard), s.Cursor(s.CursorDefault),
		s.Shadow(s.BoxShadow{Y: 12, Blur: 32, Color: s.RGBA(0, 0, 0, 0.35)}))
	card.Role(ui.RoleDialog).Label(locales.SettingsPanelTitle())
	card.OverlayShortcut(0, ui.KeyEscape, func() { a.closeSettings() })
	card.OnKey(func(k ui.KeyEvent) bool {
		if k.Key == ui.KeyEscape && k.Mods == 0 {
			a.closeSettings()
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

// panelRailEl is the wide layout's west rail: title, search, category
// nav and the scope control.
func (a *App) panelRailEl() {
	st := a.panelState()
	ui.Column().Style(s.Width(232), s.Height(s.Fill), s.Padding(12), s.Gap(8),
		s.Background(colEditorBG), s.Radius(radiusCard), s.Cursor(s.CursorDefault)).Children(func() {
		ui.Text(locales.SettingsPanelTitle()).Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(colChromeText))
		a.panelSearchFieldEl(false)
		ui.Dynamic(func() {
			_ = st.ver.Get()
			cat := st.cat.Get()
			scope := a.panelScopeBound()
			searching := strings.TrimSpace(a.settingsQuery.Get()) != ""
			a.panelNavEl(scope, cat, searching)
		})
		ui.Column().Style(s.Grow(1))
		a.panelScopeControlEl(st, 0)
		a.panelScopeHintEl(false)
	})
}

// panelSearchFieldEl is the panel's settings search box; grow gives it
// the remaining row width (narrow top row), otherwise it fills its column.
func (a *App) panelSearchFieldEl(grow bool) {
	field := ui.SearchField(a.settingsQuery)
	field.Placeholder("Search settings")
	field.Label("Search settings")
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

// panelScopeControlEl is the User/Folder scope segmented control (or
// the User pill without a project). w>0 pins its width; 0 leaves it to
// the parent column.
func (a *App) panelScopeControlEl(st *settingsPanelState, w float32) {
	if a.proj != nil {
		seg := ui.Segmented(st.scope, "User", "Folder")
		seg.Label("Settings scope")
		seg.Tooltip("User: your settings.json. Folder: this project's .vsgo/settings.json")
		seg.FillEqually()
		styled := seg.Style(s.Height(30), s.Padding(3), s.Gap(3), s.Radius(15),
			s.BorderWidth(0), s.Background(colButtonHover), s.Cursor(s.CursorDefault))
		if w > 0 {
			styled.Style(s.Width(w))
		}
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
}

// panelScopeHintEl is the one-line scope explanation under the control.
func (a *App) panelScopeHintEl(grow bool) {
	el := ui.Text(func() string {
		if a.panelScopeBound() == panelScopeFolder {
			if !a.activeTrusted() {
				return "Folder scope: locked — project not trusted, folder settings are not applied"
			}
			return "Folder scope: .vsgo/settings.json in this project"
		}
		return "User scope: your settings.json"
	}).Style(s.FontSize(11), s.TextColor(colChromeMuted))
	if grow {
		el.Style(s.Grow(1), s.MinWidth(0))
	}
}

// settingsCardNarrowBody is the narrow layout: one column holding the
// search row, category chips, the scope row, then the same header,
// rows and footer as the wide content column.
func (a *App) settingsCardNarrowBody() {
	st := a.panelState()
	ui.Column().Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0), s.Gap(8)).Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text(locales.SettingsPanelTitle()).Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(colChromeText))
			a.panelSearchFieldEl(true)
		})
		ui.Dynamic(func() {
			_ = st.ver.Get()
			cat := st.cat.Get()
			scope := a.panelScopeBound()
			searching := strings.TrimSpace(a.settingsQuery.Get()) != ""
			a.panelChipsEl(scope, cat, searching)
		})
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			a.panelScopeControlEl(st, 190)
			a.panelScopeHintEl(true)
		})
		a.panelContentHeaderEl(st)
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
		a.panelRowsScrollEl(st)
		a.panelContentFooterEl()
	})
}

// panelContentHeaderEl is the category/search-results title row.
func (a *App) panelContentHeaderEl(st *settingsPanelState) {
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text(func() string {
			if strings.TrimSpace(a.settingsQuery.Get()) != "" {
				return locales.SettingsSearchResults()
			}
			cat := st.cat.Get()
			scope := a.panelScopeBound()
			rows := a.rowsForScope(scope)
			if cat == "" || !slices.ContainsFunc(rows, func(r settingsRow) bool { return r.Category() == cat }) {
				cat = a.panelFirstCategory(scope)
			}
			return settingsCategoryTitle(cat)
		}).Style(s.FontSize(16), s.FontWeight(s.Bold), s.TextColor(colChromeText), s.Grow(1))
		ui.Text(func() string {
			return fmt.Sprintf("%d settings", len(a.panelFilteredRows(a.panelScopeBound())))
		}).Style(s.FontSize(12), s.TextColor(colChromeMuted))
		ui.Text(a.commandKeyText("workbench.action.openSettings")).Style(s.FontSize(12), s.TextColor(colChromeMuted))
		ui.Button("×").Style(s.Width(24), s.Height(24), s.Padding(0), s.Radius(radiusControl),
			s.BorderWidth(0), s.Cursor(s.CursorPointer), s.Background(s.Transparent),
			s.Hover(s.Background(colChromeHover)), s.FontSize(13), s.TextColor(colChromeMuted)).
			FocusRing(false).Label("Close Settings").Tooltip("Close Settings").OnClick(func() { a.closeSettings() })
	})
}

// panelRowsScrollEl is the scrolling rows area shared by both layouts.
func (a *App) panelRowsScrollEl(st *settingsPanelState) {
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
}

// panelContentFooterEl is the save-target note at the column foot.
func (a *App) panelContentFooterEl() {
	ui.Text(func() string {
		if a.panelScopeBound() == panelScopeFolder {
			return "Changes save to this project's .vsgo/settings.json via its Transport (a remote project's file stays on the remote machine)."
		}
		return "Changes save to your user settings.json; a folder's .vsgo/settings.json can override Folder-enabled keys."
	}).Style(s.FontSize(11), s.TextColor(colChromeMuted))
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
				})
			})
			btn.Label(settingsCategoryTitle(catName) + " category").AccessSelected(selected).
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
		ui.Text(settingsCategoryTitle(c)).Style(s.FontSize(11), s.FontWeight(s.Bold),
			s.TextColor(colChromeMuted), s.Padding(6, 8, 0))
		for _, r := range inCat {
			a.settingsRowEl(r, scope)
		}
	}
}

// settingsRowEl lays out one row: title, json key, hint and status
func (a *App) settingsRowEl(row settingsRow, scope string) {
	overridden := scope == panelScopeUser && !row.ManualZoom && !row.ManualKeybindings && a.folderHas(row.Key())
	hint := row.Hint()
	if overridden {
		hint = locales.SettingsOverriddenByFolder() + hint
	}
	ui.Row().Style(s.Width(s.Fill), s.Padding(6, 8), s.Gap(10), s.Align(s.Center),
		s.Radius(radiusControl), s.Hover(s.Background(colChromeHover))).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text(row.Title).Style(s.FontSize(13), s.TextColor(colChromeText),
					s.FontWeight(s.Medium), s.SingleLine(true), s.MinWidth(0))
				ui.Text(row.Key()).Style(s.FontSize(11), s.TextColor(colChromeMuted),
					s.Font("monospace"), s.SingleLine(true), s.MinWidth(0))
				if overridden {
					ui.Text(locales.SettingsFolderBadge()).Style(s.FontSize(11), s.TextColor(s.Palette.Accent)).
						Tooltip(locales.SettingsOverriddenTooltip())
				}
			})
			if hint != "" {
				ui.Text(hint).Style(s.FontSize(11), s.TextColor(colChromeMuted))
			}
		})
		a.panelControlEl(row, scope, overridden)
		switch {
		case row.ManualZoom && scope == panelScopeUser:
			ui.Button(locales.SettingsReset()).Style(styleBoxButton).Label(row.Title + " reset").
				Tooltip(locales.SettingsResetZoomTooltip()).OnClick(func() { a.panelReset(row, scope) })
		case scope == panelScopeFolder && a.folderHas(row.Key()):
			ui.Button(locales.SettingsInherit()).Style(styleBoxButton).Label(row.Title + " inherit").
				Tooltip(locales.SettingsInheritTooltip()).
				OnClick(func() { a.panelReset(row, scope) })
		case scope == panelScopeUser && !row.ManualKeybindings && !a.isPrefDefault(row.Key()):
			ui.Button(locales.SettingsReset()).Style(styleBoxButton).Label(row.Title + " reset").
				Tooltip(locales.SettingsResetTooltip()).OnClick(func() { a.panelReset(row, scope) })
		}
	})
}
