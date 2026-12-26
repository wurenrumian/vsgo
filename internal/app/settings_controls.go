package app

import (
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"vsgo/internal/locales"
)

func (a *App) panelControlEl(row settingsRow, scope string, overridden bool) {
	if row.ManualZoom {
		a.panelZoomControl()
		return
	}
	if row.ManualKeybindings {
		ui.Button(locales.SettingsOpenEllipsis()).Style(styleSettingsButton).Label("Keyboard Shortcuts…").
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
	}).Style(styleSettingsButton).Label(locales.SettingsUpdateCheckNow()).
		Disabled(func() bool { return a.updateCheckingSig().Get() })
	btn.OnClick(func() { a.checkForUpdatesNow() })
}
func (a *App) panelSearchHistoryControl() {
	btn := ui.Button(locales.SettingsClearSearchHistory()).Style(styleSettingsButton).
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
	ui.Row().Style(s.Height(28), s.Padding(2), s.Gap(2), s.Radius(radiusControl), s.Background(colSettingsTrackBG), s.NoShrink(true)).Children(func() {
		for _, ch := range choices {
			btn := ui.Button("").Style(
				s.Height(24), s.Padding(0), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
				s.Background(func() s.Color {
					if cur() == ch.mode {
						return colEditorBG
					}
					return s.Transparent
				}),
				ui.Animate(motionSelected),
				s.Enter(s.Background(s.Transparent)),
			).Label(ch.label)
			btn.Children(func() {
				ui.ZStack().Style(s.Height(s.Fill), s.Padding(0, 10), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Text(func() string { return ch.label }).Style(s.FontSize(13),
						s.TextColor(func() s.Color {
							if cur() == ch.mode {
								return colChromeText
							}
							return colChromeMuted
						}),
						ui.Animate(motionSelected))
				})
			})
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
	case "searchOpenMode":
		switch value {
		case "", "side":
			return locales.SettingsEnumSidePane()
		case "float":
			return locales.SettingsEnumFloatingTab()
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
	trigger.Style(styleSettingsButton, s.Width(220), s.Height(28), s.Radius(radiusControl), s.FontSize(13), s.Justify(s.SpaceBetween))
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
			s.Shadow(s.BoxShadow{Y: 12, Blur: 32, Color: s.RGBA(0, 0, 0, 0.35)}), stylePopoverMotion)
		for _, opt := range row.Field.Options {
			label := settingsEnumLabel(key, opt)
			sel.Item(opt).Label(label).Style(s.Padding(0, 8), s.Height(28), s.Radius(radiusControl),
				s.Cursor(s.CursorPointer), s.FontSize(13), s.TextColor(colChromeText),
				s.Focused(s.Background(colChromeHover)), s.Checked(s.FontWeight(s.Semibold)), ui.Animate(motionMicro)).Children(func() {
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

// styleStepperButton styles the compact stepper buttons in settings rows.
var styleStepperButton = s.Of(
	s.Height(22), s.Padding(0), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
	s.Background(s.Transparent), s.FontSize(15), s.TextColor(colChromeText),
	s.Hover(s.Background(colSettingsControlHover)), s.Pressed(s.Background(colChromePressed)),
	ui.Animate(motionMicro),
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
		s.Background(colSettingsControlBG), s.Radius(radiusControl), ui.Animate(motionTheme)).Children(func() {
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
		s.Background(colSettingsControlBG), s.Radius(radiusControl), ui.Animate(motionTheme)).Children(func() {
		ui.Button("-").Style(styleStepperButton, s.Width(30)).
			Label("Window: Zoom decrease").Tooltip(locales.SettingsZoomOut()).
			OnClick(func() { a.zoomBy(-1); a.panelBump() })
		ui.Text(func() string { return zoomPercent(ui.Current().Zoom()) }).
			Style(s.FontSize(13), s.TextColor(colChromeText), s.Width(54), s.TextAlign(s.Center))
		ui.Button("+").Style(styleStepperButton, s.Width(30)).
			Label("Window: Zoom increase").Tooltip(locales.SettingsZoomIn()).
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
	input.Placeholder(locales.SettingsValuePlaceholder()).Label(locales.SettingsValueLabel(row.Title))
	input.OnSubmit(commit)
	input.OnFocus(func(on bool) {
		if on {
			st.editing = id
		} else if st.editing == id {
			st.editing = ""
		}
	})
	el := input.Style(s.Width(220), s.Height(28), s.Radius(radiusControl),
		s.BorderWidth(0), s.Background(colSettingsControlBG), ui.Animate(motionTheme))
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
	input.Placeholder("80, 100").Label(locales.SettingsValueLabel(row.Title))
	input.OnSubmit(commit)
	input.OnFocus(func(on bool) {
		if on {
			st.editing = id
		} else if st.editing == id {
			st.editing = ""
		}
	})
	el := input.Style(s.Width(220), s.Height(28), s.Radius(radiusControl),
		s.BorderWidth(0), s.Background(colSettingsControlBG), ui.Animate(motionTheme))
	el.OnFocusLeave(commit)
	if overridden {
		el.Disabled(true).Tooltip(locales.SettingsOverriddenTooltip())
	}
}

// splitFontStack splits a stored comma-separated font stack into its
// primary family and fallback tail.
func splitFontStack(stored string) (primary, fallback string) {
	var parts []string
	for tok := range strings.SplitSeq(stored, ",") {
		if t := strings.TrimSpace(tok); t != "" {
			parts = append(parts, t)
		}
	}
	if len(parts) == 0 {
		return "", ""
	}
	return parts[0], strings.Join(parts[1:], ", ")
}

// joinFontStack joins a primary family with a comma-separated fallback list.
func joinFontStack(primary, fallback string) string {
	parts := make([]string, 0, 4)
	if p := strings.TrimSpace(primary); p != "" {
		parts = append(parts, p)
	}
	for tok := range strings.SplitSeq(fallback, ",") {
		if t := strings.TrimSpace(tok); t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, ", ")
}

// panelFontFamilyControl is the editorFontFamily specialization:
// a ui.Select over monospaced families plus a fallback-stack field.
func (a *App) panelFontFamilyControl(row settingsRow, scope string, overridden bool) {
	key := row.Key()
	st := a.panelState()
	id := panelSignalID(scope, key)
	cur := decodeStringRaw(a.panelScopeRaw(key, scope))
	primary, fallback := splitFontStack(cur)
	display := primary
	if display == "" {
		display = fontDefaultLabel()
	}
	sig := st.enumSig(id, display)
	fallbackSig := st.textSig(id, fallback)
	options := []string{}
	if primary != "" {
		options = append(options, primary)
	}
	for _, name := range cachedMonoFontFamilies() {
		if !slices.Contains(options, name) {
			options = append(options, name)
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
		raw := decodeStringRaw(a.panelScopeRaw(key, scope))
		storedPrimary := v
		if isFontDefaultLabel(v) {
			storedPrimary = ""
		}
		stored := ""
		if storedPrimary != "" {
			_, currentFallback := splitFontStack(raw)
			stored = joinFontStack(storedPrimary, currentFallback)
		}
		if stored == raw {
			return
		}
		_ = a.panelWriteScoped(key, jsonStringRaw(stored), scope)
	})
	commitFallback := func() {
		if overridden {
			return
		}
		primaryNow := sig.Peek()
		if isFontDefaultLabel(primaryNow) {
			primaryNow = ""
		}
		stored := joinFontStack(primaryNow, fallbackSig.Peek())
		if stored == decodeStringRaw(a.panelScopeRaw(key, scope)) {
			return
		}
		if err := a.panelWriteScoped(key, jsonStringRaw(stored), scope); err == nil {
			if _, normalized := splitFontStack(stored); fallbackSig.Peek() != normalized {
				fallbackSig.Set(normalized)
			}
		}
	}

	ui.Column().Style(s.Gap(6), s.Align(s.End)).Children(func() {
		sel := ui.Select(sig, options).Label(row.Title + " select")
		if overridden {
			sel.Disabled(true).Tooltip(locales.SettingsOverriddenTooltip())
		}
		sel.Style(s.Width(220), s.Height(28), s.Radius(radiusControl),
			s.Background(colSettingsControlBG), s.Hover(s.Background(colSettingsControlHover)),
			ui.Animate(motionTheme))
		input := ui.TextInput(fallbackSig)
		input.Placeholder(locales.SettingsFontFamilyFallback())
		input.Label(row.Title + " fallback fonts")
		input.OnSubmit(commitFallback)
		input.OnFocus(func(on bool) {
			if on {
				st.editing = id
			} else if st.editing == id {
				st.editing = ""
			}
		})
		el := input.Style(s.Width(220), s.Height(28), s.Radius(radiusControl),
			s.BorderWidth(0), s.Background(colSettingsControlBG), ui.Animate(motionTheme))
		el.OnFocusLeave(commitFallback)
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

var (
	monoFontsOnce sync.Once
	monoFontsList []string
)

func cachedMonoFontFamilies() []string {
	monoFontsOnce.Do(func() {
		for _, fam := range ui.FontFamilies() {
			if fam.Monospaced && !slices.Contains(monoFontsList, fam.Name) {
				monoFontsList = append(monoFontsList, fam.Name)
			}
		}
	})
	return monoFontsList
}
