package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
	"vsgo/internal/workspace"
)

func s3MustDoc(t *testing.T, a *App, rel string) *buffers.Doc {
	t.Helper()
	d, ok := a.bufs.Get(rel)
	if !ok {
		t.Fatalf("%s is not open", rel)
	}
	return d
}

// --- 1. Tab management: close to the right / close saved ---

func TestS3TabContextMenuCloseToRight(t *testing.T) {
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
	for _, want := range []string{"Close to the Right", "Close Saved"} {
		found := false
		for _, m := range menu {
			if m == want {
				found = true
			}
		}
		if !found {
			t.Errorf("tab context menu = %v, want %q", menu, want)
		}
	}
	if err := tt.ChooseMenuItem("Close to the Right"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if _, ok := a.bufs.Get("src/top.go"); !ok {
		t.Error("top.go (left of clicked tab) should survive Close to the Right")
	}
	if _, ok := a.bufs.Get(".hidden/secret.txt"); !ok {
		t.Error("secret.txt (clicked tab) should survive Close to the Right")
	}
	if _, ok := a.bufs.Get("src/sub/deep.go"); ok {
		t.Error("deep.go (right of clicked tab) should be closed")
	}
}

func TestS3CloseToRightPromptsDirtyAndCloseSavedSkipsDirty(t *testing.T) {
	a, _, _ := openBatch20App(t, map[string]string{
		"a.txt": "a\n", "b.txt": "b\n", "c.txt": "c\n", "d.txt": "d\n",
	})
	for _, rel := range []string{"a.txt", "b.txt", "c.txt", "d.txt"} {
		if a.openRel(rel, nil, false) == nil {
			t.Fatalf("openRel %s nil", rel)
		}
	}
	c := s3MustDoc(t, a, "c.txt")
	c.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "x"})

	prompts := 0
	a.closeDialog = func(*buffers.Doc) closeChoice { prompts++; return closeCancel }
	a.closeEditorsToTheRight("a.txt")
	if prompts != 1 {
		t.Fatalf("dirty prompt count = %d, want 1 (only c.txt)", prompts)
	}
	for _, rel := range []string{"a.txt", "c.txt"} {
		if _, ok := a.bufs.Get(rel); !ok {
			t.Errorf("%s should still be open after Close to the Right", rel)
		}
	}
	for _, rel := range []string{"b.txt", "d.txt"} {
		if _, ok := a.bufs.Get(rel); ok {
			t.Errorf("%s should be closed by Close to the Right", rel)
		}
	}

	a.closeSavedEditors()
	if _, ok := a.bufs.Get("a.txt"); ok {
		t.Error("clean a.txt should be closed by Close Saved")
	}
	if _, ok := a.bufs.Get("c.txt"); !ok {
		t.Error("dirty c.txt must survive Close Saved")
	}
}

func TestS3TabBarManyTabsStillRender(t *testing.T) {
	files := map[string]string{}
	for i := range 20 {
		files[filepath.ToSlash(filepath.Join("d", string(rune('a'+i))+".txt"))] = "x\n"
	}
	a, tt, _ := openBatch20App(t, files)
	for rel := range files {
		a.openRel(rel, nil, false)
	}
	tt.Advance(200 * time.Millisecond)
	if !tt.HasText("t.txt") {
		t.Fatalf("last tab t.txt missing from tab bar; texts=%q", tt.Texts())
	}
}

// --- 2. Clickable status-bar language + command ---

