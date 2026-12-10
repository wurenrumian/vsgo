package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// T-0047/T-0048 clamp contract: every write path (load, reload,
// drag, programmatic signal writes) funnels through these helpers.
func TestClampSidebarWidth(t *testing.T) {
	for in, want := range map[float32]float32{
		0:     sidebarDefaultWidth,
		-50:   sidebarDefaultWidth,
		10:    sidebarMinWidth,
		160:   160,
		264:   264,
		600:   600,
		99999: sidebarMaxWidth,
	} {
		if got := clampSidebarWidth(in); got != want {
			t.Errorf("clampSidebarWidth(%v) = %v, want %v", in, got, want)
		}
	}
}

func TestClampBottomPanelHeight(t *testing.T) {
	for in, want := range map[float32]float32{
		0:    bottomPanelDefaultHeight,
		-5:   bottomPanelDefaultHeight,
		40:   bottomPanelMinHeight,
		100:  100,
		180:  180,
		600:  600,
		4096: bottomPanelMaxHeight,
	} {
		if got := clampBottomPanelHeight(in); got != want {
			t.Errorf("clampBottomPanelHeight(%v) = %v, want %v", in, got, want)
		}
	}
	if d := defaultSettings(); d.SidebarWidth != 264 || d.BottomPanelHeight != 180 {
		t.Errorf("defaults = %+v, want sidebar 264 / bottom 180", d)
	}
}

// Stored out-of-range State values are clamped on load so a window
// can never reopen with the sidebar dragged away or the bottom area
// taller than the window.
func TestLoadSettingsClampsResizeState(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(p, []byte(`{"schemaVersion":3}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePathFor(p), []byte(`{"sidebarWidth":9999,"bottomPanelHeight":12}`), 0o644); err != nil {
		t.Fatal(err)
	}
	got := loadSettings(p)
	if got.SidebarWidth != sidebarMaxWidth || got.BottomPanelHeight != bottomPanelMinHeight {
		t.Errorf("clamped load = w%v h%v, want %v/%v", got.SidebarWidth, got.BottomPanelHeight, sidebarMaxWidth, bottomPanelMinHeight)
	}
}

// The bottom-panel height is a State key: it round-trips through
// state.json only and never lands in settings.json.
func TestBottomPanelHeightPersistedInStateOnly(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "settings.json")
	in := Settings{SidebarWidth: 300, BottomPanelHeight: 320}
	if err := saveSettingsFile(p, in); err != nil {
		t.Fatal(err)
	}
	if got := loadSettings(p); got.BottomPanelHeight != 320 || got.SidebarWidth != 300 {
		t.Errorf("round trip = %+v, want bottom 320 / sidebar 300", got)
	}
	prefsDoc := readJSONKeys(t, p)
	if _, ok := prefsDoc["bottomPanelHeight"]; ok {
		t.Errorf("settings.json carries bottomPanelHeight (State key): %v", prefsDoc)
	}
	stateDoc := readJSONKeys(t, statePathFor(p))
	if v, _ := stateDoc["bottomPanelHeight"].(float64); v != 320 {
		t.Errorf("state.json bottomPanelHeight = %v, want 320 (%v)", stateDoc["bottomPanelHeight"], stateDoc)
	}
}

// A fresh App over a settings file picks the persisted sizes up
// (clamped) into its signals.
func TestAppSeedsResizeSignalsFromSettings(t *testing.T) {
	p := tempSettingsFile(t)
	if err := saveSettingsFile(p, Settings{SidebarWidth: 9999, BottomPanelHeight: 260}); err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	if got := a.sidebarW.Peek(); got != sidebarMaxWidth {
		t.Errorf("sidebarW = %v, want clamped %v", got, sidebarMaxWidth)
	}
	if got := a.bottomPanelH.Peek(); got != 260 {
		t.Errorf("bottomPanelH = %v, want 260", got)
	}
}

// The sidebar divider drags within Limits and a double-click resets
// to 264 (framework Split Reset). The divider sits at the sidebar
// card's right edge: the EXPLORER heading box spans the card.
func TestSidebarDragClampsAndDoubleClickResets(t *testing.T) {
	a, tt := openTreeApp(t)
	tt.Advance(100 * time.Millisecond)
	head, ok := tt.Find("EXPLORER")
	if !ok {
		t.Fatal("EXPLORER heading not found")
	}
	dividerX := head.X + a.sidebarW.Peek()
	y := head.Y + head.H/2
	// Drag far past the maximum: the split stops at 600.
	tt.Drag(ui.Point{X: dividerX + 0.5, Y: y}, ui.Point{X: dividerX + 2000, Y: y})
	tt.Advance(100 * time.Millisecond)
	if got := a.sidebarW.Peek(); got != sidebarMaxWidth {
		t.Fatalf("after over-drag sidebarW = %v, want %v", got, sidebarMaxWidth)
	}
	// Double-click the divider: back to the 264 default.
	head, _ = tt.Find("EXPLORER")
	dividerX = head.X + a.sidebarW.Peek()
	tt.PressButton(ui.Point{X: dividerX + 0.5, Y: y}, 0, 2)
	tt.ReleaseButton(ui.Point{X: dividerX + 0.5, Y: y}, 0)
	tt.Advance(100 * time.Millisecond)
	if got := a.sidebarW.Peek(); got != sidebarDefaultWidth {
		t.Fatalf("after double-click sidebarW = %v, want %v", got, sidebarDefaultWidth)
	}
}

// Single-panel rendering follows the height signal: growing
// bottomPanelH by 140 moves the panel's header up by 140.
func TestBottomPanelHeightDrivesRender(t *testing.T) {
	a, tt := openTreeApp(t)
	a.showProblems.Set(true)
	tt.Advance(150 * time.Millisecond)
	at180, ok := tt.Find("PROBLEMS")
	if !ok {
		t.Fatal("PROBLEMS header not found")
	}
	a.bottomPanelH.Set(320)
	tt.Advance(150 * time.Millisecond)
	at320, ok := tt.Find("PROBLEMS")
	if !ok {
		t.Fatal("PROBLEMS header lost after resize")
	}
	if dy := at180.Y - at320.Y; dy != 140 {
		t.Errorf("header moved up %v for a 180->320 height change, want 140", dy)
	}
	// Two panels open share the area equally: each gets
	// (320 - 8 bottom padding - 8 gap)/2 = 152, so the Errors
	// header sits one panel-height plus the gap below Problems,
	// and Problems keeps the area top.
	a.showErrors.Set(true)
	tt.Advance(150 * time.Millisecond)
	shared, ok := tt.Find("PROBLEMS")
	if !ok {
		t.Fatal("PROBLEMS header lost with Errors also open")
	}
	if dy := shared.Y - at320.Y; dy != 0 {
		t.Errorf("shared-area Problems header moved %v, want 0", dy)
	}
	errs, ok := tt.Find("ERRORS")
	if !ok {
		t.Fatal("ERRORS header not found with both panels open")
	}
	if dy := errs.Y - shared.Y; dy < 150 || dy > 170 {
		t.Errorf("Problems->Errors header delta = %v, want ~160 (152 panel + 8 gap)", dy)
	}
	tt.Advance(600 * time.Millisecond) // let the 400ms debounce land
	if env := a.settings.BottomPanelHeight; env != 320 {
		t.Errorf("persisted height after debounce = %v, want 320", env)
	}
}
