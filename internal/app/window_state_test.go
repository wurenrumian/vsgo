package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	isettings "vsgo/internal/settings"
)

func TestWindowStateSlotAllocationReuse(t *testing.T) {
	tempSettingsFile(t)
	a := New()
	closeAppOnCleanup(t, a)
	o := a.Orchestrator()
	e2 := o.openWindow(a)
	e3 := o.openWindow(a)
	closeAppOnCleanup(t, e2.app)
	closeAppOnCleanup(t, e3.app)
	if e2.slot != "main-2" || e3.slot != "main-3" {
		t.Fatalf("slots = %q/%q, want main-2/main-3", e2.slot, e3.slot)
	}
	if windowStateKeyForSlot(e3.slot) != "main-3" || windowStateKey(1) != "main" {
		t.Fatalf("state keys = %q/%q", windowStateKeyForSlot(e3.slot), windowStateKey(1))
	}
	o.closeWindow(e2.id)
	e4 := o.openWindow(a)
	closeAppOnCleanup(t, e4.app)
	if e4.slot != "main-2" {
		t.Fatalf("reused slot = %q, want main-2 (smallest free)", e4.slot)
	}
	o.closeWindow(e3.id)
	o.closeWindow(e4.id)
}

func TestWindowStateCaptureRestoreLocal(t *testing.T) {
	tempSettingsFile(t)
	a := New()
	closeAppOnCleanup(t, a)
	o := a.Orchestrator()
	o.ensureRegistered(a)

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	key := localSessionKey(dir)
	state := isettings.WindowState{
		ID: "main-2", SidebarWidth: 300, SidebarHidden: true,
		BottomPanelHeight: 222, Zoom: 1.5,
		OpenProjects:  []isettings.RecentProject{{Kind: "local", Path: dir}},
		ActiveProject: key,
	}
	e := o.openWindowWithState(a, state)
	na := e.app
	closeAppOnCleanup(t, na)
	nt := ui.NewTester(na.View, 1200, 800)
	nt.Advance(150 * time.Millisecond)
	if !na.hasProject.Peek() || na.projectKey != key {
		t.Fatalf("restored project = %v/%q, want %q", na.hasProject.Peek(), na.projectKey, key)
	}
	if na.settings.SidebarWidth != 300 || !na.settings.SidebarHidden ||
		na.settings.Zoom != 1.5 || na.settings.BottomPanelHeight != 222 {
		t.Fatalf("restored fields = %+v", na.settings)
	}
	states := o.captureAllWindows()
	found := false
	for _, s := range states {
		if s.ID == "main-2" {
			found = true
			if s.ActiveProject != key || len(s.OpenProjects) != 1 {
				t.Fatalf("captured main-2 = %+v", s)
			}
		}
	}
	if !found {
		t.Fatalf("captureAllWindows missing main-2: %+v", states)
	}
	o.closeWindow(e.id)
}

func TestWindowStateLastWindowRetainsSnapshot(t *testing.T) {
	file := tempSettingsFile(t)
	a := New()
	closeAppOnCleanup(t, a)
	o := a.Orchestrator()
	o.ensureRegistered(a)
	dir := t.TempDir()
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(150 * time.Millisecond)
	a.openProjectLocal(dir)
	tt.Advance(150 * time.Millisecond)
	o.captureAllWindows()
	if !o.closeWindow(1) {
		t.Fatal("closeWindow(main) = false")
	}
	states := a.hub.windowStates()
	if len(states) != 1 || states[0].ID != "main" || len(states[0].OpenProjects) != 1 {
		t.Fatalf("last-window snapshot = %+v, want retained main", states)
	}
	got := loadSettings(file)
	if _, ok := got.WindowStateByID("main"); !ok {
		t.Fatalf("disk windows = %+v, want main retained", got.Windows)
	}
}

func TestWindowStateSingleCloseDropsSlotKeepsSession(t *testing.T) {
	file := tempSettingsFile(t)
	a := New()
	closeAppOnCleanup(t, a)
	o := a.Orchestrator()
	e := o.openWindow(a)
	na := e.app
	closeAppOnCleanup(t, na)
	dir := t.TempDir()
	nt := ui.NewTester(na.View, 1200, 800)
	nt.Advance(150 * time.Millisecond)
	na.openProjectLocal(dir)
	nt.Advance(150 * time.Millisecond)
	key := na.projectKey
	na.flushSessionAndSettings()
	o.captureAllWindows()
	o.closeWindow(e.id)
	for _, s := range a.hub.windowStates() {
		if s.ID == "main-2" {
			t.Fatalf("closed slot still in snapshot: %+v", a.hub.windowStates())
		}
	}
	got := loadSettings(file)
	if _, ok := got.WindowStateByID("main-2"); ok {
		t.Fatalf("disk still has main-2: %+v", got.Windows)
	}
	if _, ok := got.Sessions[key]; !ok {
		t.Fatalf("session for %q lost on single-window close: %v", key, got.Sessions)
	}
}
