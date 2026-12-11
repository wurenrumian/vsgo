package app

import (
	"testing"

	"vsgo/internal/buffers"
)

func closeSaveSetup(t *testing.T) (*App, string) {
	t.Helper()
	a, _, dir := openBatch20App(t, map[string]string{"note.txt": "hello\n"})
	dirtyDoc(t, a, "note.txt", "edited\n")
	return a, dir
}

func TestCloseModifiedSave(t *testing.T) {
	a, dir := closeSaveSetup(t)
	a.closeDialog = func(d *buffers.Doc) closeChoice {
		if d.Rel != "note.txt" {
			t.Errorf("closeDialog doc = %q, want note.txt", d.Rel)
		}
		return closeSave
	}
	a.CloseDoc("note.txt")
	if _, ok := a.bufs.Get("note.txt"); ok {
		t.Fatal("tab still open after Save")
	}
	if got := diskText(t, dir, "note.txt"); got != "hello\nedited\n" {
		t.Fatalf("disk = %q, want saved buffer", got)
	}
}

func TestCloseModifiedDontSave(t *testing.T) {
	a, dir := closeSaveSetup(t)
	a.closeDialog = func(*buffers.Doc) closeChoice { return closeDiscard }
	a.CloseDoc("note.txt")
	if _, ok := a.bufs.Get("note.txt"); ok {
		t.Fatal("tab still open after Don't Save")
	}
	if got := diskText(t, dir, "note.txt"); got != "hello\n" {
		t.Fatalf("disk = %q, want unchanged", got)
	}
}

func TestCloseModifiedCancel(t *testing.T) {
	a, dir := closeSaveSetup(t)
	d, _ := a.bufs.Get("note.txt")
	before := d.Buffer.String()
	a.closeDialog = func(*buffers.Doc) closeChoice { return closeCancel }
	a.CloseDoc("note.txt")
	got, ok := a.bufs.Get("note.txt")
	if !ok {
		t.Fatal("tab closed after Cancel")
	}
	if got.Buffer.String() != before || !got.Buffer.Modified() {
		t.Fatalf("buffer = %q modified=%v, want unchanged dirty buffer", got.Buffer.String(), got.Buffer.Modified())
	}
	if disk := diskText(t, dir, "note.txt"); disk != "hello\n" {
		t.Fatalf("disk = %q, want unchanged", disk)
	}
}

func TestCloseModifiedSaveFailureKeepsTab(t *testing.T) {
	a, dir := closeSaveSetup(t)
	d, _ := a.bufs.Get("note.txt")
	before := d.Buffer.String()
	// File changed on disk since open; declining the save-conflict
	// overwrite makes saveDoc fail, so the tab must stay open.
	externalRewrite(t, dir, d, "external\n")
	a.saveConflictDialog = func(string) int { return saveConflictCancel }
	a.closeDialog = func(*buffers.Doc) closeChoice { return closeSave }
	a.CloseDoc("note.txt")
	got, ok := a.bufs.Get("note.txt")
	if !ok {
		t.Fatal("tab closed after failed save")
	}
	if got.Buffer.String() != before {
		t.Fatalf("buffer = %q, want unchanged %q", got.Buffer.String(), before)
	}
	if disk := diskText(t, dir, "note.txt"); disk != "external\n" {
		t.Fatalf("disk = %q, want external content untouched", disk)
	}
}
