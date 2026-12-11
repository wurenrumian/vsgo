package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
	"vsgo/internal/settings"
	"vsgo/internal/transport"
)

func TestSecondaryEditorSharesBufferWithIndependentCarets(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	doc := a.openRel("main.go", nil, false)
	if doc == nil {
		t.Fatal("openRel(main.go) nil")
	}
	a.splitEditorRight()
	tt.Advance(150 * time.Millisecond)

	left, right := a.groupAt(0), a.groupAt(1)
	if left == nil || right == nil {
		t.Fatal("expected two groups")
	}
	rightState := right.States["main.go"]
	if rightState == nil {
		t.Fatal("right group has no secondary State")
	}
	if rightState == doc.State {
		t.Fatal("secondary view reused the primary State")
	}
	if rightState.Buffer != doc.Buffer {
		t.Fatal("secondary State does not share the doc Buffer")
	}

	// Editing through the secondary view changes the shared buffer and
	// is visible from the primary view.
	rightState.GoTo(editor.Pos{Line: 1, Col: 0})
	rightState.Run(editor.Newline)
	tt.Advance(50 * time.Millisecond)
	if !doc.Buffer.Modified() {
		t.Fatal("edit through the secondary view did not modify the shared buffer")
	}
	if got := doc.Buffer.String(); got == "" || got == "package main\n\nfunc main() {}\n" {
		t.Fatalf("buffer text did not change: %q", got)
	}
	doc.State.GoTo(editor.Pos{Line: 3, Col: 1})
	if got := doc.State.CursorPos(); got.Line != 3 || got.Col != 1 {
		t.Fatalf("primary caret moved with the secondary edit: %+v", got)
	}
	if pos := rightState.CursorPos(); pos.Line != 2 {
		t.Fatalf("secondary caret = %+v, want line 2 after the inserted line", pos)
	}

	// Scroll and selection stay per view.
	doc.State.GoTo(editor.Pos{Line: 0, Col: 0})
	rightState.GoTo(editor.Pos{Line: 2, Col: 0})
	if doc.State.CursorPos() == rightState.CursorPos() {
		t.Fatal("views share one caret")
	}
}

func TestSecondaryPromotesWhenPrimaryTabCloses(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	doc := a.openRel("main.go", nil, false)
	a.splitEditorRight()
	tt.Advance(150 * time.Millisecond)
	left, right := a.groupAt(0), a.groupAt(1)
	promoted := right.States["main.go"]
	if promoted == nil {
		t.Fatal("right secondary State missing")
	}
	promoted.Run(editor.Newline)
	if !doc.Buffer.Modified() {
		t.Fatal("precondition: buffer modified")
	}

	a.focusGroup(left)
	a.closeTabInGroup(left, fileGroupTab("main.go").ID)
	tt.Advance(100 * time.Millisecond)
	if a.primaryGroup["main.go"] != right.ID {
		t.Fatalf("primaryGroup = %d, want promoted right group %d", a.primaryGroup["main.go"], right.ID)
	}
	if doc.State != promoted {
		t.Fatal("promoted view did not become doc.State")
	}
	if _, ok := right.States["main.go"]; ok {
		t.Fatal("promoted secondary State is still in the group map")
	}
	if !doc.Buffer.Modified() {
		t.Fatal("promotion lost the unsaved edit")
	}
	if _, ok := a.bufs.Get("main.go"); !ok {
		t.Fatal("promotion closed the doc")
	}
}

