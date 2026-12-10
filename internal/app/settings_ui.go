package app

import (
	"fmt"
	"os"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Settings panel (T-0018 MVP): a floating card opened with Ctrl+, in
// the picker's visual register (absolute overlay, Esc closes). It is
// not a picker and does not touch picker.go: rows are labels with an
// inline value control and a reset button.
//
// Folder override: when the current project's .vsgo/settings.json set
// a field, its row shows "folder" and the control/reset are disabled
// (the user value stays editable in the file, but this folder wins).
//
// External edits: opening the panel stats the user settings file and
// reloads it when its mtime is newer than the one recorded at load/save
// — the MVP stand-in for fsnotify (deferred in T-0018).

// settingsRow is one line of the panel: a title, the control that
// edits the setting, and a reset action.
type settingsRow struct {
	Title      string
	Folder     bool // this project's folder file overrides the value
	Build      func() ui.Element
	ResetLabel string
	Reset      func()
}

func (a *App) openSettings() {
	// Re-read the user file first: an editor outside vsgo may have
	// changed it (fsnotify is deferred; this is the mtime check).
	a.reloadSettingsIfChanged()
	a.settingsQuery.Set("")
	a.settingsOpen.Set(true)
}

func (a *App) closeSettings() {
	a.settingsOpen.Set(false)
	if a.editorEl.Valid() {
		a.editorEl.Focus()
	}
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
// override (a separate project file) is untouched.
func (a *App) reloadSettingsIfChanged() {
	if a.settingsFile == "" {
		return
	}
	info, err := os.Stat(a.settingsFile)
	if err != nil || !info.ModTime().After(a.settingsMod) {
		return
	}
	st := loadSettings(a.settingsFile)
	a.settings = st
	a.settingsMod = info.ModTime()
	if st.SidebarWidth > 0 {
		a.sidebarW.Set(st.SidebarWidth)
	}
	a.sidebarVisible.Set(!st.SidebarHidden)
	a.themeMode.Set(st.ThemeMode)
	a.applyEditorPrefs()
	a.applyThemeNow()
}

// settingsRows lists the panel's rows, in display order. The minimum
// set for the MVP: theme, word wrap, tab size, zoom, sidebar.
func (a *App) settingsRows() []settingsRow {
	return []settingsRow{
		{
			Title:  "Theme",
			Folder: a.folder.hasTheme,
			Build: func() ui.Element {
				return ui.Button(themeModeLabel(a.effectiveThemeModeBound())).
					Style(styleBoxButton).
					Tooltip("Cycle: follow system → dark → light").
					OnClick(func() { a.cycleThemeSetting() })
			},
			ResetLabel: "Reset Theme",
			Reset:      func() { a.setThemeSetting("system") },
		},
		{
			Title:  "Editor: Word Wrap",
			Folder: a.folder.hasSoftWrap,
			Build: func() ui.Element {
				return ui.Button(onOffLabel(a.effectiveSoftWrapOn())).
					Style(styleBoxButton).
					Tooltip("Wrap long lines at the editor width").
					OnClick(func() { a.setWordWrapSetting(!a.effectiveSoftWrapOn()) })
			},
			ResetLabel: "Reset Word Wrap",
			Reset:      func() { a.resetWordWrapSetting() },
		},
		{
			Title:      "Editor: Tab Size",
			Folder:     a.folder.hasTabSize,
			Build:      func() ui.Element { return a.tabSizeControl() },
			ResetLabel: "Reset Tab Size",
			Reset:      func() { a.resetTabSizeSetting() },
		},
		{
			Title:      "Editor: Font Size",
			Build:      func() ui.Element { return a.editorFontSizeControl() },
			ResetLabel: "Reset Font Size",
			Reset:      func() { a.resetEditorFontSizeSetting() },
		},
		{
			Title:      "Window: Font Size",
			Build:      func() ui.Element { return a.uiFontSizeControl() },
			ResetLabel: "Reset Window Font Size",
			Reset:      func() { a.resetUiFontSizeSetting() },
		},
		{
			Title: "Window: Zoom",
			Build: func() ui.Element {
				return ui.Text(func() string { return zoomPercent(ui.Current().Zoom()) }).
					Style(s.FontSize(13), s.TextColor(colChromeText))
			},
			ResetLabel: "Reset Zoom",
			Reset:      func() { a.resetZoom() },
		},
		{
			Title: "Appearance: Sidebar",
			Build: func() ui.Element {
				return ui.Button(visibleLabel(a.sidebarVisible.Get())).
					Style(styleBoxButton).
					Tooltip("Show or fold the primary sidebar").
					OnClick(func() { a.toggleSidebarSetting() })
			},
			ResetLabel: "Reset Sidebar",
			Reset:      func() { a.setSidebarVisible(true) },
		},
	}
}

// visibleSettingsRows filters rows by title against the query.
func (a *App) visibleSettingsRows() []settingsRow {
	all := a.settingsRows()
	q := strings.ToLower(strings.TrimSpace(a.settingsQuery.Get()))
	if q == "" {
		return all
	}
	out := make([]settingsRow, 0, len(all))
	for _, row := range all {
		if strings.Contains(strings.ToLower(row.Title), q) {
			out = append(out, row)
		}
	}
	return out
}

// settingsPanel renders the overlay. Same shape as pickerPanel: the
// card floats over the editor, nothing is squeezed. A Dynamic around
// the card re-runs it when the query or a setting signal changes.
func (a *App) settingsPanel() {
	ui.Row().Style(s.Position(s.Absolute), s.Top(36), s.Left(0), s.Right(0), s.ZIndex(60),
		s.Padding(14, 24, 0), s.Justify(s.Center)).Children(func() {
		ui.Dynamic(func() { a.settingsCard() })
	})
}

// settingsCard is the panel's card, rebuilt by the Dynamic above.
func (a *App) settingsCard() {
	// Global Esc (T-0032②, same pattern as the picker): takes Esc
	// wherever the focus is after the search field's own OnKey,
	// so the panel closes even after focus leaves the field —
	// closeSettings returns focus to the editor.
	ui.Column().Style(s.Width(680), s.Height(448), s.Padding(12), s.Gap(8),
		s.Background(colOverlayBG), s.Radius(radiusCard), s.Cursor(s.CursorDefault),
		s.Shadow(s.BoxShadow{Y: 12, Blur: 32, Color: s.RGBA(0, 0, 0, 0.35)})).
		OverlayShortcut(0, ui.KeyEscape, func() { a.closeSettings() }).Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text("Settings").Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(colChromeText), s.Grow(1))
			ui.Text("Ctrl+,").Style(s.FontSize(12), s.TextColor(colChromeMuted))
			ui.Button("×").Style(s.Width(24), s.Height(24), s.Padding(0), s.Radius(radiusControl),
				s.BorderWidth(0), s.Cursor(s.CursorPointer), s.Background(s.Transparent),
				s.Hover(s.Background(colChromeHover)), s.FontSize(13), s.TextColor(colChromeMuted)).
				FocusRing(false).OnClick(func() { a.closeSettings() })
		})
		field := ui.SearchField(a.settingsQuery)
		field.Placeholder("Search settings")
		field.Ref(&a.settingsInputEl)
		search := field.Style(s.Width(s.Fill), s.Height(28), s.Radius(radiusControl),
			s.BorderWidth(0), s.Background(colInputBG))
		// Focus every build (the picker does the same): the field
		// keeps the keyboard while rows re-render after an edit.
		search.Focus()
		search.OnKey(func(k ui.KeyEvent) bool {
			if k.Key == ui.KeyEscape {
				a.closeSettings()
				return true
			}
			return false
		})
		rows := a.visibleSettingsRows()
		ui.Text(fmt.Sprintf("%d settings", len(rows))).
			Style(s.FontSize(12), s.TextColor(colChromeMuted), s.Padding(0, 4))
		ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
			for _, row := range rows {
				a.settingsRowEl(row)
			}
		})
		ui.Show(func() bool { return len(a.visibleSettingsRows()) == 0 }, func() {
			ui.Text("No matching settings").Style(mutedText, s.Padding(0, 10, 0, 4))
		})
		ui.Text(func() string {
			if a.proj == nil {
				return "Changes save to your user settings."
			}
			return "Changes save to user settings; .vsgo/settings.json in this folder can override."
		}).Style(s.FontSize(11), s.TextColor(colChromeMuted), s.SingleLine(true))
	})
}

