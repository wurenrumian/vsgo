package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/transport"
)

// T-0019: the HEAD diff view offers a per-change Revert action that
// restores that change's HEAD lines in the live editor buffer. The
// button is the viewer's floating hunk action, so this drives it
// through hover and a real click.
func TestDiffHunkActionRevertsInEditor(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\ntwo\nthree\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	blameGit(t, dir, "Alice", "2024-01-02T03:04:05Z", "init", "-q", "-b", "main")
	blameGit(t, dir, "Alice", "2024-01-02T03:04:05Z", "config", "core.autocrlf", "false")
	blameGit(t, dir, "Alice", "2024-01-02T03:04:05Z", "add", ".")
	blameGit(t, dir, "Alice", "2024-01-02T03:04:05Z", "commit", "-qm", "one")

	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.openProject(lt)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)

	d := a.openRel("a.txt", nil, false)
	if d == nil {
		t.Fatal("openRel a.txt nil")
	}
	d.Buffer.Edit(editor.Edit{Start: 4, End: 7, Text: "TWO"})
	g := a.focusedGroupPeek()
	if g == nil {
		t.Fatal("no focused group")
	}
	a.openDiff("a.txt")
	tab := diffGroupTab("a.txt")
	if !pollUntil(tt, func() bool { return g.Diffs[tab.ID] != nil }) {
		t.Fatalf("diff state never built: tabs=%+v loading=%v diffs=%d active=%q",
			g.Tabs, g.Loading, len(g.Diffs), g.Active.Peek())
	}
	ds := g.Diffs[tab.ID]
	if !ds.Editable || !ds.HunkActions || ds.RenderHunkActions == nil {
		t.Fatalf("diff options = editable %v hunkActions %v render %v, want all set",
			ds.Editable, ds.HunkActions, ds.RenderHunkActions != nil)
	}

	// The diff paints its lines, so find the changed line by sweeping
	// the new side: the action bar appears once the pointer is on it.
	r, ok := tt.Find("New text")
	if !ok {
		t.Fatalf("new-side header not found; texts %q", tt.Texts())
	}
	found := false
	for dy := 0; dy < 160 && !found; dy += 8 {
		tt.MoveTo(ui.Point{X: r.X + 100, Y: r.Y + float32(dy)})
		_, found = tt.Find("Revert Change")
	}
	if !found {
		t.Fatalf("hunk action never appeared over the new side (header %+v, texts %q)", r, tt.Texts())
	}
	if err := tt.Click("Revert Change"); err != nil {
		t.Fatalf("click Revert Change: %v (texts %q)", err, tt.Texts())
	}
	tt.Advance(100 * time.Millisecond)
	if got := d.Buffer.String(); got != "one\ntwo\nthree\n" {
		t.Fatalf("buffer after revert = %q, want HEAD text", got)
	}
	if d.Buffer.Modified() {
		t.Fatal("buffer still dirty after reverting the only change")
	}
}
