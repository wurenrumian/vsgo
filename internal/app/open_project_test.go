package app

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/transport"
)

// closeAppOnCleanup stops the app's LSP servers before TempDir
// cleanup: a still-running gopls holds the fixture directory on
// Windows and fails RemoveAll ("used by another process").
func closeAppOnCleanup(t *testing.T, a *App) {
	t.Helper()
	t.Cleanup(func() {
		if a.lspCancel != nil {
			a.lspCancel()
		}
		if a.lspm != nil {
			a.lspm.Close()
		}
		if a.saveTimer != nil {
			a.saveTimer.Stop()
		}
	})
}

func writeTreeFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"README.md":          "# hello\n",
		"src/sub/deep.go":    "package sub\n\nfunc Deep() {}\n",
		"src/top.go":         "package src\n",
		"my dir/spaced.txt":  "spaced\n",
		".hidden/secret.txt": "hidden\n",
	}
	for rel, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// Repro: user reports "directory can't be opened". Exercises the exact
// path: pending project -> tree renders roots -> expand nested dirs ->
// double-click a nested file.
func TestOpenProjectTreeExpandOpen(t *testing.T) {
	dir := writeTreeFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1100, 750)
	tt.Advance(200 * time.Millisecond)

	if !tt.HasText("src") || !tt.HasText("README.md") {
		t.Fatalf("roots not shown; texts=%q project=%q", tt.Texts(), a.projectName.Peek())
	}
	// Select the src row, then expand with Right arrow (tree keys).
	if err := tt.Click("src"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(50 * time.Millisecond)
	tt.Key(0, ui.KeyRight)
	tt.Advance(50 * time.Millisecond)
	if !tt.HasText("sub") {
		t.Fatalf("src did not expand; texts=%q", tt.Texts())
	}
	if err := tt.Click("sub"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyRight)
	tt.Advance(50 * time.Millisecond)
	if !tt.HasText("deep.go") {
		t.Fatalf("sub did not expand; texts=%q", tt.Texts())
	}
	// Single click opens a file (VS Code behavior). A physical
	// double-click is two click cycles, so the first already opens it.
	if err := tt.Click("deep.go"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if got := a.activeRel.Peek(); got != "src/sub/deep.go" {
		t.Fatalf("activeRel = %q, want src/sub/deep.go (click did not open)", got)
	}
}

// Real-repo smoke: opening this repository's own root must list and
// expand internal/ like any other project.
func TestOpenRealRepoRoot(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "internal")); err != nil {
		t.Skip("not running in the vsgo repo layout")
	}
	lt, err := transport.NewLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)
	if !tt.HasText("internal") {
		t.Fatalf("repo root tree missing internal/; texts=%q", tt.Texts())
	}
	if err := tt.Click("internal"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if !tt.HasText("app") {
		t.Fatalf("internal/ did not expand in real repo; texts=%q", tt.Texts())
	}
}

// Render the shell to a PNG for visual inspection (VSGO_SHOT=/path.png).
// VSGO_REPO_DIR=/path instead opens that real directory and shows its
// Source Control view (long-path truncation checks).
func TestScreenshotUI(t *testing.T) {
	out := os.Getenv("VSGO_SHOT")
	if out == "" {
		t.Skip("VSGO_SHOT not set")
	}
	if repo := os.Getenv("VSGO_REPO_DIR"); repo != "" {
		lt, err := transport.NewLocal(repo)
		if err != nil {
			t.Fatal(err)
		}
		a := New()
		a.OpenProjectSoon(lt)
		tt := ui.NewTester(a.View, 1400, 850)
		tt.Advance(300 * time.Millisecond)
		if os.Getenv("VSGO_VIEW") == "picker" {
			a.openFilesPicker()
			for i := 0; i < 100 && len(a.pickerItems.Peek()) == 0; i++ {
				time.Sleep(30 * time.Millisecond)
				tt.Advance(100 * time.Millisecond)
			}
			tt.Advance(150 * time.Millisecond)
			writeScreenshot(t, tt, out)
			return
		}
		if os.Getenv("VSGO_VIEW") == "search" {
			if err := tt.Click("Search"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(100 * time.Millisecond)
			a.searchQuery.Set("func")
			for i := 0; i < 100 && len(a.searchResults.Peek()) == 0; i++ {
				time.Sleep(30 * time.Millisecond)
				tt.Advance(100 * time.Millisecond)
			}
			time.Sleep(150 * time.Millisecond)
			tt.Advance(100 * time.Millisecond)
			writeScreenshot(t, tt, out)
			return
		}
		if err := tt.Click("Source Control"); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 100 && !tt.HasText("SOURCE CONTROL"); i++ {
			time.Sleep(30 * time.Millisecond)
			tt.Advance(100 * time.Millisecond)
		}
		time.Sleep(200 * time.Millisecond)
		tt.Advance(100 * time.Millisecond)
		writeScreenshot(t, tt, out)
		return
	}
	dir := writeTreeFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(200 * time.Millisecond)
	_ = tt.Click("src")
	tt.Advance(100 * time.Millisecond)
	_ = tt.Click("sub")
	tt.Advance(100 * time.Millisecond)
	a.openRel("src/sub/deep.go", nil, false)
	tt.Advance(200 * time.Millisecond)
	writeScreenshot(t, tt, out)
}

func writeScreenshot(t *testing.T, tt *ui.Tester, out string) {
	t.Helper()
	img := tt.Image()
	if img == nil {
		t.Fatal("tester returned nil image")
	}
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	t.Logf("wrote %s", out)
}

// The dialog path: openProjectLocal directly (as the Open Folder handler does).
func TestOpenProjectLocalDirect(t *testing.T) {
	dir := writeTreeFixture(t)
	a := New()
	tt := ui.NewTester(a.View, 1100, 750)
	tt.Advance(100 * time.Millisecond)
	a.openProjectLocal(dir)
	tt.Advance(200 * time.Millisecond)
	if a.projectName.Peek() == "" {
		t.Fatalf("projectName empty; texts=%q", tt.Texts())
	}
	if !tt.HasText("src") {
		t.Fatalf("tree not populated after dialog-path open; texts=%q", tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
}
