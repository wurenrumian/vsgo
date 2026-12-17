package app

import (
	"encoding/json"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/transport"
)

// closeAppOnCleanup tears the app down before TempDir cleanup: a
// still-running gopls or watcher holds the fixture directory on Windows
// and fails RemoveAll ("used by another process"). Mirrors
// disposeForClose's teardown (timers, bundles, settings watch, updater)
// without the window-only session flush.
func closeAppOnCleanup(t *testing.T, a *App) {
	t.Helper()
	t.Cleanup(func() {
		a.stopBackgroundTimersAndDialogs()
		a.destroyAllBundles()
		a.stopSettingsWatch()
		a.teardownUpdater()
		if a.lspCancel != nil {
			a.lspCancel()
		}
		if a.lspm != nil {
			a.lspm.Close()
		}
		a.closeWatcher()
	})
}

// tempDirRetry is t.TempDir with a retrying removal: background
// goroutines from the app under test (git index refresh, watcher
// flushes) can still be settling into the fixture dir when the
// test ends, and macOS reports that as "directory not empty" on
// the stock RemoveAll cleanup — a flake that fails the test after
// its assertions already passed. Registered before the app
// cleanups in fixture builders, so LIFO order runs it last.
func tempDirRetry(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "vsgo-test-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		var err error
		// gopls exits before closeAppOnCleanup returns, but children
		// it spawned (go list, vet) can outlive it briefly and keep
		// fixture files open on Windows. Sharded runs add more
		// concurrent handles, so allow up to 10s; the loop only
		// costs time when removal actually fails.
		for range 500 {
			if err = os.RemoveAll(dir); err == nil {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Errorf("remove temp dir %s: %v", dir, err)
	})
	return dir
}

// templateDirs records per-binary fixture templates so TestMain can
// remove them when the binary exits instead of leaking temp dirs.
var (
	templateDirsMu sync.Mutex
	templateDirs   []string
)

func registerTemplateDir(dir string) string {
	templateDirsMu.Lock()
	templateDirs = append(templateDirs, dir)
	templateDirsMu.Unlock()
	return dir
}

func TestMain(m *testing.M) {
	code := m.Run()
	templateDirsMu.Lock()
	dirs := templateDirs
	templateDirs = nil
	templateDirsMu.Unlock()
	for _, d := range dirs {
		_ = os.RemoveAll(d)
	}
	os.Exit(code)
}

// treeFixtureTemplate is built once per test binary; each test
// gets a CopyFS copy (see gitFixtureTemplate).
var treeFixtureTemplate = sync.OnceValues(buildTreeFixtureTemplate)

func buildTreeFixtureTemplate() (string, error) {
	dir, err := os.MkdirTemp("", "vsgo-tree-template-*")
	if err != nil {
		return "", err
	}
	registerTemplateDir(dir)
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
			return "", err
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			return "", err
		}
	}
	return dir, nil
}

func treeFixtureDir(t *testing.T) string {
	t.Helper()
	tpl, err := treeFixtureTemplate()
	if err == nil {
		if _, statErr := os.Stat(tpl); statErr == nil {
			return tpl
		}
	}
	// The OS temp cleaner can reap the shared template during a long
	// suite; rebuild it rather than failing every later fixture.
	tpl, err = buildTreeFixtureTemplate()
	if err != nil {
		t.Fatal(err)
	}
	return tpl
}

