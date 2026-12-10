package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// T-0077: the theme buttons' icon and tooltip follow the
// *effective appearance* (dark/light actually showing), with the
// mode (follow-system / folder override) kept as tooltip text.
// Matrix: {system+OS dark, system+OS light, forced dark, forced
// light} x {no folder override, folder override}.
func TestThemeAppearanceMatrix(t *testing.T) {
	cases := []struct {
		name     string
		mode     string
		osDark   bool
		folder   bool
		wantDk   bool
		wantIcon *ui.SVG
		wantTip  string
	}{
		{"systemOSdark", "system", true, false, true, iconMoon, "Theme: Follow System (Dark) — click to force a theme"},
		{"systemOSlight", "system", false, false, false, iconSun, "Theme: Follow System (Light) — click to force a theme"},
		{"forcedDark", "dark", false, false, true, iconMoon, "Theme: Dark — click to switch"},
		{"forcedLight", "light", true, false, false, iconSun, "Theme: Light — click to switch"},
		{"folderDarkOverridesUserLight", "dark", false, true, true, iconMoon, "Theme: Dark — click to switch (folder override; Toggle writes the folder setting)"},
		{"folderSystemOverridesUserDark", "system", false, true, false, iconSun, "Theme: Follow System (Light) — click to force a theme (folder override; Toggle writes the folder setting)"},
	}
	for _, tc := range cases {
		dark := themeAppearanceDark(tc.mode, tc.osDark)
		if dark != tc.wantDk {
			t.Errorf("%s: appearanceDark = %v, want %v", tc.name, dark, tc.wantDk)
		}
		if icon := themeStateIcon(dark); icon != tc.wantIcon {
			t.Errorf("%s: state icon for dark=%v is %p, want %p (icon must show current appearance)", tc.name, dark, icon, tc.wantIcon)
		}
		if tip := themeButtonTip(tc.mode, dark, tc.folder); tip != tc.wantTip {
			t.Errorf("%s: tip = %q, want %q", tc.name, tip, tc.wantTip)
		}
	}
}

// T-0077 regression: effectiveDark must follow the folder override
// (applyTheme already did), not just the user preference — with
// folder=dark and user=light the window shows dark, so the
// buttons' darkNow must be true.
func TestEffectiveDarkFollowsFolderOverride(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	a.themeMode.Set("light")
	if a.effectiveDark() {
		t.Fatal("user light (no folder): effectiveDark = true, want false")
	}
	a.folder = folderPrefs{hasTheme: true, ThemeMode: "dark"}
	if !a.effectiveDark() {
		t.Error("folder dark + user light: effectiveDark = false, want true (window shows dark)")
	}
	a.folder = folderPrefs{hasTheme: true, ThemeMode: "light"}
	a.themeMode.Set("dark")
	if a.effectiveDark() {
		t.Error("folder light + user dark: effectiveDark = true, want false (window shows light)")
	}
	// Clearing the override falls back to the user preference.
	a.folder = folderPrefs{}
	if !a.effectiveDark() {
		t.Error("no folder + user dark: effectiveDark = false, want true")
	}
}