// settingsRowEl lays out one row: title, folder source badge, control,
// reset. A folder-overridden control is disabled with a tooltip saying
// why, rather than silently accepting edits that cannot win.
func (a *App) settingsRowEl(row settingsRow) {
	ui.Row().Style(s.Width(s.Fill), s.Height(42), s.Padding(0, 8), s.Gap(10), s.Align(s.Center),
		s.Radius(radiusControl), s.Hover(s.Background(colChromeHover))).Children(func() {
		ui.Text(row.Title).Style(s.FontSize(13), s.TextColor(colChromeText),
			s.Grow(1), s.MinWidth(0), s.SingleLine(true))
		if row.Folder {
			ui.Text("folder").Style(s.FontSize(11), s.TextColor(s.Palette.Accent)).
				Tooltip("Overridden by this folder's .vsgo/settings.json")
		}
		ctl := row.Build()
		if row.Folder {
			ctl.Disabled(true).Tooltip("Overridden by this folder's .vsgo/settings.json")
		}
		ui.Button(row.ResetLabel).Style(styleBoxButton).Disabled(row.Folder).
			Tooltip("Restore the default").OnClick(row.Reset)
	})
}

// tabSizeControl is "− N +" for the 2..8 setting; the displayed value
// is the effective one (folder or user), with the framework's 4 as the
// unset default.
func (a *App) tabSizeControl() ui.Element {
	step := func(delta int) {
		n := a.effectiveTabDisplay() + delta
		if n < 2 {
			n = 2
		}
		if n > 8 {
			n = 8
		}
		a.settings.EditorTabSize = n
		a.applyEditorPrefs()
		a.saveSettingsSoon()
	}
	return ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
		ui.Button("-").Style(styleBoxButton, s.Width(28), s.Padding(0)).
			Tooltip("Narrower tab").OnClick(func() { step(-1) })
		ui.Text(fmt.Sprintf("%d", a.effectiveTabDisplay())).
			Style(s.FontSize(13), s.TextColor(colChromeText), s.Width(20), s.TextAlign(s.Center))
		ui.Button("+").Style(styleBoxButton, s.Width(28), s.Padding(0)).
			Tooltip("Wider tab").OnClick(func() { step(1) })
	})
}

