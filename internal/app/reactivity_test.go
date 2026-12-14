package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// Batch34 W1 (T-0084A) regression tests: MyGo reactivity invariants
// for the ui.Show/Dynamic rebuild bugs, split-pane alignment, the
// keybindings Reset tombstone, overlay SearchField stability and
// window clamping. Each test also asserts the framework's static
// invariants (tt.Untracked / tt.StaticEffects) stay empty where the
// scenario mounts no editor widgets (editor mounts report through
// the framework's own tracking, covered by batch25's assertions).

func s1AssertClean(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) != 0 {
		t.Errorf("untracked signal reads: %v", u)
	}
	if u := tt.StaticEffects(); len(u) != 0 {
		t.Errorf("static effects: %v", u)
	}
}

func s1HasExact(tt *ui.Tester, s string) bool {
	for _, txt := range tt.Texts() {
		if txt == s {
			return true
		}
	}
	return false
}

func s1TextsJoin(tt *ui.Tester) string { return strings.Join(tt.Texts(), "\n") }

// The capsule row follows projects opening and closing in other
// windows: the count-changing DynamicOn key must re-render both sides.
func TestSharedCapsulesFollowOtherWindows(t *testing.T) {
	_, a, b, ttA, ttB := newSharedProjectApps(t, 1200)
	openBundleDir(t, a, bundleProjDir(t, "alpha", map[string]string{"a.txt": "a\n"}))
	ttA.Advance(150 * time.Millisecond)
	ttB.Advance(150 * time.Millisecond)
	if !s1HasExact(ttB, "alpha") {
		t.Fatalf("b lacks the foreign alpha capsule; texts=%q", ttB.Texts())
	}
	openBundleDir(t, b, bundleProjDir(t, "beta", map[string]string{"b.txt": "b\n"}))
	ttA.Advance(150 * time.Millisecond)
	ttB.Advance(150 * time.Millisecond)
	if !s1HasExact(ttA, "alpha") || !s1HasExact(ttA, "beta") {
		t.Fatalf("a lacks the merged capsules; texts=%q", ttA.Texts())
	}
	bB := b.activeBundle
	b.closeBundle(bB)
	ttA.Advance(150 * time.Millisecond)
	ttB.Advance(150 * time.Millisecond)
	// Closing a project keeps its chip pinned; removing the shortcut
	// drops it in every window.
	if !s1HasExact(ttA, "beta") {
		t.Fatalf("chip dropped when the project closed; texts=%q", ttA.Texts())
	}
	b.removeProjectShortcut(sessionKeyForDesc(bB.desc))
	ttA.Advance(150 * time.Millisecond)
	if s1HasExact(ttA, "beta") {
		t.Fatalf("removed shortcut still shown in a; texts=%q", ttA.Texts())
	}
	if !s1HasExact(ttA, "alpha") {
		t.Fatalf("alpha chip lost after the removal; texts=%q", ttA.Texts())
	}
	// Crossing the 1050px compact tier while staying >=900 rebuilds.
	ttA.Resize(1000, 800)
	ttA.Advance(150 * time.Millisecond)
	if !s1HasExact(ttA, "alpha") {
		t.Fatalf("capsules lost across compact tier; texts=%q", ttA.Texts())
	}
	s1AssertClean(t, ttA)
}

// Fix 1b: the narrow project panel follows a shortcut removed in
// another window while staying open.
func TestProjectsPanelRowRemoval(t *testing.T) {
	_, a, b, ttA, ttB := newSharedProjectApps(t, 800)
	openBundleDir(t, a, bundleProjDir(t, "alpha", map[string]string{"a.txt": "a\n"}))
	openBundleDir(t, b, bundleProjDir(t, "beta", map[string]string{"b.txt": "b\n"}))
	ttA.Advance(150 * time.Millisecond)
	ttB.Advance(150 * time.Millisecond)
	b.projectsOpen.Set(true)
	ttB.Advance(150 * time.Millisecond)
	if !b.projectsOpen.Peek() {
		t.Fatal("projects panel did not open")
	}
	for _, want := range []string{"alpha", "beta"} {
		if !s1HasExact(ttB, want) {
			t.Fatalf("panel row %q missing; texts=%q", want, ttB.Texts())
		}
	}
	a.removeProjectShortcut(sessionKeyForDesc(a.activeBundle.desc))
	ttB.Advance(150 * time.Millisecond)
	if !b.projectsOpen.Peek() {
		t.Fatal("panel closed when the other window removed a shortcut")
	}
	if s1HasExact(ttB, "alpha") {
		t.Fatalf("removed alpha row stayed in the open panel; texts=%q", ttB.Texts())
	}
	if !s1HasExact(ttB, "beta") {
		t.Fatalf("own row missing after the removal; texts=%q", ttB.Texts())
	}
	s1AssertClean(t, ttB)
}

