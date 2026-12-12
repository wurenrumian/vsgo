package app

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/lsp"
)

func writeThirdTxt(t *testing.T, dir string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "third.txt"), []byte("one\ntwo\nthree\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func ewTabRels(ew *editorWindow) []string {
	var rels []string
	for _, tab := range ew.tabs {
		rels = append(rels, tab.rel)
	}
	return rels
}

func TestEditorWindowTabsDetachTwoFilesOneWindow(t *testing.T) {
	a, tt, _ := openCrossWindowApp(t)
	big := a.openRel("big.txt", nil, false)
	small := a.openRel("small.txt", nil, false)
	tt.Advance(200 * time.Millisecond)
	g := a.focusedGroupPeek()

	if !a.detachTabToEditorWindow(g, fileGroupTab("big.txt")) {
		t.Fatal("detach big.txt = false")
	}
	ew := a.editorWindowFor("big.txt")
	if ew == nil {
		t.Fatal("no editor window after first detach")
	}
	if !a.detachTabToEditorWindow(g, fileGroupTab("small.txt")) {
		t.Fatal("detach small.txt = false")
	}
	if len(a.orchestrator.editorWindows) != 1 {
		t.Fatalf("editor windows = %d, want exactly 1", len(a.orchestrator.editorWindows))
	}
	if got := ewTabRels(ew); !slices.Equal(got, []string{"big.txt", "small.txt"}) {
		t.Fatalf("editor window tabs = %v, want [big.txt small.txt]", got)
	}
	if ew.activeTab() == nil || ew.activeTab().rel != "small.txt" {
		t.Fatalf("active tab = %v, want small.txt (last added)", ew.activeTab())
	}
	if ew.title != "small.txt" {
		t.Fatalf("window title = %q, want small.txt", ew.title)
	}

	a.activeEditorWindow = ew
	if a.activeDoc() != small {
		t.Fatal("activeDoc should be the editor window's active tab doc")
	}
	smallTab := ew.tabFor("small.txt")
	if a.activeEditorState() != smallTab.state {
		t.Fatal("activeEditorState should be the editor window tab state")
	}

	ew.activateTab("big.txt")
	tt.Advance(100 * time.Millisecond)
	if ew.title != "big.txt" {
		t.Fatalf("window title after switch = %q, want big.txt", ew.title)
	}
	bigTab := ew.tabFor("big.txt")
	bigTab.state.GoTo(editor.Pos{Line: 2, Col: 0})
	if a.activeDoc() != big {
		t.Fatal("activeDoc after switch should be big.txt")
	}
	if a.activeEditorState() != bigTab.state {
		t.Fatal("activeEditorState after switch should be big.txt tab state")
	}
	if got := a.focusedEditorStateFor(big); got != bigTab.state {
		t.Fatal("focusedEditorStateFor(big) should be its editor window tab state")
	}
	if got := a.activeEditorCursor(big); got.Line != 2 {
		t.Fatalf("activeEditorCursor(big) = %v, want line 2", got)
	}
	if got := a.activeEditorOffset(big); got != bigTab.state.Cursor() {
		t.Fatalf("activeEditorOffset(big) = %d, want tab cursor %d", got, bigTab.state.Cursor())
	}

	ttEW := mountEditorWindowTester(t, a, ew)
	if !ttEW.HasText("big.txt") || !ttEW.HasText("small.txt") {
		t.Fatalf("tab strip missing chips: %v", ttEW.Texts())
	}
}

