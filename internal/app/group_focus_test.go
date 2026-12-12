package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// T-0105 follow-up: moving the pointer between split panes must not
// steal the group's focus (which restyles the tab bar, moves the caret
// and saves under onFocusChange). Only a press, key or text does.
func TestSplitHoverDoesNotMoveGroupFocus(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("main.go", nil, false)
	a.splitEditorRight()
	tt.Advance(200 * time.Millisecond)

	left, right := a.groupAt(0), a.groupAt(1)
	if got := a.focusedGroupPeek().ID; got != right.ID {
		t.Fatalf("split focused %d, want the new right group %d", got, right.ID)
	}
	if !a.editorEl2.Focused() {
		t.Fatal("right editor not focused after split")
	}

	// Hover the left pane: focus and both editors' focus stay put.
	tt.MoveTo(ui.Point{X: 520, Y: 400})
	tt.Advance(100 * time.Millisecond)
	if got := a.focusedGroupPeek().ID; got != right.ID {
		t.Fatalf("hover moved focus to %d, want right %d", got, right.ID)
	}
	if !a.editorEl2.Focused() {
		t.Fatal("right editor lost focus on hover")
	}
	if a.editorEl.Focused() {
		t.Fatal("left editor gained focus on hover")
	}

	// A press in the left pane is engagement: focus moves there.
	tt.ClickAt(ui.Point{X: 520, Y: 400})
	tt.Advance(100 * time.Millisecond)
	if got := a.focusedGroupPeek().ID; got != left.ID {
		t.Fatalf("click focused %d, want left %d", got, left.ID)
	}
	if !a.editorEl.Focused() {
		t.Fatal("left editor not focused after click")
	}
}

// A press on the inactive pane's scrollbar is engagement too: the pane
// takes the focus even though the editor consumes the press itself.
func TestSplitScrollbarPressFocusesPane(t *testing.T) {
	a, tt, _, _ := openLongFileForScrollTest(t)
	a.splitEditorRight()
	tt.Advance(150 * time.Millisecond)
	left := a.groupAt(0)
	if a.focusedGroupPeek().ID == left.ID {
		t.Fatal("precondition: split should focus the right group")
	}
	r := a.editorEl.Bounds()
	tt.ClickAt(ui.Point{X: r.X + r.W - 5, Y: r.Y + 40})
	tt.Advance(100 * time.Millisecond)
	if got := a.focusedGroupPeek().ID; got != left.ID {
		t.Fatalf("scrollbar press focused %d, want left %d", got, left.ID)
	}
}
