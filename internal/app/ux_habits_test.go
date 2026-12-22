package app

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
	"vsgo/internal/gitsvc"
)

func TestExplorerF2DoesNotTriggerSymbolRename(t *testing.T) {
	a, tt := openTreeApp(t)
	a.openRel("src/sub/deep.go", nil, false)
	tt.Advance(150 * time.Millisecond)

	a.treeSel.Set("README.md")
	a.treeEl.Focus()
	tt.Advance(50 * time.Millisecond)

	tt.Key(0, ui.KeyF2)
	tt.Advance(100 * time.Millisecond)

	if got := a.treeRenameRel.Peek(); got != "README.md" {
		t.Fatalf("treeRenameRel = %q, want README.md", got)
	}
	if a.renameOpen.Peek() {
		t.Fatal("F2 in explorer tree leaked to LSP symbol rename panel")
	}
}

func TestSearchRefocusWhenAlreadyOpenAndEscapeToEditor(t *testing.T) {
	a, tt := openTreeApp(t)
	a.openRel("src/sub/deep.go", nil, false)
	tt.Advance(150 * time.Millisecond)

	// Open search once and seed an existing query.
	tt.Key(ui.Cmd|ui.Shift, ui.KeyF)
	tt.Advance(150 * time.Millisecond)
	a.search.query.Set("oldquery")
	tt.Advance(50 * time.Millisecond)

	// Return focus to the editor while Search stays active in the sidebar.
	a.focusActiveEditor()
	tt.Advance(50 * time.Millisecond)
	if a.search.inputEl.Focused() {
		t.Fatal("search input should not be focused after focusing editor")
	}

	// Pressing Ctrl+Shift+F again must refocus the search input immediately
	// and select the existing query so typing replaces it.
	tt.Key(ui.Cmd|ui.Shift, ui.KeyF)
	tt.Advance(100 * time.Millisecond)
	if !a.search.inputEl.Focused() {
		t.Fatal("Ctrl+Shift+F did not refocus already-open search input")
	}
	tt.Type("new")
	tt.Advance(50 * time.Millisecond)
	if got := a.search.query.Peek(); got != "new" {
		t.Fatalf("query after refocus + type = %q, want %q (previous query should be selected)", got, "new")
	}

	// Pressing Escape in the search input returns focus to the editor.
	tt.Key(0, ui.KeyEscape)
	tt.Advance(50 * time.Millisecond)
	if !a.editorEl.Focused() {
		t.Fatal("Escape in search input did not return focus to active editor")
	}
}

func TestRenamePanelAutoSelectAndHostFocusReturn(t *testing.T) {
	a, tt := openTreeApp(t)
	d := a.openRel("src/sub/deep.go", nil, false)
	if d == nil {
		t.Fatal("openRel src/sub/deep.go nil")
	}
	tt.Advance(150 * time.Millisecond)

	a.BeginRename()
	tt.Advance(100 * time.Millisecond)
	if !a.renameOpen.Peek() {
		t.Fatal("BeginRename did not open rename panel")
	}
	// Typing should replace the prefilled identifier rather than appending to it.
	tt.Type("freshName")
	tt.Advance(50 * time.Millisecond)
	if got := a.renameInput.Peek(); got != "freshName" {
		t.Fatalf("renameInput after typing = %q, want freshName", got)
	}

	tt.Key(0, ui.KeyEscape)
	tt.Advance(50 * time.Millisecond)
	if a.renameOpen.Peek() {
		t.Fatal("Escape did not close rename panel")
	}
	if !a.editorEl.Focused() {
		t.Fatal("cancelRenamePanel did not restore focus to host editor")
	}
}

func TestStatusBarBranchClickRevealsHiddenSidebar(t *testing.T) {
	a, tt := openViewsApp(t, writeViewsFixture(t))
	if !pollUntil(tt, func() bool { return a.gitState.status.Peek() != nil }) {
		t.Fatalf("initial git refresh never landed")
	}
	a.gitState.status.Set(&gitsvc.Status{Branch: "main", Files: map[string]gitsvc.FileStatus{}})
	a.setSidebarVisible(false)
	tt.Advance(150 * time.Millisecond)
	if a.sidebarVisible.Peek() {
		t.Fatal("sidebar should start hidden")
	}

	if err := tt.Click("main"); err != nil {
		t.Fatalf("click branch: %v (texts=%q)", err, tt.Texts())
	}
	tt.Advance(150 * time.Millisecond)
	if !a.sidebarVisible.Peek() {
		t.Fatal("clicking status bar branch did not reveal hidden sidebar")
	}
	if got := a.activity.Peek(); got != "git" {
		t.Fatalf("activity = %q, want git", got)
	}
}