func TestEditorWindowTabCloseReturnsAndActivatesNeighbor(t *testing.T) {
	a, tt, _ := openCrossWindowApp(t)
	big := a.openRel("big.txt", nil, false)
	a.openRel("small.txt", nil, false)
	tt.Advance(200 * time.Millisecond)
	g := a.focusedGroupPeek()
	if !a.detachTabToEditorWindow(g, fileGroupTab("big.txt")) {
		t.Fatal("detach big.txt = false")
	}
	if !a.detachTabToEditorWindow(g, fileGroupTab("small.txt")) {
		t.Fatal("detach small.txt = false")
	}
	ew := a.editorWindowFor("big.txt")
	bigTab := ew.tabFor("big.txt")
	bigTab.state.GoTo(editor.Pos{Line: 0, Col: 0})
	bigTab.state.Run(editor.Newline)
	if !big.Buffer.Modified() {
		t.Fatal("precondition: big.txt should be dirty")
	}
	ew.activateTab("big.txt")

	a.closeEditorWindowTab(ew, "big.txt")

	if got := groupTabRels(a.focusedGroupPeek()); !slices.Equal(got, []string{"big.txt"}) {
		t.Fatalf("host group tabs = %v, want [big.txt]", got)
	}
	if got := ewTabRels(ew); !slices.Equal(got, []string{"small.txt"}) {
		t.Fatalf("editor window tabs = %v, want [small.txt]", got)
	}
	if ew.activeTab() == nil || ew.activeTab().rel != "small.txt" {
		t.Fatalf("active tab after close = %v, want small.txt", ew.activeTab())
	}
	if ew.title != "small.txt" {
		t.Fatalf("window title after close = %q, want small.txt", ew.title)
	}
	if d, ok := a.bufs.Get("big.txt"); !ok || d != big {
		t.Fatal("close tab must keep the Doc in bufs")
	}
	if !big.Buffer.Modified() {
		t.Fatal("close tab must keep unsaved edits")
	}
	big.State.Run(editor.Undo)
	if big.Buffer.Modified() {
		t.Fatal("undo history lost: edit through returned primary should undo")
	}
}

func TestEditorWindowCloseReturnsAllTabsInOrder(t *testing.T) {
	a, tt, dir := openCrossWindowApp(t)
	writeThirdTxt(t, dir)
	big := a.openRel("big.txt", nil, false)
	small := a.openRel("small.txt", nil, false)
	third := a.openRel("third.txt", nil, false)
	tt.Advance(200 * time.Millisecond)
	g := a.focusedGroupPeek()
	for _, rel := range []string{"big.txt", "small.txt", "third.txt"} {
		if !a.detachTabToEditorWindow(g, fileGroupTab(rel)) {
			t.Fatalf("detach %s = false", rel)
		}
	}
	ew := a.editorWindowFor("big.txt")
	if ew == nil || len(ew.tabs) != 3 {
		t.Fatalf("editor window tabs = %v, want 3 tabs", ewTabRels(ew))
	}

	a.closeEditorWindow(ew, true)

	if len(a.orchestrator.editorWindows) != 0 {
		t.Fatalf("editor window record leaked: %d", len(a.orchestrator.editorWindows))
	}
	got := groupTabRels(a.focusedGroupPeek())
	if !slices.Equal(got, []string{"big.txt", "small.txt", "third.txt"}) {
		t.Fatalf("host group tabs after window close = %v, want original order", got)
	}
	if d, ok := a.bufs.Get("big.txt"); !ok || d != big {
		t.Fatal("big.txt Doc changed on return")
	}
	if d, ok := a.bufs.Get("small.txt"); !ok || d != small {
		t.Fatal("small.txt Doc changed on return")
	}
	if d, ok := a.bufs.Get("third.txt"); !ok || d != third {
		t.Fatal("third.txt Doc changed on return")
	}
}

func TestEditorWindowOpenInUnopenedFile(t *testing.T) {
	a, tt, dir := openCrossWindowApp(t)
	writeThirdTxt(t, dir)
	a.openRel("big.txt", nil, false)
	tt.Advance(150 * time.Millisecond)
	g := a.focusedGroupPeek()
	if !a.detachTabToEditorWindow(g, fileGroupTab("big.txt")) {
		t.Fatal("detach big.txt = false")
	}
	ew := a.editorWindowFor("big.txt")

	pos := editor.Pos{Line: 2, Col: 0}
	tab := a.openInEditorWindow("third.txt", &pos)
	if tab == nil {
		t.Fatal("openInEditorWindow(third.txt) = nil")
	}
	if got := ewTabRels(ew); !slices.Equal(got, []string{"big.txt", "third.txt"}) {
		t.Fatalf("editor window tabs = %v, want [big.txt third.txt]", got)
	}
	if ew.activeTab() != tab {
		t.Fatal("opened file should become the active tab")
	}
	if tab.state.CursorPos().Line != 2 {
		t.Fatalf("cursor line = %d, want 2", tab.state.CursorPos().Line)
	}
	if _, ok := a.focusedGroupPeek().fileTab("third.txt"); ok {
		t.Fatal("openInEditorWindow landed third.txt in the host layout")
	}
	if _, ok := a.bufs.Get("third.txt"); !ok {
		t.Fatal("third.txt doc not opened through bufs")
	}
	if again := a.openInEditorWindow("third.txt", nil); again != tab {
		t.Fatal("second openInEditorWindow should return the existing tab")
	}
	if len(ew.tabs) != 2 {
		t.Fatalf("duplicate tab created: %v", ewTabRels(ew))
	}
}

