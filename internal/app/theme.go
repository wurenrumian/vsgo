package app

import (
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/locales"
	isettings "vsgo/internal/settings"
)

// Classic VS Code chrome colors (Dark Modern / Light Modern of the
// pre-redesign UI), as light/dark pairs so every surface follows
var (
	colEditorBG      = s.LightDark(s.Hex("#ffffff"), s.Hex("#1e1e1e"))
	colSidebarBG     = s.LightDark(s.Hex("#f3f3f3"), s.Hex("#252526"))
	colFrameBG       = s.LightDark(s.Hex("#e2e2e2"), s.Hex("#2b2b2e"))
	colActivityBG    = s.Hex("#333333")
	colTitleBG       = s.LightDark(s.Hex("#dddddd"), s.Hex("#3c3c3c"))
	colInputBG       = s.LightDark(s.Hex("#ffffff"), s.Hex("#3c3c3c"))
	colOverlayBG     = s.LightDark(s.Hex("#f3f3f3"), s.Hex("#252526"))
	colChromeText    = s.LightDark(s.Hex("#333333"), s.Hex("#cccccc"))
	colChromeMuted   = s.LightDark(s.Hex("#767676"), s.Hex("#8b8b8b"))
	colTabActiveText = s.LightDark(s.Hex("#333333"), s.Hex("#ffffff"))
	colTabInactive   = s.LightDark(s.Hex("#666666"), s.Hex("#999999"))
	colSelection     = s.LightDark(s.Hex("#dfe6ee"), s.Hex("#3d4652"))
	colChromeHover   = s.LightDark(s.RGBA(0, 0, 0, 0.08), s.RGBA(255, 255, 255, 0.10))
	colChromePressed = s.LightDark(s.RGBA(0, 0, 0, 0.14), s.RGBA(255, 255, 255, 0.16))
	colButtonBG      = s.LightDark(s.Hex("#f3f3f3"), s.Hex("#3c3c3c"))
	colButtonHover   = s.LightDark(s.Hex("#e5e5e5"), s.Hex("#505050"))
	// Settings row hover sits close to colOverlayBG so controls (inputs,
	// steppers, selects, buttons) always keep a distinct raised surface.
	colSettingsRowHover     = s.LightDark(s.RGBA(0, 0, 0, 0.045), s.RGBA(255, 255, 255, 0.045))
	colSettingsControlBG    = s.LightDark(s.Hex("#ffffff"), s.Hex("#3d3d42"))
	colSettingsControlHover = s.LightDark(s.Hex("#f5f5f5"), s.Hex("#4c4c52"))
	colSettingsTrackBG      = s.LightDark(s.Hex("#e0e0e4"), s.Hex("#38383d"))
	colError                = s.LightDark(s.Hex("#cd3131"), s.Hex("#f44747"))
	colWarning              = s.LightDark(s.Hex("#bf8803"), s.Hex("#e6c419"))
)

// Corner-radius scale. The layout and keyboard model stay classic
const (
	radiusControl = 6
	radiusTab     = 8
	radiusCard    = 12
)

// Flat title-bar / toolbar button: no pill, no border, soft corners.
var styleFlatButton = s.Of(
	s.Height(24), s.Padding(0, 8), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
	s.Background(s.Transparent), s.FontSize(13), s.TextColor(colChromeText),
	s.Hover(s.Background(colChromeHover)),
	s.Pressed(s.Background(colChromePressed)),
	ui.Animate(motionMicro),
)

// Secondary button for panels and the empty state: a filled
var styleBoxButton = s.Of(
	s.Height(28), s.Padding(0, 12), s.Radius(9), s.BorderWidth(0), s.Cursor(s.CursorPointer),
	s.Background(colButtonHover),
	s.FontSize(13), s.TextColor(colChromeText),
	s.Hover(s.Background(colChromeHover)), s.Pressed(s.Background(colChromePressed)),
	ui.Animate(motionMicro),
)

// Raised control button for settings rows so it stays distinct on row hover.
var styleSettingsButton = s.Of(
	s.Height(28), s.Padding(0, 12), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
	s.Background(colSettingsControlBG),
	s.FontSize(13), s.TextColor(colChromeText),
	s.Hover(s.Background(colSettingsControlHover)), s.Pressed(s.Background(colChromePressed)),
	ui.Animate(motionMicro),
)

// effectiveWindowFontSize resolves a window font size setting: 0
func effectiveWindowFontSize(fontSize int) int {
	if fontSize == 0 {
		return 13
	}
	return fontSize
}

