package buffers

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"vsgo/internal/transport"
)

// writeSparseTail writes prefix then extends with a sparse tail to size.
func writeSparseTail(t *testing.T, path string, prefix []byte, size int64) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.Write(prefix); err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(size); err != nil {
		t.Fatal(err)
	}
}

func previewManager(t *testing.T) (*Manager, string) {
	t.Helper()
	dir := t.TempDir()
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	return NewManager(lt), dir
}

func TestOpenPreviewLargeFileTruncatedReadOnly(t *testing.T) {
	m, dir := previewManager(t)
	// 2 MiB of 'a' (the preview window), sparse zero tail past 16 MiB.
	prefix := bytes.Repeat([]byte("a"), MaxPreviewSize)
	writeSparseTail(t, filepath.Join(dir, "big.log"), prefix, 17<<20)

	if _, err := m.Open("big.log"); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("Open err = %v, want ErrTooLarge", err)
	}
	d, err := m.OpenPreview("big.log")
	if err != nil {
		t.Fatal(err)
	}
	if !d.Truncated {
		t.Error("Truncated = false, want true")
	}
	if d.IsImage || d.IsBinary {
		t.Error("text preview marked image/binary")
	}
	if d.State == nil || !d.State.ReadOnly {
		t.Error("State.ReadOnly = false, want true")
	}
	if d.DiskSize != 17<<20 {
		t.Errorf("DiskSize = %d, want %d", d.DiskSize, 17<<20)
	}
	if got := d.Buffer.String(); len(got) != MaxPreviewSize || !utf8.ValidString(got) {
		t.Errorf("buffer len=%d valid=%v, want %d valid", len(got), utf8.ValidString(got), MaxPreviewSize)
	}
	if err := m.Save(d); !errors.Is(err, ErrTruncatedReadOnly) {
		t.Errorf("Save err = %v, want ErrTruncatedReadOnly", err)
	}
	if err := m.SaveAs(d, "copy.log"); !errors.Is(err, ErrTruncatedReadOnly) {
		t.Errorf("SaveAs err = %v, want ErrTruncatedReadOnly", err)
	}
	if err := m.SaveAll(); err != nil {
		t.Errorf("SaveAll err = %v, want nil (skips truncated)", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "copy.log")); !os.IsNotExist(err) {
		t.Errorf("copy.log stat err = %v, want not-exist (SaveAs must not write)", err)
	}
	fi, _ := os.Stat(filepath.Join(dir, "big.log"))
	if fi.Size() != 17<<20 {
		t.Errorf("on-disk size = %d, want unchanged %d", fi.Size(), 17<<20)
	}
	if _, changed := m.FetchExternal(d); changed {
		t.Error("FetchExternal reported change for truncated doc, want poller skip")
	}
	if r := m.CheckExternal(d); r != ReloadNone {
		t.Errorf("CheckExternal = %v, want ReloadNone", r)
	}
}

func TestOpenPreviewSmallDelegatesToOpen(t *testing.T) {
	m, dir := previewManager(t)
	if err := os.WriteFile(filepath.Join(dir, "small.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := m.OpenPreview("small.txt")
	if err != nil {
		t.Fatal(err)
	}
	if d.Truncated {
		t.Error("small file Truncated = true, want false (delegate to Open)")
	}
	if d.State.ReadOnly {
		t.Error("small file ReadOnly = true, want false")
	}
	if d.Buffer.String() != "hello\n" {
		t.Errorf("buffer = %q", d.Buffer.String())
	}
}

func TestOpenPreviewTruncatedUTF8TailTrimmed(t *testing.T) {
	// "aé" is 3 bytes; MaxPreviewSize % 3 == 2 cuts the final é rune.
	data := []byte(strings.Repeat("aé", MaxPreviewSize))
	// A real >16 MiB file whose first MaxPreviewSize bytes cut a rune.
	m, dir := previewManager(t)
	writeSparseTail(t, filepath.Join(dir, "big.txt"), data[:MaxPreviewSize], 17<<20)
	d, err := m.OpenPreview("big.txt")
	if err != nil {
		t.Fatal(err)
	}
	got := d.Buffer.String()
	if !d.Truncated || !utf8.ValidString(got) {
		t.Fatalf("Truncated=%v valid=%v", d.Truncated, utf8.ValidString(got))
	}
	if strings.ContainsRune(got, '�') {
		t.Error("preview contains replacement rune (mojibake)")
	}
	if len(got) >= MaxPreviewSize {
		t.Errorf("buffer len = %d, want trimmed below %d", len(got), MaxPreviewSize)
	}
}

func TestPreparePreviewDataUTF16OddTrimmed(t *testing.T) {
	// UTF-16LE BOM + 'a' + one dangling byte: trim 1 restores decodability.
	data := []byte{0xFF, 0xFE, 'a', 0, 'b'}
	out, err := preparePreviewData("x.txt", data)
	if err != nil {
		t.Fatal(err)
	}
	text, _, ok := DecodeText(out)
	if !ok || text != "a" {
		t.Errorf("decoded %q ok=%v, want %q true", text, ok, "a")
	}
	// Undecodable BOM'd UTF-16 ( lone high surrogate after trims ) errors.
	bad := []byte{0xFF, 0xFE, 0x00, 0xD8, 0x00, 0xD8}
	if _, err := preparePreviewData("x.txt", bad); err == nil {
		t.Error("preparePreviewData(lone surrogates) err = nil, want clear error")
	}
}
