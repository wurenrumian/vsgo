package app

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// The right-side action group folds below the shared 900px narrow
// threshold and is present from there up (T-0046).
func TestTitleActionsVisibleBand(t *testing.T) {
	for width, want := range map[int]bool{
		0: false, 899: false, 900: true, 959: true, 1400: true,
	} {
		if got := titleActionsVisible(width); got != want {
			t.Errorf("titleActionsVisible(%d) = %v, want %v", width, got, want)
		}
	}
}

// The title bar's right-side buttons exist at a wide-enough window
// and each one reaches its existing entry point: Commands opens the
// command palette, Settings opens the settings panel, Theme cycles
// the theme mode (the rail toggle's function). The centered title
// and the left pill buttons keep rendering alongside them.
func TestTitleBarRightButtonsClickThrough(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	if a.themeMode.Peek() != "" {
		t.Skip("VSGO_THEME set in environment")
	}
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(100 * time.Millisecond)

	for _, want := range []string{"Open Folder…", "Connect SSH…", "Commands", "Settings", "Theme"} {
		if !tt.HasText(want) {
			t.Errorf("title bar missing %q; texts=%q", want, tt.Texts())
		}
	}
	// Centered title still renders (project name, no active doc).
	a.projectName.Set(filepath.Join("work", "myproj"))
	tt.Advance(100 * time.Millisecond)
	if !tt.HasText("myproj - vsgo") {
		t.Fatalf("centered title missing; texts=%q", tt.Texts())
	}

	if err := tt.Click("Commands"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if !a.pickerOpen.Peek() {
		t.Fatal("Commands button did not open the picker")
	}
	a.closePicker()
	tt.Advance(100 * time.Millisecond)

	if err := tt.Click("Settings"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if !a.settingsOpen.Peek() {
		t.Fatal("Settings button did not open settings")
	}
	a.closeSettings()
	tt.Advance(100 * time.Millisecond)

	before := a.themeMode.Peek()
	if err := tt.Click("Theme"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if got := a.themeMode.Peek(); got == before {
		t.Fatalf("Theme button did not cycle themeMode (still %q)", got)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
}

// Below the narrow threshold the right-side group is gone while the
// left actions and the shell keep rendering. Exact-text matching:
// the welcome hint line contains the word "Settings" as a substring,
// which HasText would mistake for the button.
func TestTitleBarRightButtonsFoldNarrow(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 800, 700)
	tt.Advance(100 * time.Millisecond)
	hasExact := func(want string) bool {
		for _, got := range tt.Texts() {
			if got == want {
				return true
			}
		}
		return false
	}
	for _, gone := range []string{"Commands", "Settings", "Theme"} {
		if hasExact(gone) {
			t.Fatalf("right-side action %q should fold at 800px; texts=%q", gone, tt.Texts())
		}
	}
	if !tt.HasText("Open Folder…") {
		t.Fatalf("left actions missing at narrow width; texts=%q", tt.Texts())
	}
}