// uiFontFamilyNames lists framework font families in framework order.
func uiFontFamilyNames() []string {
	fams := ui.FontFamilies()
	names := make([]string, 0, len(fams))
	for _, fam := range fams {
		if fam.Name != "" {
			names = append(names, fam.Name)
		}
	}
	return names
}

// uiFontFamilyOptions is the enum values: "" (system default) first, then family names.
func uiFontFamilyOptions() []string {
	opts := []string{""}
	seen := map[string]bool{"": true}
	for _, name := range uiFontFamilyNames() {
		if !seen[name] {
			seen[name] = true
			opts = append(opts, name)
		}
	}
	return opts
}

// normalizeUIFontFamily validates against installed families; unknown values fall back to system default.
// Empty values skip enumeration so the common startup path stays cheap.
func normalizeUIFontFamily(v *string) *string {
	if isettings.NormalizeUIFontFamily(v) == nil {
		return nil
	}
	return isettings.NormalizeUIFontFamilyAllowed(v, uiFontFamilyNames())
}

// vscodeDarkTheme is the classic Dark Modern palette mapped onto the
// framework theme tokens (Background is the editor face). fontSize 0
func vscodeDarkTheme(fontSize int) *ui.Theme {
	return &ui.Theme{
		Dark:            true,
		Background:      s.Hex("#1e1e1e"),
		Surface:         s.Hex("#3c3c3c"),
		SurfaceHover:    s.Hex("#505050"),
		SurfacePressed:  s.Hex("#5a5a5a"),
		Border:          s.Hex("#454545"),
		Text:            s.Hex("#cccccc"),
		TextMuted:       s.Hex("#8b8b8b"),
		Accent:          s.Hex("#4c7da8"),
		AccentHover:     s.Hex("#5d8cb8"),
		AccentPressed:   s.Hex("#3d6a94"),
		AccentText:      s.Hex("#ffffff"),
		InactiveAccent:  s.Hex("#71717a"),
		Danger:          s.Hex("#f14c4c"),
		Warning:         s.Hex("#cca700"),
		Success:         s.Hex("#89d185"),
		Selection:       s.Hex("#3d4652"),
		Focus:           s.RGBA(76, 125, 168, 0.6),
		FocusRingWidth:  2,
		FocusRingOffset: 1,
		Scrollbar:       s.RGBA(255, 255, 255, 0.20),
		ScrollbarWidth:  8,
		ScrollbarStyle: ui.ScrollbarStyle{
			TrackWidth: 14, ThumbWidth: 8, Radius: 4, MinLength: 40,
			Thumb:  s.RGBA(255, 255, 255, 0.20),
			Hover:  s.RGBA(255, 255, 255, 0.38),
			Active: s.RGBA(255, 255, 255, 0.55),
		},
		TooltipDelay: tooltipShowDelay,
		Radius:       radiusControl,
		FontSize:     float32(effectiveWindowFontSize(fontSize)),
		Spacing:      4,
	}
}

// vscodeLightTheme is the classic Light Modern palette. fontSize 0
func vscodeLightTheme(fontSize int) *ui.Theme {
	return &ui.Theme{
		Background:      s.Hex("#ffffff"),
		Surface:         s.Hex("#f3f3f3"),
		SurfaceHover:    s.Hex("#e5e5e5"),
		SurfacePressed:  s.Hex("#d3d3d3"),
		Border:          s.Hex("#d4d4d4"),
		Text:            s.Hex("#333333"),
		TextMuted:       s.Hex("#767676"),
		Accent:          s.Hex("#3d6fa8"),
		AccentHover:     s.Hex("#2f5f97"),
		AccentPressed:   s.Hex("#2a568c"),
		AccentText:      s.Hex("#ffffff"),
		InactiveAccent:  s.Hex("#71717a"),
		Danger:          s.Hex("#e51400"),
		Warning:         s.Hex("#bf8803"),
		Success:         s.Hex("#388a34"),
		Selection:       s.Hex("#dfe6ee"),
		Focus:           s.RGBA(61, 111, 168, 0.55),
		FocusRingWidth:  2,
		FocusRingOffset: 1,
		Scrollbar:       s.RGBA(0, 0, 0, 0.18),
		ScrollbarWidth:  8,
		ScrollbarStyle: ui.ScrollbarStyle{
			TrackWidth: 14, ThumbWidth: 8, Radius: 4, MinLength: 40,
			Thumb:  s.RGBA(0, 0, 0, 0.18),
			Hover:  s.RGBA(0, 0, 0, 0.34),
			Active: s.RGBA(0, 0, 0, 0.50),
		},
		TooltipDelay: tooltipShowDelay,
		Radius:       radiusControl,
		FontSize:     float32(effectiveWindowFontSize(fontSize)),
		Spacing:      4,
	}
}