func TestSCMAmendEnabledWithoutStagedAndPrefillsLastCommit(t *testing.T) {
	a, tt := openTreeApp(t)
	a.gitState.status.Set(&gitsvc.Status{
		Branch: "main",
		Files:  map[string]gitsvc.FileStatus{"README.md": {Staged: ' ', Worktree: 'M'}},
	})
	// Mark the pre-seed list so the panel's own async refresh can be
	// observed landing before we seed the deterministic history.
	a.gitState.commits.Set([]gitsvc.LogCommit{{Hash: "seed", Short: "seed", Subject: "await-refresh"}})
	a.setActivity("git")
	if !pollWall(tt, 10*time.Second, func() bool {
		cs := a.gitState.commits.Peek()
		st := a.gitState.status.Peek()
		return (len(cs) == 0 || cs[0].Subject != "await-refresh") && st != nil && st.NotRepo
	}) {
		t.Fatal("panel git refresh never landed")
	}
	tt.Advance(150 * time.Millisecond)
	// Seed status and history after the panel's own refresh landed: an
	// in-flight refreshGit/refreshCommits would otherwise overwrite them.
	a.gitState.status.Set(&gitsvc.Status{
		Branch: "main",
		Files:  map[string]gitsvc.FileStatus{"README.md": {Staged: ' ', Worktree: 'M'}},
	})
	a.gitState.commits.Set([]gitsvc.LogCommit{{Hash: "abc1234", Short: "abc1234", Subject: "fix typo"}})
	tt.Advance(50 * time.Millisecond)

	commit := accessByRole(t, tt, ui.RoleButton, "Commit")
	if !commit.Disabled {
		t.Fatal("Commit should be disabled with nothing staged and Amend off")
	}

	if err := tt.Click("Amend"); err != nil {
		t.Fatalf("click Amend: %v", err)
	}
	tt.Advance(100 * time.Millisecond)

	if !a.gitState.amend.Peek() {
		t.Fatal("Amend did not toggle on")
	}
	if got := a.gitState.msg.Peek(); got != "fix typo" {
		t.Fatalf("commit message = %q, want prefilled last commit subject %q", got, "fix typo")
	}
	amendCommit := accessByRole(t, tt, ui.RoleButton, "Commit (Amend)")
	if amendCommit.Disabled {
		t.Fatal("Commit (Amend) must stay enabled with nothing staged so commit message can be amended")
	}
}

func TestSCMChangedFileContextMenuOpensFile(t *testing.T) {
	a, tt := openTreeApp(t)
	a.gitState.status.Set(&gitsvc.Status{
		Branch: "main",
		Files:  map[string]gitsvc.FileStatus{"README.md": {Worktree: 'M'}},
	})
	a.setActivity("git")
	tt.Advance(150 * time.Millisecond)

	if err := tt.RightClick("README.md"); err != nil {
		t.Fatalf("right click SCM row: %v (texts=%q)", err, tt.Texts())
	}
	tt.Advance(50 * time.Millisecond)
	if err := tt.ChooseMenuItem("Open File"); err != nil {
		t.Fatalf("choose Open File: %v (menu=%q)", err, tt.Menu())
	}
	tt.Advance(150 * time.Millisecond)

	if got := a.activeRel.Peek(); got != "README.md" {
		t.Fatalf("activeRel = %q, want README.md", got)
	}
}

func TestExplorerFolderContextMenuHasCopyPath(t *testing.T) {
	a, tt := openTreeApp(t)
	tt.Advance(150 * time.Millisecond)

	if err := tt.RightClick("src"); err != nil {
		t.Fatalf("right click folder: %v (texts=%q)", err, tt.Texts())
	}
	tt.Advance(50 * time.Millisecond)
	menu := tt.Menu()
	hasCopy, hasCopyRel := false, false
	for _, it := range menu {
		if it == "Copy Path" {
			hasCopy = true
		}
		if it == "Copy Relative Path" {
			hasCopyRel = true
		}
	}
	if !hasCopy || !hasCopyRel {
		t.Fatalf("folder context menu = %q, want Copy Path and Copy Relative Path", menu)
	}
	_ = a
}

