package buffers

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui/editor"
	"vsgo/internal/transport"
)

func untitledTestManager(t *testing.T) (*Manager, string) {
	t.Helper()
	dir := t.TempDir()
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	return NewManager(lt), dir
}

func TestUntitledNewUniqueKeys(t *testing.T) {
	m, _ := untitledTestManager(t)
	d1 := m.NewUntitled()
	d2 := m.NewUntitled()
	if d1.Rel != "untitled:1" || d2.Rel != "untitled:2" {
		t.Fatalf("keys = %q, %q, want untitled:1/2", d1.Rel, d2.Rel)
	}
	if d1.Name() != "Untitled-1" || d1.DisplayPath() != "Untitled-1" || d2.Name() != "Untitled-2" {
		t.Fatalf("names = %q/%q, %q", d1.Name(), d1.DisplayPath(), d2.Name())
	}
	if d1.URI() != "" || d1.State.Label != "Untitled-1" || d1.State.ReadOnly {
		t.Fatalf("uri=%q label=%q readonly=%v", d1.URI(), d1.State.Label, d1.State.ReadOnly)
	}
	if d1.Buffer == nil || d1.Buffer.String() != "" || d1.Buffer.Modified() {
		t.Fatalf("buffer = %v modified=%v", d1.Buffer, d1.Buffer != nil && d1.Buffer.Modified())
	}
	if got, ok := m.Get("untitled:1"); !ok || got != d1 {
		t.Fatalf("Get(untitled:1) = %v, %v", got, ok)
	}
	m.Close("untitled:1")
	d3 := m.NewUntitled()
	if d3.Rel != "untitled:1" {
		t.Fatalf("reused key = %q, want untitled:1", d3.Rel)
	}
	if len(m.Docs()) != 2 {
		t.Fatalf("Docs() = %d, want 2", len(m.Docs()))
	}
}

func TestUntitledSaveRefusesAndSaveAsRekeys(t *testing.T) {
	m, dir := untitledTestManager(t)
	d := m.NewUntitled()
	d.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "hello\n"})
	if err := m.Save(d); !errors.Is(err, ErrUntitledSave) {
		t.Fatalf("Save err = %v, want ErrUntitledSave", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "untitled:1")); !os.IsNotExist(err) {
		t.Fatalf("synthetic file stat err = %v, want not exist", err)
	}
	if err := m.SaveAll(); err != nil {
		t.Fatalf("SaveAll err = %v, want nil (untitled skipped)", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "untitled:1")); !os.IsNotExist(err) {
		t.Fatalf("SaveAll wrote synthetic file: %v", err)
	}
	if err := m.SaveAs(d, "note.txt"); err != nil {
		t.Fatalf("SaveAs err = %v", err)
	}
	if d.Rel != "note.txt" || d.Name() != "note.txt" || d.Buffer.Modified() {
		t.Fatalf("after SaveAs rel=%q name=%q modified=%v", d.Rel, d.Name(), d.Buffer.Modified())
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "note.txt")); string(b) != "hello\n" {
		t.Fatalf("note.txt = %q", b)
	}
	if _, ok := m.Get("untitled:1"); ok {
		t.Fatal("doc still registered under synthetic key")
	}
	if got, ok := m.Get("note.txt"); !ok || got != d {
		t.Fatalf("Get(note.txt) = %v, %v", got, ok)
	}
}

func TestUntitledNeverStatsSyntheticKey(t *testing.T) {
	m, _ := untitledTestManager(t)
	d := m.NewUntitled()
	d.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "x"})
	if _, ok := m.FetchExternal(d); ok {
		t.Fatal("FetchExternal reported a change for untitled")
	}
	if r := m.CheckExternal(d); r != ReloadNone {
		t.Fatalf("CheckExternal = %v, want ReloadNone", r)
	}
	if r := m.CheckSaveConflict(d); r != SaveOK {
		t.Fatalf("CheckSaveConflict = %v, want SaveOK", r)
	}
	if err := m.Reload(d); !errors.Is(err, ErrUntitledSave) {
		t.Fatalf("Reload err = %v, want ErrUntitledSave", err)
	}
	if _, err := m.Open("untitled:9"); err == nil {
		t.Fatal("Open(untitled:9) succeeded for a doc that is not open")
	}
}
