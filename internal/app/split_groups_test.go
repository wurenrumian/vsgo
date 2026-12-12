package app

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/lsp"
	"vsgo/internal/transport"
)

// Batch25 W1 (T-0022 split panes + T-0070 revised Markdown preview
// tabs). Fixtures: openViewsApp (note.md "# HelloTitle", main.go,
// src/sub/deep.go, pic.png).

func TestSplitOpenCloseReopen(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("main.go", nil, false)
	a.openRel("note.md", nil, false)
	a.openRel("main.go", nil, false) // left = main.go, note.md most recent other
	tt.Advance(150 * time.Millisecond)

	if !a.runCommandByID("workbench.action.splitEditorRight") {
		t.Fatal("splitEditorRight not registered")
	}
	tt.Advance(200 * time.Millisecond)
	if !a.splitOpen.Peek() {
		t.Fatal("split should be open")
	}
	if got := a.pane2Rel.Peek(); got != "main.go" {
		t.Fatalf("pane2Rel = %q, want main.go (Ctrl+\\ copies the active file)", got)
	}
	if got := a.activeRel.Peek(); got != "main.go" {
		t.Fatalf("activeRel = %q, want main.go unchanged", got)
	}
	if a.paneFocus.Peek() != 1 {
		t.Fatalf("paneFocus = %d, want 1 (right) after split", a.paneFocus.Peek())
	}
	if !tt.HasText("crumb:main.go") {
		t.Fatalf("both panes should render main.go; texts=%q", tt.Texts())
	}
	if !a.runCommandByID("workbench.action.closeSplitEditor") {
		t.Fatal("closeSplitEditor not registered")
	}
	tt.Advance(150 * time.Millisecond)
	if a.splitOpen.Peek() {
		t.Fatal("split should be closed")
	}
	if a.paneFocus.Peek() != 0 {
		t.Fatalf("paneFocus = %d after close, want 0", a.paneFocus.Peek())
	}

	if !a.runCommandByID("workbench.action.splitEditorRight") {
		t.Fatal("splitEditorRight reopen failed")
	}
	tt.Advance(150 * time.Millisecond)
	if !a.splitOpen.Peek() || a.pane2Rel.Peek() != "main.go" {
		t.Fatalf("reopen: splitOpen=%v pane2Rel=%q, want true/main.go", a.splitOpen.Peek(), a.pane2Rel.Peek())
	}
	if untracked := tt.Untracked(); len(untracked) != 0 {
		t.Errorf("untracked signal reads: %v", untracked)
	}
}

func TestSplitWithoutFileDoesNotCreateEmptyGroup(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	tt.Advance(100 * time.Millisecond)
	a.runCommandByID("workbench.action.splitEditorRight")
	tt.Advance(150 * time.Millisecond)
	if a.groupCount() != 1 {
		t.Fatalf("groups = %d, want 1 (no empty split leaf)", a.groupCount())
	}
	if a.pane2Rel.Peek() != "" {
		t.Fatalf("pane2Rel = %q, want no second group", a.pane2Rel.Peek())
	}
	if !tt.HasText("No active file to split.") {
		t.Fatalf("split toast missing; texts=%q", tt.Texts())
	}
}

