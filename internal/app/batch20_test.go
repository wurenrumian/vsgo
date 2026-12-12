package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/gitsvc"
	"vsgo/internal/transport"
)

// openBatch20App opens a temp project holding files (rel -> content)
// the way openTreeApp does for its fixture tree.
func openBatch20App(t *testing.T, files map[string]string) (*App, *ui.Tester, string) {
	t.Helper()
	_ = tempSettingsFile(t)
	dir := tempDirRetry(t)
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
	if a.gitState.stashPick != nil {
		t.Fatal("stashPick callback not cleared after choosing")
	}
}

// T-0040 余三项: the tab commands are registered File commands
// (chords are golden-asserted in commands_b1_test.go).
func TestBatch20TabCommandsRegistered(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	byID := map[string]Command{}
	for _, c := range a.commandList() {
		byID[c.ID] = c
	}
	want := map[string]string{
		"workbench.action.nextEditor":         "Next Editor",
		"workbench.action.previousEditor":     "Previous Editor",
		"workbench.action.reopenClosedEditor": "Reopen Closed Editor",
		"workbench.action.files.saveAs":       "Save As…",
	}
	for id, title := range want {
		c, ok := byID[id]
		if !ok {
			t.Errorf("registry missing %q", id)
			continue
		}
		if c.Title != title || c.Category != "File" || c.Run == nil {
			t.Errorf("%s = %+v, want title=%q File category", id, c, title)
		}
	}
}

// T-0040 余三项: Ctrl+Tab cycling walks the tab-bar order with
// wrap-around; one tab makes both directions a no-op.
func TestBatch20NextPreviousEditor(t *testing.T) {
	a, _, _ := openBatch20App(t, map[string]string{
		"a.go": "package a\n", "b.go": "package b\n", "c.go": "package c\n",
	})
	for _, rel := range []string{"a.go", "b.go", "c.go"} {
		if a.openRel(rel, nil, false) == nil {
			t.Fatalf("openRel(%s) failed", rel)
		}
	}
	a.activateTab("b.go")
	if !a.runCommandByID("workbench.action.nextEditor") {
		t.Fatal("nextEditor command missing")
	}
	if got := a.activeRel.Peek(); got != "c.go" {
		t.Fatalf("next from b.go = %q, want c.go", got)
	}
	if !a.runCommandByID("workbench.action.previousEditor") {
		t.Fatal("previousEditor command missing")
	}
	if got := a.activeRel.Peek(); got != "b.go" {
		t.Fatalf("previous from c.go = %q, want b.go", got)
	}
	a.activateTab("c.go")
	a.runCommandByID("workbench.action.nextEditor")
	if got := a.activeRel.Peek(); got != "a.go" {
		t.Fatalf("next from tail c.go = %q, want wrap to a.go", got)
	}
	// One tab left: both directions no-op.
	a.closeDocNow("b.go")
	a.closeDocNow("c.go")
	a.runCommandByID("workbench.action.nextEditor")
	a.runCommandByID("workbench.action.previousEditor")
	if got := a.activeRel.Peek(); got != "a.go" {
		t.Fatalf("single-tab cycling moved to %q, want a.go", got)
	}
}

// T-0040 余三项: CloseDoc pushes onto the reopen stack; reopen
// pops newest-first, skips vanished files, and an empty stack is
// a silent no-op.
func TestBatch20ReopenClosedEditor(t *testing.T) {
	a, _, _ := openBatch20App(t, map[string]string{
		"a.go": "package a\n", "b.go": "package b\n",
	})
	a.openRel("a.go", nil, false)
	a.openRel("b.go", nil, false)
	a.CloseDoc("a.go")
	a.CloseDoc("b.go")
	if len(a.closedStack) != 2 {
		t.Fatalf("closedStack = %v, want [a.go b.go]", a.closedStack)
	}
	if !a.runCommandByID("workbench.action.reopenClosedEditor") {
		t.Fatal("reopenClosedEditor command missing")
	}
	if got := a.activeRel.Peek(); got != "b.go" {
		t.Fatalf("first reopen = %q, want b.go (newest first)", got)
	}
	a.runCommandByID("workbench.action.reopenClosedEditor")
	if got := a.activeRel.Peek(); got != "a.go" {
		t.Fatalf("second reopen = %q, want a.go", got)
	}
	a.runCommandByID("workbench.action.reopenClosedEditor")
	if got := a.activeRel.Peek(); got != "a.go" {
		t.Fatalf("reopen on empty stack = %q, want unchanged a.go", got)
	}
}

