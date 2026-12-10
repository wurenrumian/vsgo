package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// Clicking the scrim outside the centered card closes the panel;
// clicking inside the card (empty main-pane area) does not.
func TestSettingsPanelClickOutsideCloses(t *testing.T) {
	a, tt, _, _ := openPanelProjectApp(t, "")
	panelOpen(t, tt)
	if !a.settingsOpen.Peek() {
		t.Fatal("panel did not open")
	}
	// Tester is 1200x800; the card is 880x600 centered
	// (x160..1040, y100..700). (24,24) is scrim.
	tt.ClickAt(ui.Point{X: 24, Y: 24})
	tt.Advance(100 * time.Millisecond)
	if a.settingsOpen.Peek() {
		t.Fatal("click outside the card did not close the settings panel")
	}
	// Reopen and click empty main-pane area inside the card: the
	// panel must stay open (the click lands on the card, not scrim).
	panelOpen(t, tt)
	tt.ClickAt(ui.Point{X: 760, Y: 640})
	tt.Advance(100 * time.Millisecond)
	if !a.settingsOpen.Peek() {
		t.Fatal("click inside the card closed the settings panel")
	}
}

// Esc closes the panel even when focus sits on a plain button
// (the case the card's OverlayShortcut alone misses).
func TestSettingsPanelEscFromButtonFocus(t *testing.T) {
	a, tt, _, _ := openPanelProjectApp(t, "")
	panelOpen(t, tt)
	panelClick(t, tt, "Window category")
	panelClick(t, tt, "Window: Zoom increase") // focus now on a button
	tt.Key(0, ui.KeyEscape)
	tt.Advance(150 * time.Millisecond)
	if a.settingsOpen.Peek() {
		t.Fatal("Esc from button focus did not close the settings panel")
	}
}
