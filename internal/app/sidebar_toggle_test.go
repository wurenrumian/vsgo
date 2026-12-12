package app

import (
	"testing"
	"time"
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

func TestTitleBarSidebarToggleButton(t *testing.T) {
	a, tt := openTreeApp(t)
	tt.Advance(100 * time.Millisecond)
	if !tt.HasText("Hide Side Bar") {
		t.Fatalf("title bar lacks Hide Side Bar; texts=%q", tt.Texts())
	}
	if err := tt.Click("Hide Side Bar"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if a.sidebarVisible.Peek() || !a.settings.SidebarHidden {
		t.Fatalf("Hide Side Bar: visible=%v hidden=%v", a.sidebarVisible.Peek(), a.settings.SidebarHidden)
	}
	if !tt.HasText("Show Side Bar") {
		t.Fatalf("title bar lacks Show Side Bar after hide; texts=%q", tt.Texts())
	}
	if err := tt.Click("Show Side Bar"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if !a.sidebarVisible.Peek() || a.settings.SidebarHidden {
		t.Fatalf("Show Side Bar: visible=%v hidden=%v", a.sidebarVisible.Peek(), a.settings.SidebarHidden)
	}
	if !tt.HasText("Hide Side Bar") {
		t.Fatalf("title bar lacks Hide Side Bar after show; texts=%q", tt.Texts())
	}

	// Narrow: title actions are hidden, the sidebar toggle stays.
	tt.Resize(800, 800)
	tt.Advance(150 * time.Millisecond)
	if a.sidebarVisible.Peek() {
		t.Fatal("800px resize did not auto-hide sidebar")
	}
	if !tt.HasText("Show Side Bar") {
		t.Fatalf("narrow title bar lacks Show Side Bar; texts=%q", tt.Texts())
	}
	if err := tt.Click("Show Side Bar"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if !a.sidebarVisible.Peek() || a.settings.SidebarHidden || a.sidebarAutoHidden {
		t.Fatalf("narrow Show Side Bar: visible=%v hidden=%v auto=%v", a.sidebarVisible.Peek(), a.settings.SidebarHidden, a.sidebarAutoHidden)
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