// applyTheme installs the classic light/dark themes for mode:
// "dark" / "light" force one; "system" (and unset "") follows
func (a *App) applyTheme(c *ui.Context) {
	fs := a.settings.UiFontSize
	fam := a.effectiveUIFontFamily()
	switch a.effectiveThemeMode() {
	case "dark":
		th := vscodeDarkTheme(fs)
		th.Font = fam
		c.SetTheme(th)
	case "light":
		th := vscodeLightTheme(fs)
		th.Font = fam
		c.SetTheme(th)
	default:
		lt := vscodeLightTheme(fs)
		lt.Font = fam
		dt := vscodeDarkTheme(fs)
		dt.Font = fam
		c.SetThemes(lt, dt)
	}
	a.syncWindowButtonsTheme()
}

// setWindowButtonsTheme applies a native caption-button theme; the seam
// lets tests record calls without a real window (nil-safe no-op).
var setWindowButtonsTheme = func(w *mygo.Window, src mygo.ThemeSource) {
	if w != nil {
		w.SetWindowButtonsTheme(src)
	}
}

// windowButtonsThemeSource maps the effective appearance to the native
// caption-button theme: dark title bars need light glyphs and vice versa.
func windowButtonsThemeSource(dark bool) mygo.ThemeSource {
	if dark {
		return mygo.ThemeDark
	}
	return mygo.ThemeLight
}

func (a *App) applyWindowButtonsTheme(w *mygo.Window) {
	if w == nil {
		return
	}
	setWindowButtonsTheme(w, windowButtonsThemeSource(a.effectiveDark()))
}

// watchWindowButtonsTheme re-applies the caption theme when the window's
// resolved theme flips (OS auto light/dark while following the system).
func (a *App) watchWindowButtonsTheme(c *ui.Context) {
	if a == nil || c == nil {
		return
	}
	ui.Watch(func() bool { return c.Theme().Dark }, func(dark, prev bool) {
		if dark != prev {
			a.syncWindowButtonsTheme()
		}
	})
}

// syncWindowButtonsTheme re-applies the caption theme to this App's own
// workspace window and its editor-only satellite windows. Other Apps
// cover their own windows when their theme re-applies.
func (a *App) syncWindowButtonsTheme() {
	if a == nil || a.orchestrator == nil {
		return
	}
	seen := map[*mygo.Window]bool{}
	apply := func(w *mygo.Window) {
		if w != nil && !seen[w] {
			seen[w] = true
			a.applyWindowButtonsTheme(w)
		}
	}
	if e := a.orchestrator.entryForApp(a); e != nil {
		apply(e.win)
	}
	for _, ew := range a.orchestrator.editorWindows {
		if ew == nil || (ew.owner != nil && ew.owner != a) {
			continue
		}
		apply(ew.win)
	}
}

// themeAppearanceDark resolves a mode to the appearance it shows:
// forced modes are their own appearance; follow-system (and unset)
func themeAppearanceDark(mode string, systemDark bool) bool {
	switch mode {
	case "dark":
		return true
	case "light":
		return false
	}
	return systemDark
}

// themeModeIcon picks the 3-state theme glyph: monitor for follow-system,
// moon for dark, sun for light.
func themeModeIcon(mode string) *ui.SVG {
	switch mode {
	case "dark":
		return iconMoon
	case "light":
		return iconSun
	default:
		return iconMonitor
	}
}

// themeButtonTip is the theme buttons' tooltip for one state: the
// mode line (themeModeTip, which already names the current
func themeButtonTip(mode string, darkNow, folderOverride bool) string {
	tip := themeModeTip(mode, darkNow)
	if folderOverride {
		tip += " (folder override; Toggle writes the folder setting)"
	}
	return tip
}

// effectiveDarkMode resolves one mode to the appearance on screen
func (a *App) effectiveDarkMode(mode string) bool {
	switch mode {
	case "dark":
		return true
	case "light":
		return false
	}
	if a.viewCtx != nil {
		return a.viewCtx.Theme().Dark
	}
	return false
}

