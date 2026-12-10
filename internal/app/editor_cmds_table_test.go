package app

import (
	"testing"

	"github.com/egoist/mygo/ui/editor"
)

// B4 drift guard: the title table key set must equal the framework
// command enumeration (all named commands except "none"), in both
// directions — a framework upgrade that adds/renames/removes a
// command turns this red until the table is updated. Every command
// with a platform default in DefaultBindings() must be covered too.
func TestEditorCommandTitlesCoverFramework(t *testing.T) {
	want := map[string]bool{}
	for _, c := range allEditorFrameworkCommands() {
		want[c.String()] = true
	}
	if len(want) == 0 {
		t.Fatal("framework command enumeration is empty")
	}
	for name := range want {
		title, ok := editorCommandTitles[name]
		if !ok {
			t.Errorf("title table missing framework command %q", name)
			continue
		}
		if title == "" {
			t.Errorf("title table entry %q is empty", name)
		}
	}
	for name := range editorCommandTitles {
		if !want[name] {
			t.Errorf("title table has %q, not a framework command", name)
		}
	}
	// DefaultBindings subset: every default-bound command (including
	// the loop-generated foldLevel1..9 family) is in the table.
	seen := map[string]bool{}
	for _, b := range editor.DefaultBindings() {
		seen[b.Command.String()] = true
	}
	for name := range seen {
		if _, ok := editorCommandTitles[name]; !ok {
			t.Errorf("DefaultBindings command %q missing from title table", name)
		}
	}
	for i := 1; i <= 9; i++ {
		name := "foldLevel" + string(rune('0'+i))
		if title := editorCommandTitles[name]; title == "" {
			t.Errorf("fold level title %q missing", name)
		}
	}
	if got := editorCommandTitles["toggleSoftWrap"]; got != "Toggle Word Wrap" {
		t.Errorf("toggleSoftWrap title = %q, want Toggle Word Wrap", got)
	}
}
