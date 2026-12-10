package app

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/transport"
)

// injectDiag delivers diagnostics through the same entry the LSP
// manager uses: lspm.OnDiagnostics (set in openProject).
func injectDiag(t *testing.T, a *App, rel string, diags ...editor.Diagnostic) {
	t.Helper()
	injectDiagCodes(t, a, rel, nil, diags...)
}

func injectDiagCodes(t *testing.T, a *App, rel string, codes []string, diags ...editor.Diagnostic) {
	t.Helper()
	d, ok := a.bufs.Get(rel)
	if !ok {
		t.Fatalf("%s is not open", rel)
	}
	if a.lspm == nil || a.lspm.OnDiagnostics == nil {
		t.Fatal("lspm.OnDiagnostics not wired")
	}
	a.lspm.OnDiagnostics(d.URI(), diags, codes)
}

func TestProblemsPanelToggleAndGroups(t *testing.T) {
	a, tt := openTreeApp(t)
	deep := a.openRel("src/sub/deep.go", nil, false)
	top := a.openRel("src/top.go", nil, false)
	tt.Advance(150 * time.Millisecond)

	off := strings.Index(deep.Snapshot().String(), "Deep")
	injectDiag(t, a, "src/sub/deep.go", editor.Diagnostic{
		Start: off, End: off + 4,
		Severity: editor.SeverityError,
		Message:  "undefined: Deep",
		Source:   "testls",
	})
	topOff := strings.Index(top.Snapshot().String(), "src")
	injectDiag(t, a, "src/top.go", editor.Diagnostic{
		Start: topOff, End: topOff + 3,
		Severity: editor.SeverityWarning,
		Message:  "unused package name",
		Source:   "testls",
	})
	tt.Advance(150 * time.Millisecond)
	if n := a.diagCount.Peek(); n != 2 {
		t.Fatalf("diagCount = %d, want 2", n)
	}

	// Ctrl+Shift+M toggles the panel on.
	tt.Key(ui.Cmd|ui.Shift, ui.KeyM)
	tt.Advance(150 * time.Millisecond)
	if !a.showProblems.Peek() {
		t.Fatal("Ctrl+Shift+M did not show the problems panel")
	}
	for _, want := range []string{
		"PROBLEMS",
		"src/sub/deep.go",
		"src/top.go",
		"Ln 3, Col 6",
		"undefined: Deep",
		"(testls)",
		"unused package name",
	} {
		if !tt.HasText(want) {
			t.Errorf("problems panel missing %q; texts=%q", want, tt.Texts())
		}
	}
	// Toggling again hides it.
	tt.Key(ui.Cmd|ui.Shift, ui.KeyM)
	tt.Advance(100 * time.Millisecond)
	if a.showProblems.Peek() {
		t.Fatal("second Ctrl+Shift+M did not hide the problems panel")
	}
}

func TestProblemsPanelEmptyState(t *testing.T) {
	a, tt := openTreeApp(t)
	a.openRel("src/top.go", nil, false)
	tt.Advance(100 * time.Millisecond)

	a.showProblems.Set(true)
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("No problems found") {
		t.Fatalf("empty state missing; texts=%q", tt.Texts())
	}
}