// T-0040 余三项: a closed file deleted from disk is discarded by
// reopen, which lands on the next older entry.
func TestBatch20ReopenSkipsDeletedFile(t *testing.T) {
	a, _, dir := openBatch20App(t, map[string]string{
		"a.go": "package a\n", "b.go": "package b\n",
	})
	a.openRel("a.go", nil, false)
	a.openRel("b.go", nil, false)
	a.CloseDoc("a.go")
	a.CloseDoc("b.go")
	if err := os.Remove(filepath.Join(dir, "b.go")); err != nil {
		t.Fatal(err)
	}
	a.runCommandByID("workbench.action.reopenClosedEditor")
	if got := a.activeRel.Peek(); got != "a.go" {
		t.Fatalf("reopen past deleted b.go = %q, want a.go", got)
	}
	if _, ok := a.bufs.Get("b.go"); ok {
		t.Fatal("deleted b.go was reopened")
	}
}

// T-0040 余三项: switching projects clears the reopen stack, so
// reopen never resurrects the other project's files.
func TestBatch20ReopenStackClearedOnProjectSwitch(t *testing.T) {
	a, tt, _ := openBatch20App(t, map[string]string{"a.go": "package a\n"})
	a.openRel("a.go", nil, false)
	a.CloseDoc("a.go")
	if len(a.closedStack) != 1 {
		t.Fatalf("closedStack = %v, want [a.go]", a.closedStack)
	}
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "other.go"), []byte("package other\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.openProjectLocal(other)
	tt.Advance(200 * time.Millisecond)
	if len(a.closedStack) != 0 {
		t.Fatalf("closedStack after switch = %v, want cleared", a.closedStack)
	}
	a.runCommandByID("workbench.action.reopenClosedEditor")
	if _, ok := a.bufs.Get("a.go"); ok {
		t.Fatal("reopen after switch resurrected the previous project's a.go")
	}
}

// T-0040 余三项: saveAs writes the buffer to the target under the
// doc's coding, redirects the doc, leaves the old path's disk
// content alone, and lands clean.
func TestBatch20SaveAs(t *testing.T) {
	a, _, dir := openBatch20App(t, map[string]string{
		"a.go":      "package a\n",
		"sub/b.go":  "package b\n",
		"other.txt": "other\n",
	})
	d := a.openRel("a.go", nil, false)
	if d == nil {
		t.Fatal("a.go did not open")
	}
	d.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "// edited\n"})

	// Declined overwrite: existing different target, confirm says
	// no — nothing may change.
	confirmLabel := ""
	a.confirmDialog = func(msg, label string) bool { confirmLabel = label; return false }
	target := filepath.Join(dir, "sub", "b.go")
	a.saveAsDialog = func(initial string) (string, bool) {
		if initial != a.proj.T.RelToAbs("a.go") {
			t.Errorf("dialog initial = %q, want a.go abs path", initial)
		}
		return target, true
	}
	a.runCommandByID("workbench.action.files.saveAs")
	if confirmLabel != "Overwrite" {
		t.Fatalf("overwrite confirm label = %q, want Overwrite", confirmLabel)
	}
	if b, _ := os.ReadFile(target); string(b) != "package b\n" {
		t.Fatalf("sub/b.go after declined overwrite = %q, want unchanged", b)
	}
	if got := a.activeRel.Peek(); got != "a.go" {
		t.Fatalf("activeRel after declined overwrite = %q, want a.go", got)
	}

	// Confirmed overwrite: content lands, old path's disk file is
	// untouched, the doc redirects and is clean.
	a.confirmDialog = func(msg, label string) bool { return true }
	a.runCommandByID("workbench.action.files.saveAs")
	if b, _ := os.ReadFile(target); string(b) != "// edited\npackage a\n" {
		t.Fatalf("sub/b.go after saveAs = %q, want edited buffer", b)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.go")); string(b) != "package a\n" {
		t.Fatalf("a.go on disk after saveAs = %q, want untouched original", b)
	}
	if got := a.activeRel.Peek(); got != "sub/b.go" {
		t.Fatalf("activeRel after saveAs = %q, want sub/b.go", got)
	}
	nd, ok := a.bufs.Get("sub/b.go")
	if !ok || nd != d {
		t.Fatalf("redirected doc = %v ok=%v, want the same *Doc re-keyed", nd, ok)
	}
	if d.Buffer.Modified() {
		t.Fatal("buffer still dirty after saveAs")
	}
	if _, ok := a.bufs.Get("a.go"); ok {
		t.Fatal("doc still registered under the old rel a.go")
	}

	// Outside the project: refused, nothing written.
	outside := filepath.Join(dir, "..", "escape-batch20.go")
	a.saveAsDialog = func(string) (string, bool) { return outside, true }
	a.runCommandByID("workbench.action.files.saveAs")
	if _, err := os.Stat(outside); !os.IsNotExist(err) {
		t.Fatalf("outside target exists (err=%v), want refused write", err)
	}
	if got := a.activeRel.Peek(); got != "sub/b.go" {
		t.Fatalf("activeRel after refused saveAs = %q, want sub/b.go", got)
	}
	a.saveAsTo("../escape-batch20.go")
	if _, err := os.Stat(outside); !os.IsNotExist(err) {
		t.Fatalf("relative escape wrote outside (err=%v), want refused", err)
	}
}
