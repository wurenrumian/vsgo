package keybindings

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"
)

func TestParseAndConstraints(t *testing.T) {
	if !HasUnsupportedConstraints(FileEntry{Key: "ctrl+a", Command: "x", When: "editorFocus"}) {
		t.Fatal("When constraint not detected")
	}
	if !HasUnsupportedConstraints(FileEntry{Key: "ctrl+a", Command: "x", Args: json.RawMessage(`{"a":1}`)}) {
		t.Fatal("Args constraint not detected")
	}
	if HasUnsupportedConstraints(FileEntry{Key: "ctrl+a", Command: "x", Args: json.RawMessage(`null`)}) {
		t.Fatal("null Args flagged as unsupported")
	}
	if id, rm := ParseEntryCommand(" -workbench.action.quit "); id != "workbench.action.quit" || !rm {
		t.Fatalf("ParseEntryCommand = (%q, %v)", id, rm)
	}
	mods, key, ok := SplitKeyTokens("Ctrl+Shift+P")
	if !ok || !slices.Equal(mods, []string{"ctrl", "shift"}) || key != "p" {
		t.Fatalf("SplitKeyTokens = (%v, %q, %v)", mods, key, ok)
	}
}

func TestClassifyConflict(t *testing.T) {
	if kind, ok := ClassifyConflict([]ConflictParty{
		{ID: "a", Source: SourceDefault},
		{ID: "b", Source: SourceUser},
	}); !ok || kind != ConflictTrue {
		t.Fatalf("two app commands = (%v, %v), want ConflictTrue", kind, ok)
	}
	if kind, ok := ClassifyConflict([]ConflictParty{
		{ID: "a", Source: SourceDefault},
		{ID: "editor.find", Source: SourceEditorDefault, EditorSide: true},
	}); !ok || kind != ConflictEditorPriority {
		t.Fatalf("app+editor = (%v, %v), want ConflictEditorPriority", kind, ok)
	}
	if _, ok := ClassifyConflict([]ConflictParty{
		{ID: "esc1", Source: SourceEsc},
		{ID: "esc2", Source: SourceEsc},
	}); ok {
		t.Fatal("all-esc parties reported conflict")
	}
}

func TestReadWriteRawsRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sub", "keybindings.json")
	raws, err := ReadRaws(p)
	if err != nil || len(raws) != 0 {
		t.Fatalf("missing ReadRaws = (%v, %v)", raws, err)
	}
	r1, err := NewRowRaw("ctrl+k", "cmd.one")
	if err != nil {
		t.Fatal(err)
	}
	r2 := json.RawMessage(`{"key":"ctrl+l","command":"cmd.two","when":"custom"}`)
	if err := WriteRaws(p, []json.RawMessage{r1, r2}); err != nil {
		t.Fatal(err)
	}
	got, err := ReadRaws(p)
	if err != nil || len(got) != 2 {
		t.Fatalf("ReadRaws = (%d, %v)", len(got), err)
	}
	if string(got[1]) != string(r2) {
		t.Fatalf("raw entry not preserved verbatim: %s", got[1])
	}
}

func TestEdgeCasesFormatReadSplit(t *testing.T) {
	if got := string(FormatRaws(nil)); got != "[]\n" {
		t.Fatalf("FormatRaws(nil) = %q, want []\\n", got)
	}
	badPath := filepath.Join(t.TempDir(), "bad.json")
	if err := WriteRaws(badPath, []json.RawMessage{json.RawMessage(`{"key":"ctrl+a","command":"x"}`)}); err != nil {
		t.Fatal(err)
	}
	// Overwrite with empty list atomically.
	if err := WriteRaws(badPath, nil); err != nil {
		t.Fatal(err)
	}
	got, err := ReadRaws(badPath)
	if err != nil || len(got) != 0 {
		t.Fatalf("after empty overwrite: (%d, %v)", len(got), err)
	}
	for _, bad := range []string{"", "   ", "ctrl+", "ctrl+a b"} {
		if _, _, ok := SplitKeyTokens(bad); ok {
			t.Errorf("SplitKeyTokens(%q) = ok, want false", bad)
		}
	}
}
