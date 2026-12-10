package app

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// Classic VS Code chrome colors (Dark Modern / Light Modern of the
// pre-redesign UI), as light/dark pairs so every surface follows the
// window theme. The editor background of each pair is the active
// tab's background, which is what makes the tab bar read as one
// connected strip in classic VS Code.
var (
	colEditorBG  = s.LightDark(s.Hex("#ffffff"), s.Hex("#1e1e1e"))
	colSidebarBG = s.LightDark(s.Hex("#f3f3f3"), s.Hex("#252526"))
	// Frame tone behind every floating card (rail, sidebar, editor,
	// status bar): one step darker than the sidebar card in light,
	// one step lighter in dark, so each card separates by bg alone.
	colFrameBG       = s.LightDark(s.Hex("#e2e2e2"), s.Hex("#2b2b2e"))
	colActivityBG    = s.Hex("#333333")
	colTitleBG       = s.LightDark(s.Hex("#dddddd"), s.Hex("#3c3c3c"))
	colInputBG       = s.LightDark(s.Hex("#ffffff"), s.Hex("#3c3c3c"))
	colOverlayBG     = s.LightDark(s.Hex("#f3f3f3"), s.Hex("#252526"))
	colChromeText    = s.LightDark(s.Hex("#333333"), s.Hex("#cccccc"))
	colChromeMuted   = s.LightDark(s.Hex("#767676"), s.Hex("#8b8b8b"))
	colTabActiveText = s.LightDark(s.Hex("#333333"), s.Hex("#ffffff"))
	colTabInactive   = s.LightDark(s.Hex("#666666"), s.Hex("#999999"))
	// Quiet slate for chosen list rows (tree/search/git/picker): the
	// framework's SelectionColor slot exists exactly so a file tree
	// beside an editor doesn't shout in the accent blue.
	colSelection     = s.LightDark(s.Hex("#dfe6ee"), s.Hex("#3d4652"))
	colChromeHover   = s.LightDark(s.RGBA(0, 0, 0, 0.08), s.RGBA(255, 255, 255, 0.10))
	colChromePressed = s.LightDark(s.RGBA(0, 0, 0, 0.14), s.RGBA(255, 255, 255, 0.16))
	colButtonBG      = s.LightDark(s.Hex("#f3f3f3"), s.Hex("#3c3c3c"))
	colButtonHover   = s.LightDark(s.Hex("#e5e5e5"), s.Hex("#505050"))
	// Problems panel severity ink: softened classic VS Code red/yellow
	// (the editor theme's Error/Warning tokens, slightly muted for text).
	colError   = s.LightDark(s.Hex("#cd3131"), s.Hex("#f44747"))
	colWarning = s.LightDark(s.Hex("#bf8803"), s.Hex("#e6c419"))
)

// Corner-radius scale. The layout and keyboard model stay classic
// VS Code, but the corners follow MyGo's own softer register instead
// of VS Code's hard 2px: controls 6, tabs 8, floating cards 12.
// Edge-to-edge structural rails (activity bar, status bar, editor
// face) stay square — rounding only reads well on inset surfaces.
const (
	radiusControl = 6
	radiusTab     = 8
	radiusCard    = 12
)

// Flat title-bar / toolbar button: no pill, no border, soft corners.
// CursorPointer: an unset cursor inherits the ancestor's (the
// editor's text cursor otherwise leaks over every button).
var styleFlatButton = s.Of(
	s.Height(24), s.Padding(0, 8), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
	s.Background(s.Transparent), s.FontSize(13), s.TextColor(colChromeText),
	s.Hover(s.Background(colChromeHover)),
	s.Pressed(s.Background(colChromePressed)),
)

// Secondary button for panels and the empty state: a filled,
// borderless rounded rectangle (classic VS Code buttons carry no
// outline). Softer than the control radius scale and a touch
// taller so box buttons read as buttons, not small squares.
var styleBoxButton = s.Of(
	s.Height(28), s.Padding(0, 12), s.Radius(9), s.BorderWidth(0), s.Cursor(s.CursorPointer),
	// Base fill is the button-hover tone: colButtonBG equals the
	// overlay/sidebar card tone in light theme, which made box
	// buttons read as bare text there.
	s.Background(colButtonHover),
	s.FontSize(13), s.TextColor(colChromeText),
	s.Hover(s.Background(colChromeHover)), s.Pressed(s.Background(colChromePressed)),
)

// effectiveWindowFontSize resolves a window font size setting: 0 is
// the framework default (13).
func effectiveWindowFontSize(fontSize int) int {
	if fontSize == 0 {
		return 13
	}
	return fontSize
}

// vscodeDarkTheme is the classic Dark Modern palette mapped onto the
// framework theme tokens (Background is the editor face). fontSize 0
// means the default 13.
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
		Scrollbar:       s.RGBA(255, 255, 255, 0.35),
		Radius:          radiusControl,
		FontSize:        float32(effectiveWindowFontSize(fontSize)),
		Spacing:         4,
	}
}

// vscodeLightTheme is the classic Light Modern palette. fontSize 0
// means the default 13.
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
		Scrollbar:       s.RGBA(0, 0, 0, 0.32),
		Radius:          radiusControl,
		FontSize:        float32(effectiveWindowFontSize(fontSize)),
		Spacing:         4,
	}
}

// applyTheme installs the classic light/dark themes for mode:
// "dark" / "light" force one; "system" (and unset "") follows the
// OS appearance live via SetThemes.
func (a *App) applyTheme(c *ui.Context) {
	fs := a.settings.UiFontSize
	switch a.effectiveThemeMode() {
	case "dark":
		c.SetTheme(vscodeDarkTheme(fs))
	case "light":
		c.SetTheme(vscodeLightTheme(fs))
	default:
		c.SetThemes(vscodeLightTheme(fs), vscodeDarkTheme(fs))
	}
}

// effectiveDark reports the theme the window currently shows: the
// forced mode when set, else the system-following theme's Dark flag.
// Safe inside bindings (Theme() subscribes) and handlers alike.
func (a *App) effectiveDark() bool {
	switch a.themeMode.Get() {
	case "dark":
		return true
	case "light":
		return false
	}
	return ui.Current().Theme().Dark
}

// nextThemeMode is the rail toggle's cycle: system -> forced
// opposite of what's showing -> the other forced mode -> system.
// Starting from system it first forces the opposite of the current
// appearance, so the first click always visibly flips.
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
// from "system" it forces the opposite of the current appearance,
// otherwise it rotates. The write is folder-override aware like
// cycleThemeSetting: when the folder sets themeMode the next value
// goes to the folder file, else to the user preference.
func (a *App) toggleTheme() {
	next := nextThemeMode(a.effectiveThemeMode(), a.effectiveDark())
	if a.folderHas("themeMode") {
		if err := a.setFolderPref("themeMode", jsonStringRaw(next)); err != nil {
			a.toastError("Settings: themeMode: " + err.Error())
			return
		}
	} else if err := a.setUserPref("themeMode", jsonStringRaw(next)); err != nil {
		a.toastError("Settings: themeMode: " + err.Error())
		return
	}
	a.panelBump()
}

// classicEditorTheme is one editor theme whose colors are light/dark
// pairs of the classic VS Code token colors, so every open document
// follows the window theme without being rebuilt. Assigned to each
// doc's State in wireEditor.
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
