package app

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func firstDefaultShortcut(t *testing.T, cmd editor.Command) (ui.Modifiers, ui.Key) {
	t.Helper()
	for _, b := range editor.DefaultBindings() {
		if b.Command == cmd && b.ThenKey == 0 {
			return b.Mods, b.Key
		}
	}
	t.Fatalf("no default single-stroke binding for command %v", cmd)
	return 0, 0
}

func TestFindBarToggleShortcuts(t *testing.T) {
	a, tt := openTreeApp(t)
	a.openRel("src/sub/deep.go", nil, false)
	tt.Advance(200 * time.Millisecond)

	doc, ok := a.bufs.Get("src/sub/deep.go")
	if !ok || doc.State == nil {
		t.Fatal("doc not open")
	}
	st := doc.State
	a.editorEl.Focus()
	tt.Advance(50 * time.Millisecond)

	findMods, findKey := firstDefaultShortcut(t, editor.Find)
	replMods, replKey := firstDefaultShortcut(t, editor.FindReplace)

	// Ctrl+F opens Find; a second Ctrl+F closes it while focus is in the Find bar.
	tt.Key(findMods, findKey)
	tt.Advance(80 * time.Millisecond)
	if !a.editorTopBarOpen(st) {
		t.Fatal("first Find shortcut did not open Find bar")
	}
	if _, ok := tt.Find("Replace all"); ok {
		t.Fatal("Find-only bar unexpectedly showed Replace all")
	}

	tt.Key(findMods, findKey)
	tt.Advance(80 * time.Millisecond)
	if a.editorTopBarOpen(st) {
		t.Fatal("second Find shortcut did not close Find bar")
	}

	// Reopen Find, click back into editor text, then press Ctrl+F to close.
	tt.Key(findMods, findKey)
	tt.Advance(80 * time.Millisecond)
	if !a.editorTopBarOpen(st) {
		t.Fatal("Find shortcut did not reopen Find bar")
	}
	eb := a.editorEl.Bounds()
	tt.ClickAt(ui.Point{X: eb.X + 90, Y: eb.Y + eb.H - 40})
	tt.Advance(50 * time.Millisecond)
	tt.Key(findMods, findKey)
	tt.Advance(80 * time.Millisecond)
	if a.editorTopBarOpen(st) {
		t.Fatal("Find shortcut with editor focused did not close open Find bar")
	}

	// Ctrl+H opens Replace; a second Ctrl+H closes it.
	tt.Key(replMods, replKey)
	tt.Advance(80 * time.Millisecond)
	if !a.editorTopBarOpen(st) {
		t.Fatal("first Replace shortcut did not open Replace bar")
	}
	if _, ok := tt.Find("Replace all"); !ok {
		t.Fatalf("Replace shortcut did not show Replace all; texts=%q", tt.Texts())
	}

	tt.Key(replMods, replKey)
	tt.Advance(80 * time.Millisecond)
	if a.editorTopBarOpen(st) {
		t.Fatal("second Replace shortcut did not close Replace bar")
	}

	// Ctrl+F -> Ctrl+H expands Replace -> Ctrl+H closes it.
	tt.Key(findMods, findKey)
	tt.Advance(80 * time.Millisecond)
	tt.Key(replMods, replKey)
	tt.Advance(80 * time.Millisecond)
	if _, ok := tt.Find("Replace all"); !ok {
		t.Fatalf("Replace shortcut from Find bar did not expand Replace row; texts=%q", tt.Texts())
	}
	tt.Key(replMods, replKey)
	tt.Advance(80 * time.Millisecond)
	if a.editorTopBarOpen(st) {
		t.Fatal("Replace shortcut while Replace row expanded did not close bar")
	}
}

func TestFindBarHoverCursors(t *testing.T) {
	a, tt := openTreeApp(t)
	a.openRel("src/sub/deep.go", nil, false)
	tt.Advance(200 * time.Millisecond)

	doc, ok := a.bufs.Get("src/sub/deep.go")
	if !ok || doc.State == nil {
		t.Fatal("doc not open")
	}
	doc.State.Run(editor.Find)
	tt.Advance(100 * time.Millisecond)
	tt.Type("package")
	tt.Advance(100 * time.Millisecond)

	// Hovering buttons on the Find bar shows Pointer, never the editor's Text cursor.
	for _, label := range []string{"Close", "Match case", "Next match"} {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("find bar control %q not found; texts=%q", label, tt.Texts())
		}
		tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
		if got := tt.Cursor(); got != s.CursorPointer {
			t.Errorf("over find bar %q: cursor = %v, want Pointer", label, got)
		}
	}

	// Hovering the match status text shows Default arrow, not Text I-beam.
	statusRect, ok := tt.Find("1 of 1")
	if !ok {
		t.Fatalf("find bar status not found; texts=%q", tt.Texts())
	}
	tt.MoveTo(ui.Point{X: statusRect.X + statusRect.W/2, Y: statusRect.Y + statusRect.H/2})
	if got := tt.Cursor(); got != s.CursorDefault {
		t.Errorf("over find bar status: cursor = %v, want Default", got)
	}

	// Hovering the query input (just left of the Match case toggle) shows Text I-beam.
	aaRect, ok := tt.Find("Match case")
	if !ok {
		t.Fatal("Match case button not found")
	}
	tt.MoveTo(ui.Point{X: aaRect.X - 40, Y: aaRect.Y + aaRect.H/2})
	if got := tt.Cursor(); got != s.CursorText {
		t.Errorf("over find query input: cursor = %v, want Text", got)
	}

	// Moving back onto code below the Find bar restores the editor's Text cursor.
	eb := a.editorEl.Bounds()
	tt.MoveTo(ui.Point{X: eb.X + 90, Y: eb.Y + eb.H - 40})
	if got := tt.Cursor(); got != s.CursorText {
		t.Errorf("back over editor text: cursor = %v, want Text", got)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked signal reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("static effects: %v", se)
	}
}