func TestPromotionWithThreeGroups(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	doc := a.openRel("main.go", nil, false)
	a.splitEditorRight()
	a.splitEditorDown() // three groups all showing main.go
	tt.Advance(200 * time.Millisecond)
	if a.groupCount() != 3 {
		t.Fatalf("groups = %d, want 3", a.groupCount())
	}
	groups := a.leafGroups()
	primary := groups[0]
	if a.primaryGroup["main.go"] != primary.ID {
		t.Fatalf("precondition primary = %d, want %d", a.primaryGroup["main.go"], primary.ID)
	}
	survivors := 0
	for _, g := range groups[1:] {
		if g.States["main.go"] != nil {
			survivors++
		}
	}
	if survivors != 2 {
		t.Fatalf("secondary views = %d, want 2", survivors)
	}
	doc.State.Run(editor.Newline)
	a.focusGroup(primary)
	a.closeGroup(primary)
	tt.Advance(200 * time.Millisecond)
	if a.groupCount() != 2 {
		t.Fatalf("groups after close = %d, want 2", a.groupCount())
	}
	if !doc.Buffer.Modified() {
		t.Fatal("edits were lost when the primary group closed")
	}
	if a.primaryGroup["main.go"] == 0 {
		t.Fatal("no group was promoted to primary")
	}
	for _, g := range a.leafGroups() {
		if _, ok := g.fileTab("main.go"); !ok {
			t.Fatalf("surviving group %d lost main.go", g.ID)
		}
	}
}

func TestClosePrimaryGroupPromotesRemainingView(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	doc := a.openRel("main.go", nil, false)
	a.splitEditorRight()
	tt.Advance(150 * time.Millisecond)
	left, right := a.groupAt(0), a.groupAt(1)
	promoted := right.States["main.go"]
	if promoted == nil {
		t.Fatal("right secondary State missing")
	}
	promoted.Run(editor.Newline)
	a.focusGroup(left)
	a.closeGroup(left)
	tt.Advance(150 * time.Millisecond)
	if a.groupCount() != 1 {
		t.Fatalf("groups = %d, want 1", a.groupCount())
	}
	if doc.State != promoted {
		t.Fatal("closing the primary group did not promote the remaining view")
	}
	if a.primaryGroup["main.go"] != right.ID {
		t.Fatalf("primaryGroup = %d, want %d", a.primaryGroup["main.go"], right.ID)
	}
	if !doc.Buffer.Modified() {
		t.Fatal("promotion lost edits made in the secondary view")
	}
	if _, ok := a.bufs.Get("main.go"); !ok {
		t.Fatal("remaining view's doc was closed with its group")
	}
}

func TestSecondaryLastViewHonoursDirtyClose(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	doc := a.openRel("main.go", nil, false)
	a.splitEditorRight()
	tt.Advance(150 * time.Millisecond)
	right := a.groupAt(1)
	right.States["main.go"].Run(editor.Newline)
	if !doc.Buffer.Modified() {
		t.Fatal("precondition: buffer modified")
	}

	a.focusGroupIndex(0)
	a.closeTabInGroup(a.groupAt(0), fileGroupTab("main.go").ID) // promote; the empty left leaf collapses
	tt.Advance(100 * time.Millisecond)
	right = a.groupAt(0)

	prompts := 0
	a.closeDialog = func(*buffers.Doc) closeChoice { prompts++; return closeCancel }
	a.closeTabInGroup(right, fileGroupTab("main.go").ID)
	if prompts != 1 {
		t.Fatalf("dirty last view prompted %d times, want 1", prompts)
	}
	if _, ok := a.bufs.Get("main.go"); !ok {
		t.Fatal("cancel closed the last view")
	}
	a.closeDialog = func(*buffers.Doc) closeChoice { return closeDiscard }
	a.closeTabInGroup(right, fileGroupTab("main.go").ID)
	if _, ok := a.bufs.Get("main.go"); ok {
		t.Fatal("discard did not close the last view")
	}
}

