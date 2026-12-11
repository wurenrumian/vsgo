package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
	"vsgo/internal/transport"
)

func openEOLApp(t *testing.T) (*App, *ui.Tester, string) {
	t.Helper()
	t.Setenv("VSGO_SETTINGS", filepath.Join(t.TempDir(), "settings.json"))
	dir := t.TempDir()
	files := map[string][]byte{
		"a.txt":   []byte("hello\nworld\n"),
		"img.png": []byte("\x89PNG\r\n\x1a\n"),
		"bin.bin": []byte{0, 1, 2, 3},
	}
	for rel, data := range files {
		if err := os.WriteFile(filepath.Join(dir, rel), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)
	return a, tt, dir
}

func readRel(t *testing.T, dir, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestToggleEOLCleanDocWritesThrough(t *testing.T) {
	a, tt, dir := openEOLApp(t)
	d := a.openRel("a.txt", nil, false)
	if d == nil {
		t.Fatal("openRel returned nil")
	}
	tt.Advance(100 * time.Millisecond)
	if d.EOL() != buffers.EOLLF || d.Buffer.Modified() {
		t.Fatalf("precondition EOL=%v modified=%v, want LF/clean", d.EOL(), d.Buffer.Modified())
	}

	a.toggleActiveEOL()
	if d.EOL() != buffers.EOLCRLF {
		t.Errorf("EOL = %v, want CRLF", d.EOL())
	}
	if d.Buffer.Modified() {
		t.Error("clean doc still modified after toggle")
	}
	if got := readRel(t, dir, "a.txt"); got != "hello\r\nworld\r\n" {
		t.Errorf("disk = %q, want CRLF bytes", got)
	}

	a.toggleActiveEOL()
	if d.EOL() != buffers.EOLLF {
		t.Errorf("EOL after toggle back = %v, want LF", d.EOL())
	}
	if got := readRel(t, dir, "a.txt"); got != "hello\nworld\n" {
		t.Errorf("disk after toggle back = %q, want LF bytes", got)
	}
}

func TestToggleEOLModifiedDocDefersWrite(t *testing.T) {
	a, tt, dir := openEOLApp(t)
	d := a.openRel("a.txt", nil, false)
	if d == nil {
		t.Fatal("openRel returned nil")
	}
	tt.Advance(100 * time.Millisecond)
	d.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "x"})
	if !d.Buffer.Modified() {
		t.Fatal("buffer not modified after edit")
	}

	a.toggleActiveEOL()
	if d.EOL() != buffers.EOLCRLF {
		t.Errorf("EOL = %v, want CRLF", d.EOL())
	}
	if !d.Buffer.Modified() {
		t.Error("modified doc became clean after toggle")
	}
	if got := readRel(t, dir, "a.txt"); got != "hello\nworld\n" {
		t.Errorf("disk = %q, want untouched", got)
	}
}

func TestToggleEOLNoOpForNilImageBinaryExternal(t *testing.T) {
	a, _, dir := openEOLApp(t)

	a.toggleActiveEOL() // nil active doc: no-op, no panic

	img := a.openRel("img.png", nil, false)
	if img == nil || !img.IsImage {
		t.Fatalf("img.png did not open as image: %+v", img)
	}
	a.toggleActiveEOL()
	if img.EOL() != buffers.EOLLF {
		t.Errorf("image EOL = %v, want unchanged LF", img.EOL())
	}
	if got := readRel(t, dir, "img.png"); got != "\x89PNG\r\n\x1a\n" {
		t.Errorf("image disk changed: %q", got)
	}

	bin := a.openRel("bin.bin", nil, false)
	if bin == nil || !bin.IsBinary {
		t.Fatalf("bin.bin did not open as binary: %+v", bin)
	}
	a.toggleActiveEOL()
	if bin.EOL() != buffers.EOLLF {
		t.Errorf("binary EOL = %v, want unchanged LF", bin.EOL())
	}

	outside := t.TempDir()
	abs := filepath.Join(outside, "ext.txt")
	if err := os.WriteFile(abs, []byte("ext\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ext, err := a.bufs.OpenExternal(abs, []byte("ext\n"), 4, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	a.setFocusedPaneDoc(ext.Rel)
	if a.activeDoc() != ext {
		t.Fatal("external doc is not active")
	}
	a.toggleActiveEOL()
	if ext.EOL() != buffers.EOLLF {
		t.Errorf("external EOL = %v, want unchanged LF", ext.EOL())
	}
	if data, err := os.ReadFile(abs); err != nil || string(data) != "ext\n" {
		t.Errorf("external disk = %q err=%v, want untouched", data, err)
	}
}
