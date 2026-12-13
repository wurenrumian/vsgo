package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/transport"
)

func narrowRect(t *testing.T, tt *ui.Tester, text string) ui.Rect {
	t.Helper()
	r, ok := tt.Find(text)
	if !ok {
		t.Fatalf("%q not found; texts=%q", text, tt.Texts())
	}
	return r
}

func assertWithinRight(t *testing.T, what string, r ui.Rect, maxRight float32) {
	t.Helper()
	if r.X < 0 || r.X+r.W > maxRight+1 {
		t.Errorf("%s rect X=%.0f W=%.0f right=%.0f exceeds %.0f", what, r.X, r.W, r.X+r.W, maxRight)
	}
}

// At 720px the settings panel drops the west rail: category chips sit
// above the rows (single column) and every control stays inside the
// window, including after a further resize to 640px while open.
func TestSettingsPanelNarrow720(t *testing.T) {
	a, tt, p := openSettingsApp(t)
	tt.Resize(720, 800)
	tt.Advance(150 * time.Millisecond)
	tt.Key(ui.Cmd, ui.KeyComma)
	tt.Advance(200 * time.Millisecond)
	if !a.settingsOpen.Peek() {
		t.Fatal("Ctrl+, did not open the settings panel at 720px")
	}
	for _, c := range []string{"Appearance category", "Fonts category", "Editor category", "Git category", "Window category", "General category"} {
		assertWithinRight(t, c, narrowRect(t, tt, c), 720)
	}
	if err := tt.Click("Editor category"); err != nil {
		t.Fatalf("click Editor category chip: %v", err)
	}
	tt.Advance(100 * time.Millisecond)
	cat := narrowRect(t, tt, "Editor category")
	wrap := narrowRect(t, tt, "Word Wrap")
	if cat.Y+cat.H > wrap.Y+1 {
		t.Errorf("720px panel is not single-column: Editor chip bottom=%.0f, Word Wrap top=%.0f", cat.Y+cat.H, wrap.Y)
	}
	assertWithinRight(t, "Word Wrap", wrap, 720)
	assertWithinRight(t, "Word Wrap toggle", narrowRect(t, tt, "Word Wrap toggle"), 720)
	if err := tt.Click("Word Wrap toggle"); err != nil {
		t.Fatalf("click word wrap switch at 720px: %v", err)
	}
	if !pollUntil(tt, func() bool {
		got := loadSettings(p).EditorSoftWrap
		return got != nil && *got
	}) {
		t.Fatalf("720px narrow panel did not persist word wrap; file=%+v", loadSettings(p).EditorSoftWrap)
	}

	tt.Resize(640, 800)
	tt.Advance(200 * time.Millisecond)
	assertWithinRight(t, "Word Wrap toggle@640", narrowRect(t, tt, "Word Wrap toggle"), 640)
	if err := tt.Click("Window category"); err != nil {
		t.Fatalf("click Window category chip at 640px: %v", err)
	}
	tt.Advance(100 * time.Millisecond)
	assertWithinRight(t, "Window: Zoom@640", narrowRect(t, tt, "Window: Zoom"), 640)
}

// At 1000px the desktop rail layout is unchanged: the category rail
// stays west of the row content.
func TestSettingsPanelWide1000RailLayout(t *testing.T) {
	_, tt, _ := openSettingsApp(t)
	tt.Resize(1000, 800)
	tt.Advance(150 * time.Millisecond)
	tt.Key(ui.Cmd, ui.KeyComma)
	tt.Advance(200 * time.Millisecond)
	if err := tt.Click("Editor category"); err != nil {
		t.Fatalf("click Editor category: %v", err)
	}
	tt.Advance(100 * time.Millisecond)
	rail := narrowRect(t, tt, "Editor category")
	wrap := narrowRect(t, tt, "Word Wrap")
	if rail.X+rail.W > wrap.X {
		t.Errorf("1000px layout changed: rail right=%.0f not west of Word Wrap X=%.0f", rail.X+rail.W, wrap.X)
	}
	assertWithinRight(t, "Word Wrap toggle@1000", narrowRect(t, tt, "Word Wrap toggle"), 1000)
}

