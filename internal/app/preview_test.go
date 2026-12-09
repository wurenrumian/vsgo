package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/transport"
)

func openTreeApp(t *testing.T) (*App, *ui.Tester) {
	t.Helper()
	dir := writeTreeFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)
	return a, tt
}

// Preview tabs: a clean preview is replaced by the next preview, an
// edited one is pinned permanently, and an explicit open pins too.
func TestPreviewTabsReplaceAndPin(t *testing.T) {
	a, _ := openTreeApp(t)

	d1 := a.openPreviewRel("src/top.go", nil)
	if d1 == nil || !d1.Transient {
		t.Fatalf("top.go not transient preview: %+v", d1)
	}
	d2 := a.openPreviewRel("README.md", nil)
	if d2 == nil || !d2.Transient {
		t.Fatalf("README.md not transient preview: %+v", d2)
	}
	if _, ok := a.bufs.Get("src/top.go"); ok {
		t.Fatal("clean preview top.go should have been replaced")
	}
	// Editing pins: the next preview must not close README.md.
	d2.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "x"})
	d3 := a.openPreviewRel("src/sub/deep.go", nil)
	if d3 == nil || !d3.Transient {
		t.Fatalf("deep.go not transient preview: %+v", d3)
	}
	d2, ok := a.bufs.Get("README.md")
	if !ok {
		t.Fatal("edited preview README.md was closed instead of pinned")
	}
	if d2.Transient {
		t.Error("edited preview should be pinned (not transient)")
	}
	// Explicit open pins the preview it names.
	a.openRel("src/sub/deep.go", nil, false)
	d3, _ = a.bufs.Get("src/sub/deep.go")
	if d3.Transient {
		t.Error("explicit open should have pinned deep.go")
	}
}

// Tree single-click previews; Enter on the selected file pins it.
func TestTreeClickPreviewsEnterPins(t *testing.T) {
	a, tt := openTreeApp(t)
	if err := tt.Click("src"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(50 * time.Millisecond)
	if err := tt.Click("top.go"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	d, ok := a.bufs.Get("src/top.go")
	if !ok || !d.Transient {
		t.Fatalf("single tree click should open a preview tab: ok=%v doc=%+v", ok, d)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Advance(100 * time.Millisecond)
	if d.Transient {
		t.Error("Enter should pin the preview tab")
	}
}

// Middle-click on a tab closes it.
func TestMiddleClickClosesTab(t *testing.T) {
	a, tt := openTreeApp(t)
	a.openRel("src/top.go", nil, false)
	a.openRel("README.md", nil, false)
	tt.Advance(150 * time.Millisecond)

	rect, ok := tt.Find("top.go")
	if !ok {
		t.Fatalf("top.go tab not found; texts=%q", tt.Texts())
	}
	center := ui.Point{X: rect.X + rect.W/2, Y: rect.Y + rect.H/2}
	tt.PressButton(center, 2, 1) // middle button
	tt.ReleaseButton(center, 2)
	tt.Advance(100 * time.Millisecond)
	if _, ok := a.bufs.Get("src/top.go"); ok {
		t.Error("middle-click did not close the top.go tab")
	}
	if _, ok := a.bufs.Get("README.md"); !ok {
		t.Error("middle-click closed the wrong tab")
	}
}

// Tab right-click menu: Close Others keeps only the clicked tab.
// (secret.txt: its name appears only on the tab — .hidden is
// collapsed in the tree — so RightClick's text search is unambiguous.)
func TestTabContextMenuCloseOthers(t *testing.T) {
	a, tt := openTreeApp(t)
	a.openRel("src/top.go", nil, false)
	a.openRel(".hidden/secret.txt", nil, false)
	a.openRel("src/sub/deep.go", nil, false)
	tt.Advance(150 * time.Millisecond)

	if err := tt.RightClick("secret.txt"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(50 * time.Millisecond)
	menu := tt.Menu()
	found := false
	for _, m := range menu {
		if m == "Close Others" {
			found = true
		}
	}
	if !found {
		t.Fatalf("tab context menu = %v, want Close Others", menu)
	}
	if err := tt.ChooseMenuItem("Close Others"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if _, ok := a.bufs.Get(".hidden/secret.txt"); !ok {
		t.Error("secret.txt should survive Close Others")
	}
	if _, ok := a.bufs.Get("src/top.go"); ok {
		t.Error("top.go should have been closed by Close Others")
	}
	if _, ok := a.bufs.Get("src/sub/deep.go"); ok {
		t.Error("deep.go should have been closed by Close Others")
	}
}

// File right-click menu creates a new file through the prompt panel.
func TestFileContextMenuNewFile(t *testing.T) {
	a, tt := openTreeApp(t)
	dir := a.proj.T.RootAbs()
	if err := tt.Click("src"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(50 * time.Millisecond)
	if err := tt.RightClick("top.go"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(50 * time.Millisecond)
	found := false
	for _, m := range tt.Menu() {
		if m == "New File…" {
			found = true
		}
	}
	if !found {
		t.Fatalf("file context menu = %v, want New File…", tt.Menu())
	}
	if err := tt.ChooseMenuItem("New File…"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if !a.promptOpen.Peek() {
		t.Fatal("prompt panel did not open")
	}
	tt.Type("added.go")
	tt.Key(0, ui.KeyEnter)
	tt.Advance(150 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(dir, "src", "added.go")); err != nil {
		t.Fatalf("src/added.go not created: %v", err)
	}
	if got := a.activeRel.Peek(); got != "src/added.go" {
		t.Fatalf("activeRel = %q, want src/added.go", got)
	}
}
