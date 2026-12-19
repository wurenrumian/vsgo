package buffers

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/transport"
)

func testModTime() time.Time { return time.Unix(1_700_000_000, 0) }

// ③: an external doc decodes through the shared chain (GBK
// meta sticks), names itself by the absolute base, and Save refuses
// with ErrExternalReadonly leaving the bytes untouched.
func TestOpenExternalGBKReadonly(t *testing.T) {
	root := t.TempDir()
	lt, err := transport.NewLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(lt)

	outside := t.TempDir()
	abs := filepath.Join(outside, "sub", "gbk.go")
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatal(err)
	}
	gbk := gbkBytes(t, "你好，世界\n")
	if err := os.WriteFile(abs, gbk, 0o644); err != nil {
		t.Fatal(err)
	}

	d, err := m.OpenExternal(abs, gbk, int64(len(gbk)), testModTime())
	if err != nil {
		t.Fatalf("OpenExternal: %v", err)
	}
	if !d.External() {
		t.Fatal("doc.External() = false, want true")
	}
	if d.Rel != KeyForExternal(abs) || !IsExternalKey(d.Rel) {
		t.Fatalf("Rel = %q, want external key", d.Rel)
	}
	if got := d.Buffer.String(); got != "你好，世界\n" {
		t.Fatalf("buffer = %q, want GBK-decoded text", got)
	}
	if d.EncodingLabel() != "GBK" {
		t.Fatalf("EncodingLabel = %q, want GBK", d.EncodingLabel())
	}
	if d.Name() != "gbk.go" {
		t.Fatalf("Name = %q, want gbk.go", d.Name())
	}
	if d.DisplayPath() != abs {
		t.Fatalf("DisplayPath = %q, want %q", d.DisplayPath(), abs)
	}
	if d.LanguageID() != "go" {
		t.Fatalf("LanguageID = %q, want go", d.LanguageID())
	}

	// Re-opening the same abs returns the same *Doc; so does Open
	// by external key (the app's jump-stack re-open path).
	d2, err := m.OpenExternal(abs, gbk, int64(len(gbk)), testModTime())
	if err != nil || d2 != d {
		t.Fatalf("second OpenExternal = %p err=%v, want same doc", d2, err)
	}
	d3, err := m.Open(d.Rel)
	if err != nil || d3 != d {
		t.Fatalf("Open(key) = %p err=%v, want same doc", d3, err)
	}

	if err := m.Save(d); !errors.Is(err, ErrExternalReadonly) {
		t.Fatalf("Save(external) err = %v, want ErrExternalReadonly", err)
	}
	if got, _ := os.ReadFile(abs); !bytes.Equal(got, gbk) {
		t.Fatalf("file after refused Save = % x, want unchanged % x", got, gbk)
	}
}

// ③: SaveAll skips external docs without interrupting the
// batch — the project doc still saves, the external file is
// untouched even with a (API-forced) dirty external buffer.
func TestSaveAllSkipsExternal(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	lt, err := transport.NewLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(lt)
	proj, err := m.Open("a.txt")
	if err != nil {
		t.Fatal(err)
	}

	outside := t.TempDir()
	abs := filepath.Join(outside, "ext.txt")
	extBytes := []byte("external")
	if err := os.WriteFile(abs, extBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	ext, err := m.OpenExternal(abs, extBytes, int64(len(extBytes)), testModTime())
	if err != nil {
		t.Fatal(err)
	}

	proj.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "x"})
	ext.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "y"}) // API-level only; the app editor is ReadOnly
	if err := m.SaveAll(); err != nil {
		t.Fatalf("SaveAll err = %v, want nil (external skipped)", err)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(got) != "xone" {
		t.Fatalf("project file = %q, want saved %q", got, "xone")
	}
	if got, _ := os.ReadFile(abs); string(got) != "external" {
		t.Fatalf("external file = %q, want untouched", got)
	}
}

// ③: external docs are never polled — Fetch/Apply/Check all
// report no-change even after the file changes on disk.
func TestExternalNeverPolled(t *testing.T) {
	lt, err := transport.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(lt)
	outside := t.TempDir()
	abs := filepath.Join(outside, "ext.txt")
	if err := os.WriteFile(abs, []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := m.OpenExternal(abs, []byte("v1"), 2, testModTime())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(abs, []byte("v2-longer"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.FetchExternal(d); ok {
		t.Error("FetchExternal(external) ok = true, want false")
	}
	if got := m.ApplyExternal(d, ExternalSnapshot{Data: []byte("v2-longer")}); got != ReloadNone {
		t.Errorf("ApplyExternal(external) = %v, want ReloadNone", got)
	}
	if got := m.CheckExternal(d); got != ReloadNone {
		t.Errorf("CheckExternal(external) = %v, want ReloadNone", got)
	}
	if d.Buffer.String() != "v1" {
		t.Errorf("buffer = %q, want still v1", d.Buffer.String())
	}
}

func TestBinaryDocDoesNotRetainRawBytes(t *testing.T) {
	dir := t.TempDir()
	raw := []byte{0x00, 0x01, 0x02, 0x03, 0xff}
	if err := os.WriteFile(filepath.Join(dir, "blob.bin"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(lt)
	d, err := m.Open("blob.bin")
	if err != nil {
		t.Fatal(err)
	}
	if !d.IsBinary {
		t.Fatal("expected IsBinary = true")
	}
	if d.ImageData != nil {
		t.Fatalf("binary doc retained %d raw bytes, want nil", len(d.ImageData))
	}
	if got := m.ApplyExternal(d, ExternalSnapshot{Data: raw}); got != ReloadNone {
		t.Fatalf("ApplyExternal(same) = %v, want ReloadNone", got)
	}
	changed := []byte{0x00, 0x01, 0x02, 0x03, 0xfe}
	if got := m.ApplyExternal(d, ExternalSnapshot{Data: changed}); got != Reloaded {
		t.Fatalf("ApplyExternal(changed) = %v, want Reloaded", got)
	}
	if d.ImageData != nil {
		t.Fatalf("binary doc retained %d raw bytes after reload, want nil", len(d.ImageData))
	}
	if got := m.ApplyExternal(d, ExternalSnapshot{Data: changed}); got != ReloadNone {
		t.Fatalf("ApplyExternal(same after reload) = %v, want ReloadNone", got)
	}
}