func TestSecondaryPrefsAndDiagnosticsBroadcast(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	doc := a.openRel("main.go", nil, false)
	a.splitEditorRight()
	tt.Advance(150 * time.Millisecond)
	right := a.groupAt(1)
	st := right.States["main.go"]
	if st == nil {
		t.Fatal("secondary State missing")
	}

	var seen map[*editor.State]bool = map[*editor.State]bool{}
	a.forEachEditorState(doc, func(s *editor.State) { seen[s] = true })
	if len(seen) != 2 || !seen[doc.State] || !seen[st] {
		t.Fatalf("forEachEditorState saw %d states, want primary + secondary", len(seen))
	}

	on := true
	a.settings.EditorSoftWrap = &on
	a.applyEditorPrefs()
	if !doc.State.SoftWrap || !st.SoftWrap {
		t.Fatalf("soft wrap broadcast: primary=%v secondary=%v", doc.State.SoftWrap, st.SoftWrap)
	}
	bindings := a.editorBindings()
	a.refreshEditorBindings()
	if len(st.Bindings) != len(bindings) {
		t.Fatalf("secondary bindings = %d, want %d", len(st.Bindings), len(bindings))
	}

	a.applyDiffBase(doc, "package main\n", true)
	if doc.State.DiffBase == nil || st.DiffBase == nil {
		t.Fatalf("DiffBase broadcast: primary=%v secondary=%v", doc.State.DiffBase, st.DiffBase)
	}
	if doc.State.DiffBase != st.DiffBase {
		t.Fatal("views received separate DiffBase buffers for one doc")
	}
	a.applyDiffBase(doc, "", false)
	if doc.State.DiffBase != nil || st.DiffBase != nil {
		t.Fatal("clearing DiffBase did not reach every view")
	}
}

func TestSecondaryCopiesDeclarativeState(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	doc := a.openRel("main.go", nil, false)
	doc.State.HoverDelay = 123
	doc.State.NoPointerHover = true
	doc.State.NoDefinitionClick = true
	doc.State.NoDefinitionLink = true
	doc.State.GutterMarks = []editor.GutterMark{{Line: 1}}
	doc.State.LineBackgrounds = []editor.LineBackground{{First: 1, Last: 1}}
	a.splitEditorRight()
	tt.Advance(150 * time.Millisecond)
	sec := a.groupAt(1).States["main.go"]
	if sec == nil {
		t.Fatal("secondary State missing")
	}
	if sec.HoverDelay != doc.State.HoverDelay || !sec.NoPointerHover ||
		!sec.NoDefinitionClick || !sec.NoDefinitionLink {
		t.Fatalf("hover/definition flags = %+v, want copied", sec)
	}
	if len(sec.GutterMarks) != 1 || len(sec.LineBackgrounds) != 1 {
		t.Fatalf("decorations = %d/%d, want copied", len(sec.GutterMarks), len(sec.LineBackgrounds))
	}
}

func TestForEachEditorStateIgnoresInactiveBundleViews(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("main.go", nil, false)
	a.splitEditorRight()
	tt.Advance(150 * time.Millisecond)

	foreignBuf := editor.NewBuffer("foreign\n")
	foreign := &buffers.Doc{Rel: "main.go", Buffer: foreignBuf, State: &editor.State{Buffer: foreignBuf}}
	var seen []*editor.State
	a.forEachEditorState(foreign, func(st *editor.State) { seen = append(seen, st) })
	if len(seen) != 1 || seen[0] != foreign.State {
		t.Fatalf("inactive bundle visited %d views, want only its own State", len(seen))
	}
	for _, st := range seen {
		if st == a.activeDoc().State {
			t.Fatal("inactive bundle doc wrote through the active project's primary view")
		}
	}
}

func TestPendingJumpTargetsOnlyItsGroup(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	doc := a.openRel("main.go", nil, false)
	a.splitEditorRight()
	tt.Advance(150 * time.Millisecond)
	left, right := a.groupAt(0), a.groupAt(1)
	ls := doc.State
	rs := right.States["main.go"]
	ls.GoTo(editor.Pos{Line: 0, Col: 0})
	rs.GoTo(editor.Pos{Line: 0, Col: 0})

	a.markPendingGoto("main.go", editor.Pos{Line: 2, Col: 1}, left)
	right.bump()
	tt.Advance(100 * time.Millisecond)
	if got := rs.CursorPos(); got.Line != 0 || got.Col != 0 {
		t.Fatalf("unfocused view consumed the jump: %+v", got)
	}
	if _, ok := a.pendingGoto["main.go"]; !ok {
		t.Fatal("pending jump was consumed by the wrong group")
	}
	left.bump()
	tt.Advance(100 * time.Millisecond)
	if got := ls.CursorPos(); got.Line != 2 || got.Col != 1 {
		t.Fatalf("focused view did not consume the jump: %+v", got)
	}
	if _, ok := a.pendingGoto["main.go"]; ok {
		t.Fatal("pending jump survived its target group")
	}
}