func TestLinePickerSupportsLineAndColumn(t *testing.T) {
	a, tt := openViewsApp(t, writeViewsFixture(t))
	d := a.openRel("main.go", nil, false)
	if d == nil {
		t.Fatal("openRel main.go nil")
	}
	tt.Advance(150 * time.Millisecond)

	a.openLinePicker()
	tt.Advance(100 * time.Millisecond)
	tt.Type("3:5")
	tt.Advance(100 * time.Millisecond)

	items := a.pickerItems.Peek()
	if len(items) != 1 || items[0].Line != 3 || items[0].Col != 5 {
		t.Fatalf("linePickItems = %+v, want Line=3 Col=5", items)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Advance(150 * time.Millisecond)

	got := d.State.CursorPos()
	if got.Line != 2 || got.Col != 4 {
		t.Fatalf("cursor pos = %+v, want Line=2 Col=4", got)
	}
}

func TestSSHPanelBackdropClickDismisses(t *testing.T) {
	a, tt := openTreeApp(t)
	a.sshOpen.Set(true)
	tt.Advance(150 * time.Millisecond)
	if !a.sshOpen.Peek() {
		t.Fatal("ssh panel did not open")
	}

	// Click in mainArea below the centered 500px SSH overlay card.
	tt.ClickAt(ui.Point{X: 420, Y: 700})
	tt.Advance(100 * time.Millisecond)
	if a.sshOpen.Peek() {
		t.Fatal("clicking outside SSH panel did not dismiss it")
	}
}

func TestQuickOpenFileLineColJump(t *testing.T) {
	a, tt := openViewsApp(t, writeViewsFixture(t))
	a.openFilesPicker()
	if !pollUntil(tt, func() bool { return a.fileCandsVer.Peek() > 0 }) {
		t.Fatal("file candidates never loaded")
	}
	tt.Advance(100 * time.Millisecond)

	tt.Type("main.go:3:6")
	tt.Advance(100 * time.Millisecond)
	items := a.pickerItems.Peek()
	if len(items) == 0 || items[0].Rel != "main.go" || items[0].Line != 3 || items[0].Col != 6 {
		t.Fatalf("picker items = %+v, want main.go Line=3 Col=6", items)
	}

	tt.Key(0, ui.KeyEnter)
	tt.Advance(150 * time.Millisecond)
	d, ok := a.bufs.Get("main.go")
	if !ok {
		t.Fatal("main.go did not open")
	}
	if got := d.State.CursorPos(); got.Line != 2 || got.Col != 5 {
		t.Fatalf("cursor pos = %+v, want Line=2 Col=5", got)
	}
}

func TestQuickOpenBackspaceReturnsToFilesMode(t *testing.T) {
	a, tt := openTreeApp(t)
	a.openFilesPicker()
	tt.Advance(100 * time.Millisecond)

	tt.Type(">")
	tt.Advance(50 * time.Millisecond)
	if got := a.pickerMode.Peek(); got != "commands" {
		t.Fatalf("mode after '>' = %q, want commands", got)
	}
	tt.Key(0, ui.KeyBackspace)
	tt.Advance(50 * time.Millisecond)
	if got := a.pickerMode.Peek(); got != "files" {
		t.Fatalf("mode after Backspace on empty query = %q, want files", got)
	}

	// Direct Command Palette open stays in commands on Backspace.
	a.closePicker()
	a.openCommandsPicker()
	tt.Advance(50 * time.Millisecond)
	tt.Key(0, ui.KeyBackspace)
	tt.Advance(50 * time.Millisecond)
	if got := a.pickerMode.Peek(); got != "commands" {
		t.Fatalf("direct commands picker mode after Backspace = %q, want commands", got)
	}
}

func TestSearchResultJumpLandsOnMatchColumn(t *testing.T) {
	a, tt := openViewsApp(t, writeViewsFixture(t))
	hit, ok := parseRgLine("main.go:3:func main() {}")
	if !ok {
		t.Fatal("parseRgLine failed")
	}
	m, err := newSearchMatcher(searchOptions{Query: "main"})
	if err != nil {
		t.Fatal(err)
	}
	hits := []searchHit{hit}
	annotateHits(hits, m)
	rows := buildSearchRows(hits, nil)
	if len(rows) != 2 || rows[1].RawCol != 5 {
		t.Fatalf("rows = %+v, want RawCol=5 for 'main' in 'func main() {}'", rows)
	}

	a.activateSearchRow(rows[1])
	tt.Advance(150 * time.Millisecond)
	d, ok := a.bufs.Get("main.go")
	if !ok {
		t.Fatal("main.go did not open")
	}
	if got := d.State.SelectedText(); got != "main" {
		t.Fatalf("selected text = %q, want main", got)
	}
	if startPos := d.Snapshot().Pos(d.State.Selection().Start()); startPos.Line != 2 || startPos.Col != 5 {
		t.Fatalf("selection start = %+v, want Line=2 Col=5", startPos)
	}
	if got := d.State.CursorPos(); got.Line != 2 || got.Col != 9 {
		t.Fatalf("cursor pos = %+v, want Line=2 Col=9", got)
	}
}

func TestTabBarDoubleClickEmptyCreatesUntitled(t *testing.T) {
	a, tt := openTreeApp(t)
	a.openRel("README.md", nil, false)
	tt.Advance(150 * time.Millisecond)

	g := a.focusedGroupPeek()
	bar := a.groupTabBars[g.ID]
	if !bar.Valid() {
		t.Fatal("group tab bar element invalid")
	}
	r := bar.Bounds()
	// Double-click near the right empty region of the tab bar.
	pt := ui.Point{X: r.X + r.W - 40, Y: r.Y + r.H/2}
	tt.PressButton(pt, 0, 2)
	tt.ReleaseButton(pt, 0)
	tt.Advance(150 * time.Millisecond)

	if got := a.activeRel.Peek(); !buffers.IsUntitledKey(got) {
		t.Fatalf("activeRel after empty tab bar double-click = %q, want untitled tab", got)
	}
}

func TestExplorerOSRevealMenuInvokesRevealCmd(t *testing.T) {
	a, tt := openTreeApp(t)
	tt.Advance(150 * time.Millisecond)

	orig := startRevealCmd
	t.Cleanup(func() { startRevealCmd = orig })
	var gotName string
	var gotArgs []string
	startRevealCmd = func(name string, args ...string) error {
		gotName = name
		gotArgs = append([]string(nil), args...)
		return nil
	}

	if err := tt.RightClick("README.md"); err != nil {
		t.Fatalf("right click README.md: %v", err)
	}
	tt.Advance(50 * time.Millisecond)
	label := osRevealMenuLabel(runtime.GOOS)
	if err := tt.ChooseMenuItem(label); err != nil {
		t.Fatalf("choose %q: %v (menu=%q)", label, err, tt.Menu())
	}
	tt.Advance(50 * time.Millisecond)
	wantName, wantArgs := revealCommandFor(runtime.GOOS, filepath.Join(a.projectName.Peek(), "README.md"))
	if gotName != wantName || strings.Join(gotArgs, " ") != strings.Join(wantArgs, " ") {
		t.Fatalf("reveal cmd = %q %q, want %q %q", gotName, gotArgs, wantName, wantArgs)
	}
	_ = a
}

func TestConfirmQuitThreeWaySaveDiscardCancel(t *testing.T) {
	a, _, dir := openBatch20App(t, map[string]string{"note.txt": "before\n"})
	d := a.openRel("note.txt", nil, false)
	if d == nil {
		t.Fatal("openRel note.txt nil")
	}
	d.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "edited "})

	// Cancel aborts quit and keeps file dirty.
	a.closeDialog = func(*buffers.Doc) closeChoice { return closeCancel }
	if a.confirmQuit() {
		t.Fatal("confirmQuit = true on Cancel, want false")
	}
	if !d.Buffer.Modified() {
		t.Fatal("doc should remain dirty after Cancel")
	}

	// Save writes buffer to disk and allows quit.
	a.closeDialog = func(*buffers.Doc) closeChoice { return closeSave }
	if !a.confirmQuit() {
		t.Fatal("confirmQuit = false on Save, want true")
	}
	if d.Buffer.Modified() {
		t.Fatal("doc still dirty after Save on quit")
	}
	data, err := os.ReadFile(filepath.Join(dir, "note.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "edited before\n" {
		t.Fatalf("disk content = %q, want %q", string(data), "edited before\n")
	}

	// Discard allows quit without saving newer edits.
	d.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "discarded "})
	a.closeDialog = func(*buffers.Doc) closeChoice { return closeDiscard }
	if !a.confirmQuit() {
		t.Fatal("confirmQuit = false on Discard, want true")
	}
	data, err = os.ReadFile(filepath.Join(dir, "note.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "edited before\n" {
		t.Fatalf("disk content after Discard = %q, want unchanged", string(data))
	}
}