func TestEditorWindowPickerOwnerCommands(t *testing.T) {
	a, tt, _ := openCrossWindowApp(t)
	a.openRel("big.txt", nil, false)
	tt.Advance(150 * time.Millisecond)
	g := a.focusedGroupPeek()
	if !a.detachTabToEditorWindow(g, fileGroupTab("big.txt")) {
		t.Fatal("detach big.txt = false")
	}
	ew := a.editorWindowFor("big.txt")
	a.activeEditorWindow = ew
	ttEW := mountEditorWindowTester(t, a, ew)

	ttEW.Key(ui.Cmd|ui.Shift, ui.KeyP)
	ttEW.Advance(200 * time.Millisecond)
	if a.pickerOwner != ew {
		t.Fatalf("pickerOwner = %v, want the editor window", a.pickerOwner)
	}
	if !a.pickerOpen.Peek() {
		t.Fatal("Cmd+Shift+P in editor window did not open the picker")
	}
	if !ttEW.HasText("Show Command Palette") {
		t.Fatalf("editor window missing command palette: %v", ttEW.Texts())
	}
	if ttEW.HasText("Open New Window") {
		t.Fatalf("layout/window commands should be hidden in editor window palette: %v", ttEW.Texts())
	}
	tt.Advance(200 * time.Millisecond)
	if tt.HasText("Show Command Palette") {
		t.Fatal("host window rendered the editor window's command palette")
	}

	a.closePicker()
	ttEW.Advance(150 * time.Millisecond)
	if a.pickerOwner != nil || a.pickerOpen.Peek() {
		t.Fatal("closePicker should clear owner and close")
	}
	if !ew.el.Valid() || !ew.el.Focused() {
		t.Fatalf("closePicker should refocus editor window editor: valid=%v focused=%v", ew.el.Valid(), ew.el.Focused())
	}
}

func TestEditorWindowLocationsPickerOpensInWindow(t *testing.T) {
	a, tt, _ := openCrossWindowApp(t)
	a.openRel("big.txt", nil, false)
	tt.Advance(150 * time.Millisecond)
	g := a.focusedGroupPeek()
	if !a.detachTabToEditorWindow(g, fileGroupTab("big.txt")) {
		t.Fatal("detach big.txt = false")
	}
	ew := a.editorWindowFor("big.txt")
	a.activeEditorWindow = ew
	ttEW := mountEditorWindowTester(t, a, ew)

	loc := lsp.Location{URI: a.proj.T.RelURI("small.txt"), Line: 0}
	a.openLocationsPicker([]lsp.Location{loc})
	ttEW.Advance(150 * time.Millisecond)
	if a.pickerOwner != ew {
		t.Fatalf("pickerOwner = %v, want the editor window", a.pickerOwner)
	}
	if len(a.locItems) != 1 {
		t.Fatalf("locItems = %d, want 1", len(a.locItems))
	}
	a.choosePick(a.locItems[0])
	ttEW.Advance(150 * time.Millisecond)

	if a.pickerOpen.Peek() || a.pickerOwner != nil {
		t.Fatal("picker should be closed after choosing a location")
	}
	tab := ew.tabFor("small.txt")
	if tab == nil {
		t.Fatalf("small.txt did not open in editor window: %v", ewTabRels(ew))
	}
	if ew.activeTab() != tab {
		t.Fatal("chosen location should activate its tab")
	}
	if _, ok := a.focusedGroupPeek().fileTab("small.txt"); ok {
		t.Fatal("location landing fell into the host layout")
	}
}

func TestEditorWindowRenameOwner(t *testing.T) {
	a, tt, _ := openCrossWindowApp(t)
	a.openRel("big.txt", nil, false)
	tt.Advance(150 * time.Millisecond)
	g := a.focusedGroupPeek()
	if !a.detachTabToEditorWindow(g, fileGroupTab("big.txt")) {
		t.Fatal("detach big.txt = false")
	}
	ew := a.editorWindowFor("big.txt")
	a.trustActiveProject()
	a.activeEditorWindow = ew
	ew.activeTab().state.GoTo(editor.Pos{Line: 0, Col: 0})
	a.BeginRename()
	if !a.renameOpen.Peek() {
		t.Fatal("BeginRename in editor window did not open the rename panel")
	}
	if a.renameOwner != ew {
		t.Fatalf("renameOwner = %v, want the editor window", a.renameOwner)
	}
	ttEW := mountEditorWindowTester(t, a, ew)
	if !ttEW.HasText("Rename to:") {
		t.Fatalf("editor window missing rename panel: %v", ttEW.Texts())
	}
	tt.Advance(200 * time.Millisecond)
	if tt.HasText("Rename to:") {
		t.Fatal("host window rendered the editor window's rename panel")
	}
	a.cancelRenamePanel()
	ttEW.Advance(150 * time.Millisecond)
	if a.renameOpen.Peek() || a.renameOwner != nil {
		t.Fatal("cancelRenamePanel should clear owner and close")
	}
	if !ew.el.Valid() || !ew.el.Focused() {
		t.Fatalf("cancel should refocus editor window editor: valid=%v focused=%v", ew.el.Valid(), ew.el.Focused())
	}
}

