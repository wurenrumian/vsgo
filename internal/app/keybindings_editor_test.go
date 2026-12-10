package app

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func kbFindEditorRow(t *testing.T, rows []editorKbRow, id string) editorKbRow {
	t.Helper()
	for _, r := range rows {
		if r.ID == id {
			return r
		}
	}
	t.Fatalf("editor row %q missing", id)
	return editorKbRow{}
}

// Model derivation: row count is the framework command count, rows
// with a default are exactly the DefaultBindings distinct commands,
// sources cover User/Unbound/Default, and a two-part default renders
// both parts.
func TestEditorKbRowsModel(t *testing.T) {
	a := New()
	a.kbModel = mustParseModel(t, a, `[
		{"key": "ctrl+alt+f", "command": "editor.find"},
		{"key": "ctrl+slash", "command": "-editor.toggleComment"},
		{"key": "ctrl+alt+k ctrl+x", "command": "editor.toggleFold"}
	]`)
	rows := a.buildEditorKbRows()
	if want := len(allEditorFrameworkCommands()); len(rows) != want {
		t.Fatalf("editor rows = %d, want framework commands %d", len(rows), want)
	}
	distinctDefaults := map[editor.Command]bool{}
	for _, b := range editor.DefaultBindings() {
		distinctDefaults[b.Command] = true
	}
	withDefault := 0
	for _, r := range rows {
		if r.DefaultParts != nil {
			withDefault++
		}
	}
	if withDefault != len(distinctDefaults) {
		t.Errorf("rows with default = %d, want DefaultBindings distinct %d", withDefault, len(distinctDefaults))
	}
	find := kbFindEditorRow(t, rows, "editor.find")
	if find.Source != kbSrcUser || find.ChordText != chordDisplay([]chordPart{{Mods: ui.Ctrl | ui.Alt, Key: ui.KeyF}}) {
		t.Errorf("find row = source %v chord %q", find.Source, find.ChordText)
	}
	unbound := kbFindEditorRow(t, rows, "editor.toggleComment")
	if unbound.Source != kbSrcUnbound || unbound.Parts != nil {
		t.Errorf("toggleComment row = source %v parts %v, want Unbound/nil", unbound.Source, unbound.Parts)
	}
	if want := chordDisplay(unbound.DefaultParts); unbound.Placeholder != want || want == "" {
		t.Errorf("unbound placeholder = %q, want default %q", unbound.Placeholder, want)
	}
	undo := kbFindEditorRow(t, rows, "editor.undo")
	if undo.Source != kbSrcDefault || len(undo.Parts) != 1 {
		t.Errorf("undo row = source %v parts %v, want Default/1 part", undo.Source, undo.Parts)
	}
	fold := kbFindEditorRow(t, rows, "editor.toggleFold")
	if fold.Source != kbSrcUser || len(fold.Parts) != 2 {
		t.Errorf("toggleFold row = source %v parts %v, want User/2 parts", fold.Source, fold.Parts)
	}

	// Two-part default rendering with no user row.
	a.kbModel = mustParseModel(t, a, `[]`)
	defRow := kbFindEditorRow(t, a.buildEditorKbRows(), "editor.toggleFold")
	def, ok := defaultBindingFor(editor.ToggleFold)
	if !ok {
		t.Fatal("no ToggleFold default")
	}
	if defRow.Source != kbSrcDefault || !partsEqual(defRow.Parts, partsOfBinding(def)) {
		t.Errorf("toggleFold default row = %+v, want default parts %v", defRow, partsOfBinding(def))
	}
	if want := chordDisplay(partsOfBinding(def)); defRow.ChordText != want {
		t.Errorf("toggleFold chord text = %q, want %q", defRow.ChordText, want)
	}
	// A no-default command still lists, with no chord.
	ghost := kbFindEditorRow(t, a.buildEditorKbRows(), "editor.uppercase")
	if ghost.DefaultParts != nil || ghost.Parts != nil || ghost.Source != kbSrcDefault {
		t.Errorf("uppercase row = %+v, want no-default Default row", ghost)
	}
}

// kbRecordEditor drives one Editor-group recording through the page:
// filter by ID, click the row's recorder, press the chord.
func kbRecordEditor(t *testing.T, a *App, tt *ui.Tester, query, label string, mods ui.Modifiers, key ui.Key) {
	t.Helper()
	a.kbPageQuery.Set(query)
	tt.Advance(150 * time.Millisecond)
	if err := tt.Click(label); err != nil {
		t.Fatalf("click recorder %q: %v; texts=%q", label, err, tt.Texts())
	}
	tt.Advance(50 * time.Millisecond)
	tt.Key(mods, key)
}

