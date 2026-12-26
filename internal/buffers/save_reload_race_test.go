package buffers

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/transport"
)

func TestFinishSaveAsKeepsDirtyOnConcurrentEdit(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(lt)
	d, err := mgr.Open("a.txt")
	if err != nil {
		t.Fatal(err)
	}
	d.Buffer.Edit(editor.Edit{Start: 0, End: 2, Text: "v2"})
	w, err := mgr.WriteAsContext(context.Background(), d, "b.txt")
	if err != nil {
		t.Fatal(err)
	}
	// Simulate an edit landing while WriteAsContext was in flight.
	d.Buffer.Edit(editor.Edit{Start: 0, End: 2, Text: "v3"})
	if err := mgr.FinishSaveAs(d, "b.txt", w); err != nil {
		t.Fatal(err)
	}
	if !d.Buffer.Modified() {
		t.Fatal("FinishSaveAs cleared Modified despite edit during WriteAsContext")
	}
}

func TestPreparePreviewDataShortInvalidUTF8BOMNoPanic(t *testing.T) {
	// Trimming 1 byte leaves just the BOM without panicking.
	short := []byte{0xEF, 0xBB, 0xBF, 0xFF}
	got, err := preparePreviewData("short.txt", short)
	if err != nil || len(got) != len(utf8BOM) {
		t.Fatalf("preparePreviewData(short) = (%x, %v), want BOM nil", got, err)
	}
	// More than 3 invalid trailing bytes cannot be trimmed into valid UTF-8.
	bad := []byte{0xEF, 0xBB, 0xBF, 0xFF, 0xFF, 0xFF, 0xFF}
	if _, err := preparePreviewData("bad.txt", bad); err == nil {
		t.Fatal("expected error for invalid UTF-8 BOM preview")
	}
}

func TestEncodeTextUTF16AlignmentOnFallback(t *testing.T) {
	// Valid UTF-8 text with UTF-16LE encoding must always have even byte length.
	out := encodeText("hello\nworld", docEncoding{kind: encUTF16LE, bom: true, eol: EOLLF})
	if len(out)%2 != 0 {
		t.Fatalf("UTF-16LE output length %d is odd", len(out))
	}
}