func TestSearchHitSelectsMatchAndCtrlShiftHFocusesReplace(t *testing.T) {
	a, tt := openViewsApp(t, writeViewsFixture(t))
	hit, ok := parseRgLine("main.go:3:func main() {}")
	if !ok {
		t.Fatal("parseRgLine failed")
	}
	m, err := newSearchMatcher(searchOptions{Query: "main"})
	if err != nil {
		t.Fatal(err)
	}
	hits := []searchHit{hit}
	annotateHits(hits, m)
	rows := buildSearchRows(hits, nil)

	a.activateSearchRow(rows[1])
	tt.Advance(150 * time.Millisecond)
	d, ok := a.bufs.Get("main.go")
	if !ok {
		t.Fatal("main.go did not open")
	}
	if got := d.State.SelectedText(); got != "main" {
		t.Fatalf("selected text after search jump = %q, want %q", got, "main")
	}

	tt.Key(ui.Cmd|ui.Shift, ui.KeyH)
	tt.Advance(150 * time.Millisecond)
	if a.activity.Peek() != "search" {
		t.Fatalf("activity = %q after Ctrl+Shift+H, want search", a.activity.Peek())
	}
	if a.search.replaceField == nil || !a.search.replaceField.Focused() {
		t.Fatal("Ctrl+Shift+H did not focus Replace input")
	}
	tt.Type("replacement")
	tt.Advance(50 * time.Millisecond)
	if got := a.search.replace.Peek(); got != "replacement" {
		t.Fatalf("replace input = %q, want replacement", got)
	}
}

