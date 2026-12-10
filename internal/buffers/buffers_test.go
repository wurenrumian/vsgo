package buffers

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"vsgo/internal/transport"
)

func TestIsImagePath(t *testing.T) {
	for _, rel := range []string{
		"a.png", "a.jpg", "a.jpeg", "a.gif", "a.webp", "a.svg", "a.bmp",
		"favicon.ico", "scan.tif", "scan.tiff", "pic.avif", "photo.heic",
		"photo.heif", "x.jfif", "x.jxl", "x.qoi", "UPPER.PNG", "dir/Photo.JPG",
	} {
		if !IsImagePath(rel) {
			t.Errorf("IsImagePath(%q) = false, want true", rel)
		}
	}
	for _, rel := range []string{"a.zip", "notes.txt", "main.go", "a.pdf", "kernel.cu", "kernel.cuh", "main.hxx", "stub.pyi", "mod.mts", "mod.cts"} {
		if IsImagePath(rel) {
			t.Errorf("IsImagePath(%q) = true, want false", rel)
		}
	}
}

func TestIsBinaryPath(t *testing.T) {
	for _, rel := range []string{
		"a.zip", "a.tar.gz", "a.pdf", "lib.so", "app.exe", "disk.iso",
		"song.mp3", "clip.mp4", "font.woff2", "lib.pyc", "mod.wasm",
		"ARCHIVE.ZIP",
	} {
		if !IsBinaryPath(rel) {
			t.Errorf("IsBinaryPath(%q) = false, want true", rel)
		}
	}
	for _, rel := range []string{"main.go", "pic.png", "favicon.ico", "README", "kernel.cu", "kernel.cuh", "main.hxx", "stub.pyi", "mod.mts", "mod.cts"} {
		if IsBinaryPath(rel) {
			t.Errorf("IsBinaryPath(%q) = true, want false", rel)
		}
	}
}

func TestOpenBinaryAndImagePreviews(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.zip"), []byte("PK\x03\x04\x00\x00"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "p.ico"), []byte{0, 0, 1, 0, 9, 0}, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "note.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(lt)

	d, err := m.Open("a.zip")
	if err != nil {
		t.Fatalf("Open(a.zip): %v", err)
	}
	if !d.IsBinary || d.IsImage {
		t.Fatalf("a.zip: IsBinary=%v IsImage=%v, want binary only", d.IsBinary, d.IsImage)
	}
	if d.Buffer.String() != "" {
		t.Fatalf("binary doc buffer = %q, want empty", d.Buffer.String())
	}
	if err := m.Save(d); !errors.Is(err, ErrImageReadOnly) {
		t.Fatalf("Save(binary) err = %v, want ErrImageReadOnly", err)
	}

	img, err := m.Open("p.ico")
	if err != nil {
		t.Fatalf("Open(p.ico): %v", err)
	}
	if !img.IsImage || img.IsBinary {
		t.Fatalf("p.ico: IsImage=%v IsBinary=%v, want image only", img.IsImage, img.IsBinary)
	}

	txt, err := m.Open("note.txt")
	if err != nil {
		t.Fatalf("Open(note.txt): %v", err)
	}
	if txt.IsImage || txt.IsBinary {
		t.Fatalf("note.txt: IsImage=%v IsBinary=%v, want neither", txt.IsImage, txt.IsBinary)
	}
	if txt.Buffer.String() != "hello" {
		t.Fatalf("note.txt buffer = %q, want hello", txt.Buffer.String())
	}
}
