package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/gitsvc"
	"vsgo/internal/transport"
)

// openBatch20App opens a temp project holding files (rel -> content)
// the way openTreeApp does for its fixture tree.
func openBatch20App(t *testing.T, files map[string]string) (*App, *ui.Tester, string) {
	t.Helper()
	_ = tempSettingsFile(t)
	dir := t.TempDir()
	for rel, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)
	if a.bufs == nil {
		t.Fatal("project did not open (bufs nil)")
	}
	return a, tt, dir
}

// T-0019 余项: the four stash commands are registered Git commands
// with the VS Code titles and no default chords.
func TestBatch20StashCommandsRegistered(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	byID := map[string]Command{}
	for _, c := range a.commandList() {
		byID[c.ID] = c
	}
	want := map[string]string{
		"git.stash":      "Git: Stash Changes",
		"git.stashApply": "Git: Apply Stash…",
		"git.stashPop":   "Git: Pop Stash…",
		"git.stashDrop":  "Git: Drop Stash…",
	}
	for id, title := range want {
		c, ok := byID[id]
		if !ok {
			t.Errorf("registry missing %q", id)
			continue
		}
		if c.Title != title || c.Category != "Git" || c.DefaultKey != 0 || c.DefaultMods != 0 || c.EditorHandled || c.Run == nil {
			t.Errorf("%s = %+v, want title=%q Git category, no chord", id, c, title)
		}
	}
}

// T-0019 余项: with no project (hence no git service) every stash
// command is a quiet no-op, never a panic.
func TestBatch20StashCommandsNoProject(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	for _, id := range []string{"git.stash", "git.stashApply", "git.stashPop", "git.stashDrop"} {
		if !a.runCommandByID(id) {
			t.Fatalf("runCommandByID(%s) = false, want registered", id)
		}
	}
	a.gitStash()
	a.gitStashPick(a.gitStashApply)
}

// T-0019 余项: the stash picker carries ref+message rows and the
// chosen entry reaches the picked action exactly once.
func TestBatch20StashPickerChoosesEntry(t *testing.T) {
	a, tt, _ := openBatch20App(t, map[string]string{"a.go": "package a\n"})
	entries := []gitsvc.StashEntry{
		{Ref: "stash@{0}", Index: 0, Message: "WIP on main: abc init"},
		{Ref: "stash@{1}", Index: 1, Message: "On feature: custom"},
	}
	var got *gitsvc.StashEntry
	a.openStashPicker(entries, func(e gitsvc.StashEntry) { got = &e })
	tt.Advance(100 * time.Millisecond)
	if !a.pickerOpen.Peek() || a.pickerMode.Peek() != "stash" {
		t.Fatalf("picker = open=%v mode=%q, want stash picker", a.pickerOpen.Peek(), a.pickerMode.Peek())
	}
	items := a.pickerItems.Get()
	if len(items) != 2 || items[0].ID != "stash@{0}" {
		t.Fatalf("stash rows = %+v, want 2 rows keyed by ref", items)
	}
	a.choosePick(items[1])
	if got == nil || got.Ref != "stash@{1}" || got.Message != "On feature: custom" {
		t.Fatalf("picked entry = %+v, want stash@{1}", got)
	}
	if a.pickerOpen.Peek() {
		t.Fatal("picker still open after choosing a stash entry")
	}
	if a.stashPick != nil {
		t.Fatal("stashPick callback not cleared after choosing")
	}
}
