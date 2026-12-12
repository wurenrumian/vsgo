package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/workspace"
)

// --- 4. Find in Folder + per-file replace ---
func TestOpenSearchInFolder(t *testing.T) {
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

func TestExplorerFindInFolderMenu(t *testing.T) {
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

func TestReplaceInFileOpenAndClosed(t *testing.T) {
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
func TestNewPromptTitlesShowTargetDir(t *testing.T) {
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

func TestRenameFolderWithCleanOpenFiles(t *testing.T) {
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
func TestClosePickerCancelsFilesLoad(t *testing.T) {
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
func TestNewCommandsRegistered(t *testing.T) {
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
