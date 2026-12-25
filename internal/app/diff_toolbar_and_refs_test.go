package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/locales"
	"vsgo/internal/lsp"
	"vsgo/internal/transport"
)

func TestDiffToolbarAndStepHunk(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package main\n\nfunc main() {\n\tprintln(\"hi\")\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := New()
	defer a.disposeForClose()
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a.openProject(lt)
	tt := ui.NewTester(a.View, 1200, 800)

	g := a.focusedGroupPeek()
	tab := diffGroupTab("a.go")
	oldBuf := editor.NewBuffer("package main\n\nfunc main() {\n\tprintln(\"old\")\n}\n")
	newBuf := editor.NewBuffer("package main\n\nfunc main() {\n\tprintln(\"new\")\n\tprintln(\"more\")\n}\n")
	ds := &editor.DiffState{Old: oldBuf, New: newBuf, ScrollPastEnd: true}
	a.openTabInGroup(g, tab)
	g.Diffs[tab.ID] = ds
	a.activateTabInGroup(g, tab.ID)
	tt.Frame()

	// Toggle Split <-> Unified.
	if ds.Layout != editor.DiffSplit {
		t.Fatalf("initial layout = %v, want DiffSplit", ds.Layout)
	}
	a.toggleActiveDiffLayout()
	if ds.Layout != editor.DiffUnified {
		t.Fatalf("after toggle layout = %v, want DiffUnified", ds.Layout)
	}
	tt.Frame()

	// Toggle IgnoreWhitespace from the diff toolbar.
	if err := tt.Click(locales.DiffIgnoreWhitespace()); err != nil {
		t.Fatalf("click ignore whitespace: %v", err)
	}
	tt.Frame()
	if !ds.IgnoreWhitespace {
		t.Fatal("IgnoreWhitespace not enabled by toolbar click")
	}
	if err := tt.Click(locales.DiffIgnoreWhitespace()); err != nil {
		t.Fatalf("click ignore whitespace again: %v", err)
	}
	tt.Frame()
	if ds.IgnoreWhitespace {
		t.Fatal("IgnoreWhitespace not disabled by second toolbar click")
	}

	// Step hunk forward and backward.
	a.stepDiffHunk(g, tab.ID, ds, 1)
	if got := g.DiffHunkIdx[tab.ID]; got != 0 {
		t.Fatalf("DiffHunkIdx = %d, want 0", got)
	}
	tt.Frame()
	if len(tt.Untracked()) > 0 {
		t.Fatalf("untracked signal reads: %v", tt.Untracked())
	}
}

func TestReferencesPanelShowsSnippetsAndStaysOpenOnJump(t *testing.T) {
	dir := t.TempDir()
	src := "package main\n\nfunc hello() {}\nfunc main() { hello() }\n"
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	a := New()
	defer a.disposeForClose()
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a.openProject(lt)
	tt := ui.NewTester(a.View, 1200, 800)

	d := a.openRel("main.go", nil, true)
	uri := d.URI()
	locs := []lsp.Location{
		{URI: uri, Line: 2, Character: 5},
		{URI: uri, Line: 3, Character: 14},
	}
	a.openReferencesPanel(locs, "References")
	tt.Frame()

	if !a.showRefs.Peek() || a.activeBottomTabPeek() != "references" {
		t.Fatalf("references panel not active: show=%v tab=%q", a.showRefs.Peek(), a.activeBottomTabPeek())
	}
	items := a.refsItems.Peek()
	if len(items) != 2 || !strings.Contains(items[0].Snippet, "func hello()") {
		t.Fatalf("unexpected ref items: %+v", items)
	}
	// Clicking a reference jumps without closing the panel.
	a.jumpToLocation(items[1].Loc)
	if !a.showRefs.Peek() {
		t.Fatal("references panel closed unexpectedly on jump")
	}
}

func TestNavigationHistoryRecordsTabSwitchesAndDedups(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.go"), []byte("package b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := New()
	defer a.disposeForClose()
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a.openProject(lt)

	a.openRel("a.go", nil, true)
	a.openRel("b.go", nil, true)
	g := a.focusedGroupPeek()
	ta, _ := g.fileTab("a.go")
	tb, _ := g.fileTab("b.go")

	a.activateTabInGroup(g, ta.ID)
	a.activateTabInGroup(g, tb.ID)
	a.jumpBy(-1)
	if got := a.activeRel.Peek(); got != "a.go" {
		t.Fatalf("jumpBy(-1) = %q, want a.go", got)
	}
	a.jumpBy(1)
	if got := a.activeRel.Peek(); got != "b.go" {
		t.Fatalf("jumpBy(+1) = %q, want b.go", got)
	}
}
