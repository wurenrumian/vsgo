package app

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Cursors follow the component under the pointer (user report: the
// editor's I-beam stuck over everything after leaving the editor):
// text in the editor, pointer on clickable rows/tabs, arrow on
// passive chrome (breadcrumbs, status bar).
func TestCursorByComponent(t *testing.T) {
	a, tt := openTreeApp(t)
	a.openRel("src/sub/deep.go", nil, false)
	tt.Advance(200 * time.Millisecond)

	eb := a.editorEl.Bounds()
	if eb.H == 0 {
		t.Fatalf("editor bounds empty: %+v", eb)
	}
	// First code line area (past the gutter).
	tt.MoveTo(ui.Point{X: eb.X + 90, Y: eb.Y + 10})
	if got := tt.Cursor(); got != s.CursorText {
		t.Errorf("over editor text: cursor = %v, want Text", got)
	}
	// Clickable: tab label or tree row (whichever Find matches first).
	if r, ok := tt.Find("deep.go"); ok {
		tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
		if got := tt.Cursor(); got != s.CursorPointer {
			t.Errorf("over clickable %q: cursor = %v, want Pointer", "deep.go", got)
		}
	} else {
		t.Fatal("deep.go element not found")
	}
	// Breadcrumb strip (passive, directly above the editor).
	tt.MoveTo(ui.Point{X: eb.X + 40, Y: eb.Y - 12})
	if got := tt.Cursor(); got != s.CursorDefault {
		t.Errorf("over breadcrumbs: cursor = %v, want Default", got)
	}
	// Status bar (passive text area, bottom card).
	tt.MoveTo(ui.Point{X: 600, Y: 780})
	if got := tt.Cursor(); got != s.CursorDefault {
		t.Errorf("over status bar: cursor = %v, want Default", got)
	}
}