func TestCtrlTabMRUAndCtrlPageDownLinear(t *testing.T) {
	a, tt, _ := openBatch20App(t, map[string]string{
		"a.go": "package a\n", "b.go": "package b\n", "c.go": "package c\n",
	})
	a.openRel("a.go", nil, false)
	a.openRel("b.go", nil, false)
	a.openRel("c.go", nil, false)
	a.activateTab("a.go") // MRU: [a.go, c.go, b.go]
	tt.Advance(100 * time.Millisecond)

	// Ctrl+Tab jumps to previously active tab (c.go), not linear next (b.go).
	tt.Key(ui.Ctrl, ui.KeyTab)
	tt.Advance(100 * time.Millisecond)
	if got := a.activeRel.Peek(); got != "c.go" {
		t.Fatalf("after first Ctrl+Tab activeRel = %q, want c.go", got)
	}
	// Second Ctrl+Tab toggles straight back to a.go.
	tt.Key(ui.Ctrl, ui.KeyTab)
	tt.Advance(100 * time.Millisecond)
	if got := a.activeRel.Peek(); got != "a.go" {
		t.Fatalf("after second Ctrl+Tab activeRel = %q, want a.go", got)
	}
	// Ctrl+PageDown steps linearly to b.go.
	tt.Key(ui.Ctrl, ui.KeyPageDown)
	tt.Advance(100 * time.Millisecond)
	if got := a.activeRel.Peek(); got != "b.go" {
		t.Fatalf("after Ctrl+PageDown activeRel = %q, want b.go", got)
	}
}