func TestEditorWindowTabRemovedOnCloseDoc(t *testing.T) {
	a, tt, _ := openCrossWindowApp(t)
	a.openRel("big.txt", nil, false)
	a.openRel("small.txt", nil, false)
	tt.Advance(150 * time.Millisecond)
	g := a.focusedGroupPeek()
	if !a.detachTabToEditorWindow(g, fileGroupTab("big.txt")) {
		t.Fatal("detach big.txt = false")
	}
	if !a.detachTabToEditorWindow(g, fileGroupTab("small.txt")) {
		t.Fatal("detach small.txt = false")
	}
	ew := a.editorWindowFor("big.txt")

	a.CloseDoc("big.txt")
	if _, ok := a.bufs.Get("big.txt"); ok {
		t.Fatal("big.txt doc should be closed")
	}
	if ew.tabFor("big.txt") != nil {
		t.Fatal("closed doc left its tab in the editor window")
	}
	if got := ewTabRels(ew); !slices.Equal(got, []string{"small.txt"}) {
		t.Fatalf("editor window tabs = %v, want [small.txt]", got)
	}

	a.closeDocNoConfirm("small.txt")
	if len(a.orchestrator.editorWindows) != 0 {
		t.Fatalf("closing the last tab's doc should end the editor window: %d left", len(a.orchestrator.editorWindows))
	}
}

func TestEditorWindowForIgnoresOtherOwnersTab(t *testing.T) {
	a, tt, _ := openCrossWindowApp(t)
	doc := a.openRel("big.txt", nil, false)
	tt.Advance(150 * time.Millisecond)
	before := a.relTabCount("big.txt")

	foreignState := a.newSecondaryEditorState(doc)
	foreign := &editorWindow{
		owner: &App{}, ver: ui.NewSignal(0),
		tabs: []*editorWindowTab{{rel: "big.txt", doc: doc, state: foreignState}},
	}
	a.orchestrator.editorWindows = append(a.orchestrator.editorWindows, foreign)

	if got := a.editorWindowFor("big.txt"); got != nil {
		t.Fatalf("editorWindowFor found another owner's window %v, want nil", got)
	}
	if ew, tab := a.editorWindowTabFor("big.txt"); ew != nil || tab != nil {
		t.Fatalf("editorWindowTabFor = (%v, %v), want (nil, nil)", ew, tab)
	}
	if got := a.relTabCount("big.txt"); got != before {
		t.Fatalf("relTabCount = %d, want unchanged %d", got, before)
	}

	own := &editorWindow{
		owner: a, ver: ui.NewSignal(0),
		tabs: []*editorWindowTab{{rel: "big.txt", doc: doc, state: foreignState}},
	}
	a.orchestrator.editorWindows = append(a.orchestrator.editorWindows, own)
	if got := a.editorWindowFor("big.txt"); got != own {
		t.Fatalf("editorWindowFor did not find own window: %v", got)
	}
	if got := a.relTabCount("big.txt"); got != before+1 {
		t.Fatalf("relTabCount with own tab = %d, want %d", got, before+1)
	}

	// pickerCommands keys off pickerOwner only: a host-owned picker
	// lists every command even while a satellite holds focus.
	hasNewWindow := func(cmds []Command) bool {
		for _, c := range cmds {
			if c.ID == "workbench.action.newWindow" {
				return true
			}
		}
		return false
	}
	a.activeEditorWindow = own
	a.pickerOwner = nil
	if !hasNewWindow(a.pickerCommands()) {
		t.Fatal("host picker should list newWindow even with a focused satellite")
	}
	a.pickerOwner = own
	if hasNewWindow(a.pickerCommands()) {
		t.Fatal("editor-window picker should hide newWindow")
	}
}