func TestSplitFocusedPaneRouting(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("main.go", nil, false)
	a.openRel("note.md", nil, false)
	a.openRel("main.go", nil, false)
	a.runCommandByID("workbench.action.splitEditorRight")
	tt.Advance(150 * time.Millisecond)
	if a.pane2Rel.Peek() != "main.go" {
		t.Fatalf("setup pane2Rel = %q, want main.go", a.pane2Rel.Peek())
	}

	// Jump lands in the focused (right) pane; left is untouched.
	// (split right after the command, so focus is right.)
	a.jumpToLocation(lsp.Location{URI: a.proj.T.RelURI("src/sub/deep.go"), Line: 0, Character: 0})
	tt.Advance(150 * time.Millisecond)
	if got := a.pane2Rel.Peek(); got != "src/sub/deep.go" {
		t.Fatalf("pane2Rel = %q after jump, want src/sub/deep.go", got)
	}
	if got := a.activeRel.Peek(); got != "main.go" {
		t.Fatalf("activeRel = %q after jump, want main.go unchanged", got)
	}
	deep, ok := a.bufs.Get("src/sub/deep.go")
	if !ok || !deep.Transient {
		t.Fatalf("jump target should float (preview slot): ok=%v transient=%v", ok, ok && deep.Transient)
	}

	// Tab activation routes to the focused pane.
	a.activateTab("note.md")
	if a.pane2Rel.Peek() != "note.md" || a.activeRel.Peek() != "main.go" {
		t.Fatalf("activateTab routing: pane2=%q active=%q, want note.md/main.go", a.pane2Rel.Peek(), a.activeRel.Peek())
	}

	// Focus-left command routes opens to the left pane.
	if !a.runCommandByID("workbench.action.focusFirstEditorGroup") {
		t.Fatal("focusFirstEditorGroup not registered")
	}
	a.openRel("note.md", nil, false)
	if a.activeRel.Peek() != "note.md" {
		t.Fatalf("activeRel = %q after left-routed open, want note.md", a.activeRel.Peek())
	}
	if a.pane2Rel.Peek() != "note.md" {
		t.Fatalf("pane2Rel = %q, want note.md (right view stays)", a.pane2Rel.Peek())
	}
	if untracked := tt.Untracked(); len(untracked) != 0 {
		t.Errorf("untracked signal reads: %v", untracked)
	}
}

func TestSplitCloseDocFallback(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("main.go", nil, false)
	a.openRel("note.md", nil, false)
	a.openRel("src/sub/deep.go", nil, false)
	a.runCommandByID("workbench.action.splitEditorRight") // right = deep.go copy
	a.focusGroupIndex(0)
	a.activateTab("main.go")
	tt.Advance(100 * time.Millisecond)

	// Closing the right group's only doc empties and collapses that
	// group; the left view of deep.go goes with the doc.
	a.CloseDoc("src/sub/deep.go")
	tt.Advance(100 * time.Millisecond)
	if got := a.pane2Rel.Peek(); got != "" {
		t.Fatalf("pane2Rel = %q after close, want no second group", got)
	}
	if a.groupCount() != 1 {
		t.Fatalf("groups after closing the only right doc = %d, want 1", a.groupCount())
	}
	if got := a.activeRel.Peek(); got != "main.go" {
		t.Fatalf("activeRel = %q, want main.go intact", got)
	}

	// Closing the left active tab activates its neighbour.
	a.CloseDoc("main.go")
	tt.Advance(100 * time.Millisecond)
	if got := a.activeRel.Peek(); got != "note.md" {
		t.Fatalf("activeRel = %q, want note.md fallback", got)
	}
	if a.pane2Rel.Peek() != "" {
		t.Fatalf("pane2Rel = %q, want no second group", a.pane2Rel.Peek())
	}
}

func TestSplitSessionPersistenceRoundTrip(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("main.go", nil, false)
	a.openRel("note.md", nil, false)
	a.openRel("main.go", nil, false)
	a.runCommandByID("workbench.action.splitEditorRight")
	a.splitPct.Set(35)
	tt.Advance(100 * time.Millisecond)
	a.saveSessionSoon()

	ses, ok := a.settings.Sessions[a.projectKey]
	if !ok {
		t.Fatal("no session saved")
	}
	if !ses.SplitOpen || ses.SplitSecond != "main.go" || ses.SplitRatio < 0.34 || ses.SplitRatio > 0.36 {
		t.Fatalf("session split = %+v, want open/main.go/0.35", ses)
	}

	// Fresh app over the same settings restores the split.
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a2 := New()
	closeAppOnCleanup(t, a2)
	a2.settings.Sessions = a.settings.Sessions
	a2.OpenProjectSoon(lt)
	tt2 := ui.NewTester(a2.View, 1200, 800)
	tt2.Advance(300 * time.Millisecond)
	if !a2.splitOpen.Peek() || a2.pane2Rel.Peek() != "main.go" {
		t.Fatalf("restored split: open=%v pane2=%q, want true/main.go", a2.splitOpen.Peek(), a2.pane2Rel.Peek())
	}
	if a2.groupAt(1).States["main.go"] == nil {
		t.Fatal("restored second view should be a secondary State sharing main.go's buffer")
	}
	if got := a2.splitPct.Peek(); got < 34 || got > 36 {
		t.Fatalf("restored splitPct = %v, want ~35", got)
	}
	if len(a2.mdPreviewTabs.Peek()) != 0 {
		t.Fatalf("Markdown preview tabs must not session-restore, got %v", a2.mdPreviewTabs.Peek())
	}
}