func (a *App) effectiveTabDisplay() int {
	if t := a.effectiveTabSize(); t > 0 {
		return t
	}
	return 4 // framework default when neither user nor folder set one
}

// editorFontSizeControl is "− N +" for the 9..24 editor font size;
// 0 (unset) displays as "Default" (the framework's 13) and steps
// from that default, like tabSizeControl steps from 4.
func (a *App) editorFontSizeControl() ui.Element {
	step := func(delta int) {
		n := a.effectiveFontDisplay() + delta
		if n < 9 {
			n = 9
		}
		if n > 24 {
			n = 24
		}
		a.setEditorFontSizeSetting(n)
	}
	label := "Default"
	if n := a.settings.EditorFontSize; n > 0 {
		label = fmt.Sprintf("%d", n)
	}
	return ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
		ui.Button("-").Style(styleBoxButton, s.Width(28), s.Padding(0)).
			Tooltip("Smaller editor font").OnClick(func() { step(-1) })
		ui.Text(label).
			Style(s.FontSize(13), s.TextColor(colChromeText), s.Width(52), s.TextAlign(s.Center))
		ui.Button("+").Style(styleBoxButton, s.Width(28), s.Padding(0)).
			Tooltip("Larger editor font").OnClick(func() { step(1) })
	})
}

func (a *App) effectiveFontDisplay() int {
	if n := a.effectiveEditorFontSize(); n > 0 {
		return n
	}
	return 13 // framework default when unset
}

// uiFontSizeControl is "− N +" for the 11..16 window font size;
// 0 (unset) displays as "Default" (the framework's 13) and steps
// from that default, like editorFontSizeControl steps from 13.
func (a *App) uiFontSizeControl() ui.Element {
	step := func(delta int) {
		n := a.effectiveUiFontDisplay() + delta
		if n < 11 {
			n = 11
		}
		if n > 16 {
			n = 16
		}
		a.setUiFontSizeSetting(n)
	}
	label := "Default"
	if n := a.settings.UiFontSize; n > 0 {
		label = fmt.Sprintf("%d", n)
	}
	return ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
		ui.Button("-").Style(styleBoxButton, s.Width(28), s.Padding(0)).
			Tooltip("Smaller window font").OnClick(func() { step(-1) })
		ui.Text(label).
			Style(s.FontSize(13), s.TextColor(colChromeText), s.Width(52), s.TextAlign(s.Center))
		ui.Button("+").Style(styleBoxButton, s.Width(28), s.Padding(0)).
			Tooltip("Larger window font").OnClick(func() { step(1) })
	})
}

func (a *App) effectiveUiFontDisplay() int {
	if n := a.effectiveUiFontSize(); n > 0 {
		return n
	}
	return 13 // framework default when unset
}

// --- setting writers (user-level fields only; never the folder file) ---

func (a *App) cycleThemeSetting() {
	next := "dark"
	switch a.themeMode.Peek() {
	case "dark":
		next = "light"
	case "light":
		next = "system"
	}
	a.setThemeSetting(next)
}

func (a *App) setThemeSetting(mode string) {
	a.themeMode.Set(mode)
	a.settings.ThemeMode = mode
	a.saveSettingsSoon()
}

func (a *App) resetWordWrapSetting() {
	a.settings.EditorSoftWrap = nil
	a.applyEditorPrefs()
	a.saveSettingsSoon()
}

func (a *App) resetTabSizeSetting() {
	a.settings.EditorTabSize = 0
	a.applyEditorPrefs()
	a.saveSettingsSoon()
}

func (a *App) setEditorFontSizeSetting(n int) {
	a.settings.EditorFontSize = n
	a.applyEditorPrefs()
	a.saveSettingsSoon()
}

func (a *App) resetEditorFontSizeSetting() {
	a.setEditorFontSizeSetting(0)
}

func (a *App) toggleSidebarSetting() {
	a.setSidebarVisible(!a.sidebarVisible.Peek())
}

func (a *App) setUiFontSizeSetting(n int) {
	a.settings.UiFontSize = n
	a.saveSettingsSoon()
	// Re-applying the theme rebuilds themed surfaces; the settings
	// panel itself is keyed only on settingsOpen/settingsQuery, both
	// untouched here, so it stays open with its query intact (the
	// theme toggle precedent).
	a.applyThemeNow()
}

func (a *App) resetUiFontSizeSetting() {
	a.setUiFontSizeSetting(0)
}

func (a *App) setSidebarVisible(visible bool) {
	a.noteManualSidebar()
	a.sidebarVisible.Set(visible)
	a.settings.SidebarHidden = !visible
	a.saveSettingsSoon()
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
