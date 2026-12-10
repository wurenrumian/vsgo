package app

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/transport"
)

// The registry: stable unique IDs, titles, a Run for every entry,
// and the core actions the palette must offer.
func TestCommandRegistry(t *testing.T) {
	a := New()
	cmds := a.commandList()
	if len(cmds) == 0 {
		t.Fatal("empty command registry")
	}
	seen := map[string]bool{}
	for _, c := range cmds {
		if c.ID == "" || c.Title == "" {
			t.Errorf("command missing ID or title: %+v", c)
		}
		if seen[c.ID] {
			t.Errorf("duplicate command ID %q", c.ID)
		}
		seen[c.ID] = true
		if c.Run == nil {
			t.Errorf("command %q has no Run", c.ID)
		}
	}
	for _, id := range []string{
		"workbench.action.quickOpen",
		"workbench.action.showCommands",
		"workbench.action.findInFiles",
		"workbench.view.explorer",
		"workbench.view.search",
		"workbench.view.scm",
		"editor.action.revealDefinition",
		"editor.action.referenceSearch",
		"workbench.action.showDocumentSymbols",
		"editor.action.rename",
		"editor.action.formatDocument",
		"workbench.action.files.save",
		"workbench.action.zoomIn",
		"workbench.action.zoomOut",
		"workbench.action.zoomReset",
		"workbench.action.openFolderSettings",
		"workbench.action.openUserSettings",
		"workbench.action.openKeybindings",
		"workbench.action.openKeybindingsFile",
	} {
		if !seen[id] {
			t.Errorf("registry missing %q", id)
		}
	}
	if a.runCommandByID("no.such.command") {
		t.Error("runCommandByID(unknown) = true, want false")
	}
}