func TestS3StatusBarLanguageClickOpensPicker(t *testing.T) {
	a, tt := openViewsApp(t, writeViewsFixture(t))
	// main.go's language id is "go", shown in the status bar.
	a.openRel("main.go", nil, false)
	tt.Advance(200 * time.Millisecond)
	if !tt.HasText("go") {
		t.Fatalf("language text missing; texts=%q", tt.Texts())
	}
	if err := tt.Click("go"); err != nil {
		t.Fatalf("click language: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(150 * time.Millisecond)
	if !a.pickerOpen.Peek() {
		t.Fatal("language click did not open the picker")
	}
	if got := a.pickerEffectiveMode(); got != "language" {
		t.Fatalf("picker mode = %q, want language", got)
	}
}

func TestS3ChangeLanguageModeCommand(t *testing.T) {
	a, _, _ := openBatch20App(t, map[string]string{"s.py": "x = 1\n"})
	// No active file: toasts "No active file", opens nothing.
	gotToast := ""
	a.toast = func(msg string) { gotToast = msg }
	if !a.runCommandByID("editor.action.changeLanguageMode") {
		t.Fatal("editor.action.changeLanguageMode not registered")
	}
	if gotToast != "No active file" {
		t.Fatalf("toast = %q, want %q", gotToast, "No active file")
	}
	if a.pickerOpen.Peek() {
		t.Fatal("picker opened with no active file")
	}
	a.openRel("s.py", nil, false)
	a.runCommandByID("editor.action.changeLanguageMode")
	if !a.pickerOpen.Peek() || a.pickerEffectiveMode() != "language" {
		t.Fatalf("command did not open language picker: open=%v mode=%q",
			a.pickerOpen.Peek(), a.pickerEffectiveMode())
	}
}

// --- 3a. Errors copy ---

func TestS3ErrorsCopyButtons(t *testing.T) {
	a, tt := openTreeApp(t)
	a.recordError("first boom")
	a.recordError("second boom")
	a.showErrors.Set(true)
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("Copy All") {
		t.Fatalf("Copy All missing; texts=%q", tt.Texts())
	}
	if err := tt.Click("Copy All"); err != nil {
		t.Fatalf("click Copy All: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(100 * time.Millisecond)
	clip := tt.Clipboard()
	entries := a.errorEntries.Peek()
	if len(entries) != 2 {
		t.Fatalf("entries = %d, want 2", len(entries))
	}
	wantAll := formatErrorEntry(entries[0]) + "\n" + formatErrorEntry(entries[1])
	if clip != wantAll {
		t.Fatalf("clipboard after Copy All = %q, want %q", clip, wantAll)
	}
	// Per-row Copy: a single formatted entry.
	if err := tt.Click("Copy"); err != nil {
		t.Fatalf("click Copy: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(100 * time.Millisecond)
	clip = tt.Clipboard()
	if clip != formatErrorEntry(entries[0]) && clip != formatErrorEntry(entries[1]) {
		t.Fatalf("clipboard after row Copy = %q, want one formatted entry", clip)
	}
	if !strings.Contains(formatErrorEntry(entries[0]), entries[0].Msg) {
		t.Fatalf("formatted entry %q lacks message", formatErrorEntry(entries[0]))
	}
	// HH:MM:SS shape.
	ts := formatErrorEntry(entries[0])[:8]
	if len(ts) != 8 || ts[2] != ':' || ts[5] != ':' {
		t.Fatalf("timestamp prefix = %q, want HH:MM:SS", ts)
	}
}

// --- 3b. Problems severity filter ---

func TestS3FilterProblemGroupsPure(t *testing.T) {
	groups := []problemGroup{
		{Rel: "a.go", Items: []problemItem{
			{Rel: "a.go", Diag: editor.Diagnostic{Severity: editor.SeverityError, Message: "e1"}},
			{Rel: "a.go", Diag: editor.Diagnostic{Severity: editor.SeverityWarning, Message: "w1"}},
		}},
		{Rel: "b.go", Items: []problemItem{
			{Rel: "b.go", Diag: editor.Diagnostic{Severity: editor.SeverityWarning, Message: "w2"}},
		}},
	}
	errs := filterProblemGroups(groups, problemFilterErrors)
	if len(errs) != 1 || errs[0].Rel != "a.go" || len(errs[0].Items) != 1 {
		t.Fatalf("errors filter = %+v, want only a.go/e1", errs)
	}
	rows := buildProblemRows(errs)
	if len(rows) != 2 || !rows[0].Header || rows[0].Count != 1 {
		t.Fatalf("filtered rows = %+v, want header(count=1)+item", rows)
	}
	warns := filterProblemGroups(groups, problemFilterWarnings)
	if len(warns) != 2 || len(warns[0].Items) != 1 || len(warns[1].Items) != 1 {
		t.Fatalf("warnings filter = %+v, want both files with 1 each", warns)
	}
	if all := filterProblemGroups(groups, problemFilterAll); len(all) != 2 || len(all[0].Items) != 2 {
		t.Fatalf("all filter = %+v, want unchanged", all)
	}
}

func TestS3ProblemsFilterUI(t *testing.T) {
	a, tt := openTreeApp(t)
	deep := a.openRel("src/sub/deep.go", nil, false)
	top := a.openRel("src/top.go", nil, false)
	tt.Advance(150 * time.Millisecond)
	off := strings.Index(deep.Snapshot().String(), "Deep")
	injectDiag(t, a, "src/sub/deep.go", editor.Diagnostic{
		Start: off, End: off + 4, Severity: editor.SeverityError,
		Message: "undefined: Deep", Source: "testls",
	})
	topOff := strings.Index(top.Snapshot().String(), "src")
	injectDiag(t, a, "src/top.go", editor.Diagnostic{
		Start: topOff, End: topOff + 3, Severity: editor.SeverityWarning,
		Message: "unused package name", Source: "testls",
	})
	tt.Advance(150 * time.Millisecond)
	a.showProblems.Set(true)
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("undefined: Deep") || !tt.HasText("unused package name") {
		t.Fatalf("both problems should show under All; texts=%q", tt.Texts())
	}

	if err := tt.Click("Errors"); err != nil {
		t.Fatalf("click Errors filter: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("undefined: Deep") {
		t.Errorf("error missing under Errors filter; texts=%q", tt.Texts())
	}
	if tt.HasText("unused package name") {
		t.Errorf("warning shown under Errors filter; texts=%q", tt.Texts())
	}
	if n := a.diagCount.Peek(); n != 2 {
		t.Errorf("diagCount = %d, want 2 (filter must not change totals)", n)
	}

	if err := tt.Click("Warnings"); err != nil {
		t.Fatalf("click Warnings filter: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("unused package name") || tt.HasText("undefined: Deep") {
		t.Errorf("warnings filter wrong; texts=%q", tt.Texts())
	}

	if err := tt.Click("All"); err != nil {
		t.Fatalf("click All filter: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("undefined: Deep") || !tt.HasText("unused package name") {
		t.Errorf("All filter should restore both; texts=%q", tt.Texts())
	}
}

// --- 4. Find in Folder + per-file replace ---

func TestS3OpenSearchInFolder(t *testing.T) {
	a, _ := openTreeApp(t)
	a.openSearchInFolder("src/sub")
	if got := a.activity.Peek(); got != "search" {
		t.Fatalf("activity = %q, want search", got)
	}
	if got := a.search.include.Peek(); got != "src/sub/**" {
		t.Fatalf("include = %q, want src/sub/**", got)
	}
	a.openSearchInFolder(".")
	if got := a.search.include.Peek(); got != "" {
		t.Fatalf("include for root = %q, want empty", got)
	}
}

func TestS3ExplorerFindInFolderMenu(t *testing.T) {
	a, tt := openTreeApp(t)
	if err := tt.RightClick("src"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(50 * time.Millisecond)
	found := false
	for _, m := range tt.Menu() {
		if m == "Find in Folder…" {
			found = true
		}
	}
	if !found {
		t.Fatalf("folder menu = %v, want Find in Folder…", tt.Menu())
	}
	if err := tt.ChooseMenuItem("Find in Folder…"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if got := a.search.include.Peek(); got != "src/**" {
		t.Fatalf("include = %q, want src/**", got)
	}
	if got := a.activity.Peek(); got != "search" {
		t.Fatalf("activity = %q, want search", got)
	}
}

func TestS3ReplaceInFileOpenAndClosed(t *testing.T) {
	a, tt, dir := openBatch20App(t, map[string]string{
		"a.txt": "foo foo\nfoo\n",
		"b.txt": "foo\n",
	})
	a.openRel("a.txt", nil, false)
	tt.Advance(100 * time.Millisecond)
	a.search.query.Set("foo")
	a.search.replace.Set("bar")
	a.search.results.Set([]searchHit{
		{Rel: "a.txt", Line: 1, Text: "foo foo"},
		{Rel: "a.txt", Line: 2, Text: "foo"},
		{Rel: "b.txt", Line: 1, Text: "foo"},
	})
	// Decline first: nothing changes.
	a.confirmDialog = func(string, string) bool { return false }
	a.ReplaceInFile("a.txt")
	if got := s3MustDoc(t, a, "a.txt").Buffer.String(); got != "foo foo\nfoo\n" {
		t.Fatalf("declined replace changed buffer: %q", got)
	}
	// Accept for the open file only.
	label := ""
	a.confirmDialog = func(_ string, l string) bool { label = l; return true }
	a.ReplaceInFile("a.txt")
	if label != "Replace" {
		t.Fatalf("confirm label = %q, want Replace", label)
	}
	d := s3MustDoc(t, a, "a.txt")
	if got := d.Buffer.String(); got != "bar bar\nbar\n" {
		t.Fatalf("buffer after ReplaceInFile = %q, want bar bar/bar", got)
	}
	if !d.Buffer.Modified() {
		t.Error("open buffer should stay dirty after replace")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "b.txt")); string(b) != "foo\n" {
		t.Fatalf("b.txt touched by a.txt replace: %q", b)
	}
	// Closed file: written directly, asynchronously.
	a.ReplaceInFile("b.txt")
	if !pollUntil(tt, func() bool {
		b, err := os.ReadFile(filepath.Join(dir, "b.txt"))
		return err == nil && string(b) == "bar\n"
	}) {
		b, _ := os.ReadFile(filepath.Join(dir, "b.txt"))
		t.Fatalf("closed b.txt = %q, want bar", b)
	}
	// Header button visible once the replace box has text, and
	// clicking it replaces only its file (fresh fixture state via
	// results for a.txt already replaced: re-seed buffer text).
	a.search.results.Set([]searchHit{{Rel: "b.txt", Line: 1, Text: "bar"}})
	a.setActivity("search")
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("Replace") {
		t.Fatalf("per-file Replace button missing; texts=%q", tt.Texts())
	}
}

// --- 5. Prompt titles + folder rename ---

func TestS3NewPromptTitlesShowTargetDir(t *testing.T) {
	a, _, _ := openBatch20App(t, map[string]string{"src/top.go": "package src\n"})
	a.promptNewFile("src/sub")
	if got := a.promptTitle.Peek(); got != "New File in src/sub/" {
		t.Fatalf("promptNewFile title = %q, want %q", got, "New File in src/sub/")
	}
	a.cancelPrompt()
	a.promptNewFile(".")
	if got := a.promptTitle.Peek(); got != "New File" {
		t.Fatalf("root promptNewFile title = %q, want New File", got)
	}
	a.cancelPrompt()
	a.promptNewFolder("src")
	if got := a.promptTitle.Peek(); got != "New Folder in src/" {
		t.Fatalf("promptNewFolder title = %q, want %q", got, "New Folder in src/")
	}
	a.cancelPrompt()
	a.promptNewFolder(".")
	if got := a.promptTitle.Peek(); got != "New Folder" {
		t.Fatalf("root promptNewFolder title = %q, want New Folder", got)
	}
}

func TestS3RenameFolderWithCleanOpenFiles(t *testing.T) {
	a, _, dir := openBatch20App(t, map[string]string{
		"sub/f2.txt":       "two\n",
		"sub/inner/f1.txt": "one\n",
		"outside.txt":      "out\n",
	})
	a.openRel("outside.txt", nil, false)
	a.openRel("sub/f2.txt", nil, false)
	a.openRel("sub/inner/f1.txt", nil, false) // active inside the folder

	a.startTreeRename(workspace.Node{Rel: "sub", Name: "sub", IsDir: true})
	a.treeRenameInput.Set("sub2")
	a.commitTreeRename()

	if _, err := os.Stat(filepath.Join(dir, "sub2", "inner", "f1.txt")); err != nil {
		t.Fatalf("renamed folder file missing: %v", err)
	}
	for _, rel := range []string{"sub2/f2.txt", "sub2/inner/f1.txt"} {
		if _, ok := a.bufs.Get(rel); !ok {
			t.Errorf("%s should be reopened at its new path", rel)
		}
	}
	for _, rel := range []string{"sub/f2.txt", "sub/inner/f1.txt"} {
		if _, ok := a.bufs.Get(rel); ok {
			t.Errorf("%s should be gone after folder rename", rel)
		}
	}
	if got := a.activeRel.Peek(); got != "sub2/inner/f1.txt" {
		t.Fatalf("activeRel = %q, want sub2/inner/f1.txt (was active)", got)
	}

	// Dirty inside refuses: dir untouched, doc still open modified.
	d := s3MustDoc(t, a, "sub2/inner/f1.txt")
	d.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "x"})
	a.startTreeRename(workspace.Node{Rel: "sub2", Name: "sub2", IsDir: true})
	a.treeRenameInput.Set("sub3")
	a.commitTreeRename()
	if _, err := os.Stat(filepath.Join(dir, "sub3")); !os.IsNotExist(err) {
		t.Fatalf("dirty rename should be refused, sub3 exists")
	}
	if _, err := os.Stat(filepath.Join(dir, "sub2")); err != nil {
		t.Fatalf("sub2 should remain after refused rename: %v", err)
	}
	d2 := s3MustDoc(t, a, "sub2/inner/f1.txt")
	if !strings.HasPrefix(d2.Buffer.String(), "xone") {
		t.Fatalf("dirty buffer lost: %q", d2.Buffer.String())
	}
}

// --- 6. Picker cancellation wiring ---

func TestS3ClosePickerCancelsFilesLoad(t *testing.T) {
	a, _, _ := openBatch20App(t, map[string]string{"a.txt": "a\n"})
	ctx, cancel := context.WithCancel(context.Background())
	a.setPickerFilesCancel(cancel)
	a.closePicker()
	select {
	case <-ctx.Done():
	default:
		t.Fatal("closePicker did not cancel the files load context")
	}
	// Beginning a new load cancels the previous walk too.
	ctx2, cancel2 := context.WithCancel(context.Background())
	a.setPickerFilesCancel(cancel2)
	a.beginPickerLoad()
	select {
	case <-ctx2.Done():
	default:
		t.Fatal("beginPickerLoad did not cancel the previous walk")
	}
}

// --- commands registry ---

func TestS3NewCommandsRegistered(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	byID := map[string]Command{}
	for _, c := range a.commandList() {
		byID[c.ID] = c
	}
	want := map[string]string{
		"workbench.action.closeEditorsToTheRight": "Close Editors to the Right",
		"workbench.action.closeUnmodifiedEditors": "Close Saved Editors",
		"editor.action.changeLanguageMode":        "Change Language Mode",
	}
	for id, title := range want {
		c, ok := byID[id]
		if !ok {
			t.Errorf("registry missing %q", id)
			continue
		}
		if c.Title != title || c.DefaultKey != 0 || c.DefaultMods != 0 || c.Run == nil {
			t.Errorf("%s = %+v, want title=%q, no chord", id, c, title)
		}
	}
}