// Fix 2a: pixel window resizes must not destroy/remount the split
// editors; only crossing the narrow threshold collapses panes.
func TestSplitResizeNoEditorRebuild(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("main.go", nil, false)
	a.openRel("note.md", nil, false)
	a.openRel("main.go", nil, false)
	a.runCommandByID("workbench.action.splitEditorRight")
	a.openRel("note.md", nil, false) // focused right group shows note.md
	tt.Advance(200 * time.Millisecond)
	if !a.editorEl.Valid() || !a.editorEl2.Valid() {
		t.Fatal("both pane editors should be mounted in split")
	}
	ed1, ed2 := a.editorEl, a.editorEl2

	tt.Resize(1150, 800)
	tt.Advance(150 * time.Millisecond)
	if a.editorEl != ed1 || a.editorEl2 != ed2 {
		t.Fatal("pixel resize remounted a split editor (Dynamic key must ignore sub-threshold widths)")
	}
	tt.Resize(840, 800)
	tt.Advance(200 * time.Millisecond)
	// Narrow: only the focused (right) pane renders.
	if !tt.HasText("crumb:note.md") || tt.HasText("crumb:main.go") {
		t.Fatalf("narrow collapse should show only focused pane; texts=%q", tt.Texts())
	}
	tt.Resize(1200, 800)
	tt.Advance(200 * time.Millisecond)
	if !tt.HasText("crumb:main.go") || !tt.HasText("crumb:note.md") {
		t.Fatalf("widening should restore both panes; texts=%q", tt.Texts())
	}
	s1AssertClean(t, tt)
}

// Fix 2b: sidebar (Ctrl+B path) and bottom-panel toggles must not
// destroy/remount the editor (mainArea/editorArea mount once).
func TestSidebarBottomTogglePreserveEditor(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("main.go", nil, false)
	tt.Advance(200 * time.Millisecond)
	if !a.editorEl.Valid() {
		t.Fatal("editor not mounted")
	}
	ed := a.editorEl

	a.sidebarVisible.Set(false)
	tt.Advance(150 * time.Millisecond)
	if a.editorEl != ed {
		t.Fatal("hiding the sidebar remounted the editor")
	}
	a.sidebarVisible.Set(true)
	tt.Advance(150 * time.Millisecond)
	if a.editorEl != ed {
		t.Fatal("showing the sidebar remounted the editor")
	}

	a.showProblems.Set(true)
	tt.Advance(200 * time.Millisecond)
	if !tt.HasText("PROBLEMS") {
		t.Fatalf("problems panel missing; texts=%q", tt.Texts())
	}
	if a.editorEl != ed {
		t.Fatal("opening Problems remounted the editor")
	}
	a.showProblems.Set(false)
	tt.Advance(150 * time.Millisecond)
	if a.editorEl != ed {
		t.Fatal("closing Problems remounted the editor")
	}
	s1AssertClean(t, tt)
}

