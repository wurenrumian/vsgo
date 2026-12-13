package app

import (
	"path/filepath"
	"testing"
	"time"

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

// Zoom set in one hub window reaches the other window's settings
// and view context through its own UI thread.
func TestZoomBroadcastToPeerWindow(t *testing.T) {
	_, a1, a2, tt1, tt2, _ := newSharedHubApps(t)
	a1.setZoomLevel(1.1)
	tt1.Advance(100 * time.Millisecond)
	pumpBoth(tt1, tt2)
	if a1.settings.Zoom != 1.1 {
		t.Fatalf("source zoom = %v, want 1.1", a1.settings.Zoom)
	}
	if a2.settings.Zoom != 1.1 {
		t.Fatalf("peer settings.Zoom = %v, want 1.1", a2.settings.Zoom)
	}
	if a2.viewCtx == nil || a2.viewCtx.Zoom() != 1.1 {
		t.Fatalf("peer viewCtx zoom = %v, want 1.1", a2.viewCtx.Zoom())
	}
}

// A newly opened workbench window inherits the source window's zoom
// before its first View applies it.
func TestZoomNewWindowInheritsLevel(t *testing.T) {
	tempSettingsFile(t)
	a := New()
	closeAppOnCleanup(t, a)
	a.settings.Zoom = 1.1
	e := a.Orchestrator().openWindow(a)
	closeAppOnCleanup(t, e.app)
	if e.app.settings.Zoom != 1.1 {
		t.Fatalf("new window zoom = %v, want inherited 1.1", e.app.settings.Zoom)
	}
	nt := ui.NewTester(e.app.View, 1200, 800)
	defer nt.Close()
	nt.Advance(150 * time.Millisecond)
	if e.app.viewCtx == nil || e.app.viewCtx.Zoom() != 1.1 {
		t.Fatalf("new window viewCtx zoom = %v, want 1.1", e.app.viewCtx.Zoom())
	}
	a.Orchestrator().closeWindow(e.id)
}

// An editor-only window applies its owner's zoom on mount and
// follows later owner zoom changes.
func TestEditorWindowAppliesOwnerZoom(t *testing.T) {
	a, _ := openTreeApp(t)
	a.settings.Zoom = 1.1
	ew := a.getOrCreateEditorWindow()
	if ew == nil {
		t.Fatal("no editor window record")
	}
	ttEW := mountEditorWindowTester(t, a, ew)
	if ew.ctx == nil || ew.ctx.Zoom() != 1.1 {
		t.Fatalf("editor window zoom on mount = %v, want owner 1.1", ew.ctx.Zoom())
	}
	a.setZoomLevel(1.25)
	ttEW.Advance(100 * time.Millisecond)
	if ew.ctx.Zoom() != 1.25 {
		t.Fatalf("editor window zoom after owner change = %v, want 1.25", ew.ctx.Zoom())
	}
}