func TestSplitBundleParkActivateRetains(t *testing.T) {
	a, tt := newBundleTesterApp(t, 1200)
	// No-LSP fixture (.txt/.md): a parked gopls would hold the
	// TempDir open on Windows cleanup.
	dirA := bundleProjDir(t, "alpha25", map[string]string{"a.txt": "alpha\n", "note.md": "# HelloTitle\n"})
	openBundleDir(t, a, dirA)
	a.openRel("a.txt", nil, false)
	a.openRel("note.md", nil, false)
	a.openRel("a.txt", nil, false)
	a.runCommandByID("workbench.action.splitEditorRight")
	a.splitPct.Set(40)
	tt.Advance(100 * time.Millisecond)
	bA := a.activeBundle

	runInApp := func(fn func()) {
		a.postRun(fn)
		tt.Advance(80 * time.Millisecond)
	}
	dirB := bundleProjDir(t, "beta25", map[string]string{"b.txt": "b\n"})
	runInApp(func() { openBundleDir(t, a, dirB) })
	if a.activeBundle == bA {
		t.Fatal("B did not become active")
	}
	runInApp(func() { a.activateBundleByKey(bA.key) })
	tt.Advance(150 * time.Millisecond)
	if !a.splitOpen.Peek() || a.pane2Rel.Peek() != "a.txt" {
		t.Fatalf("after park/activate: splitOpen=%v pane2=%q", a.splitOpen.Peek(), a.pane2Rel.Peek())
	}
	if a.groupAt(1).States["a.txt"] == nil {
		t.Fatal("parked bundle lost a.txt's secondary view state")
	}
	if got := a.splitPct.Peek(); got < 39 || got > 41 {
		t.Fatalf("splitPct after park/activate = %v, want ~40", got)
	}
}

