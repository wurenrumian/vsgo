package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/transport"
)

// Narrow band edges: 899 narrow, 900/959 hysteresis, 960 wide.
func TestNarrowBandEdges(t *testing.T) {
	for width, want := range map[int]int{
		0: 0, 899: 0, 900: 1, 959: 1, 960: 2, 1400: 2,
	} {
		if got := narrowBand(width); got != want {
			t.Errorf("narrowBand(%d) = %d, want %d", width, got, want)
		}
	}
}

// Narrow decision table: entering hides, hysteresis holds, wide
// restores only an auto-hide, staying narrow never re-hides.
func TestNarrowSidebarDecision(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		width                      int
		wasNarrow, autoHidden, vis bool
		wantVis, wantAuto          bool
	}{
		{"enter 899 hides", 899, false, false, true, false, true},
		{"stay 899 manual show sticks", 899, true, false, true, true, false},
		{"stay 899 auto-hidden stays", 899, true, true, false, false, true},
		{"900 hysteresis holds auto-hide", 900, true, true, false, false, true},
		{"959 hysteresis holds auto-hide", 959, false, true, false, false, true},
		{"959 hysteresis holds manual show", 959, false, false, true, true, false},
		{"960 restores auto-hide", 960, false, true, false, true, false},
		{"960 no restore without auto mark", 960, false, false, false, false, false},
		{"enter narrow already hidden by user", 899, false, false, false, false, false},
	} {
		gotVis, gotAuto := narrowSidebarDecision(tc.width, tc.wasNarrow, tc.autoHidden, tc.vis)
		if gotVis != tc.wantVis || gotAuto != tc.wantAuto {
			t.Errorf("%s: decision(%d, narrow=%v auto=%v vis=%v) = (%v,%v), want (%v,%v)",
				tc.name, tc.width, tc.wasNarrow, tc.autoHidden, tc.vis, gotVis, gotAuto, tc.wantVis, tc.wantAuto)
		}
	}
}

// The App-level sequence, including that auto-hide never persists
// SidebarHidden and a manual toggle clears the auto mark.
func TestApplyNarrowSidebarSequence(t *testing.T) {
	a := New()
	if !a.sidebarVisible.Peek() {
		t.Fatal("sidebar should start visible")
	}
	a.applyNarrowSidebar(1200)
	if !a.sidebarVisible.Peek() || a.sidebarAutoHidden {
		t.Fatal("wide width changed sidebar")
	}
	a.applyNarrowSidebar(899)
	if a.sidebarVisible.Peek() || !a.sidebarAutoHidden {
		t.Fatalf("899: visible=%v auto=%v, want hidden+auto", a.sidebarVisible.Peek(), a.sidebarAutoHidden)
	}
	if a.settings.SidebarHidden {
		t.Fatal("auto-hide persisted SidebarHidden")
	}
	a.applyNarrowSidebar(950)
	if a.sidebarVisible.Peek() {
		t.Fatal("hysteresis band restored sidebar early")
	}
	a.applyNarrowSidebar(960)
	if !a.sidebarVisible.Peek() || a.sidebarAutoHidden {
		t.Fatal("960 did not restore auto-hidden sidebar")
	}
	// Manual override while narrow sticks until the next entry.
	a.applyNarrowSidebar(850)
	if a.sidebarVisible.Peek() {
		t.Fatal("second narrow entry did not hide")
	}
	a.setSidebarVisible(true) // manual toggle path
	if a.sidebarAutoHidden {
		t.Fatal("manual toggle did not clear autoHidden")
	}
	a.applyNarrowSidebar(850) // still narrow: no re-hide
	if !a.sidebarVisible.Peek() {
		t.Fatal("staying narrow re-hid after manual show")
	}
	a.applyNarrowSidebar(1200)
	a.applyNarrowSidebar(800) // next entry hides again
	if a.sidebarVisible.Peek() || !a.sidebarAutoHidden {
		t.Fatal("re-entering narrow did not hide again")
	}
	// Manual hide while narrow kills the pending auto-restore.
	a.setSidebarVisible(false)
	a.applyNarrowSidebar(1200)
	if a.sidebarVisible.Peek() {
		t.Fatal("wide width restored after manual hide")
	}
}

