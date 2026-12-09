package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// The activity-bar theme button cycles system -> dark -> light ->
// system (the tester defaults to a light appearance, so the first
// click forces dark), and the shell keeps rendering after each.
func TestThemeToggleButtonFlips(t *testing.T) {
	a := New()
	if a.themeMode.Peek() != "" {
		t.Skip("VSGO_THEME set in environment")
	}
	tt := ui.NewTester(a.View, 1000, 700)
	tt.Advance(100 * time.Millisecond)

	if err := tt.Click("Toggle Theme"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if got := a.themeMode.Peek(); got != "dark" {
		t.Fatalf("after first toggle themeMode = %q, want dark", got)
	}
	if err := tt.Click("Toggle Theme"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if got := a.themeMode.Peek(); got != "light" {
		t.Fatalf("after second toggle themeMode = %q, want light", got)
	}
	// Third click returns to following the system.
	if err := tt.Click("Toggle Theme"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if got := a.themeMode.Peek(); got != "system" {
		t.Fatalf("after third toggle themeMode = %q, want system", got)
	}
	if !tt.HasText("Open Folder…") {
		t.Fatalf("shell broken after theme switches; texts=%q", tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
}

// The cycle always flips visibly from system mode, whichever
// appearance the OS currently has.
func TestNextThemeMode(t *testing.T) {
	cases := []struct {
		mode string
		dark bool
		want string
	}{
		{"system", true, "light"},
		{"system", false, "dark"},
		{"", true, "light"},
		{"", false, "dark"},
		{"dark", true, "light"},
		{"dark", false, "light"},
		{"light", true, "system"},
		{"light", false, "system"},
	}
	for _, tc := range cases {
		if got := nextThemeMode(tc.mode, tc.dark); got != tc.want {
			t.Errorf("nextThemeMode(%q, dark=%v) = %q, want %q", tc.mode, tc.dark, got, tc.want)
		}
	}
	if tip := themeModeTip("system", true); tip == "" || themeModeTip("system", false) == tip {
		t.Errorf("system tooltips should name the current appearance: %q", tip)
	}
}
