package app

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
)

// Ctrl+= / Ctrl+- step the window zoom through the level list,
// Ctrl+0 resets to 100%; the level persists in settings.
func TestZoomShortcutsAndPersist(t *testing.T) {
	a, tt := openTreeApp(t)

	tt.Key(ui.Cmd, ui.KeyEqual)
	if a.settings.Zoom != 1.1 {
		t.Fatalf("after Ctrl+= zoom = %v, want 1.1", a.settings.Zoom)
	}
	tt.Key(ui.Cmd, ui.KeyEqual)
	if a.settings.Zoom != 1.25 {
		t.Fatalf("after 2x Ctrl+= zoom = %v, want 1.25", a.settings.Zoom)
	}
	tt.Key(ui.Cmd, ui.KeyMinus)
	if a.settings.Zoom != 1.1 {
		t.Fatalf("after Ctrl+- zoom = %v, want 1.1", a.settings.Zoom)
	}
	tt.Key(ui.Cmd, ui.Key0)
	if a.settings.Zoom != 1 {
		t.Fatalf("after Ctrl+0 zoom = %v, want 1", a.settings.Zoom)
	}

	// Persist + reload, and out-of-range values clamp to unset.
	path := filepath.Join(t.TempDir(), "settings.json")
	a.settings.Zoom = 1.5
	if err := saveSettingsFile(path, a.settings); err != nil {
		t.Fatal(err)
	}
	if got := loadSettings(path).Zoom; got != 1.5 {
		t.Fatalf("reloaded zoom = %v, want 1.5", got)
	}
	a.settings.Zoom = 99
	if err := saveSettingsFile(path, a.settings); err != nil {
		t.Fatal(err)
	}
	if got := loadSettings(path).Zoom; got != 0 {
		t.Fatalf("out-of-range zoom reloaded as %v, want 0 (unset)", got)
	}
}

func TestNextZoomLevel(t *testing.T) {
	if got := nextZoomLevel(1, 1); got != 1.1 {
		t.Errorf("1 up = %v, want 1.1", got)
	}
	if got := nextZoomLevel(1, -1); got != 0.9 {
		t.Errorf("1 down = %v, want 0.9", got)
	}
	if got := nextZoomLevel(5, 1); got != 5 {
		t.Errorf("at max up = %v, want 5 (clamped)", got)
	}
	if got := nextZoomLevel(0.5, -1); got != 0.5 {
		t.Errorf("at min down = %v, want 0.5 (clamped)", got)
	}
	if got := zoomPercent(1.25); got != "125%" {
		t.Errorf("zoomPercent(1.25) = %q, want 125%%", got)
	}
}