// effectiveDark reports the theme the window currently shows: the
// folder override when set, else the user's forced mode, else
func (a *App) effectiveDark() bool {
	return a.effectiveDarkMode(a.effectiveThemeMode())
}

// effectiveDarkBound is effectiveDark for bindings: subscribes to both
// themeMode and the window's live Theme signal (OS changes and folder overrides).
func (a *App) effectiveDarkBound() bool {
	if a.viewCtx != nil {
		_ = a.viewCtx.Theme()
	}
	return a.effectiveDarkMode(a.effectiveThemeModeBound())
}

// nextThemeMode is the rail toggle's cycle: system -> forced
func nextThemeMode(mode string, darkNow bool) string {
	switch mode {
	case "dark":
		return "light"
	case "light":
		return "system"
	default: // "system", unset, or anything else
		if darkNow {
			return "light"
		}
		return "dark"
	}
}

// themeModeTip describes the current mode for the rail tooltip.
func themeModeTip(mode string, darkNow bool) string {
	switch mode {
	case "dark":
		return "Theme: Dark — click to switch"
	case "light":
		return "Theme: Light — click to switch"
	default:
		now := "Light"
		if darkNow {
			now = "Dark"
		}
		return "Theme: Follow System (" + now + ") — click to force a theme"
	}
}

// toggleTheme advances the theme mode cycle (system/dark/light):
// from "system" it forces the opposite of the current appearance
func (a *App) toggleTheme() {
	next := nextThemeMode(a.effectiveThemeMode(), a.effectiveDark())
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

// classicEditorTheme is one editor theme whose colors are light/dark
var classicEditorTheme = makeClassicEditorTheme()

func makeClassicEditorTheme() *editor.Theme {
	pair := func(light, dark string) s.Color {
		return s.LightDark(s.Hex(light), s.Hex(dark))
	}
	t := &editor.Theme{
		Background:        pair("#ffffff", "#1e1e1e"),
		Text:              pair("#333333", "#d4d4d4"),
		LineNumber:        pair("#999999", "#858585"),
		ActiveLineNumber:  pair("#333333", "#d4d4d4"),
		ActiveLine:        s.LightDark(s.RGBA(0, 0, 0, 0.035), s.RGBA(255, 255, 255, 0.045)),
		Selection:         pair("#add6ff", "#264f78"),
		InactiveSelection: pair("#e5ebf1", "#3a3d41"),
		Cursor:            pair("#212121", "#aeaead"),
		MatchingBracket:   s.LightDark(s.RGBA(0, 0, 0, 0.35), s.RGBA(234, 234, 234, 0.25)),
		Error:             pair("#cd3131", "#f44747"),
		Warning:           pair("#bf8803", "#ffcc00"),
		Info:              pair("#007acc", "#75beff"),
		Hint:              pair("#6e7681", "#eeeeee"),
		Added:             pair("#587c0c", "#487e02"),
		Deleted:           pair("#a1260d", "#a1260d"),
		Modified:          pair("#0066b8", "#0e639c"),
	}
	tok := func(k editor.TokenKind, light, dark string) {
		t.Tokens[k].Color = pair(light, dark)
	}
	tok(editor.TokenKeyword, "#0000ff", "#569cd6")
	tok(editor.TokenType, "#267f99", "#4ec9b0")
	tok(editor.TokenFunction, "#795e26", "#dcdcaa")
	tok(editor.TokenProperty, "#001080", "#9cdcfe")
	tok(editor.TokenConstant, "#0070c1", "#569cd6")
	tok(editor.TokenNumber, "#098658", "#b5cea8")
	tok(editor.TokenString, "#a31515", "#ce9178")
	tok(editor.TokenComment, "#008000", "#6a9955")
	tok(editor.TokenOperator, "#333333", "#d4d4d4")
	tok(editor.TokenPunctuation, "#333333", "#d4d4d4")
	tok(editor.TokenTag, "#800000", "#569cd6")
	tok(editor.TokenAttribute, "#ee0000", "#9cdcfe")
	tok(editor.TokenMeta, "#795e26", "#dcdcaa")
	tok(editor.TokenHeading, "#0000ff", "#569cd6")
	t.Tokens[editor.TokenHeading].Bold = true
	t.Tokens[editor.TokenStrong].Bold = true
	t.Tokens[editor.TokenEmphasis].Italic = true
	tok(editor.TokenInvalid, "#cd3131", "#f44747")
	return t
}
