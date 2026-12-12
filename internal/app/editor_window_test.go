package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
)

func mountEditorWindowTester(t *testing.T, a *App, ew *editorWindow) *ui.Tester {
	t.Helper()
	tt := ui.NewTester(func() { a.editorWindowView(ew) }, 900, 700)
	tt.Advance(150 * time.Millisecond)
	t.Cleanup(tt.Close)
	return tt
}

func groupTabRels(g *editorGroup) []string {
	var rels []string
	for _, tab := range g.Tabs {
		rels = append(rels, tab.Rel)
	}
	return rels
}

func TestEditorWindowDetachTakeoverAndSync(t *testing.T) {
	a, tt, _ := openCrossWindowApp(t)
	big := a.openRel("big.txt", nil, false)
	a.openRel("small.txt", nil, false)
	tt.Advance(200 * time.Millisecond)
	if big == nil || big.State == nil {
		t.Fatal("precondition: big.txt did not open")
	}
	g := a.focusedGroupPeek()
	windowsBefore := a.Orchestrator().len()

	if !a.detachTabToEditorWindow(g, fileGroupTab("big.txt")) {
		t.Fatal("detachTabToEditorWindow(big.txt) = false")
	}
	ew := a.editorWindowFor("big.txt")
	if ew == nil {
		t.Fatal("no editor window after detach")
	}
	tab := ew.activeTab()
	owns := tab != nil && tab.ownsPrimary
	sameState := tab != nil && tab.state == big.State
	if !owns || !sameState {
		t.Fatalf("sole view should take over doc.State: ownsPrimary=%v state==doc.State=%v", owns, sameState)
	}
	if tab == nil || tab.state == nil || tab.state.Buffer != big.Buffer {
		t.Fatal("editor window does not share the doc Buffer")
	}
	if got := groupTabRels(g); slices.Contains(got, "big.txt") || !slices.Contains(got, "small.txt") {
		t.Fatalf("group tabs after detach = %v, want small.txt only", got)
	}
	if d, ok := a.bufs.Get("big.txt"); !ok || d != big {
		t.Fatal("detach closed the Doc (bufs lost big.txt)")
	}
	if a.Orchestrator().len() != windowsBefore {
		t.Fatalf("workbench window count changed: %d -> %d", windowsBefore, a.Orchestrator().len())
	}
	// Re-opening the detached file in the host opens a second view
	// there (shared Buffer) without stealing native focus; the
	// editor window keeps its tab.
	a.activeEditorWindow = nil
	a.openRel("big.txt", nil, false)
	if got := groupTabRels(a.focusedGroupPeek()); !slices.Contains(got, "big.txt") {
		t.Fatalf("openRel should open a host view of the detached file: %v", got)
	}
	if ew.tabFor("big.txt") == nil {
		t.Fatal("host open must keep the editor window tab")
	}
	if a.activeEditorWindow != nil {
		t.Fatal("host open must not mark the editor window active")
	}

	// Both windows edit the same Buffer: typing in the editor window is
	// visible through the host doc, and undo is shared too.
	tab.state.GoTo(editor.Pos{Line: 0, Col: 0})
	ttEW := mountEditorWindowTester(t, a, ew)
	if !ttEW.HasText("big.txt") {
		t.Fatalf("editor window header missing big.txt: %v", ttEW.Texts())
	}
	ew.el.Focus()
	ttEW.Type("EWEDIT\n")
	ttEW.Advance(100 * time.Millisecond)
	if !big.Buffer.Modified() {
		t.Fatal("typing in editor window did not modify the shared buffer")
	}
	if got := big.Buffer.String(); !strings.HasPrefix(got, "EWEDIT\n") {
		t.Fatalf("buffer head = %q, want EWEDIT", got[:min(16, len(got))])
	}
	tab.state.Run(editor.Undo)
	ttEW.Advance(50 * time.Millisecond)
	if got := big.Buffer.String(); strings.HasPrefix(got, "EWEDIT") {
		t.Fatalf("undo in editor window did not affect shared buffer: %q", got[:min(16, len(got))])
	}

	// Return: tab back at its original index, no duplicate, same Doc.
	a.closeEditorWindow(ew, true)
	if len(a.orchestrator.editorWindows) != 0 {
		t.Fatalf("editor window record leaked: %d", len(a.orchestrator.editorWindows))
	}
	if got := groupTabRels(g); !slices.Equal(got, []string{"small.txt", "big.txt"}) {
		t.Fatalf("tabs after return = %v, want [small.txt big.txt] (host-opened slot kept)", got)
	}
	if d, ok := a.bufs.Get("big.txt"); !ok || d != big {
		t.Fatal("return replaced the Doc")
	}
	if tab.state != nil {
		t.Fatal("returned primary state should stay mounted as doc.State, not with the window")
	}
}