// At 720px the search sidebar stacks the include/exclude inputs
// (full sidebar width each) instead of squeezing them side by side;
// query toggles and Replace All stay inside the sidebar and clickable.
func TestSearchViewNarrow720(t *testing.T) {
	a, tt := openTreeApp(t)
	tt.Resize(720, 800)
	tt.Advance(150 * time.Millisecond)
	a.setSidebarVisible(true)
	a.setActivity("search")
	tt.Advance(200 * time.Millisecond)
	head := narrowRect(t, tt, "SEARCH")
	sideRight := head.X + head.W
	inc := narrowRect(t, tt, "files to include")
	exc := narrowRect(t, tt, "files to exclude")
	if exc.Y < inc.Y+inc.H-1 {
		t.Errorf("720px include/exclude not stacked: include Y=%.0f H=%.0f, exclude Y=%.0f", inc.Y, inc.H, exc.Y)
	}
	assertWithinRight(t, "files to include", inc, sideRight)
	assertWithinRight(t, "files to exclude", exc, sideRight)
	assertWithinRight(t, "Replace…", narrowRect(t, tt, "Replace…"), sideRight)
	assertWithinRight(t, "Replace All", narrowRect(t, tt, "Replace All"), sideRight)
	assertWithinRight(t, "Aa", narrowRect(t, tt, "Aa"), sideRight)

	if err := tt.Click("Aa"); err != nil {
		t.Fatalf("click Aa toggle at 720px: %v", err)
	}
	tt.Advance(50 * time.Millisecond)
	if !a.search.matchCase.Peek() {
		t.Error("Aa toggle click at 720px did not flip matchCase")
	}
	if err := tt.Click("Replace All"); err != nil {
		t.Fatalf("click Replace All at 720px: %v", err)
	}
	tt.Advance(50 * time.Millisecond)
}

// At 1000px include/exclude stay side by side in one row.
func TestSearchViewWide1000SideBySide(t *testing.T) {
	a, tt := openTreeApp(t)
	tt.Resize(1000, 800)
	tt.Advance(150 * time.Millisecond)
	a.setSidebarVisible(true)
	a.setActivity("search")
	tt.Advance(200 * time.Millisecond)
	inc := narrowRect(t, tt, "files to include")
	exc := narrowRect(t, tt, "files to exclude")
	if exc.Y < inc.Y-1 || exc.Y > inc.Y+1 {
		t.Errorf("1000px include/exclude should share a row: include Y=%.0f, exclude Y=%.0f", inc.Y, exc.Y)
	}
}

// At 720px a long SCM filename must not push the per-row Stage/Discard
// buttons out of the sidebar; the Stage button stays clickable.
func TestGitViewNarrow720RowActionsInSidebar(t *testing.T) {
	dir := writeGitFixture(t)
	long := "a-very-long-file-name-for-narrow-window-overflow.go"
	if err := os.WriteFile(filepath.Join(dir, long), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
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
	tt.Resize(720, 800)
	tt.Advance(150 * time.Millisecond)
	a.setSidebarVisible(true)
	a.setActivity("git")
	if !pollUntil(tt, func() bool { return tt.HasText(long) }) {
		t.Fatalf("long SCM row never rendered; texts=%q", tt.Texts())
	}
	// The sidebar's own right edge: the SCM title row no longer spans
	// the full width (the refresh button shares it), so the title text
	// rect would understate the sidebar.
	side := narrowRect(t, tt, "Sidebar")
	sideRight := side.X + side.W
	for _, label := range []string{"Stage " + long, "Discard " + long} {
		assertWithinRight(t, label, narrowRect(t, tt, label), sideRight)
	}
	if err := tt.Click("Stage " + long); err != nil {
		t.Fatalf("click Stage for long row at 720px: %v", err)
	}
	if !pollUntil(tt, func() bool {
		st := a.fileStatus(long).Staged
		return st != 0 && st != ' ' && st != '.'
	}) {
		t.Fatalf("Stage click at 720px did not stage %q (staged=%q)", long, a.fileStatus(long).Staged)
	}
}