// Fix 3 (settings): typing in the search field must not remount it
// or mutate signals inside ui.Dynamic; Esc from a focused regular
// button inside the card closes the panel (card-level OnKey).
func TestSettingsSearchKeepsFieldAndEscFromButton(t *testing.T) {
	a, tt, _, _ := openPanelProjectApp(t, "")
	panelOpen(t, tt)
	if !a.settingsOpen.Peek() {
		t.Fatal("settings did not open")
	}
	before := a.settingsInputEl
	if !before.Valid() {
		t.Fatal("settings search field not mounted")
	}
	// Snapshot owned-write reports before typing: the assertion
	// below covers only writes DURING typing (project-open writes
	// from sibling-owned files predate it and are out of scope).
	writesBefore := len(tt.OwnedWrites())
	tt.Type("wrap")
	tt.Advance(200 * time.Millisecond)
	if a.settingsQuery.Peek() != "wrap" {
		t.Fatalf("settingsQuery = %q, want wrap", a.settingsQuery.Peek())
	}
	if a.settingsInputEl != before {
		t.Fatal("settings SearchField remounted on a keystroke")
	}
	if !a.settingsInputEl.Focused() {
		t.Fatal("settings SearchField lost focus while typing")
	}
	if !tt.HasText("Search Results") {
		t.Fatalf("search should switch the pane to results; texts=%q", tt.Texts())
	}
	// No signal writes in owned scopes DURING typing: the old
	// whole-card Dynamic mutated control signals via
	// panelSyncSignals on every keystroke rebuild.
	if w := tt.OwnedWrites()[writesBefore:]; len(w) != 0 {
		t.Errorf("signal writes inside owned scopes while typing (Dynamic mutation?): %v", w)
	}
	s1AssertClean(t, tt)

	// Esc with a regular button focused inside the card.
	if err := tt.Focus("Editor category"); err != nil {
		t.Fatalf("focus nav button: %v; texts=%q", err, tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(150 * time.Millisecond)
	if a.settingsOpen.Peek() {
		t.Fatal("Esc from a focused card button did not close Settings")
	}
}

// Fix 3 (keybindings): typing must not remount its SearchField.
func TestKeybindingsSearchKeepsField(t *testing.T) {
	a, tt, _ := kbSeedApp(t, `[{"key":"ctrl+alt+s","command":"workbench.action.files.save"}]`)
	kbOpenPage(t, a, tt)
	before := a.kbPageInputEl
	if !before.Valid() {
		t.Fatal("keybindings search field not mounted")
	}
	tt.Type("save")
	tt.Advance(200 * time.Millisecond)
	if a.kbPageQuery.Peek() != "save" {
		t.Fatalf("kbPageQuery = %q, want save", a.kbPageQuery.Peek())
	}
	if a.kbPageInputEl != before {
		t.Fatal("keybindings SearchField remounted on a keystroke")
	}
	if !a.kbPageInputEl.Focused() {
		t.Fatal("keybindings SearchField lost focus while typing")
	}
	s1AssertClean(t, tt)
}

// Fix 5: unbinding Ctrl+S then Reset must restore the default save
// chord immediately — the old manual tombstone loop re-registered a
// no-op for the previously bound chord after the defaults, leaving
// Ctrl+S dead until restart.
func TestKeybindingsResetRestoresDefaultSave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keybindings.json")
	if err := os.WriteFile(path, []byte(`[{"key":"ctrl+s","command":"-workbench.action.files.save"}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VSGO_KEYBINDINGS", path)

	a, tt := openGitFixture(t)
	doc := a.openRel("main.go", nil, false)
	if doc == nil {
		t.Fatal("main.go did not open")
	}
	tt.Advance(200 * time.Millisecond)
	doc.Buffer.Set("package main // s1 dirty\n")
	if !doc.Buffer.Modified() {
		t.Fatal("buffer should be modified")
	}
	// Unbound: Ctrl+S must NOT save.
	tt.Key(ui.Cmd, ui.KeyS)
	tt.Advance(150 * time.Millisecond)
	if !doc.Buffer.Modified() {
		t.Fatal("Ctrl+S saved despite the -command unbind row")
	}
	// Reset the command's rows, then reload.
	if err := a.resetUserKeybinding("workbench.action.files.save"); err != nil {
		t.Fatal(err)
	}
	a.requestKeybindingsReload()
	tt.Advance(250 * time.Millisecond)
	if len(a.keybinds) != 0 {
		t.Fatalf("keybinds after reset+reload = %+v, want none", a.keybinds)
	}
	// Default chord lives again, in the same session.
	tt.Key(ui.Cmd, ui.KeyS)
	tt.Advance(200 * time.Millisecond)
	if doc.Buffer.Modified() {
		t.Fatal("Ctrl+S still dead after Reset+reload (tombstone regression)")
	}
	onDisk, err := os.ReadFile(filepath.Join(a.proj.T.RootAbs(), "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(onDisk), "s1 dirty") {
		t.Fatalf("disk content missing edit: %q", onDisk[:min(60, len(onDisk))])
	}
}

// Fix 4: overlay cards clamp to the window at small sizes.
func TestOverlayCardsClampToWindow(t *testing.T) {
	a, tt, _, _ := openPanelProjectApp(t, "")
	tt.Resize(700, 450)
	tt.Advance(150 * time.Millisecond)
	panelOpen(t, tt)
	tt.Advance(150 * time.Millisecond)
	if rect, ok := tt.Find("Settings"); !ok {
		t.Fatalf("settings card not found; texts=%q", tt.Texts())
	} else if rect.W > 700-16 || rect.H > 450-16 {
		t.Errorf("settings card rect = %v, overflows the 700x450 window", rect)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(150 * time.Millisecond)

	kbOpenPage(t, a, tt)
	tt.Advance(150 * time.Millisecond)
	// The card title text sits inside the card; its rect must stay
	// well within the window at the clamped width.
	if rect, ok := tt.Find("Keyboard Shortcuts"); !ok {
		t.Fatalf("keybindings card not found; texts=%q", tt.Texts())
	} else if rect.X < 0 || rect.X+rect.W > 700 {
		t.Errorf("keybindings title rect = %v, outside the 700px window", rect)
	}
	// Picker card clamp: open the picker and check its input row
	// stays inside the window width.
	a.closeKeybindingsPage()
	tt.Advance(100 * time.Millisecond)
	a.openFilesPicker()
	tt.Advance(200 * time.Millisecond)
	if rect, ok := tt.Find("Search files by name"); ok && rect.X+rect.W > 700 {
		t.Errorf("picker search rect = %v, overflows the 700px window", rect)
	}
	s1AssertClean(t, tt)
}

// Fix 6: split-pane alignment — status bar and title follow the
// focused pane; Ctrl+W closes a showing Markdown preview tab before
// the source doc; overlay close returns focus to the right editor.
func TestSplitStatusTitlePreviewCloseAndFocus(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("main.go", nil, false)
	a.openRel("note.md", nil, false)
	a.openRel("main.go", nil, false) // left = main.go
	a.runCommandByID("workbench.action.splitEditorRight")
	a.openRel("note.md", nil, false) // second view in the focused right group
	a.focusGroupIndex(0)
	a.closeTabInGroup(a.groupAt(0), fileGroupTab("note.md").ID) // keep note.md only on the right
	a.focusGroupIndex(1)
	tt.Advance(200 * time.Millisecond)
	if a.focusedGroupIndex() != 1 || a.groupAt(1).activeRel() != "note.md" {
		t.Fatalf("precondition: focus=%d pane2=%q", a.focusedGroupIndex(), a.groupAt(1).activeRel())
	}
	// Title follows the focused (right) pane.
	if !strings.Contains(s1TextsJoin(tt), "note.md - ") {
		t.Fatalf("title should name the focused pane doc; texts=%q", tt.Texts())
	}
	// Status Ln/Col follows the focused pane's caret.
	left, _ := a.bufs.Get("main.go")
	right, _ := a.bufs.Get("note.md")
	left.State.GoTo(editor.Pos{Line: 2, Col: 0})
	right.State.GoTo(editor.Pos{Line: 0, Col: 0})
	tt.Advance(150 * time.Millisecond)
	if !strings.Contains(s1TextsJoin(tt), "Ln 1, Col 1") {
		t.Fatalf("status should show the right pane caret (Ln 1); texts=%q", tt.Texts())
	}
	a.focusPane(0)
	tt.Advance(150 * time.Millisecond)
	if !strings.Contains(s1TextsJoin(tt), "Ln 3, Col 1") {
		t.Fatalf("status should follow focus to the left pane (Ln 3); texts=%q", tt.Texts())
	}
	if !strings.Contains(s1TextsJoin(tt), "main.go - ") {
		t.Fatalf("title should follow focus to the left pane; texts=%q", tt.Texts())
	}
	a.focusPane(1)
	tt.Advance(150 * time.Millisecond)

	// Markdown preview tab in the right pane; Ctrl+W closes the
	// preview first, leaving the source doc open.
	if !a.runCommandByID("editor.action.markdownPreviewTab") {
		t.Fatal("markdownPreviewTab not registered")
	}
	tt.Advance(200 * time.Millisecond)
	if a.groupAt(1).Preview.Peek() != "note.md" {
		t.Fatalf("precondition: rightPreview=%q", a.groupAt(1).Preview.Peek())
	}
	if !a.runCommandByID("workbench.action.closeActiveEditor") {
		t.Fatal("closeActiveEditor not registered")
	}
	tt.Advance(150 * time.Millisecond)
	if a.groupAt(1).Preview.Peek() != "" {
		t.Fatalf("Ctrl+W left preview showing: %q", a.groupAt(1).Preview.Peek())
	}
	if _, ok := a.bufs.Get("note.md"); !ok {
		t.Fatal("Ctrl+W closed the .md source instead of its preview tab")
	}
	if a.groupAt(1).activeRel() != "note.md" {
		t.Fatalf("right group active = %q after preview close, want note.md", a.groupAt(1).activeRel())
	}
	// Second Ctrl+W now closes the source doc.
	if !a.runCommandByID("workbench.action.closeActiveEditor") {
		t.Fatal("closeActiveEditor not registered (2nd)")
	}
	tt.Advance(150 * time.Millisecond)
	if _, ok := a.bufs.Get("note.md"); ok {
		t.Fatal("second Ctrl+W should close the source doc")
	}

	// Overlay close returns focus to the focused pane's editor:
	// reopen note.md in the right pane, focus right, cycle the
	// picker open/closed, and expect the RIGHT editor focused.
	a.openRel("note.md", nil, false) // routes to focused (right) pane
	tt.Advance(200 * time.Millisecond)
	if a.groupAt(1).activeRel() != "note.md" {
		t.Fatalf("precondition: pane2=%q, want note.md reopened right", a.groupAt(1).activeRel())
	}
	a.focusPane(1)
	tt.Advance(100 * time.Millisecond)
	a.closePicker()
	tt.Advance(100 * time.Millisecond)
	if !a.editorEl2.Valid() || !a.editorEl2.Focused() {
		t.Fatalf("closePicker should refocus the right editor: valid=%v focused=%v",
			a.editorEl2.Valid(), a.editorEl2.Focused())
	}
	if a.editorEl.Focused() {
		t.Fatal("focus went to the LEFT editor instead of the focused right pane")
	}
}
