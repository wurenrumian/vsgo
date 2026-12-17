package app

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/lsp"
)

// openFilesPickerPoll opens the files picker with Ctrl+P and waits
// for its candidates to land.
func openFilesPickerPoll(t *testing.T, a *App, tt *ui.Tester) []pickItem {
	t.Helper()
	tt.Key(ui.Cmd, ui.KeyP)
	if !pollUntil(tt, func() bool {
		return a.pickerOpen.Peek() && !a.pickerLoading.Peek() && len(a.pickerItems.Peek()) > 0
	}) {
		t.Fatalf("files picker did not open with items; open=%v texts=%q",
			a.pickerOpen.Peek(), tt.Texts())
	}
	tt.Advance(100 * time.Millisecond)
	return a.pickerItems.Peek()
}

// Clicking outside the picker card closes it ; clicking
// blank card area does not; clicking a list row chooses it.
func TestPickerClickOutsideClosesFilesMode(t *testing.T) {
	a, tt := openTreeApp(t)
	openFilesPickerPoll(t, a, tt)
	anchor := pickerCardAnchorFor(t, a, tt)

	// Outside: same x as the card's right interior, well below the
	// 340px card — mainArea editor area, scrim territory.
	tt.ClickAt(ui.Point{X: anchor.X + 590, Y: anchor.Y + 400})
	tt.Advance(150 * time.Millisecond)
	if a.pickerOpen.Peek() {
		t.Fatal("click outside the card did not close the picker")
	}

	// Reopen and click blank card area (right end of the results
	// row, past the short text): the picker must stay open.
	openFilesPickerPoll(t, a, tt)
	anchor = pickerCardAnchorFor(t, a, tt)
	tt.ClickAt(ui.Point{X: anchor.X + 590, Y: anchor.Y + 2})
	tt.Advance(150 * time.Millisecond)
	if !a.pickerOpen.Peek() {
		t.Fatal("click inside the card (blank area) closed the picker")
	}

	// Click the second list row: first row top follows the results
	// row + gap 6; rows are RowHeight 24. Mid-card x lands in the
	// row. A single click enters the row : it chooses and
	// runs the field's Enter path (floating open), closing the
	// picker — no second click needed.
	second := a.pickerItems.Peek()[1]
	pt := ui.Point{X: anchor.X + 300, Y: anchor.Y + anchor.H + 6 + 24 + 12}
	tt.ClickAt(pt)
	tt.Advance(150 * time.Millisecond)
	if a.pickerOpen.Peek() {
		t.Fatal("single click on a list row did not close the picker")
	}
	if got := a.pickerSel.Peek(); got != second.ID {
		t.Fatalf("pickerSel = %q after row click, want clicked row %q (anchor=%+v pt=%+v)", got, second.ID, anchor, pt)
	}
	if got := a.activeRel.Peek(); got != second.Rel {
		t.Fatalf("single row click opened %q, want clicked row %q (anchor=%+v pt=%+v)", got, second.Rel, anchor, pt)
	}
}

// The commands palette (Ctrl+Shift+P) closes on an outside click
// the same way.
func TestPickerClickOutsideClosesCommandsMode(t *testing.T) {
	a, tt := openTreeApp(t)
	tt.Key(ui.Cmd|ui.Shift, ui.KeyP)
	if !pollUntil(tt, func() bool {
		return a.pickerOpen.Peek() && a.pickerMode.Peek() == "commands" &&
			len(a.pickerItems.Peek()) > 0
	}) {
		t.Fatal("commands palette did not open")
	}
	tt.Advance(100 * time.Millisecond)
	anchor := pickerCardAnchorFor(t, a, tt)
	tt.ClickAt(ui.Point{X: anchor.X + 590, Y: anchor.Y + 400})
	tt.Advance(150 * time.Millisecond)
	if a.pickerOpen.Peek() {
		t.Fatal("click outside the card did not close the commands palette")
	}
	// Reopen and click above the card (tab-bar height band): the
	// scrim spans all of mainArea, not just below the card.
	tt.Key(ui.Cmd|ui.Shift, ui.KeyP)
	if !pollUntil(tt, func() bool { return a.pickerOpen.Peek() }) {
		t.Fatal("commands palette did not reopen")
	}
	tt.Advance(100 * time.Millisecond)
	anchor = pickerCardAnchorFor(t, a, tt)
	tt.ClickAt(ui.Point{X: anchor.X + 590, Y: anchor.Y - 100})
	tt.Advance(150 * time.Millisecond)
	if a.pickerOpen.Peek() {
		t.Fatal("click above the card did not close the commands palette")
	}
}