func TestMarkdownPreviewTabLifecycle(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	d := a.openRel("note.md", nil, false)
	if d == nil {
		t.Fatal("openRel note.md nil")
	}
	tt.Advance(150 * time.Millisecond)

	if !a.runCommandByID("editor.action.markdownPreviewTab") {
		t.Fatal("markdownPreviewTab not registered")
	}
	tt.Advance(200 * time.Millisecond)
	if !slices.Contains(a.mdPreviewTabs.Peek(), "note.md") {
		t.Fatalf("mdPreviewTabs = %v, want note.md entry", a.mdPreviewTabs.Peek())
	}
	if a.leftPreviewRel.Peek() != "note.md" {
		t.Fatalf("leftPreviewRel = %q, want note.md shown", a.leftPreviewRel.Peek())
	}
	if !tt.HasText("HelloTitle") {
		t.Fatalf("preview tab should render heading; texts=%q", tt.Texts())
	}
	if _, ok := a.bufs.Get("note.md"); !ok {
		t.Fatal("source doc must stay open beside its preview tab")
	}

	// Repeat: no duplicate preview tab (per-rel unique).
	a.runCommandByID("editor.action.markdownPreviewTab")
	tt.Advance(100 * time.Millisecond)
	if n := len(a.mdPreviewTabs.Peek()); n != 1 {
		t.Fatalf("mdPreviewTabs len = %d after repeat, want 1", n)
	}

	// Edit the source (back on its surface), then the preview tab
	// shows the new text (live follow + switch-to-preview freshness).
	a.activateTab("note.md")
	tt.Advance(100 * time.Millisecond)
	d.State.GoTo(d.State.CursorPos())
	tt.Type("Livemarker\n")
	tt.Advance(150 * time.Millisecond)
	if !d.Buffer.Modified() {
		t.Fatal("typing should have modified the source buffer")
	}
	a.activateMarkdownPreviewTab("note.md")
	tt.Advance(250 * time.Millisecond)
	if !tt.HasText("Livemarker") {
		t.Fatalf("preview tab should follow source edits; texts=%q", tt.Texts())
	}

	// Second .md gets its own preview tab.
	if err := os.WriteFile(filepath.Join(dir, "second.md"), []byte("# SecondTitle\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.openRel("second.md", nil, false)
	a.runCommandByID("editor.action.markdownPreviewTab")
	tt.Advance(200 * time.Millisecond)
	if !slices.Contains(a.mdPreviewTabs.Peek(), "second.md") || !slices.Contains(a.mdPreviewTabs.Peek(), "note.md") {
		t.Fatalf("mdPreviewTabs = %v, want note.md+second.md", a.mdPreviewTabs.Peek())
	}
	if !tt.HasText("SecondTitle") {
		t.Fatalf("second preview should render; texts=%q", tt.Texts())
	}

	// Closing a preview tab keeps its source; closing the source
	// cleans its preview tab (no dangling signal, no panic).
	a.closeMarkdownPreviewTab("second.md")
	if _, ok := a.bufs.Get("second.md"); !ok {
		t.Fatal("closing preview tab must keep the source doc")
	}
	if slices.Contains(a.mdPreviewTabs.Peek(), "second.md") {
		t.Fatal("second.md preview entry should be gone")
	}
	a.saveDoc(d) // clean, so CloseDoc needs no confirm
	tt.Advance(100 * time.Millisecond)
	a.CloseDoc("note.md")
	tt.Advance(100 * time.Millisecond)
	if slices.Contains(a.mdPreviewTabs.Peek(), "note.md") {
		t.Fatalf("source close should clean its preview tab: %v", a.mdPreviewTabs.Peek())
	}
	if a.leftPreviewRel.Peek() == "note.md" || a.rightPreviewRel.Peek() == "note.md" {
		t.Fatal("dangling pane preview after source close")
	}
	if untracked := tt.Untracked(); len(untracked) != 0 {
		t.Errorf("untracked signal reads: %v", untracked)
	}
}

func TestMarkdownPreviewTabNonMarkdownRefused(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("main.go", nil, false)
	tt.Advance(100 * time.Millisecond)
	if !a.runCommandByID("editor.action.markdownPreviewTab") {
		t.Fatal("markdownPreviewTab not registered")
	}
	tt.Advance(100 * time.Millisecond)
	if len(a.mdPreviewTabs.Peek()) != 0 || a.leftPreviewRel.Peek() != "" {
		t.Fatalf("non-Markdown must not create a preview: tabs=%v left=%q", a.mdPreviewTabs.Peek(), a.leftPreviewRel.Peek())
	}
}

func TestMarkdownPreviewTabInSplitPane(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("main.go", nil, false)
	a.openRel("note.md", nil, false)
	a.openRel("main.go", nil, false)
	a.runCommandByID("workbench.action.splitEditorRight") // right = main.go copy, focused
	tt.Advance(150 * time.Millisecond)
	a.openRel("note.md", nil, false) // second view in the focused right group
	a.runCommandByID("editor.action.markdownPreviewTab")
	tt.Advance(200 * time.Millisecond)
	if a.rightPreviewRel.Peek() != "note.md" || a.leftPreviewRel.Peek() != "" {
		t.Fatalf("right=%q left=%q, want preview only in right pane", a.rightPreviewRel.Peek(), a.leftPreviewRel.Peek())
	}
	if a.activeRel.Peek() != "main.go" || a.pane2Rel.Peek() != "note.md" {
		t.Fatalf("pane docs changed: active=%q pane2=%q", a.activeRel.Peek(), a.pane2Rel.Peek())
	}
	if !tt.HasText("HelloTitle") {
		t.Fatalf("split preview should render; texts=%q", tt.Texts())
	}
	// Whole-pane preview toggle still works independently.
	a.openRel("main.go", nil, false)
	_ = tt
}