func TestExplorerAutoRevealFolderEnterAndCopyPaste(t *testing.T) {
	a, tt, dir := openBatch20App(t, map[string]string{
		"README.md":       "hello\n",
		"sub/nested/a.go": "package nested\n",
	})
	// Default (absent = off) leaves Explorer selection untouched.
	a.openRel("sub/nested/a.go", nil, false)
	tt.Advance(100 * time.Millisecond)
	if got := a.treeSel.Peek(); got != "" {
		t.Fatalf("treeSel = %q with default explorerAutoReveal=off, want empty", got)
	}

	// Enabling explorerAutoReveal expands parent dirs and selects the active file.
	on := true
	a.settings.ExplorerAutoReveal = &on
	a.openRel("sub/nested/a.go", nil, false)
	tt.Advance(100 * time.Millisecond)
	if got := a.treeSel.Peek(); got != "sub/nested/a.go" {
		t.Fatalf("auto-reveal treeSel = %q, want sub/nested/a.go", got)
	}
	if !a.treeOpen.PeekHas("sub") || !a.treeOpen.PeekHas("sub/nested") {
		t.Fatalf("auto-reveal did not expand ancestor dirs: %v", a.treeOpen.PeekKeys())
	}

	// Disabling explorerAutoReveal stops tab activation from moving treeSel.
	off := false
	a.settings.ExplorerAutoReveal = &off
	a.openRel("README.md", nil, false)
	tt.Advance(100 * time.Millisecond)
	if got := a.treeSel.Peek(); got != "sub/nested/a.go" {
		t.Fatalf("treeSel moved to %q while explorerAutoReveal=false", got)
	}

	// Copy + Paste duplicates README.md to "README copy.md".
	a.treeSel.Set("README.md")
	a.seedTreeMulti("README.md")
	if !a.copyTreeSelection() {
		t.Fatal("copyTreeSelection returned false")
	}
	if !a.pasteTreeSelection() {
		t.Fatal("pasteTreeSelection returned false")
	}
	gotBytes, err := os.ReadFile(filepath.Join(dir, "README copy.md"))
	if err != nil {
		t.Fatalf("copied file missing: %v", err)
	}
	if string(gotBytes) != "hello\n" {
		t.Fatalf("copied content = %q, want hello\\n", string(gotBytes))
	}
}

func TestBottomPanelTabbedSwitching(t *testing.T) {
	a, tt := openTreeApp(t)
	a.toggleProblems()
	a.toggleErrors()
	tt.Advance(150 * time.Millisecond)

	if got := a.activeBottomTabPeek(); got != "errors" {
		t.Fatalf("activeBottomTab = %q, want errors", got)
	}
	if !tt.HasText("ERRORS") {
		t.Fatalf("ERRORS panel missing; texts=%q", tt.Texts())
	}
	if tt.HasText("PROBLEMS") {
		t.Fatalf("PROBLEMS panel should not stack vertically while Errors tab is active; texts=%q", tt.Texts())
	}

	if err := tt.Click("Problems"); err != nil {
		t.Fatalf("click Problems tab: %v (texts=%q)", err, tt.Texts())
	}
	tt.Advance(150 * time.Millisecond)
	if got := a.activeBottomTabPeek(); got != "problems" {
		t.Fatalf("activeBottomTab after clicking Problems tab = %q, want problems", got)
	}
	if !tt.HasText("PROBLEMS") {
		t.Fatalf("PROBLEMS panel missing after tab switch; texts=%q", tt.Texts())
	}
}

func TestF1CommandPaletteDiffEscAndSCMAutoStagePrompt(t *testing.T) {
	a, tt := openViewsApp(t, writeViewsFixture(t))
	// F1 opens Command Palette.
	tt.Key(0, ui.KeyF1)
	tt.Advance(100 * time.Millisecond)
	if !a.pickerOpen.Peek() || a.pickerMode.Peek() != "commands" {
		t.Fatalf("F1 picker state open=%v mode=%q, want commands", a.pickerOpen.Peek(), a.pickerMode.Peek())
	}
	a.closePicker()
	tt.Advance(50 * time.Millisecond)

	// Esc in a Diff tab returns to the file's Editor tab.
	a.openRel("main.go", nil, false)
	g := a.focusedGroupPeek()
	diffTab := diffGroupTab("main.go")
	a.openTabInGroup(g, diffTab)
	a.activateTabInGroup(g, diffTab.ID)
	tt.Advance(100 * time.Millisecond)
	tt.Key(0, ui.KeyEscape)
	tt.Advance(100 * time.Millisecond)
	if active, ok := g.activeTab(); !ok || active.Kind != tabFile || active.Rel != "main.go" {
		t.Fatalf("active tab after Esc in diff = %+v (ok=%v), want file main.go", active, ok)
	}

	// SCM commit with 0 staged + 1 unstaged prompts Stage All & Commit.
	a.gitState.status.Set(&gitsvc.Status{
		Branch: "main",
		Files:  map[string]gitsvc.FileStatus{"main.go": {Staged: ' ', Worktree: 'M'}},
	})
	a.gitState.msg.Set("quick fix")
	var askedMsg, askedOK string
	a.confirmDialog = func(msg, okLabel string) bool {
		askedMsg, askedOK = msg, okLabel
		return false
	}
	a.gitCommitMessage()
	if !strings.Contains(askedMsg, "Stage all") || askedOK == "" {
		t.Fatalf("auto-stage prompt = (%q, %q), want Stage all confirm", askedMsg, askedOK)
	}
}
