package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Binary preview: a known binary opens as a read-only placeholder
// doc and pane instead of an error or editable garbage.
func TestBinaryPreviewPane(t *testing.T) {
	a, tt := openTreeApp(t)
	dir := a.proj.T.RootAbs()
	if err := os.WriteFile(filepath.Join(dir, "bundle.zip"), []byte("PK\x03\x04\x00\x00\x01\x02\x03"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.openRel("bundle.zip", nil, false)
	tt.Advance(200 * time.Millisecond)
	d, ok := a.bufs.Get("bundle.zip")
	if !ok {
		t.Fatal("bundle.zip doc not open")
	}
	if !d.IsBinary || d.IsImage {
		t.Fatalf("IsBinary=%v IsImage=%v, want binary only", d.IsBinary, d.IsImage)
	}
	if !tt.HasText("Binary file") {
		t.Fatalf("binary pane not rendered; texts=%q", tt.Texts())
	}
}
