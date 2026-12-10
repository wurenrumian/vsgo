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

// keybindings.json parsing: single chords naming registered
// commands survive (including a "-command" unbind); when-rows,
// multi-chord rows, unknown commands and unparsable keys are
// skipped; args are parsed but ignored.
func TestLoadKeybindingsParsing(t *testing.T) {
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
	entries, err := loadKeybindings(path, valid)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 {
		t.Fatalf("entries = %+v, want 3 (palette, f6, unbind)", entries)
	}
	if entries[0].Mods != ui.Ctrl|ui.Shift || entries[0].Key != ui.KeyP || entries[0].Remove {
		t.Errorf("entries[0] = %+v, want Ctrl+Shift+P showCommands", entries[0])
	}
	if entries[1].Key != ui.KeyF6 || entries[1].CommandID != "workbench.view.explorer" {
		t.Errorf("entries[1] = %+v, want F6 explorer", entries[1])
	}
	if !entries[2].Remove || entries[2].CommandID != "workbench.view.explorer" {
		t.Errorf("entries[2] = %+v, want unbind of explorer", entries[2])
	}

	// Missing file and empty path are not errors.
	if got, err := loadKeybindings(filepath.Join(t.TempDir(), "absent.json"), valid); err != nil || got != nil {
		t.Errorf("absent file = %v, %v; want nil, nil", got, err)
	}
	if got, err := loadKeybindings("", valid); err != nil || got != nil {
		t.Errorf("empty path = %v, %v; want nil, nil", got, err)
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
