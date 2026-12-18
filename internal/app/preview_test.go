package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/lsp"
	"vsgo/internal/transport"
)

// waitTreePrefetched waits until the asynchronous root prefetch has
// delivered its rootsVersion update, so later UI clicks cannot race a
// late tree re-render (flaky on slow CI runners).
func waitTreePrefetched(t *testing.T, tt *ui.Tester, a *App) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if a.proj != nil && (a.treeLoading == nil || !a.treeLoading.Peek()) {
			tt.Advance(20 * time.Millisecond)
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("tree prefetch did not settle")
		}
		tt.Advance(20 * time.Millisecond)
		time.Sleep(5 * time.Millisecond)
	}
}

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
	t.Cleanup(tt.Close)
	tt.Advance(200 * time.Millisecond)
	waitTreePrefetched(t, tt, a)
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

// Source Control single-click opens both the file and its working diff
// as floating preview tabs; the next clicked row replaces both, while
// an explicit pinned open clears the preview state.
func TestSCMClickFloatsFileAndDiffTabs(t *testing.T) {
	skipIfShort(t)
	a, tt := openGitFixture(t)
	if err := writeFile(filepath.Join(a.proj.T.RootAbs(), "main.go"), "package main\n\n// changed\n"); err != nil {
		t.Fatal(err)
	}
	a.refreshGit()
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		return st != nil && !st.NotRepo && len(st.Files) >= 2
	}) {
		t.Fatalf("git status never arrived: %+v", a.gitState.status.Peek())
	}
	a.activity.Set("git")
	tt.Advance(150 * time.Millisecond)
	if err := tt.Click("untracked.go"); err != nil {
		t.Fatal(err)
	}
	if !pollUntil(tt, func() bool { return a.gitState.diffRel.Peek() == "untracked.go" }) {
		t.Fatalf("first click did not open diff (diffRel=%q)", a.gitState.diffRel.Peek())
	}
	g := a.focusedGroupPeek()
	if g == nil {
		t.Fatal("focused group missing")
	}
	untracked, ok := a.bufs.Get("untracked.go")
	if !ok || !untracked.Transient || a.previewRel != "untracked.go" {
		t.Fatalf("file tab should be floating preview: ok=%v doc=%+v previewRel=%q", ok, untracked, a.previewRel)
	}
	firstDiff := diffGroupTab("untracked.go").ID
	if _, ok := g.findTab(firstDiff); !ok {
		t.Fatalf("diff tab missing; tabs=%+v", g.Tabs)
	}
	if a.previewDiffID != firstDiff {
		t.Fatalf("previewDiffID = %q, want %q", a.previewDiffID, firstDiff)
	}

	if err := tt.Click("main.go"); err != nil {
		t.Fatal(err)
	}
	if !pollUntil(tt, func() bool { return a.gitState.diffRel.Peek() == "main.go" }) {
		t.Fatalf("second click did not open diff (diffRel=%q)", a.gitState.diffRel.Peek())
	}
	if _, ok := a.bufs.Get("untracked.go"); ok {
		t.Fatal("old floating file preview should have been replaced")
	}
	if g.hasTab(firstDiff) {
		t.Fatal("old floating diff preview should have been replaced")
	}
	mainDoc, ok := a.bufs.Get("main.go")
	if !ok || !mainDoc.Transient || a.previewRel != "main.go" {
		t.Fatalf("main.go should be floating preview: ok=%v doc=%+v previewRel=%q", ok, mainDoc, a.previewRel)
	}
	secondDiff := diffGroupTab("main.go").ID
	if a.previewDiffID != secondDiff || !g.hasTab(secondDiff) {
		t.Fatalf("main.go diff should be floating preview: id=%q has=%v", a.previewDiffID, g.hasTab(secondDiff))
	}

	a.openDiff("main.go")
	if a.previewDiffID != "" {
		t.Fatalf("explicit openDiff should pin diff preview, previewDiffID=%q", a.previewDiffID)
	}
	if a.previewRel != "" || mainDoc.Transient {
		t.Fatalf("explicit openDiff should pin file preview: previewRel=%q transient=%v", a.previewRel, mainDoc.Transient)
	}
}