// pickerCardAnchorFor returns the "%d results" text rect inside
// the picker card — text only the picker shows, anchoring the
// card geometry without guessing the window size. Card layout
// (pickerPanel): padding 10, search 28, gap 6, so the results
// row sits at cardX+14/cardY+44 in a 620x340 card; +590x from
// the anchor is the card's right interior, +400y is well below
// the card.
func pickerCardAnchorFor(t *testing.T, a *App, tt *ui.Tester) ui.Rect {
	t.Helper()
	count := fmt.Sprintf("%d results", len(a.pickerItems.Peek()))
	r, ok := tt.Find(count)
	if !ok {
		t.Fatalf("results anchor %q not found; texts=%q", count, tt.Texts())
	}
	return r
}

// ②: Esc closes the picker (and the settings panel) even
// when the keyboard focus is not in its Filter/search field —
// the framework OverlayShortcut path, not the field's OnKey.
// The Filter-local Esc and arrows/Enter keep working (the
// focused element takes its keys before the overlay shortcut).
func TestPickerAndSettingsEscapeWithoutFilterFocus(t *testing.T) {
	a, tt := openTreeApp(t)
	a.openRel("src/sub/deep.go", nil, false)
	tt.Advance(150 * time.Millisecond)

	locs := []lsp.Location{
		{URI: a.proj.T.RelURI("src/sub/deep.go"), Line: 2, Character: 0},
		{URI: a.proj.T.RelURI("src/top.go"), Line: 0, Character: 0},
	}
	a.openLocationsPicker(locs)
	tt.Advance(100 * time.Millisecond)
	if !a.pickerOpen.Peek() {
		t.Fatal("picker did not open")
	}
	// Focus somewhere that is not the Filter: back in the editor
	// (the user clicked into it while the card floats). The
	// framework gives the key to the focused element first and
	// the overlay shortcut what it leaves (ui/inputmore.go) —
	// the editor leaves Escape, a focused button does not —
	// so this is the realistic "focus left the Filter" case.
	a.editorEl.Focus()
	tt.Advance(50 * time.Millisecond)
	if !a.editorEl.Focused() || a.pickerInputEl.Focused() {
		t.Fatalf("precondition: editorFocused=%v filterFocused=%v, want editor only",
			a.editorEl.Focused(), a.pickerInputEl.Focused())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(100 * time.Millisecond)
	if a.pickerOpen.Peek() {
		t.Fatal("Esc outside the Filter did not close the picker")
	}

	// Filter-local Esc still closes (reopen: focus returns to it).
	a.openLocationsPicker(locs)
	tt.Advance(100 * time.Millisecond)
	tt.Key(0, ui.KeyEscape)
	tt.Advance(100 * time.Millisecond)
	if a.pickerOpen.Peek() {
		t.Fatal("Esc in the Filter did not close the picker")
	}

	// Tree-focused Escape closes too (focus on a list row).
	a.openLocationsPicker(locs)
	tt.Advance(100 * time.Millisecond)
	if err := tt.Focus("src"); err != nil {
		t.Fatalf("focus tree row: %v", err)
	}
	if a.pickerInputEl.Focused() {
		t.Fatal("precondition: Filter still focused")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(100 * time.Millisecond)
	if a.pickerOpen.Peek() {
		t.Fatal("Esc with tree focus did not close the picker")
	}

	// Settings panel: same pattern.
	a.openSettings()
	tt.Advance(100 * time.Millisecond)
	if !a.settingsOpen.Peek() {
		t.Fatal("settings did not open")
	}
	a.editorEl.Focus()
	tt.Advance(50 * time.Millisecond)
	if !a.editorEl.Focused() || a.settingsInputEl.Focused() {
		t.Fatalf("precondition: editorFocused=%v settingsFocused=%v, want editor only",
			a.editorEl.Focused(), a.settingsInputEl.Focused())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(100 * time.Millisecond)
	if a.settingsOpen.Peek() {
		t.Fatal("Esc outside the settings field did not close the panel")
	}
}
