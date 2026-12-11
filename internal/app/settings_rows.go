package app

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// settings_rows.go: schema-driven row builders, effective/display
// value decoding, and the per-kind control widgets. Split from
// settings_ui.go (lifecycle, scope tabs, search, panel container);
// same package, no behavior change.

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
