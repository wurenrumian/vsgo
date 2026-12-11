package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/transport"
)

func TestSessionLayoutNestedRoundTrip(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	for _, rel := range []string{"main.go", "note.md", "src/sub/deep.go", "main.go"} {
		a.openRel(rel, nil, false)
	}
	a.splitEditorDown() // bottom = deep.go
	tt.Advance(100 * time.Millisecond)
	a.openRel("note.md", nil, false) // move note.md into the focused bottom group
	a.splitEditorRight()             // third (empty) group right of the bottom
	tt.Advance(100 * time.Millisecond)
	if got := a.groupCount(); got != 3 {
		t.Fatalf("group count = %d, want 3", got)
	}
	a.saveSessionSoon()

	ses, ok := a.settings.Sessions[a.projectKey]
	if !ok || ses.Layout == nil {
		t.Fatal("nested layout not saved")
	}
	l := ses.Layout
	if l.Axis != splitAxisColumn || l.Second == nil || l.Second.Axis != splitAxisRow {
		t.Fatalf("saved tree = %+v, want column[root, row[bottom, right]]", l)
	}

	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a2 := New()
	closeAppOnCleanup(t, a2)
	a2.settings.Sessions = a.settings.Sessions
	a2.OpenProjectSoon(lt)
	tt2 := ui.NewTester(a2.View, 1200, 800)
	tt2.Advance(300 * time.Millisecond)
	if got := a2.groupCount(); got != 3 {
		t.Fatalf("restored groups = %d, want 3", got)
	}
	if a2.layout.Axis != splitAxisColumn || a2.layout.Second == nil || a2.layout.Second.Axis != splitAxisRow {
		t.Fatalf("restored tree = %+v", a2.layout)
	}
	if got := a2.groupAt(1).activeRel(); got != "note.md" {
		t.Fatalf("bottom group active = %q, want note.md", got)
	}
	if got := a2.focusedGroupPeek().ID; got != a2.groupAt(2).ID {
		t.Fatalf("focused group = %d, want the restored empty right group %d", got, a2.groupAt(2).ID)
	}
	if len(a2.layout.Second.Second.Group.Tabs) != 0 {
		t.Fatalf("empty group restored tabs: %+v", a2.layout.Second.Second.Group.Tabs)
	}
}

func TestSessionLayoutLegacyFieldsStillRead(t *testing.T) {
	dir := writeViewsFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.settings.Sessions = map[string]Session{
		localSessionKey(dir): {
			OpenFiles:   []string{"main.go", "note.md"},
			Active:      "main.go",
			SplitOpen:   true,
			SplitSecond: "note.md",
			SplitRatio:  0.4,
		},
	}
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(300 * time.Millisecond)
	if got := a.groupCount(); got != 2 {
		t.Fatalf("legacy session groups = %d, want 2", got)
	}
	if a.layout.Axis != splitAxisRow || a.splitPct.Peek() < 39 || a.splitPct.Peek() > 41 {
		t.Fatalf("legacy split axis/ratio = %q/%v", a.layout.Axis, a.splitPct.Peek())
	}
	if got := a.groupAt(1).activeRel(); got != "note.md" {
		t.Fatalf("legacy right group = %q, want note.md", got)
	}
}
