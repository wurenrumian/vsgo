package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// T-0036: the three navigation commands are registered as Editor
// commands with the audited chords (Cmd+F12 free in the framework
// editor's DefaultBindings, which bind only bare F12).
func TestNavigationCommandsRegistered(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	byID := map[string]Command{}
	for _, c := range a.commandList() {
		byID[c.ID] = c
	}
	want := map[string]struct {
		title string
		mods  ui.Modifiers
		key   ui.Key
	}{
		"editor.action.goToTypeDefinition":   {"Go to Type Definition", 0, 0},
		"editor.action.goToImplementation":   {"Go to Implementation", ui.Cmd, ui.KeyF12},
		"editor.action.goToSourceDefinition": {"Go to Source Definition", 0, 0},
	}
	for id, w := range want {
		c, ok := byID[id]
		if !ok {
			t.Errorf("registry missing %q", id)
			continue
		}
		if c.Title != w.title || c.Category != "Editor" || c.DefaultMods != w.mods || c.DefaultKey != w.key || c.EditorHandled {
			t.Errorf("%s = %+v, want title=%q Editor mods=%v key=%v not EditorHandled", id, c, w.title, w.mods, w.key)
		}
		if c.Run == nil {
			t.Errorf("%s has no Run", id)
		}
	}
}

// T-0036: the three commands on a doc no server serves (.md) are a
// silent no-op — no panic, no navigation, still on the same doc.
func TestNavigationOnMarkdownNoOp(t *testing.T) {
	a, tt := openTreeApp(t)
	d := a.openRel("README.md", nil, false)
	if d == nil {
		t.Fatal("README.md did not open")
	}
	tt.Advance(100 * time.Millisecond)
	for _, id := range []string{
		"editor.action.goToTypeDefinition",
		"editor.action.goToImplementation",
		"editor.action.goToSourceDefinition",
	} {
		if !a.runCommandByID(id) {
			t.Fatalf("runCommandByID(%s) = false", id)
		}
	}
	tt.Advance(200 * time.Millisecond)
	if got := a.activeRel.Peek(); got != "README.md" {
		t.Fatalf("active doc = %q, want README.md (no-op navigation)", got)
	}
}