// Integration through the width Watch: Tester.Resize drives
// Context.Size, the band watch folds/restores the sidebar.
func TestNarrowSidebarResizeWatch(t *testing.T) {
	a, tt := openTreeApp(t)
	tt.Resize(800, 800)
	tt.Advance(100 * time.Millisecond)
	if a.sidebarVisible.Peek() {
		t.Fatal("800px resize did not auto-hide sidebar")
	}
	if a.settings.SidebarHidden {
		t.Fatal("auto-hide persisted SidebarHidden")
	}
	tt.Resize(930, 800)
	tt.Advance(100 * time.Millisecond)
	if a.sidebarVisible.Peek() {
		t.Fatal("930px hysteresis restored sidebar early")
	}
	tt.Resize(1000, 800)
	tt.Advance(100 * time.Millisecond)
	if !a.sidebarVisible.Peek() {
		t.Fatal("1000px resize did not restore sidebar")
	}
}

// UiFontSize load clamping mirrors EditorFontSize: 0 and 11..16 pass,
// anything else is cleared to the default (0).
func TestUiFontSizeLoadClamp(t *testing.T) {
	for _, tc := range []struct {
		json string
		want int
	}{
		{`{"uiFontSize":0}`, 0},
		{`{"uiFontSize":11}`, 11},
		{`{"uiFontSize":16}`, 16},
		{`{"uiFontSize":10}`, 0},
		{`{"uiFontSize":17}`, 0},
		{`{}`, 0},
	} {
		p := filepath.Join(t.TempDir(), "settings.json")
		if err := os.WriteFile(p, []byte(tc.json), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := loadSettings(p).UiFontSize; got != tc.want {
			t.Errorf("load %s: UiFontSize = %d, want %d", tc.json, got, tc.want)
		}
	}
	if got := vscodeDarkTheme(0).FontSize; got != 13 {
		t.Errorf("dark theme 0 font size = %v, want default 13", got)
	}
	if got := vscodeLightTheme(16).FontSize; got != 16 {
		t.Errorf("light theme 16 font size = %v, want 16", got)
	}
}

// Window font size: a persisted 16 reaches the theme font size, the
// panel stepper (-) persists 15 and re-applies live without closing
// the panel or losing its search query, and a reconstructed App over
// the same file comes up at 15.
func TestUiFontSizePanelPersistsAndApplies(t *testing.T) {
	p := tempSettingsFile(t)
	if err := saveSettingsFile(p, Settings{UiFontSize: 16, SidebarWidth: 264}); err != nil {
		t.Fatal(err)
	}
	dir := writeTreeFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)
	if got := a.viewCtx.Theme().FontSize; got != 16 {
		t.Fatalf("theme font size = %v, want 16 from settings", got)
	}

	tt.Key(ui.Cmd, ui.KeyComma)
	tt.Advance(200 * time.Millisecond)
	if !tt.HasText("Window: Font Size") {
		t.Fatalf("window font size row missing; texts=%q", tt.Texts())
	}
	tt.Type("font size")
	tt.Advance(150 * time.Millisecond)
	// Click the window row's "-" (left of its unique "16" value).
	vr, ok := tt.Find("16")
	if !ok {
		t.Fatalf("window font value 16 not found; texts=%q", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: vr.X - 4 - 14, Y: vr.Y + vr.H/2})
	if !pollUntil(tt, func() bool { return loadSettings(p).UiFontSize == 15 }) {
		t.Fatalf("persisted uiFontSize = %d, want 15", loadSettings(p).UiFontSize)
	}
	tt.Advance(100 * time.Millisecond)
	if got := a.viewCtx.Theme().FontSize; got != 15 {
		t.Fatalf("theme font size after step = %v, want 15", got)
	}
	if !a.settingsOpen.Peek() {
		t.Fatal("settings panel closed on theme re-apply")
	}
	if q := a.settingsQuery.Peek(); q != "font size" {
		t.Fatalf("settings query = %q after theme re-apply, want retained", q)
	}

	// Reconstruct over the same file: the new App's theme is 15.
	a2 := New()
	closeAppOnCleanup(t, a2)
	tt2 := ui.NewTester(a2.View, 1200, 800)
	tt2.Advance(200 * time.Millisecond)
	if got := a2.settings.UiFontSize; got != 15 {
		t.Fatalf("reconstructed UiFontSize = %d, want 15", got)
	}
	if got := a2.viewCtx.Theme().FontSize; got != 15 {
		t.Fatalf("reconstructed theme font size = %v, want 15", got)
	}
}