func TestSCMDiffTabDoubleClickPinsPreview(t *testing.T) {
	skipIfShort(t)
	a, tt := openGitFixture(t)
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		return st != nil && !st.NotRepo && len(st.Files) > 0
	}) {
		t.Fatalf("git status never arrived: %+v", a.gitState.status.Peek())
	}
	a.activity.Set("git")
	tt.Advance(150 * time.Millisecond)
	if err := tt.Click("untracked.go"); err != nil {
		t.Fatal(err)
	}
	if !pollUntil(tt, func() bool { return a.gitState.diffRel.Peek() == "untracked.go" }) {
		t.Fatalf("click did not open diff (diffRel=%q)", a.gitState.diffRel.Peek())
	}
	if a.previewDiffID != diffGroupTab("untracked.go").ID {
		t.Fatalf("diff tab should start floating: previewDiffID=%q", a.previewDiffID)
	}
	doublePressTab(t, tt, "untracked.go (diff)")
	if a.previewDiffID != "" {
		t.Fatalf("double-clicking diff tab should pin it: previewDiffID=%q", a.previewDiffID)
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

// User report 2026-12-11: a fast single-click on another file after a
// floating preview must replace that preview. The old press-pin gesture
// treated any second press within its window as a double-click, so the
// second file opened pinned while the first stayed floating.
func TestRapidTreeClicksReplacePreviewWithoutPinning(t *testing.T) {
	a, tt := openTreeApp(t)
	if err := tt.Click("src"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(50 * time.Millisecond)
	tt.Key(0, ui.KeyRight)
	tt.Advance(50 * time.Millisecond)
	if err := tt.Click("top.go"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(50 * time.Millisecond)
	first, ok := a.bufs.Get("src/top.go")
	if !ok || !first.Transient {
		t.Fatalf("first single click should float top.go: ok=%v doc=%+v", ok, first)
	}
	// A different row; the pointer moved, so this is a new single click,
	// not a double-press.
	if err := tt.Click("README.md"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	second, ok := a.bufs.Get("README.md")
	if !ok || !second.Transient {
		t.Fatalf("second single click should float README.md: ok=%v doc=%+v", ok, second)
	}
	if _, ok := a.bufs.Get("src/top.go"); ok {
		t.Error("the clean floating top.go should have been replaced by README.md")
	}
	if got := a.previewRel; got != "README.md" {
		t.Errorf("previewRel = %q, want README.md", got)
	}
	if n := len(a.bufs.Docs()); n != 1 {
		t.Errorf("open docs = %d, want exactly the one floating tab", n)
	}
}

// rule 1: consecutive single-click (preview) opens reuse the
// one floating slot — the last file wins, earlier previews close.
func TestPreviewReuseThreeSingles(t *testing.T) {
	a, _ := openTreeApp(t)
	a.openPreviewRel("src/top.go", nil)
	a.openPreviewRel("README.md", nil)
	d := a.openPreviewRel("src/sub/deep.go", nil)
	if d == nil || !d.Transient {
		t.Fatalf("deep.go not transient: %+v", d)
	}
	if a.previewRel != "src/sub/deep.go" {
		t.Errorf("previewRel = %q, want src/sub/deep.go", a.previewRel)
	}
	for _, rel := range []string{"src/top.go", "README.md"} {
		if _, ok := a.bufs.Get(rel); ok {
			t.Errorf("%s should have been replaced by the next preview", rel)
		}
	}
	if n := len(a.bufs.Docs()); n != 1 {
		t.Errorf("open docs = %d, want exactly the one floating tab", n)
	}
}

// rule 4: typing into a floating preview pins it instantly
// (Transient clears, slot frees); the next single-click opens a new
// preview beside it instead of replacing it.
func TestPreviewEditPinsViaTyping(t *testing.T) {
	a, tt := openTreeApp(t)
	d := a.openPreviewRel("src/top.go", nil)
	if d == nil || !d.Transient {
		t.Fatalf("top.go not transient: %+v", d)
	}
	tt.Advance(200 * time.Millisecond)
	// Click into the editor text (a preview does not steal keyboard
	// focus on open), then type a real character through input.
	eb := a.editorEl.Bounds()
	if eb.H == 0 {
		t.Fatal("editor bounds empty")
	}
	tt.ClickAt(ui.Point{X: eb.X + 90, Y: eb.Y + 10})
	tt.Advance(50 * time.Millisecond)
	tt.Type("x")
	if !pollUntil(tt, func() bool { return !d.Transient }) {
		t.Fatal("typing into a preview did not pin it (T-0071 rule 4)")
	}
	if a.previewRel != "" {
		t.Errorf("previewRel = %q after edit-pin, want empty", a.previewRel)
	}
	a.openPreviewRel("README.md", nil)
	tt.Advance(50 * time.Millisecond)
	if _, ok := a.bufs.Get("src/top.go"); !ok {
		t.Error("edited-then-pinned top.go was replaced by the next preview")
	}
	if got := a.previewRel; got != "README.md" {
		t.Errorf("previewRel = %q, want new floating README.md", got)
	}
	if n := len(a.bufs.Docs()); n != 2 {
		t.Errorf("open docs = %d, want pinned top.go + floating README.md", n)
	}
}

// rule 2: double-clicking the floating file's tree row pins
// it; double-clicking an already-pinned file leaves it pinned.
func TestTreeDoubleClickPinsPreview(t *testing.T) {
	a, tt := openTreeApp(t)
	if err := tt.Click("src"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(50 * time.Millisecond)
	tt.Key(0, ui.KeyRight)
	tt.Advance(50 * time.Millisecond)
	if err := tt.Click("sub"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyRight)
	tt.Advance(50 * time.Millisecond)
	rect, ok := tt.Find("deep.go")
	if !ok {
		t.Fatalf("deep.go tree row not found; texts=%q", tt.Texts())
	}
	center := ui.Point{X: rect.X + rect.W/2, Y: rect.Y + rect.H/2}
	d := a.openPreviewRel("src/sub/deep.go", nil)
	if d == nil || !d.Transient {
		t.Fatalf("deep.go not transient before double-click: %+v", d)
	}
	tt.Advance(100 * time.Millisecond)
	// Physical double-click: first press, then a second press the
	// platform counts as click 2 (the framework list's own test
	// shape); OnActivate fires on the second.
	tt.PressButton(center, 0, 1)
	tt.ReleaseButton(center, 0)
	tt.PressButton(center, 0, 2)
	tt.ReleaseButton(center, 0)
	tt.Advance(150 * time.Millisecond)
	if d.Transient {
		t.Error("double-click should pin the preview tab (T-0071 rule 2)")
	}
	if a.previewRel != "" {
		t.Errorf("previewRel = %q after double-click pin, want empty", a.previewRel)
	}
	// Already pinned: another double-click changes nothing.
	tt.PressButton(center, 0, 1)
	tt.ReleaseButton(center, 0)
	tt.PressButton(center, 0, 2)
	tt.ReleaseButton(center, 0)
	tt.Advance(100 * time.Millisecond)
	if d.Transient {
		t.Error("double-click on a pinned tab demoted it")
	}
}

// rule 3: clicking a tab only activates it — floating stays
// floating, pinned stays pinned. (secret.txt/top.go labels exist
// only on their tabs here: the tree stays collapsed.)
func TestTabClickKeepsTransientState(t *testing.T) {
	a, tt := openTreeApp(t)
	pinned := a.openRel(".hidden/secret.txt", nil, false)
	preview := a.openPreviewRel("src/top.go", nil)
	if pinned == nil || preview == nil {
		t.Fatalf("setup opens failed: pinned=%v preview=%v", pinned, preview)
	}
	tt.Advance(150 * time.Millisecond)
	if err := tt.Click("secret.txt"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if got := a.activeRel.Peek(); got != ".hidden/secret.txt" {
		t.Fatalf("activeRel = %q after pinned tab click", got)
	}
	if pinned.Transient {
		t.Error("clicking the pinned tab pinned-unpinned it (should stay pinned)")
	}
	if err := tt.Click("top.go"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if got := a.activeRel.Peek(); got != "src/top.go" {
		t.Fatalf("activeRel = %q after preview tab click", got)
	}
	if !preview.Transient {
		t.Error("clicking the preview tab pinned it (should stay floating)")
	}
	if a.previewRel != "src/top.go" {
		t.Errorf("previewRel = %q after tab clicks, want src/top.go", a.previewRel)
	}
}

// doublePressTab is the physical tab double-click shape: press,
// release, press again at the same point (framework Clicks may stay 1),
// then release.
func doublePressTab(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	rect, ok := tt.Find(label)
	if !ok {
		t.Fatalf("%q tab not found; texts=%q", label, tt.Texts())
	}
	center := ui.Point{X: rect.X + rect.W/2, Y: rect.Y + rect.H/2}
	tt.PressButton(center, 0, 1)
	tt.ReleaseButton(center, 0)
	tt.PressButton(center, 0, 1)
	tt.ReleaseButton(center, 0)
	tt.Advance(100 * time.Millisecond)
}

// 2026-12-11: a pinned tab can be floated again by double-clicking it
// (and a floating tab pins on the next double-click). Demoting closes a
// clean floating preview so the one-preview slot stays unambiguous.
func TestTabDoubleClickTogglesPreview(t *testing.T) {
	a, tt := openTreeApp(t)
	pinned := a.openRel(".hidden/secret.txt", nil, false)
	if pinned == nil || pinned.Transient {
		t.Fatalf("secret.txt not pinned: %+v", pinned)
	}
	if d := a.openPreviewRel("README.md", nil); d == nil || !d.Transient {
		t.Fatalf("README.md not floating: %+v", d)
	}
	tt.Advance(150 * time.Millisecond)

	doublePressTab(t, tt, "secret.txt")
	if !pinned.Transient {
		t.Fatal("double-clicking a pinned tab did not float it")
	}
	if a.previewRel != pinned.Rel {
		t.Errorf("previewRel = %q, want %q", a.previewRel, pinned.Rel)
	}
	if _, ok := a.bufs.Get("README.md"); ok {
		t.Error("old clean floating README.md should have been replaced when secret.txt floated")
	}

	tt.Advance(1100 * time.Millisecond) // outside the double-press window
	doublePressTab(t, tt, "secret.txt")
	if pinned.Transient {
		t.Fatal("double-clicking a floating tab did not pin it again")
	}
	if a.previewRel != "" {
		t.Errorf("previewRel = %q after pinning, want empty", a.previewRel)
	}
}

// A modified tab stays pinned: floating it would let the one preview
// slot replace unsaved text.
func TestTabDoubleClickDoesNotFloatDirtyDoc(t *testing.T) {
	a, tt := openTreeApp(t)
	d := a.openRel(".hidden/secret.txt", nil, false)
	if d == nil || d.Transient {
		t.Fatalf("secret.txt not pinned: %+v", d)
	}
	d.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "x"})
	tt.Advance(150 * time.Millisecond)

	doublePressTab(t, tt, "secret.txt")
	if d.Transient {
		t.Error("a modified pinned tab was demoted to a preview")
	}
	if a.previewRel != "" {
		t.Errorf("previewRel = %q after rejected demotion, want empty", a.previewRel)
	}
}

// rule 5: Ctrl+P + Enter opens floating and reuses the slot;
// the picker's mouse double-click (list OnActivate) pins instead.
func TestPickerEnterFloatsDoubleClickPins(t *testing.T) {
	a, tt := openTreeApp(t)
	pickViaEnter := func(query string) {
		t.Helper()
		a.openFilesPicker()
		if !pollUntil(tt, func() bool { return a.fileCandsVer.Peek() > 0 }) {
			t.Fatal("picker candidates never arrived")
		}
		tt.Advance(100 * time.Millisecond)
		tt.Type(query)
		tt.Advance(100 * time.Millisecond)
		tt.Key(0, ui.KeyEnter)
		tt.Advance(150 * time.Millisecond)
	}
	pickViaEnter("README")
	d, ok := a.bufs.Get("README.md")
	if !ok || !d.Transient {
		t.Fatalf("picker Enter should float README.md: ok=%v doc=%+v", ok, d)
	}
	if a.previewRel != "README.md" {
		t.Errorf("previewRel = %q, want README.md", a.previewRel)
	}
	pickViaEnter("deep")
	if _, ok := a.bufs.Get("README.md"); ok {
		t.Error("second picker Enter should have replaced the clean preview")
	}
	deep, ok := a.bufs.Get("src/sub/deep.go")
	if !ok || !deep.Transient {
		t.Fatalf("second picker Enter should float deep.go: ok=%v doc=%+v", ok, deep)
	}
	// Double-click path: the framework's list OnActivate (physical
	// double-click) routes to choosePickMode(pin=true).
	a.choosePickMode(pickItem{Rel: "src/top.go"}, true)
	td, ok := a.bufs.Get("src/top.go")
	if !ok || td.Transient {
		t.Fatalf("picker double-click should pin top.go: ok=%v doc=%+v", ok, td)
	}
	if a.previewRel != "src/sub/deep.go" {
		t.Errorf("previewRel = %q after pinning top.go, want untouched deep.go slot", a.previewRel)
	}
}

// rule 5: every jump family lands in jumpToLocation, which now
// floats and reuses the slot; a pinned target is activated, never
// demoted to a preview.
func TestJumpToLocationFloatsAndReuses(t *testing.T) {
	a, tt := openTreeApp(t)
	a.jumpToLocation(lsp.Location{URI: a.proj.T.RelURI("src/top.go"), Line: 0, Character: 0})
	tt.Advance(100 * time.Millisecond)
	d1, ok := a.bufs.Get("src/top.go")
	if !ok || !d1.Transient {
		t.Fatalf("jump should float top.go: ok=%v doc=%+v", ok, d1)
	}
	a.jumpToLocation(lsp.Location{URI: a.proj.T.RelURI("src/sub/deep.go"), Line: 0, Character: 0})
	tt.Advance(100 * time.Millisecond)
	if _, ok := a.bufs.Get("src/top.go"); ok {
		t.Error("second jump should have replaced the clean floating top.go")
	}
	deep, ok := a.bufs.Get("src/sub/deep.go")
	if !ok || !deep.Transient || a.previewRel != "src/sub/deep.go" {
		t.Fatalf("jump should float deep.go in the slot: ok=%v doc=%+v previewRel=%q", ok, deep, a.previewRel)
	}
	// Pinned target (the same-doc symbol-jump shape): no demotion,
	// and the floating slot elsewhere is untouched.
	pinned := a.openRel("README.md", nil, false)
	a.jumpToLocation(lsp.Location{URI: a.proj.T.RelURI("README.md"), Line: 0, Character: 0})
	tt.Advance(100 * time.Millisecond)
	if pinned.Transient {
		t.Error("jump to a pinned doc demoted it to a preview")
	}
	if a.previewRel != "src/sub/deep.go" {
		t.Errorf("previewRel = %q after pinned jump, want untouched deep.go", a.previewRel)
	}
}

// rule 4 (programmatic): applyEdits (format/rename/organize
// imports path) pins the edited preview.
func TestApplyEditsPinsPreview(t *testing.T) {
	a, _ := openTreeApp(t)
	d := a.openPreviewRel("src/top.go", nil)
	if d == nil || !d.Transient {
		t.Fatalf("top.go not transient: %+v", d)
	}
	a.applyEdits([]lsp.Edit{{
		URI: d.URI(), StartLine: 0, StartChar: 0, EndLine: 0, EndChar: 1,
		Encoding: "utf-8", NewText: "X",
	}})
	if d.Transient {
		t.Error("programmatic applyEdits should pin the preview (T-0071 rule 4)")
	}
	if a.previewRel != "" {
		t.Errorf("previewRel = %q after applyEdits pin, want empty", a.previewRel)
	}
}

// rule 7: saveAs lands pinned — Transient clears and the
// preview slot is cleared (not transferred to the new rel).
func TestSaveAsPinsPreview(t *testing.T) {
	a, _ := openTreeApp(t)
	d := a.openPreviewRel("src/top.go", nil)
	if d == nil || !d.Transient {
		t.Fatalf("top.go not transient: %+v", d)
	}
	root := a.proj.T.RootAbs()
	a.saveAsDialog = func(string) (string, bool) {
		return filepath.Join(root, "saved.go"), true
	}
	if !a.runCommandByID("workbench.action.files.saveAs") {
		t.Fatal("saveAs command not registered")
	}
	if d.Transient {
		t.Error("saveAs landing should be pinned (T-0071 rule 7)")
	}
	if a.previewRel != "" {
		t.Errorf("previewRel = %q after saveAs, want cleared (not transferred)", a.previewRel)
	}
	if got := a.activeRel.Peek(); got != "saved.go" {
		t.Fatalf("activeRel = %q after saveAs, want saved.go", got)
	}
	if _, err := os.Stat(filepath.Join(root, "saved.go")); err != nil {
		t.Fatalf("saved.go not written: %v", err)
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

// Middle-click directly on a tab's close ("×") button also closes the tab.
func TestMiddleClickOnTabCloseButtonClosesTab(t *testing.T) {
	a, tt := openTreeApp(t)
	a.openRel("src/top.go", nil, false)
	a.openRel("README.md", nil, false)
	tt.Advance(150 * time.Millisecond)

	rect, ok := tt.Find("Close top.go")
	if !ok {
		t.Fatalf("Close top.go button not found; texts=%q", tt.Texts())
	}
	center := ui.Point{X: rect.X + rect.W/2, Y: rect.Y + rect.H/2}
	tt.PressButton(center, 2, 1) // middle button
	tt.ReleaseButton(center, 2)
	tt.Advance(100 * time.Millisecond)
	if _, ok := a.bufs.Get("src/top.go"); ok {
		t.Error("middle-click on tab close button did not close top.go")
	}
	if _, ok := a.bufs.Get("README.md"); !ok {
		t.Error("middle-click on tab close button closed the wrong tab")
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

func menuHas(menu []string, item string) bool {
	for _, m := range menu {
		if m == item {
			return true
		}
	}
	return false
}

// Tab context menu: Keep Open pins a floating preview tab.
func TestTabMenuKeepOpenPinsPreview(t *testing.T) {
	a, tt := openTreeApp(t)
	d := a.openPreviewRel(".hidden/secret.txt", nil)
	if d == nil || !d.Transient {
		t.Fatalf("secret.txt not floating: %+v", d)
	}
	tt.Advance(150 * time.Millisecond)

	if err := tt.RightClick("secret.txt"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(50 * time.Millisecond)
	menu := tt.Menu()
	if !menuHas(menu, "Keep Open") {
		t.Fatalf("tab context menu = %v, want Keep Open", menu)
	}
	if menuHas(menu, "Make Preview") {
		t.Errorf("floating tab menu = %v, must not offer Make Preview", menu)
	}
	if err := tt.ChooseMenuItem("Keep Open"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if d.Transient {
		t.Error("Keep Open did not pin the preview tab")
	}
	if a.previewRel != "" {
		t.Errorf("previewRel = %q after Keep Open, want empty", a.previewRel)
	}
}

// Tab context menu: Make Preview floats a clean pinned tab.
func TestTabMenuMakePreviewFloatsCleanPinned(t *testing.T) {
	a, tt := openTreeApp(t)
	d := a.openRel(".hidden/secret.txt", nil, false)
	if d == nil || d.Transient {
		t.Fatalf("secret.txt not pinned: %+v", d)
	}
	tt.Advance(150 * time.Millisecond)

	if err := tt.RightClick("secret.txt"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(50 * time.Millisecond)
	menu := tt.Menu()
	if !menuHas(menu, "Make Preview") {
		t.Fatalf("tab context menu = %v, want Make Preview", menu)
	}
	if menuHas(menu, "Keep Open") {
		t.Errorf("pinned tab menu = %v, must not offer Keep Open", menu)
	}
	if err := tt.ChooseMenuItem("Make Preview"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if !d.Transient {
		t.Error("Make Preview did not float the pinned tab")
	}
	if a.previewRel != d.Rel {
		t.Errorf("previewRel = %q after Make Preview, want %q", a.previewRel, d.Rel)
	}
}

// A modified pinned tab's menu omits Make Preview instead of
// offering an action that only refuses with a toast.
func TestTabMenuOmitsMakePreviewForModifiedDoc(t *testing.T) {
	a, tt := openTreeApp(t)
	d := a.openRel(".hidden/secret.txt", nil, false)
	if d == nil || d.Transient {
		t.Fatalf("secret.txt not pinned: %+v", d)
	}
	d.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "x"})
	tt.Advance(150 * time.Millisecond)

	if err := tt.RightClick("secret.txt"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(50 * time.Millisecond)
	menu := tt.Menu()
	if menuHas(menu, "Make Preview") {
		t.Errorf("modified tab menu = %v, must omit Make Preview", menu)
	}
	if menuHas(menu, "Keep Open") {
		t.Errorf("modified pinned tab menu = %v, must not offer Keep Open", menu)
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