// Full recording flow for an editor command: keybindings.json gains
// the editor user row (unrecognized rows preserved verbatim), the
// reloaded model classifies it User, the translation binds the new
// chord and unbinds the default, the open doc's State.Bindings is
// refreshed, and pressing the new chord in the editor really runs
// the command while the old default chord no longer does.
func TestEditorKeybindingsPageRecording(t *testing.T) {
	seed := `[{"key": "ctrl+shift+k", "command": "no.such.command"}]`
	a, tt, path := kbSeedApp(t, seed)
	d := a.openRel("src/top.go", nil, false)
	if d == nil {
		t.Fatal("openRel returned nil")
	}
	tt.Advance(100 * time.Millisecond)
	if got := d.State.CursorPos().Line; got != 0 {
		t.Fatalf("initial cursor line = %d, want 0", got)
	}
	kbOpenPage(t, a, tt)
	if !tt.HasText("Editor") {
		t.Fatalf("Editor group heading missing; texts=%q", tt.Texts())
	}
	kbRecordEditor(t, a, tt, "editor.moveDown", "Cursor Down shortcut", ui.Ctrl|ui.Alt, ui.KeyJ)
	ok := pollUntil(tt, func() bool {
		for _, r := range readKBRows(t, path) {
			if r.Key == "ctrl+alt+j" && r.Command == "editor.moveDown" {
				return true
			}
		}
		return false
	})
	if !ok {
		t.Fatalf("recorded editor chord not written; rows=%+v", readKBRows(t, path))
	}
	// Unrecognized rows survive the format-preserving write-back.
	kept := false
	for _, r := range readKBRows(t, path) {
		if r.Command == "no.such.command" {
			kept = true
		}
	}
	if !kept {
		t.Fatalf("unrecognized row lost; rows=%+v", readKBRows(t, path))
	}
	tt.Advance(200 * time.Millisecond)
	row := kbFindEditorRow(t, a.buildEditorKbRows(), "editor.moveDown")
	if row.Source != kbSrcUser || row.ChordText != ui.ShortcutText(ui.Ctrl|ui.Alt, ui.KeyJ) {
		t.Errorf("moveDown row after record = source %v chord %q", row.Source, row.ChordText)
	}
	if a.kbRecordingID.Peek() != "" {
		t.Fatalf("recording id after capture = %q", a.kbRecordingID.Peek())
	}
	bindings := a.editorBindings()
	if !findEditorBinding(bindings, ui.Ctrl|ui.Alt, ui.KeyJ, 0, 0, editor.MoveDown) {
		t.Errorf("editorBindings missing user MoveDown binding: %+v", bindings)
	}
	if !findEditorBinding(bindings, 0, ui.KeyDown, 0, 0, editor.NoCommand) {
		t.Errorf("editorBindings missing default Down unbind: %+v", bindings)
	}
	if !findEditorBinding(d.State.Bindings, ui.Ctrl|ui.Alt, ui.KeyJ, 0, 0, editor.MoveDown) {
		t.Errorf("open doc State.Bindings not refreshed: %+v", d.State.Bindings)
	}
	// Real trigger in the editor: new chord moves, old default not.
	a.closeKeybindingsPage()
	tt.Advance(100 * time.Millisecond)
	tt.Key(ui.Ctrl|ui.Alt, ui.KeyJ)
	tt.Advance(150 * time.Millisecond)
	if got := d.State.CursorPos().Line; got != 1 {
		t.Fatalf("cursor line after recorded chord = %d, want 1", got)
	}
	tt.Key(0, ui.KeyDown)
	tt.Advance(150 * time.Millisecond)
	if got := d.State.CursorPos().Line; got != 1 {
		t.Fatalf("cursor line after unbound default Down = %d, want still 1", got)
	}
}

// Two-part recording keeps the second key: the existing user row's
// second key wins over the default's.
func TestEditorKeybindingsPageRecordingTwoPart(t *testing.T) {
	second, ok := editorDefaultSecondPart(editor.ToggleFold)
	if !ok {
		t.Fatal("ToggleFold has no two-part default")
	}
	defSecond := renderChord([]chordPart{second})

	cases := []struct {
		name string
		seed string
		want string
	}{
		{"default second kept", `[]`, "ctrl+alt+j " + defSecond},
		{"user second kept", `[{"key": "ctrl+alt+k ctrl+x", "command": "editor.toggleFold"}]`, "ctrl+alt+j ctrl+x"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, tt, path := kbSeedApp(t, tc.seed)
			kbOpenPage(t, a, tt)
			kbRecordEditor(t, a, tt, "editor.toggleFold", "Toggle Folding shortcut", ui.Ctrl|ui.Alt, ui.KeyJ)
			ok := pollUntil(tt, func() bool {
				for _, r := range readKBRows(t, path) {
					if r.Key == tc.want && r.Command == "editor.toggleFold" {
						return true
					}
				}
				return false
			})
			if !ok {
				t.Fatalf("two-part recorded chord = %+v, want key %q", readKBRows(t, path), tc.want)
			}
			tt.Advance(150 * time.Millisecond)
			row := kbFindEditorRow(t, a.buildEditorKbRows(), "editor.toggleFold")
			if row.Source != kbSrcUser || len(row.Parts) != 2 {
				t.Errorf("toggleFold row after record = source %v parts %v", row.Source, row.Parts)
			}
		})
	}
}