func TestProblemClickJumpsToFileAndLine(t *testing.T) {
	a, tt := openTreeApp(t)
	deep := a.openRel("src/sub/deep.go", nil, false)
	a.openRel("src/top.go", nil, false) // active file differs from the diag's
	tt.Advance(150 * time.Millisecond)

	off := strings.Index(deep.Snapshot().String(), "Deep")
	injectDiag(t, a, "src/sub/deep.go", editor.Diagnostic{
		Start: off, End: off + 4,
		Severity: editor.SeverityError,
		Message:  "undefined: Deep",
		Source:   "testls",
	})
	a.showProblems.Set(true)
	tt.Advance(150 * time.Millisecond)

	if err := tt.Click("undefined: Deep"); err != nil {
		t.Fatalf("click problem row: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(200 * time.Millisecond)
	if got := a.activeRel.Peek(); got != "src/sub/deep.go" {
		t.Fatalf("activeRel = %q, want src/sub/deep.go", got)
	}
	d := a.activeDoc()
	if d == nil {
		t.Fatal("no active doc after problem click")
	}
	if d.Transient {
		t.Error("problem click should open permanently, not as preview")
	}
	// "func Deep() {}" is line index 2.
	if pos := d.State.CursorPos(); pos.Line != 2 {
		t.Errorf("cursor line = %d, want 2 (Ln 3)", pos.Line)
	}
}

// The editor right-click menu surfaces the framework/LSP actions.
func TestEditorContextMenuItems(t *testing.T) {
	a, tt := openTreeApp(t)
	a.openRel("src/sub/deep.go", nil, false)
	tt.Advance(200 * time.Millisecond)

	eb := a.editorEl.Bounds()
	if eb.H == 0 {
		t.Fatal("editor bounds empty")
	}
	tt.RightClickAt(ui.Point{X: eb.X + 90, Y: eb.Y + 10})
	tt.Advance(100 * time.Millisecond)
	menu := tt.Menu()
	for _, want := range []string{
		"Find", "Replace",
		"Go to Definition", "Find All References",
		"Format Document", "Toggle Word Wrap", "Save",
	} {
		found := false
		for _, m := range menu {
			if m == want {
				found = true
			}
		}
		if !found {
			t.Errorf("editor context menu = %v, want %q", menu, want)
		}
	}
	// Find is a real dispatch (State.Run(editor.Find)), not a label:
	// choosing it opens the editor's find bar.
	if err := tt.ChooseMenuItem("Find"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("Previous match") {
		t.Fatalf("Find menu item did not open the find bar; texts=%q", tt.Texts())
	}
}

// Choosing Toggle Word Wrap flips SoftWrap on the open docs and the
// persisted setting, and a fresh App over the same settings file
// applies it in wireEditor.
func TestSoftWrapTogglePersists(t *testing.T) {
	p := tempSettingsFile(t)
	dir := writeTreeFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1000, 700)
	tt.Advance(200 * time.Millisecond)

	d := a.openRel("src/top.go", nil, false)
	tt.Advance(100 * time.Millisecond)
	if d.State.SoftWrap {
		t.Fatal("SoftWrap should default off with no persisted value")
	}
	if a.settings.EditorSoftWrap != nil {
		t.Fatalf("EditorSoftWrap = %v, want nil (framework default)", *a.settings.EditorSoftWrap)
	}

	a.toggleSoftWrap(d)
	if !d.State.SoftWrap {
		t.Error("toggle did not flip State.SoftWrap on")
	}
	// toggleSoftWrap debounces the write; flush it as app shutdown would.
	a.saveSettings()
	got := loadSettings(p)
	if got.EditorSoftWrap == nil || !*got.EditorSoftWrap {
		t.Fatalf("persisted editorSoftWrap = %v, want true", got.EditorSoftWrap)
	}

	// Reconstruct the app over the same settings file: wireEditor must
	// apply the persisted value to a newly opened doc.
	a2 := New()
	closeAppOnCleanup(t, a2)
	lt2, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a2.OpenProjectSoon(lt2)
	tt2 := ui.NewTester(a2.View, 1000, 700)
	tt2.Advance(200 * time.Millisecond)
	d2 := a2.openRel("src/top.go", nil, false)
	tt2.Advance(100 * time.Millisecond)
	if d2 == nil || !d2.State.SoftWrap {
		t.Fatalf("reconstructed app doc SoftWrap = %+v, want true", d2)
	}

	// Toggling again (from the reconstructed app) flips back off.
	a2.toggleSoftWrap(d2)
	if d2.State.SoftWrap {
		t.Error("second toggle did not flip SoftWrap off")
	}
}
