package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestActivityBarReclickHidesSidebar(t *testing.T) {
	a, tt := openTreeApp(t)
	if err := tt.Click("Search"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if got := a.activity.Peek(); got != "search" {
		t.Fatalf("activity = %q, want search", got)
	}
	if !a.sidebarVisible.Peek() || a.settings.SidebarHidden {
		t.Fatalf("switching view hid sidebar: visible=%v hidden=%v", a.sidebarVisible.Peek(), a.settings.SidebarHidden)
	}

	if err := tt.Click("Search"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if a.sidebarVisible.Peek() {
		t.Fatal("re-clicking active icon did not hide sidebar")
	}
	if !a.settings.SidebarHidden {
		t.Fatal("hide did not persist SidebarHidden")
	}
	if got := a.activity.Peek(); got != "search" {
		t.Fatalf("activity = %q after hide, want search kept", got)
	}
}

func TestActivityBarHiddenClickRestoresSidebar(t *testing.T) {
	a, tt := openTreeApp(t)
	a.setSidebarVisible(false)
	tt.Advance(100 * time.Millisecond)
	if a.sidebarVisible.Peek() || !a.settings.SidebarHidden {
		t.Fatalf("setup: visible=%v hidden=%v", a.sidebarVisible.Peek(), a.settings.SidebarHidden)
	}

	if err := tt.Click("Search"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if !a.sidebarVisible.Peek() || a.settings.SidebarHidden {
		t.Fatalf("hidden click did not restore: visible=%v hidden=%v", a.sidebarVisible.Peek(), a.settings.SidebarHidden)
	}
	if got := a.activity.Peek(); got != "search" {
		t.Fatalf("activity = %q, want search", got)
	}

	a.setSidebarVisible(false)
	tt.Advance(100 * time.Millisecond)
	if err := tt.Click("Search"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if !a.sidebarVisible.Peek() || a.settings.SidebarHidden {
		t.Fatalf("hidden same-icon click did not restore: visible=%v hidden=%v", a.sidebarVisible.Peek(), a.settings.SidebarHidden)
	}
	if got := a.activity.Peek(); got != "search" {
		t.Fatalf("activity = %q, want search", got)
	}
}

func TestActivityBarDifferentIconKeepsSidebarVisible(t *testing.T) {
	a, tt := openTreeApp(t)
	if err := tt.Click("Search"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if err := tt.Click("Explorer"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if !a.sidebarVisible.Peek() || a.settings.SidebarHidden {
		t.Fatalf("different icon hid sidebar: visible=%v hidden=%v", a.sidebarVisible.Peek(), a.settings.SidebarHidden)
	}
	if got := a.activity.Peek(); got != "explorer" {
		t.Fatalf("activity = %q, want explorer", got)
	}
}

// The title bar no longer renders a Show/Hide Side Bar button (the
// activity bar owns that gesture); the toggle command still works.
func TestTitleBarSidebarButtonRemovedCommandToggles(t *testing.T) {
	a, tt := openTreeApp(t)
	tt.Advance(100 * time.Millisecond)
	assertNoSidebarTitleButton := func(stage string) {
		t.Helper()
		for _, gone := range []string{"Show Side Bar", "Hide Side Bar"} {
			if s1HasExact(tt, gone) {
				t.Fatalf("%s: title bar still renders %q; texts=%q", stage, gone, tt.Texts())
			}
		}
	}
	assertNoSidebarTitleButton("initial")
	if !a.runCommandByID("workbench.action.toggleSidebarVisibility") {
		t.Fatal("toggleSidebarVisibility command missing")
	}
	tt.Advance(100 * time.Millisecond)
	if a.sidebarVisible.Peek() || !a.settings.SidebarHidden {
		t.Fatalf("command hide: visible=%v hidden=%v", a.sidebarVisible.Peek(), a.settings.SidebarHidden)
	}
	assertNoSidebarTitleButton("after hide")
	if !a.runCommandByID("workbench.action.toggleSidebarVisibility") {
		t.Fatal("toggleSidebarVisibility command missing on second run")
	}
	tt.Advance(100 * time.Millisecond)
	if !a.sidebarVisible.Peek() || a.settings.SidebarHidden {
		t.Fatalf("command show: visible=%v hidden=%v", a.sidebarVisible.Peek(), a.settings.SidebarHidden)
	}
	assertNoSidebarTitleButton("after show")

	// Narrow auto-hide still applies, with no title-bar button either.
	tt.Resize(800, 800)
	tt.Advance(150 * time.Millisecond)
	if a.sidebarVisible.Peek() {
		t.Fatal("800px resize did not auto-hide sidebar")
	}
	assertNoSidebarTitleButton("narrow")
	if !a.runCommandByID("workbench.action.toggleSidebarVisibility") {
		t.Fatal("toggleSidebarVisibility command missing at narrow width")
	}
	tt.Advance(100 * time.Millisecond)
	if !a.sidebarVisible.Peek() || a.settings.SidebarHidden || a.sidebarAutoHidden {
		t.Fatalf("narrow command show: visible=%v hidden=%v auto=%v", a.sidebarVisible.Peek(), a.settings.SidebarHidden, a.sidebarAutoHidden)
	}
}

func TestActivityBarNarrowRestoreClearsAutoHidden(t *testing.T) {
	a, tt := openTreeApp(t)
	a.applyNarrowSidebar(899)
	if a.sidebarVisible.Peek() || !a.sidebarAutoHidden {
		t.Fatalf("899: visible=%v auto=%v, want hidden+auto", a.sidebarVisible.Peek(), a.sidebarAutoHidden)
	}
	if a.settings.SidebarHidden {
		t.Fatal("auto-hide persisted SidebarHidden")
	}

	if err := tt.Click("Explorer"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if !a.sidebarVisible.Peek() {
		t.Fatal("activity click did not restore auto-hidden sidebar")
	}
	if a.sidebarAutoHidden {
		t.Fatal("manual restore left sidebarAutoHidden set")
	}
	if a.settings.SidebarHidden {
		t.Fatal("manual restore persisted SidebarHidden")
	}

	a.applyNarrowSidebar(960)
	if !a.sidebarVisible.Peek() || a.sidebarAutoHidden {
		t.Fatalf("960 after manual restore: visible=%v auto=%v", a.sidebarVisible.Peek(), a.sidebarAutoHidden)
	}
	if a.settings.SidebarHidden {
		t.Fatal("960 after manual restore persisted SidebarHidden")
	}
}

// A hidden sidebar is revealed by the view commands/keybindings
// (Ctrl+Shift+F/E/G and findInFiles), not just by the activity bar.
func TestSidebarRevealCommandsShowHiddenSidebar(t *testing.T) {
	a, tt := openTreeApp(t)
	hide := func() {
		t.Helper()
		a.setSidebarVisible(false)
		a.sidebarAutoHidden = true
		tt.Advance(100 * time.Millisecond)
		if a.sidebarVisible.Peek() {
			t.Fatal("setup: sidebar still visible after hide")
		}
	}
	assertShown := func(wantActivity string) {
		t.Helper()
		tt.Advance(100 * time.Millisecond)
		if !a.sidebarVisible.Peek() {
			t.Fatalf("sidebar not revealed for activity %q", wantActivity)
		}
		if a.sidebarAutoHidden {
			t.Fatal("reveal left sidebarAutoHidden set")
		}
		if got := a.activity.Peek(); got != wantActivity {
			t.Fatalf("activity = %q, want %q", got, wantActivity)
		}
	}

	hide()
	tt.Key(ui.Cmd|ui.Shift, ui.KeyF)
	assertShown("search")
	if !a.search.inputEl.Valid() || !a.search.inputEl.Focused() {
		t.Fatalf("search query not focused after reveal (valid=%v focused=%v)",
			a.search.inputEl.Valid(), a.search.inputEl.Focused())
	}

	hide()
	tt.Key(ui.Cmd|ui.Shift, ui.KeyE)
	assertShown("explorer")

	hide()
	tt.Key(ui.Cmd|ui.Shift, ui.KeyG)
	assertShown("git")

	hide()
	ran := false
	a.postRun(func() { ran = a.runCommandByID("workbench.action.findInFiles") })
	assertShown("search")
	if !ran {
		t.Fatal("findInFiles command missing")
	}
	assertShown("search")
	if !a.search.inputEl.Valid() || !a.search.inputEl.Focused() {
		t.Fatal("search query not focused after findInFiles reveal")
	}

	// Activity-bar toggle semantics survive: re-clicking the active
	// icon still hides the sidebar.
	if err := tt.Click("Search"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if a.sidebarVisible.Peek() {
		t.Fatal("re-clicking active Search icon did not hide sidebar after reveal")
	}
}