// Reset deletes the user row and restores the default, both for a
// recorded chord and for a "-editor.<name>" unbind row.
func TestEditorKeybindingsPageReset(t *testing.T) {
	t.Run("unbind row", func(t *testing.T) {
		seed := `[{"key": "ctrl+slash", "command": "-editor.toggleComment"}]`
		a, tt, path := kbSeedApp(t, seed)
		kbOpenPage(t, a, tt)
		a.kbPageQuery.Set("editor.toggleComment")
		tt.Advance(150 * time.Millisecond)
		if row := kbFindEditorRow(t, a.buildEditorKbRows(), "editor.toggleComment"); row.Source != kbSrcUnbound {
			t.Fatalf("pre-reset source = %v, want Unbound", row.Source)
		}
		if err := tt.Click("Toggle Line Comment reset"); err != nil {
			t.Fatalf("click reset: %v; texts=%q", err, tt.Texts())
		}
		ok := pollUntil(tt, func() bool {
			for _, r := range readKBRows(t, path) {
				if strings.Contains(r.Command, "toggleComment") {
					return false
				}
			}
			return true
		})
		if !ok {
			t.Fatalf("reset did not drop the unbind row; rows=%+v", readKBRows(t, path))
		}
		tt.Advance(150 * time.Millisecond)
		if row := kbFindEditorRow(t, a.buildEditorKbRows(), "editor.toggleComment"); row.Source != kbSrcDefault {
			t.Errorf("post-reset source = %v, want Default", row.Source)
		}
	})
	t.Run("recorded chord", func(t *testing.T) {
		a, tt, path := kbSeedApp(t, `[]`)
		kbOpenPage(t, a, tt)
		kbRecordEditor(t, a, tt, "editor.moveDown", "Cursor Down shortcut", ui.Ctrl|ui.Alt, ui.KeyJ)
		ok := pollUntil(tt, func() bool {
			for _, r := range readKBRows(t, path) {
				if r.Command == "editor.moveDown" {
					return true
				}
			}
			return false
		})
		if !ok {
			t.Fatalf("recorded chord not written; rows=%+v", readKBRows(t, path))
		}
		tt.Advance(150 * time.Millisecond)
		a.kbPageQuery.Set("editor.moveDown")
		tt.Advance(150 * time.Millisecond)
		if err := tt.Click("Cursor Down reset"); err != nil {
			t.Fatalf("click reset: %v; texts=%q", err, tt.Texts())
		}
		ok = pollUntil(tt, func() bool {
			for _, r := range readKBRows(t, path) {
				if strings.Contains(r.Command, "moveDown") {
					return false
				}
			}
			return true
		})
		if !ok {
			t.Fatalf("reset did not drop the user row; rows=%+v", readKBRows(t, path))
		}
		tt.Advance(150 * time.Millisecond)
		row := kbFindEditorRow(t, a.buildEditorKbRows(), "editor.moveDown")
		if row.Source != kbSrcDefault || !partsEqual(row.Parts, []chordPart{{Mods: 0, Key: ui.KeyDown}}) {
			t.Errorf("post-reset moveDown row = source %v parts %v", row.Source, row.Parts)
		}
		if findEditorBinding(a.editorBindings(), 0, ui.KeyDown, 0, 0, editor.NoCommand) {
			t.Errorf("default Down unbind survived reset: %+v", a.editorBindings())
		}
	})
}

// Conflict tiers for the Editor group (keybindingConflicts
// two-tier口径): an editor user chord equal to an app command's
// effective chord passes Validate and is flagged EditorPriority on
// the row; a chord another editor user row owns is refused.
func TestEditorKeybindingsConflictAndValidate(t *testing.T) {
	modName := "ctrl"
	if runtime.GOOS == "darwin" {
		modName = "cmd"
	}
	a := New()
	// workbench.view.explorer's effective default is Cmd+Shift+E.
	a.kbModel = mustParseModel(t, a, fmt.Sprintf(`[{"key": %q, "command": "editor.find"}]`, modName+"+shift+e"))
	row := kbFindEditorRow(t, a.buildEditorKbRows(), "editor.find")
	if row.Conflict == nil || row.Conflict.Kind != conflictEditorPriority {
		t.Errorf("editor.find conflict = %+v, want EditorPriority", row.Conflict)
	}
	// The same chord with no editor user row on it passes Validate
	// (it surfaces as the EditorPriority warning above, not a
	// refusal — the app side's editor-collision口径 mirrored).
	a.kbModel = mustParseModel(t, a, `[]`)
	other := kbFindEditorRow(t, a.buildEditorKbRows(), "editor.moveDown")
	if err := a.kbValidateEditorRecorder(other)(ui.KeyShortcut{Mods: ui.Cmd | ui.Shift, Key: ui.KeyE}); err != nil {
		t.Errorf("validate vs app-owned chord = %v, want pass (EditorPriority warning)", err)
	}
	a.kbModel = mustParseModel(t, a, `[{"key": "ctrl+alt+j", "command": "editor.undo"}]`)
	other = kbFindEditorRow(t, a.buildEditorKbRows(), "editor.moveDown")
	if err := a.kbValidateEditorRecorder(other)(ui.KeyShortcut{Mods: ui.Ctrl | ui.Alt, Key: ui.KeyJ}); err == nil {
		t.Error("validate vs editor user chord = nil, want refuse")
	}
}