func TestPushCurrentUsesFocusedView(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	doc := a.openRel("main.go", nil, false)
	a.splitEditorRight()
	tt.Advance(150 * time.Millisecond)
	right := a.groupAt(1)
	rs := right.States["main.go"]
	rs.GoTo(editor.Pos{Line: 2, Col: 2})
	doc.State.GoTo(editor.Pos{Line: 0, Col: 0})
	a.focusGroup(right)
	a.pushCurrent()
	if len(a.backStack) == 0 {
		t.Fatal("pushCurrent recorded nothing")
	}
	got := a.backStack[len(a.backStack)-1].pos
	if got != (editor.Pos{Line: 2, Col: 2}) {
		t.Fatalf("pushCurrent pos = %+v, want the focused secondary view", got)
	}
	if a.groupForState(doc, rs) != right {
		t.Fatal("groupForState did not map the secondary view to its group")
	}
}

func TestSecondarySessionRoundTripKeepsBothCursors(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("main.go", nil, false)
	a.splitEditorRight()
	tt.Advance(150 * time.Millisecond)
	_, right := a.groupAt(0), a.groupAt(1)
	doc := a.activeDoc()
	doc.State.GoTo(editor.Pos{Line: 0, Col: 2})
	right.States["main.go"].GoTo(editor.Pos{Line: 2, Col: 4})
	a.saveSessionSoon()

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
	if a2.groupCount() != 2 {
		t.Fatalf("restored groups = %d, want 2", a2.groupCount())
	}
	l2, r2 := a2.groupAt(0), a2.groupAt(1)
	if l2.activeRel() != "main.go" || r2.activeRel() != "main.go" {
		t.Fatalf("restored views = %q/%q, want main.go twice", l2.activeRel(), r2.activeRel())
	}
	d2, ok := a2.bufs.Get("main.go")
	if !ok {
		t.Fatal("restored doc missing")
	}
	if got := d2.State.CursorPos(); got.Line != 0 || got.Col != 2 {
		t.Fatalf("primary cursor = %+v, want 0:2", got)
	}
	if r2.States["main.go"] == nil {
		t.Fatal("restored right view is not a secondary State")
	}
	if got := r2.States["main.go"].CursorPos(); got.Line != 2 || got.Col != 4 {
		t.Fatalf("secondary cursor = %+v, want 2:4", got)
	}
	if l2.ID == r2.ID {
		t.Fatal("session collapsed both views into one group")
	}
}

func TestSecondarySnapshotCarriesPerViewCursor(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("main.go", nil, false)
	a.splitEditorRight()
	tt.Advance(150 * time.Millisecond)
	right := a.groupAt(1)
	a.activeDoc().State.GoTo(editor.Pos{Line: 2, Col: 1})
	right.States["main.go"].GoTo(editor.Pos{Line: 2, Col: 3})
	snap := a.captureLayoutSnapshot()
	if snap == nil || snap.First == nil || snap.Second == nil {
		t.Fatalf("snapshot = %+v", snap)
	}
	first := snap.First.Group.Tabs[0].Cursor
	second := snap.Second.Group.Tabs[0].Cursor
	if first == nil || second == nil || *first == *second {
		t.Fatalf("per-view cursors = %+v/%+v, want distinct", first, second)
	}
	if *first != (settings.FileCursor{Line: 2, Col: 1}) || *second != (settings.FileCursor{Line: 2, Col: 3}) {
		t.Fatalf("cursors = %+v/%+v", *first, *second)
	}
}

func TestSecondaryBareHelpersAreSafe(t *testing.T) {
	a := &App{}
	if st := a.newSecondaryEditorState(nil); st != nil {
		t.Fatalf("newSecondaryEditorState(nil) = %v", st)
	}
	var g *editorGroup
	if st := a.stateForGroupRel(g, "a.go"); st != nil {
		t.Fatalf("stateForGroupRel(nil) = %v", st)
	}
	a.releaseTabState(nil, groupTab{})
	a.dropRelState(nil, "a.go")
	a.forEachEditorState(nil, func(*editor.State) { t.Fatal("no callbacks without a doc") })
}