func TestEditorWindowDetachSecondaryWhenOtherGroupShows(t *testing.T) {
	a, tt, _ := openCrossWindowApp(t)
	doc := a.openRel("big.txt", nil, false)
	if doc == nil {
		t.Fatal("precondition: big.txt did not open")
	}
	a.splitEditorRight()
	tt.Advance(200 * time.Millisecond)
	left, right := a.groupAt(0), a.groupAt(1)
	if left == nil || right == nil {
		t.Fatal("expected two groups after split")
	}
	oldSecondary := right.States["big.txt"]
	if oldSecondary == nil || oldSecondary == doc.State {
		t.Fatal("precondition: right group should hold a secondary State")
	}

	if !a.detachTabToEditorWindow(right, fileGroupTab("big.txt")) {
		t.Fatal("detach from secondary group = false")
	}
	ew := a.editorWindowFor("big.txt")
	if ew == nil {
		t.Fatal("no editor window after detach")
	}
	tab := ew.activeTab()
	if tab != nil && tab.ownsPrimary {
		t.Fatal("editor window took doc.State while the left group still shows the file")
	}
	if tab == nil || tab.state == nil || tab.state == doc.State || tab.state == oldSecondary {
		t.Fatal("editor window must use its own fresh secondary State")
	}
	if tab.state.Buffer != doc.Buffer {
		t.Fatal("secondary editor window does not share the Buffer")
	}
	if _, ok := left.fileTab("big.txt"); !ok {
		t.Fatal("left group lost its big.txt tab on detach")
	}
	if slices.Contains(groupTabRels(right), "big.txt") {
		t.Fatal("right group kept big.txt after detach")
	}
	ewState := tab.state
	ewState.GoTo(editor.Pos{Line: 0, Col: 0})
	ewState.Run(editor.Newline)
	if !doc.Buffer.Modified() {
		t.Fatal("edit through editor-window secondary did not modify shared buffer")
	}

	// The right group was pruned on detach, so return falls back to the
	// focused group without duplicating the tab.
	a.closeEditorWindow(ew, true)
	count := 0
	for _, gr := range a.leafGroups() {
		if _, ok := gr.fileTab("big.txt"); ok {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("big.txt tabs after return = %d, want exactly 1", count)
	}
	if a.wiredStates[ewState] {
		t.Fatal("discarded secondary State still wired after return")
	}
	if doc.State == ewState {
		t.Fatal("discarded secondary became doc.State")
	}
}

func TestEditorWindowSaveFromEditorWindow(t *testing.T) {
	a, _, dir := openCrossWindowApp(t)
	doc := a.openRel("small.txt", nil, false)
	if doc == nil {
		t.Fatal("precondition: small.txt did not open")
	}
	g := a.focusedGroupPeek()
	if !a.detachTabToEditorWindow(g, fileGroupTab("small.txt")) {
		t.Fatal("detach small.txt = false")
	}
	ew := a.editorWindowFor("small.txt")
	ew.activeTab().state.GoTo(editor.Pos{Line: 0, Col: 0})
	ttEW := mountEditorWindowTester(t, a, ew)
	ew.el.Focus()
	ttEW.Type("SAVEDMARK\n")
	ttEW.Advance(100 * time.Millisecond)
	if !doc.Buffer.Modified() {
		t.Fatal("precondition: buffer should be dirty")
	}
	if !a.saveDoc(doc) {
		t.Fatal("saveDoc from editor window failed")
	}
	if doc.Buffer.Modified() {
		t.Fatal("buffer still modified after saveDoc")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "small.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(raw), "SAVEDMARK\n") {
		t.Fatalf("disk head = %q, want SAVEDMARK", string(raw)[:min(16, len(raw))])
	}
}

func TestEditorWindowExcludedFromSessionAndWindows(t *testing.T) {
	a, tt, _ := openCrossWindowApp(t)
	a.openRel("big.txt", nil, false)
	a.openRel("small.txt", nil, false)
	tt.Advance(150 * time.Millisecond)
	o := a.Orchestrator()
	o.ensureRegistered(a)
	before := o.len()
	g := a.focusedGroupPeek()
	if !a.detachTabToEditorWindow(g, fileGroupTab("big.txt")) {
		t.Fatal("detach = false")
	}
	if o.len() != before || len(o.editorWindows) != 1 {
		t.Fatalf("len=%d editorWindows=%d, want %d/1", o.len(), len(o.editorWindows), before)
	}
	if states := o.captureAllWindows(); len(states) != before {
		t.Fatalf("Windows snapshot = %d entries, want %d (editor window must not enter it)", len(states), before)
	}
	a.saveSessionSoon()
	sess := a.settings.Sessions[a.currentSessionKey()]
	if slices.Contains(sess.OpenFiles, "big.txt") {
		t.Fatalf("detached big.txt leaked into session OpenFiles: %v", sess.OpenFiles)
	}
	if !slices.Contains(sess.OpenFiles, "small.txt") {
		t.Fatalf("small.txt missing from session: %v", sess.OpenFiles)
	}

	// Quit flush returns the tab first, so the flushed session keeps it.
	o.flushAllWindows()
	if len(o.editorWindows) != 0 {
		t.Fatalf("flush left %d editor windows open", len(o.editorWindows))
	}
	if _, ok := g.fileTab("big.txt"); !ok {
		t.Fatal("big.txt tab not returned by flushAllWindows")
	}
	sess = a.settings.Sessions[a.currentSessionKey()]
	if !slices.Contains(sess.OpenFiles, "big.txt") {
		t.Fatalf("flushed session lost returned big.txt: %v", sess.OpenFiles)
	}
}

func TestEditorWindowQuitConfirmOnceForDetached(t *testing.T) {
	a, _, _ := openCrossWindowApp(t)
	big := a.openRel("big.txt", nil, false)
	small := a.openRel("small.txt", nil, false)
	g := a.focusedGroupPeek()
	if !a.detachTabToEditorWindow(g, fileGroupTab("big.txt")) {
		t.Fatal("detach = false")
	}
	big.State.Run(editor.Newline)
	small.State.Run(editor.Newline)
	if len(a.dirtyDocs()) != 2 {
		t.Fatalf("dirtyDocs = %d, want 2 (detached doc must stay visible)", len(a.dirtyDocs()))
	}
	confirms := 0
	a.confirmDialog = func(string, string) bool { confirms++; return true }
	if !a.confirmQuit() {
		t.Fatal("confirmQuit = false")
	}
	if confirms != 2 {
		t.Fatalf("confirmDialog calls = %d, want 2 (one per dirty doc, detached included once)", confirms)
	}
}

func TestEditorWindowRejectsNonFileAndExternal(t *testing.T) {
	a, _, _ := openCrossWindowApp(t)
	a.openRel("big.txt", nil, false)
	g := a.focusedGroupPeek()
	g.addTab(diffGroupTab("big.txt"))
	if a.detachTabToEditorWindow(g, diffGroupTab("big.txt")) {
		t.Fatal("detach accepted a diff tab")
	}
	ext := fileGroupTab(buffers.KeyForExternal("/tmp/outside.txt"))
	g.addTab(ext)
	if a.detachTabToEditorWindow(g, ext) {
		t.Fatal("detach accepted an external tab")
	}
	if a.editorWindowFor("big.txt") != nil {
		t.Fatal("editor window created for a rejected detach")
	}
}

func TestEditorWindowCommandMove(t *testing.T) {
	a, tt, _ := openCrossWindowApp(t)
	a.openRel("big.txt", nil, false)
	tt.Advance(150 * time.Millisecond)
	if !a.runCommandByID("workbench.action.moveEditorToNewWindow") {
		t.Fatal("moveEditorToNewWindow command not registered")
	}
	if a.editorWindowFor("big.txt") == nil {
		t.Fatal("command did not open an editor window")
	}
	if _, ok := a.focusedGroupPeek().fileTab("big.txt"); ok {
		t.Fatal("tab still in group after command detach")
	}
}

func TestEditorWindowOpenStandalone(t *testing.T) {
	a, _, _ := openCrossWindowApp(t)
	d, err := a.bufs.Open("big.txt")
	if err != nil || d == nil || d.State == nil {
		t.Fatalf("precondition: bufs.Open(big.txt) = %v, %v", d, err)
	}
	a.wireEditor(d)
	ew := a.openEditorWindow("big.txt", 0, 0)
	if ew == nil {
		t.Fatal("openEditorWindow returned nil for an open doc")
	}
	if wt := ew.activeTab(); wt == nil || wt.ownsPrimary || wt.state == d.State || wt.state.Buffer != d.Buffer {
		t.Fatal("standalone editor window must use a secondary State sharing the Buffer")
	}
	if again := a.openEditorWindow("big.txt", 0, 0); again != ew {
		t.Fatal("second openEditorWindow minted a duplicate window")
	}
	a.closeEditorWindow(ew, false)
	if a.editorWindowFor("big.txt") != nil {
		t.Fatal("editor window record leaked after close")
	}
}

func failEditorNative(ew *editorWindow) *mygo.Window { return nil }

func TestEditorWindowDetachRollbackOnNativeFailure(t *testing.T) {
	a, tt, _ := openCrossWindowApp(t)
	big := a.openRel("big.txt", nil, false)
	a.openRel("small.txt", nil, false)
	tt.Advance(200 * time.Millisecond)
	g := a.focusedGroupPeek()
	origState := big.State
	a.Orchestrator().openEditorNative = failEditorNative

	if a.detachTabToEditorWindow(g, fileGroupTab("big.txt")) {
		t.Fatal("detach with failing native opener = true")
	}
	if len(a.orchestrator.editorWindows) != 0 {
		t.Fatalf("editor window record leaked: %d", len(a.orchestrator.editorWindows))
	}
	if got := groupTabRels(g); !slices.Equal(got, []string{"big.txt", "small.txt"}) {
		t.Fatalf("tabs after rollback = %v, want [big.txt small.txt]", got)
	}
	if big.State != origState {
		t.Fatal("rollback replaced doc.State")
	}
	if a.primaryGroup["big.txt"] != g.ID {
		t.Fatalf("primaryGroup = %d, want %d after rollback", a.primaryGroup["big.txt"], g.ID)
	}
	if !a.wiredStates[origState] {
		t.Fatal("doc.State unwired after rollback")
	}
	if d, ok := a.bufs.Get("big.txt"); !ok || d != big {
		t.Fatal("rollback lost the Doc")
	}
	if st := a.ensureStateForTab(g, fileGroupTab("big.txt")); st != origState {
		t.Fatal("group view does not resolve to the restored primary State")
	}
}

func TestEditorWindowDetachRollbackRestoresPromotion(t *testing.T) {
	a, tt, _ := openCrossWindowApp(t)
	doc := a.openRel("big.txt", nil, false)
	a.splitEditorRight()
	tt.Advance(200 * time.Millisecond)
	left, right := a.groupAt(0), a.groupAt(1)
	if left == nil || right == nil {
		t.Fatal("expected two groups after split")
	}
	origPrimary := doc.State
	origSecondary := right.States["big.txt"]
	if origSecondary == nil || origSecondary == origPrimary {
		t.Fatal("precondition: right group should hold a secondary State")
	}
	a.Orchestrator().openEditorNative = failEditorNative

	if a.detachTabToEditorWindow(left, fileGroupTab("big.txt")) {
		t.Fatal("detach with failing native opener = true")
	}
	if len(a.orchestrator.editorWindows) != 0 {
		t.Fatalf("editor window record leaked: %d", len(a.orchestrator.editorWindows))
	}
	if doc.State != origPrimary {
		t.Fatal("rollback did not restore doc.State to the original primary")
	}
	if a.primaryGroup["big.txt"] != left.ID {
		t.Fatalf("primaryGroup = %d, want left group %d", a.primaryGroup["big.txt"], left.ID)
	}
	if _, ok := left.fileTab("big.txt"); !ok {
		t.Fatal("left tab lost on rollback")
	}
	if right.States["big.txt"] != origSecondary {
		t.Fatal("promoted secondary not restored to the right group")
	}
	if !a.wiredStates[origPrimary] || !a.wiredStates[origSecondary] {
		t.Fatal("rollback left a restored State unwired")
	}
	if a.ensureStateForTab(left, fileGroupTab("big.txt")) != origPrimary {
		t.Fatal("left view does not resolve to the restored primary")
	}
	if a.ensureStateForTab(right, fileGroupTab("big.txt")) != origSecondary {
		t.Fatal("right view does not resolve to the restored secondary")
	}
}

func TestEditorWindowThemeHotFollow(t *testing.T) {
	a, tt, _ := openCrossWindowApp(t)
	a.openRel("big.txt", nil, false)
	tt.Advance(150 * time.Millisecond)
	g := a.focusedGroupPeek()
	if !a.detachTabToEditorWindow(g, fileGroupTab("big.txt")) {
		t.Fatal("detach = false")
	}
	ew := a.editorWindowFor("big.txt")
	ttEW := mountEditorWindowTester(t, a, ew)
	if ew.ctx == nil {
		t.Fatal("editor window view did not capture its ui.Context")
	}
	if ew.ctx == a.viewCtx {
		t.Fatal("editor window shares the host window context")
	}
	before := ew.ctx.Theme()
	hostBefore := a.viewCtx.Theme()
	a.themeMode.Set("dark")
	tt.Advance(200 * time.Millisecond)
	ttEW.Advance(200 * time.Millisecond)
	if ew.ctx.Theme() == before {
		t.Fatal("editor window theme did not follow themeMode change")
	}
	if a.viewCtx.Theme() == hostBefore && ew.ctx.Theme() == hostBefore {
		t.Fatal("neither window followed the theme change")
	}
}

func TestEditorWindowIdentityInForEachState(t *testing.T) {
	a, tt, _ := openCrossWindowApp(t)
	doc := a.openRel("big.txt", nil, false)
	tt.Advance(150 * time.Millisecond)
	g := a.focusedGroupPeek()
	if !a.detachTabToEditorWindow(g, fileGroupTab("big.txt")) {
		t.Fatal("detach = false")
	}
	ew := a.editorWindowFor("big.txt")
	if ew == nil || ew.activeTab() == nil || ew.activeTab().doc != doc {
		t.Fatal("precondition: editor window doc identity")
	}
	foreignState := a.newSecondaryEditorState(doc)
	foreignTab := &editorWindowTab{rel: "big.txt", doc: &buffers.Doc{Rel: "big.txt"}, state: foreignState}
	foreign := &editorWindow{owner: a, tabs: []*editorWindowTab{foreignTab}, ver: ui.NewSignal(0)}
	a.orchestrator.editorWindows = append(a.orchestrator.editorWindows, foreign)
	var seen []*editor.State
	a.forEachEditorState(doc, func(st *editor.State) { seen = append(seen, st) })
	if slices.Contains(seen, foreignState) {
		t.Fatal("forEachEditorState visited a foreign same-rel editor window")
	}
	if !slices.Contains(seen, ew.activeTab().state) {
		t.Fatal("forEachEditorState skipped the real editor window state")
	}
}

func TestEditorWindowOpenStandaloneFontPrefs(t *testing.T) {
	a, _, _ := openCrossWindowApp(t)
	d, err := a.bufs.Open("big.txt")
	if err != nil || d == nil || d.State == nil {
		t.Fatal("precondition: bufs.Open")
	}
	a.wireEditor(d)
	a.settings.EditorFontWeight = 650
	ew := a.openEditorWindow("big.txt", 0, 0)
	if ew == nil {
		t.Fatal("openEditorWindow returned nil")
	}
	if wt := ew.activeTab(); wt == nil || wt.state == nil || wt.state.Font.Weight != 650 {
		weight := 0
		if wt != nil && wt.state != nil {
			weight = wt.state.Font.Weight
		}
		t.Fatalf("standalone editor window font weight = %v, want 650 (applyFontPrefsToState)", weight)
	}
	a.closeEditorWindow(ew, false)
}

func TestEditorWindowToastRoutesToFocusedWindow(t *testing.T) {
	a, tt, _ := openCrossWindowApp(t)
	a.openRel("big.txt", nil, false)
	tt.Advance(150 * time.Millisecond)
	g := a.focusedGroupPeek()
	if !a.detachTabToEditorWindow(g, fileGroupTab("big.txt")) {
		t.Fatal("detach = false")
	}
	ew := a.editorWindowFor("big.txt")
	if ew == nil {
		t.Fatal("no editor window")
	}
	ttEW := mountEditorWindowTester(t, a, ew)
	var mainToasts, ewToasts []string
	a.toast = func(msg string) { mainToasts = append(mainToasts, msg) }
	ew.toast = func(msg string) { ewToasts = append(ewToasts, msg) }

	a.activeEditorWindow = ew
	a.toastMsg("gopls starting")
	if len(ewToasts) != 1 || len(mainToasts) != 0 {
		t.Fatalf("focused editor window routing: ew=%v main=%v", ewToasts, mainToasts)
	}

	a.activeEditorWindow = nil
	a.toastMsg("main notice")
	if len(ewToasts) != 1 || len(mainToasts) != 1 {
		t.Fatalf("host routing after blur: ew=%v main=%v", ewToasts, mainToasts)
	}
	_ = ttEW
}
