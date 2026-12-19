package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/locales"
	"vsgo/internal/transport"
)

func openSearchFoldApp(t *testing.T) (*App, *ui.Tester) {
	t.Helper()
	t.Setenv("VSGO_SETTINGS", filepath.Join(t.TempDir(), "settings.json"))
	dir := t.TempDir()
	files := map[string]string{
		"alpha.go": "package p\nfunc firstAlpha() {}\nfunc secondAlpha() {}\n",
		"beta.go":  "package p\nfunc firstBeta() {}\nfunc secondBeta() {}\n",
	}
	for rel, body := range files {
		if err := os.WriteFile(filepath.Join(dir, rel), []byte(body), 0o644); err != nil {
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
	tt.Advance(150 * time.Millisecond)
	a.revealActivity("search")
	tt.Advance(150 * time.Millisecond)
	a.search.results.Set([]searchHit{
		{ID: "a:2:5", Rel: "alpha.go", Line: 2, Text: "func firstAlpha() {}", Col: 5, Len: 10},
		{ID: "a:3:5", Rel: "alpha.go", Line: 3, Text: "func secondAlpha() {}", Col: 5, Len: 11},
		{ID: "b:2:5", Rel: "beta.go", Line: 2, Text: "func firstBeta() {}", Col: 5, Len: 9},
		{ID: "b:3:5", Rel: "beta.go", Line: 3, Text: "func secondBeta() {}", Col: 5, Len: 10},
	})
	a.search.ran.Set(true)
	a.search.foldVer.Update(func(v int) int { return v + 1 })
	tt.Advance(150 * time.Millisecond)
	return a, tt
}

func TestSearchCollapseExpandAllButton(t *testing.T) {
	a, tt := openSearchFoldApp(t)
	if a.allSearchFilesCollapsed() {
		t.Fatal("groups should start expanded")
	}
	if err := tt.Click(locales.SearchCollapseAll()); err != nil {
		t.Fatalf("click collapse all: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	if !a.allSearchFilesCollapsed() {
		t.Fatal("expected all groups collapsed after clicking Collapse All")
	}
	if len(a.search.rowsMemo.Peek()) != 2 {
		t.Fatalf("rows = %d, want 2 headers only", len(a.search.rowsMemo.Peek()))
	}
	if err := tt.Click(locales.SearchExpandAll()); err != nil {
		t.Fatalf("click expand all: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	if a.allSearchFilesCollapsed() {
		t.Fatal("expected all groups expanded after clicking Expand All")
	}
	if len(a.search.rowsMemo.Peek()) != 6 {
		t.Fatalf("rows = %d, want 6 (2 headers + 4 hits)", len(a.search.rowsMemo.Peek()))
	}
}

func TestSearchHeaderSingleClickJumpsAndExpands(t *testing.T) {
	a, tt := openSearchFoldApp(t)
	a.search.collapsed["alpha.go"] = true
	a.search.foldVer.Update(func(v int) int { return v + 1 })
	tt.Advance(100 * time.Millisecond)

	a.activateSearchRow(searchRow{ID: "h:alpha.go", Rel: "alpha.go", Header: true})
	tt.Advance(250 * time.Millisecond)
	if a.search.collapsed["alpha.go"] {
		t.Fatal("collapsed group should expand on header activation")
	}
	if got := a.search.sel.Peek(); got != "a:2:5" {
		t.Fatalf("selected hit = %q, want a:2:5", got)
	}
	d := a.activeDoc()
	if d == nil || d.Rel != "alpha.go" {
		t.Fatalf("active doc = %v, want alpha.go", d)
	}
	if st := a.focusedEditorStateFor(d); st == nil || st.CursorPos().Line != 1 {
		t.Fatalf("cursor line = %v, want 1 (line 2)", st)
	}
}

func TestSearchHeaderDoubleClickFoldsWithoutJumping(t *testing.T) {
	a, tt := openSearchFoldApp(t)
	oldDelay := searchHeaderDblClickDelay
	searchHeaderDblClickDelay = 120 * time.Millisecond
	t.Cleanup(func() { searchHeaderDblClickDelay = oldDelay })

	r, ok := tt.Find("alpha.go")
	if !ok {
		t.Fatalf("alpha.go header not found; texts=%v", tt.Texts())
	}
	pt := ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
	tt.ClickCount(pt, 1)
	tt.Advance(30 * time.Millisecond)
	tt.ClickCount(pt, 2)
	tt.Advance(250 * time.Millisecond)
	if !a.search.collapsed["alpha.go"] {
		t.Fatalf("double-clicking header did not collapse alpha.go (r=%+v sel=%q press=%q suppress=%q)",
			r, a.search.sel.Peek(), a.search.headerClick.pressRel, a.search.headerClick.suppressRel)
	}
	if d := a.activeDoc(); d != nil && d.Rel == "alpha.go" {
		t.Fatal("double-clicking header unexpectedly opened alpha.go")
	}
}

func TestSearchHeaderChevronTogglesFoldWithoutJumping(t *testing.T) {
	a, tt := openSearchFoldApp(t)
	if err := tt.Click("Collapse alpha.go"); err != nil {
		t.Fatalf("click chevron: %v", err)
	}
	tt.Advance(280 * time.Millisecond)
	if !a.search.collapsed["alpha.go"] {
		t.Fatal("clicking chevron did not collapse alpha.go")
	}
	if d := a.activeDoc(); d != nil && d.Rel == "alpha.go" {
		t.Fatal("clicking chevron unexpectedly opened alpha.go")
	}
	if err := tt.Click("Expand alpha.go"); err != nil {
		t.Fatalf("click expand chevron: %v", err)
	}
	tt.Advance(100 * time.Millisecond)
	if a.search.collapsed["alpha.go"] {
		t.Fatal("clicking chevron did not re-expand alpha.go")
	}
}