// Ctrl+Shift+P opens the palette in commands mode; typing filters;
// Enter runs the chosen command (switching to the Search view);
// Esc closes a reopened palette. The count and a keybinding hint
// are rendered in the panel.
func TestCommandPaletteShortcutFilterEnterEsc(t *testing.T) {
	a, tt := openTreeApp(t)

	tt.Key(ui.Cmd|ui.Shift, ui.KeyP)
	tt.Advance(150 * time.Millisecond)
	if !a.pickerOpen.Peek() {
		t.Fatal("Ctrl+Shift+P did not open the picker")
	}
	if got := a.pickerMode.Peek(); got != "commands" {
		t.Fatalf("mode = %q, want commands", got)
	}
	wantCount := fmt.Sprintf("%d results", len(a.commandList()))
	if !tt.HasText(wantCount) {
		t.Fatalf("count %q missing; texts=%q", wantCount, tt.Texts())
	}
	// The hint is rendered via ui.ShortcutText: "Ctrl+Shift+P" off
	// macOS, "⇧⌘P" on it — never hardcode one platform's form.
	if want := ui.ShortcutText(ui.Cmd|ui.Shift, ui.KeyP); !tt.HasText(want) {
		t.Fatalf("keybinding hint %q missing; texts=%q", want, tt.Texts())
	}

	tt.Type("show search")
	tt.Advance(150 * time.Millisecond)
	items := a.pickerItems.Peek()
	if len(items) == 0 {
		t.Fatalf("no items for query %q; texts=%q", a.pickerQuery.Peek(), tt.Texts())
	}
	if items[0].CmdID != "workbench.view.search" {
		t.Fatalf("first match = %+v, want View: Show Search", items[0])
	}

	tt.Key(0, ui.KeyEnter)
	tt.Advance(200 * time.Millisecond)
	if got := a.activity.Peek(); got != "search" {
		t.Fatalf("activity = %q after Enter on Show Search, want search", got)
	}
	if a.pickerOpen.Peek() {
		t.Fatal("picker still open after Enter executed a command")
	}

	// Reopen and close with Esc.
	tt.Key(ui.Cmd|ui.Shift, ui.KeyP)
	tt.Advance(150 * time.Millisecond)
	if !a.pickerOpen.Peek() {
		t.Fatal("palette did not reopen")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(150 * time.Millisecond)
	if a.pickerOpen.Peek() {
		t.Fatal("Esc did not close the palette")
	}
}

// In the files picker, a leading ">" switches to commands mode and
// is stripped from the query.
func TestPickerGreaterPrefixSwitchesToCommands(t *testing.T) {
	a, tt := openTreeApp(t)
	a.openFilesPicker()
	tt.Advance(150 * time.Millisecond)

	tt.Type(">show search")
	if !pollUntil(tt, func() bool {
		return a.pickerMode.Peek() == "commands" && a.pickerQuery.Peek() == "show search"
	}) {
		t.Fatalf("mode=%q query=%q, want commands / %q",
			a.pickerMode.Peek(), a.pickerQuery.Peek(), "show search")
	}
	items := a.pickerItems.Peek()
	if len(items) == 0 || items[0].CmdID != "workbench.view.search" {
		t.Fatalf("items = %+v, want View: Show Search first", items)
	}
}

// File picker keyboard flow: the first row is selected on open,
// Down/PageDown/PageUp move the choice, Enter opens the chosen row.
func TestPickerKeyboardNavigation(t *testing.T) {
	a, tt := openTreeApp(t)
	a.openFilesPicker()
	if !pollUntil(tt, func() bool { return len(a.pickerItems.Peek()) > 1 }) {
		t.Fatal("file candidates never arrived")
	}
	items := a.pickerItems.Peek()
	first, second, last := items[0], items[1], items[len(items)-1]
	if got := a.pickerSel.Peek(); got != first.ID {
		t.Fatalf("initial selection = %q, want first row %q", got, first.ID)
	}
	wantCount := fmt.Sprintf("%d results", len(items))
	if !tt.HasText(wantCount) {
		t.Fatalf("count %q missing; texts=%q", wantCount, tt.Texts())
	}

	tt.Key(0, ui.KeyDown)
	tt.Advance(100 * time.Millisecond)
	if got := a.pickerSel.Peek(); got != second.ID {
		t.Fatalf("after Down selection = %q, want second row %q", got, second.ID)
	}

	tt.Key(0, ui.KeyPageDown)
	tt.Advance(100 * time.Millisecond)
	if got := a.pickerSel.Peek(); got != last.ID {
		t.Fatalf("after PageDown selection = %q, want last row %q", got, last.ID)
	}

	tt.Key(0, ui.KeyPageUp)
	tt.Advance(100 * time.Millisecond)
	if got := a.pickerSel.Peek(); got != first.ID {
		t.Fatalf("after PageUp selection = %q, want first row %q", got, first.ID)
	}

	tt.Key(0, ui.KeyDown)
	tt.Advance(100 * time.Millisecond)
	tt.Key(0, ui.KeyEnter)
	tt.Advance(200 * time.Millisecond)
	if got := a.activeRel.Peek(); got != second.Rel {
		t.Fatalf("Enter opened %q, want chosen row %q", got, second.Rel)
	}
	if a.pickerOpen.Peek() {
		t.Fatal("picker still open after Enter opened a file")
	}
}

// A query with no hits shows the mode's empty text (and a zero count).
func TestPickerEmptyStates(t *testing.T) {
	a, tt := openTreeApp(t)

	a.openFilesPicker()
	if !pollUntil(tt, func() bool { return a.fileCandsVer.Peek() > 0 }) {
		t.Fatal("file candidates never arrived")
	}
	tt.Advance(100 * time.Millisecond)
	tt.Type("zzzznope")
	tt.Advance(150 * time.Millisecond)
	if items := a.pickerItems.Peek(); len(items) != 0 {
		t.Fatalf("items = %+v, want none for a nonsense query", items)
	}
	if !tt.HasText("No matching files") {
		t.Fatalf("files empty text missing; texts=%q", tt.Texts())
	}
	if !tt.HasText("0 results") {
		t.Fatalf("zero count missing; texts=%q", tt.Texts())
	}

	a.openCommandsPicker()
	tt.Advance(150 * time.Millisecond)
	tt.Type("zzzznope")
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("No matching commands") {
		t.Fatalf("commands empty text missing; texts=%q", tt.Texts())
	}
}

// keybindings.json model parsing (rewritten from the pre-B2
// TestLoadKeybindingsParsing when loadKeybindings was folded away:
// it had no production callers, so the assertions now target
// loadKeybindingModel, the function it wrapped, directly): a valid
// single chord and a "-command" unbind classify as app-single (the
// rows the old wrapper returned, in file order); a two-part chord
// classifies app-two; when-rows, args rows, unknown commands and
// unparsable keys are unrecognized and counted (B2: see
// commands_b2_test.go classification table).
func TestLoadKeybindingModelParsing(t *testing.T) {
	a := New()
	valid := map[string]bool{}
	for _, c := range a.commandList() {
		valid[c.ID] = true
	}
	path := filepath.Join(t.TempDir(), "keybindings.json")
	content := `[
		{"key": "ctrl+shift+p", "command": "workbench.action.showCommands"},
		{"key": "ctrl+k ctrl+s", "command": "workbench.action.quickOpen"},
		{"key": "ctrl+alt+f", "command": "workbench.action.findInFiles", "when": "editorTextFocus"},
		{"key": "ctrl+9", "command": "no.such.command"},
		{"key": "ctrl+banana", "command": "workbench.view.explorer"},
		{"key": "f6", "command": "workbench.view.explorer", "args": {"x": 1}},
		{"key": "ctrl+shift+e", "command": "-workbench.view.explorer"}
	]`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	model, err := loadKeybindingModel(path, valid)
	if err != nil {
		t.Fatal(err)
	}
	if len(model.Rows) != 7 {
		t.Fatalf("rows = %+v, want 7", model.Rows)
	}
	if model.AppSingleCount != 2 || model.AppTwoCount != 1 || model.EditorCount != 0 || model.UnrecognizedCount != 4 {
		t.Errorf("counts = single %d two %d editor %d unrecognized %d, want 2/1/0/4",
			model.AppSingleCount, model.AppTwoCount, model.EditorCount, model.UnrecognizedCount)
	}
	r0 := model.Rows[0]
	if r0.Class != kbClassAppSingle || len(r0.Parts) != 1 || r0.Parts[0].Mods != ui.Ctrl|ui.Shift || r0.Parts[0].Key != ui.KeyP || r0.Remove || r0.CommandID != "workbench.action.showCommands" {
		t.Errorf("rows[0] = %+v, want Ctrl+Shift+P showCommands app-single", r0)
	}
	if r1 := model.Rows[1]; r1.Class != kbClassAppTwo || len(r1.Parts) != 2 {
		t.Errorf("rows[1] = %+v, want two-part app row", r1)
	}
	for i := 2; i <= 5; i++ {
		if model.Rows[i].Class != kbClassUnrecognized {
			t.Errorf("rows[%d] = %+v, want unrecognized (when/unknown/bad-key/args)", i, model.Rows[i])
		}
	}
	if r6 := model.Rows[6]; r6.Class != kbClassAppSingle || !r6.Remove || r6.CommandID != "workbench.view.explorer" {
		t.Errorf("rows[6] = %+v, want unbind of explorer", r6)
	}

	// Missing file and empty path are not errors.
	if got, err := loadKeybindingModel(filepath.Join(t.TempDir(), "absent.json"), valid); err != nil || len(got.Rows) != 0 {
		t.Errorf("absent file = %v, %v; want empty model, nil", got, err)
	}
	if got, err := loadKeybindingModel("", valid); err != nil || len(got.Rows) != 0 {
		t.Errorf("empty path = %v, %v; want empty model, nil", got, err)
	}
}

// A keybindings.json row rebinds a default chord: Ctrl+Shift+E
// (default: Explorer) runs Show Search instead, because the file's
// shortcut is registered after the defaults and wins the chord.
func TestKeybindingsRemapDispatch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keybindings.json")
	content := `[{"key": "ctrl+shift+e", "command": "workbench.view.search"}]`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VSGO_KEYBINDINGS", path)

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

	if len(a.keybinds) != 1 || a.keybinds[0].CommandID != "workbench.view.search" {
		t.Fatalf("keybinds = %+v, want the Show Search row applied", a.keybinds)
	}
	tt.Key(ui.Ctrl|ui.Shift, ui.KeyE)
	tt.Advance(150 * time.Millisecond)
	if got := a.activity.Peek(); got != "search" {
		t.Fatalf("activity = %q after remapped Ctrl+Shift+E, want search", got)
	}
}