func writeTreeFixture(t *testing.T) string {
	t.Helper()
	tpl := treeFixtureDir(t)
	dir := tempDirRetry(t)
	if err := os.CopyFS(dir, os.DirFS(tpl)); err != nil {
		t.Fatal(err)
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
	closeAppOnCleanup(t, a)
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
	if dir := os.Getenv("VSGO_GALLERY"); dir != "" {
		runGallery(t, dir)
		return
	}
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
		w, h := float32(1400), float32(850)
		if v, err := strconv.Atoi(os.Getenv("VSGO_SHOT_W")); err == nil && v > 0 {
			w = float32(v)
		}
		if v, err := strconv.Atoi(os.Getenv("VSGO_SHOT_H")); err == nil && v > 0 {
			h = float32(v)
		}
		tt := ui.NewTester(a.View, w, h)
		tt.Advance(300 * time.Millisecond)
		waitGit := func() {
			for i := 0; i < 60 && tt.HasText("Loading git"); i++ {
				time.Sleep(20 * time.Millisecond)
				tt.Advance(100 * time.Millisecond)
			}
		}
		if os.Getenv("VSGO_VIEW") == "picker" {
			if bgFile := os.Getenv("VSGO_SHOT_FILE"); bgFile != "" {
				a.openRel(bgFile, nil, false)
				tt.Advance(150 * time.Millisecond)
			}
			waitGit()
			a.openFilesPicker()
			for i := 0; i < 100 && len(a.pickerItems.Peek()) == 0; i++ {
				time.Sleep(30 * time.Millisecond)
				tt.Advance(100 * time.Millisecond)
			}
			if q := os.Getenv("VSGO_SHOT_QUERY"); q != "" {
				a.pickerQuery.Set(q)
				tt.Advance(150 * time.Millisecond)
			}
			tt.Advance(150 * time.Millisecond)
			writeScreenshot(t, tt, out)
			return
		}
		if os.Getenv("VSGO_VIEW") == "settings" {
			if bgFile := os.Getenv("VSGO_SHOT_FILE"); bgFile != "" {
				a.openRel(bgFile, nil, false)
				tt.Advance(150 * time.Millisecond)
			}
			a.openSettings()
			if cat := os.Getenv("VSGO_SHOT_CAT"); cat != "" {
				a.panelState().cat.Set(cat)
			}
			waitGit()
			tt.Advance(250 * time.Millisecond)
			writeScreenshot(t, tt, out)
			return
		}
		if os.Getenv("VSGO_VIEW") == "keybindings" {
			if bgFile := os.Getenv("VSGO_SHOT_FILE"); bgFile != "" {
				a.openRel(bgFile, nil, false)
				tt.Advance(150 * time.Millisecond)
			}
			a.openKeybindingsPage()
			waitGit()
			tt.Advance(250 * time.Millisecond)
			writeScreenshot(t, tt, out)
			return
		}
		if os.Getenv("VSGO_VIEW") == "editor" {
			a.setActivity("explorer")
			tt.Advance(100 * time.Millisecond)
			_ = tt.Click("internal")
			tt.Advance(100 * time.Millisecond)
			rel := os.Getenv("VSGO_SHOT_FILE")
			if rel == "" {
				rel = "internal/app/editor_minimap.go"
			}
			if d := a.openRel(rel, nil, false); d != nil {
				if os.Getenv("VSGO_MINIMAP") == "1" {
					_ = a.setUserPref("editorMinimap", json.RawMessage(`true`))
				}
				tt.Advance(150 * time.Millisecond)
				line := 454
				if v, err := strconv.Atoi(os.Getenv("VSGO_SHOT_LINE")); err == nil && v >= 0 {
					line = v
				} else if rel != "internal/app/editor_minimap.go" {
					line = 120
				}
				d.State.SetScrollY(d.State.LineTop(line))
				d.State.GoTo(editor.Pos{Line: line + 5, Col: 8})
				d.State.Refresh()
				tt.Advance(100 * time.Millisecond)
				a.publishStickyScroll()
				a.repaintMinimapForState(d.State)
				tt.Advance(150 * time.Millisecond)
			}
			waitGit()
			tt.Advance(250 * time.Millisecond)
			writeScreenshot(t, tt, out)
			return
		}
		if os.Getenv("VSGO_VIEW") == "search" {
			if err := tt.Click("Search"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(100 * time.Millisecond)
			q := os.Getenv("VSGO_SHOT_QUERY")
			if q == "" {
				q = "func"
			}
			a.search.word.Set(true)
			a.search.query.Set(q)
			for i := 0; i < 100 && len(a.search.results.Peek()) == 0; i++ {
				time.Sleep(30 * time.Millisecond)
				tt.Advance(100 * time.Millisecond)
			}
			for _, row := range a.search.rowsMemo.Peek() {
				if !row.Header {
					a.openSearchHit(row)
					break
				}
			}
			waitGit()
			time.Sleep(150 * time.Millisecond)
			tt.Advance(250 * time.Millisecond)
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
		for i := 0; i < 100 && len(a.gitState.commits.Peek()) == 0; i++ {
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

// gallerySlugs are the nine gallery states, in capture order. File
// names are "<slug>.png" under VSGO_GALLERY.
var gallerySlugs = []string{
	"welcome", "explorer", "search-empty", "source-control",
	"problems", "errors", "ssh-panel", "settings", "commands", "keybindings",
}

// galleryProjectApp opens the tree fixture the same way the VSGO_SHOT
// fixture branch does.
func galleryProjectApp(t *testing.T) (*App, *ui.Tester) {
	t.Helper()
	dir := writeTreeFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(200 * time.Millisecond)
	return a, tt
}

func galleryShot(t *testing.T, tt *ui.Tester, dir, slug string) {
	t.Helper()
	tt.Advance(150 * time.Millisecond)
	writeScreenshot(t, tt, filepath.Join(dir, slug+".png"))
}

// runGallery renders the nine UI states to PNGs under dir (created
// when missing), driving views/panels through the same entry points
// the tests use. Only runs under VSGO_GALLERY (see TestScreenshotUI);
// with no env the screenshot test keeps its old behavior.
func runGallery(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Welcome page: no project open.
	{
		a := New()
		tt := ui.NewTester(a.View, 1280, 800)
		tt.Advance(200 * time.Millisecond)
		galleryShot(t, tt, dir, "welcome")
	}
	a, tt := galleryProjectApp(t)
	// Explorer with the fixture tree.
	galleryShot(t, tt, dir, "explorer")
	// Search empty state (no query run).
	a.setActivity("search")
	galleryShot(t, tt, dir, "search-empty")
	// Source Control.
	a.setActivity("git")
	for i := 0; i < 100 && !tt.HasText("SOURCE CONTROL"); i++ {
		time.Sleep(20 * time.Millisecond)
		tt.Advance(100 * time.Millisecond)
	}
	galleryShot(t, tt, dir, "source-control")
	a.setActivity("explorer")
	// Problems panel with one injected diagnostic (problems_test way).
	deep := a.openRel("src/sub/deep.go", nil, false)
	if deep == nil {
		t.Fatal("gallery: deep.go did not open")
	}
	off := strings.Index(deep.Snapshot().String(), "Deep")
	injectDiag(t, a, "src/sub/deep.go", editor.Diagnostic{
		Start: off, End: off + 4,
		Severity: editor.SeverityError,
		Message:  "undefined: Deep",
		Source:   "gallery",
	})
	a.showProblems.Set(true)
	galleryShot(t, tt, dir, "problems")
	a.showProblems.Set(false)
	tt.Advance(100 * time.Millisecond)
	// Errors panel with one recorded failure (batch3_test way).
	a.recordError("gallery: boom")
	a.showErrors.Set(true)
	galleryShot(t, tt, dir, "errors")
	a.showErrors.Set(false)
	tt.Advance(100 * time.Millisecond)
	// SSH panel.
	a.sshOpen.Set(true)
	galleryShot(t, tt, dir, "ssh-panel")
	a.sshOpen.Set(false)
	tt.Advance(100 * time.Millisecond)
	// Settings panel (Ctrl+, path).
	a.openSettings()
	galleryShot(t, tt, dir, "settings")
	a.closeSettings()
	tt.Advance(100 * time.Millisecond)
	// Command palette (Ctrl+Shift+P path).
	a.openCommandsPicker()
	galleryShot(t, tt, dir, "commands")
	a.closePicker()
	// Keyboard Shortcuts page (B3).
	a.openKeybindingsPage()
	galleryShot(t, tt, dir, "keybindings")
	a.closeKeybindingsPage()
	tt.Advance(100 * time.Millisecond)
	// All gallery files must exist and be non-empty.
	for _, slug := range gallerySlugs {
		p := filepath.Join(dir, slug+".png")
		info, err := os.Stat(p)
		if err != nil {
			t.Fatalf("gallery: missing %s: %v", p, err)
		}
		if info.Size() == 0 {
			t.Fatalf("gallery: %s is empty", p)
		}
	}
}

// The dialog path: openProjectLocal directly (as the Open Folder handler does).
func TestOpenProjectLocalDirect(t *testing.T) {
	dir := writeTreeFixture(t)
	a := New()
	closeAppOnCleanup(t, a)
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
