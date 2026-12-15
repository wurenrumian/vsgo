package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func treeFolderExpanded(a *App, rel string) bool {
	return a.treeOpen != nil && a.treeOpen.Has(rel)
}

func doublePressAt(t *testing.T, tt *ui.Tester, p ui.Point, afterFirstRelease, afterSecondPress func()) {
	t.Helper()
	tt.PressButton(p, 0, 1)
	tt.ReleaseButton(p, 0)
	if afterFirstRelease != nil {
		afterFirstRelease()
	}
	tt.PressButton(p, 0, 2)
	if afterSecondPress != nil {
		afterSecondPress()
	}
	tt.ReleaseButton(p, 0)
	tt.Advance(80 * time.Millisecond)
}

func TestTreeFolderClicksToggleOnceEach(t *testing.T) {
	a, tt := openTreeApp(t)
	if err := tt.Click("src"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(80 * time.Millisecond)
	if !treeFolderExpanded(a, "src") || !tt.HasExactText("top.go") {
		t.Fatalf("first click should expand src; open=%v texts=%q", a.treeOpen.PeekKeys(), tt.Texts())
	}
	tt.Click("src")
	tt.Advance(80 * time.Millisecond)
	if treeFolderExpanded(a, "src") {
		t.Fatalf("second click should collapse src; open=%v", a.treeOpen.PeekKeys())
	}
}

// A double click is two clicks, so it opens and closes once each and ends
// where it started; the second press must not toggle a third time.
func TestTreeFolderDoubleClickTogglesTwice(t *testing.T) {
	a, tt := openTreeApp(t)
	rect, ok := tt.Find("src")
	if !ok {
		t.Fatalf("src row not found; texts=%q", tt.Texts())
	}
	p := ui.Point{X: rect.X + rect.W/2, Y: rect.Y + rect.H/2}
	doublePressAt(t, tt, p,
		func() {
			if !treeFolderExpanded(a, "src") {
				t.Fatal("first click should have expanded src")
			}
		},
		func() {
			if !treeFolderExpanded(a, "src") {
				t.Fatal("the second press must not toggle on top of the click")
			}
		})
	if treeFolderExpanded(a, "src") {
		t.Fatalf("double click should toggle twice and end collapsed; open=%v", a.treeOpen.PeekKeys())
	}
}

func srcArrowPoint(t *testing.T, a *App) ui.Point {
	t.Helper()
	el, ok := a.treeRowEls["src"]
	if !ok {
		t.Fatal("src row element not cached")
	}
	b := el.Bounds()
	if b.W == 0 || b.H == 0 {
		t.Fatalf("src row bounds empty: %+v", b)
	}
	// Depth 0: prefix left padding 2 plus half the 16px arrow.
	return ui.Point{X: b.X + 10, Y: b.Y + b.H/2}
}

func TestTreeFolderArrowSingleClickToggles(t *testing.T) {
	a, tt := openTreeApp(t)
	p := srcArrowPoint(t, a)
	tt.PressButton(p, 0, 1)
	tt.ReleaseButton(p, 0)
	tt.Advance(80 * time.Millisecond)
	if !treeFolderExpanded(a, "src") {
		t.Fatalf("arrow click should expand src; open=%v texts=%q", a.treeOpen.PeekKeys(), tt.Texts())
	}
	if got := a.treeSel.Peek(); got == "src" {
		t.Fatalf("arrow point hit the row, not the arrow (row selected src)")
	}
	tt.Advance(120 * time.Millisecond)
	p = srcArrowPoint(t, a)
	tt.PressButton(p, 0, 1)
	tt.ReleaseButton(p, 0)
	tt.Advance(80 * time.Millisecond)
	if treeFolderExpanded(a, "src") {
		t.Fatal("second arrow click should collapse src")
	}
}

func TestTreeFolderArrowDoubleClickTogglesTwice(t *testing.T) {
	a, tt := openTreeApp(t)
	p := srcArrowPoint(t, a)
	doublePressAt(t, tt, p, nil, nil)
	if treeFolderExpanded(a, "src") {
		t.Fatalf("arrow double click should toggle twice and end collapsed; open=%v", a.treeOpen.PeekKeys())
	}
}

func TestTreeFolderEnterToggles(t *testing.T) {
	a, tt := openTreeApp(t)
	if err := tt.Click("src"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(80 * time.Millisecond)
	if !treeFolderExpanded(a, "src") {
		t.Fatalf("click should expand src; open=%v", a.treeOpen.PeekKeys())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Advance(80 * time.Millisecond)
	if treeFolderExpanded(a, "src") {
		t.Fatalf("Enter on a folder should toggle it; open=%v", a.treeOpen.PeekKeys())
	}
}

func TestTreeFolderClickKeepsOpenDocument(t *testing.T) {
	a, tt := openTreeApp(t)
	a.openRel("README.md", nil, false)
	if err := tt.Click("src"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(80 * time.Millisecond)
	if got := a.activeRel.Peek(); got != "README.md" {
		t.Fatalf("folder click changed the open document to %q", got)
	}
}

func TestTreeFileClickSelectsWithoutTogglingFolder(t *testing.T) {
	a, tt := openTreeApp(t)
	if err := tt.Click("src"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(80 * time.Millisecond)
	if err := tt.Click("top.go"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(80 * time.Millisecond)
	if got := a.treeSel.Peek(); got != "src/top.go" {
		t.Fatalf("file click should select top.go, sel=%q", got)
	}
	if !treeFolderExpanded(a, "src") {
		t.Fatal("file click toggled its parent folder")
	}
}

func TestExplorerTreeBadgeTrailingPad(t *testing.T) {
	a, tt := openGitFixture(t)
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		return st != nil && st.Files["untracked.go"].Untracked
	}) {
		t.Fatalf("status not loaded: %+v badge=%q", a.gitState.status.Peek(), a.gitFileBadge("untracked.go"))
	}
	tt.Advance(150 * time.Millisecond)
	badge, ok := tt.Find(a.gitFileBadge("untracked.go"))
	if !ok {
		t.Fatalf("badge %q not found; texts=%q", a.gitFileBadge("untracked.go"), tt.Texts())
	}
	el, ok := a.treeRowEls["untracked.go"]
	if !ok {
		t.Fatal("untracked.go tree row not mounted")
	}
	row := el.Bounds()
	gap := (row.X + row.W) - (badge.X + badge.W)
	if gap < 8 || gap > 12 {
		t.Fatalf("badge trailing pad = %.1f, want 8-10 (row=%+v badge=%+v)", gap, row, badge)
	}
}
