package buffers

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	textunicode "golang.org/x/text/encoding/unicode"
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

// Batch33 (T-0082): a touch (same bytes, newer mtime) must update
// DiskMod in ApplyExternal's unchanged branch — otherwise
// FetchExternal re-reads the file every poll round forever.
func TestApplyExternalTouchUpdatesDiskModAndStopsReread(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(p, []byte("hello\r\nworld\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(lt)
	d, err := m.Open("a.txt")
	if err != nil {
		t.Fatal(err)
	}
	newMod := d.DiskMod.Add(2 * time.Hour)
	if err := os.Chtimes(p, newMod, newMod); err != nil {
		t.Fatal(err)
	}
	snap, changed := m.FetchExternal(d)
	if !changed {
		t.Fatal("FetchExternal after touch = unchanged, want changed (mtime moved)")
	}
	if got := m.ApplyExternal(d, snap); got != ReloadNone {
		t.Fatalf("ApplyExternal(touch) = %v, want ReloadNone", got)
	}
	if !d.DiskMod.Equal(newMod) {
		t.Fatalf("DiskMod = %v, want touched mtime %v (re-read storm bug)", d.DiskMod, newMod)
	}
	if _, changed := m.FetchExternal(d); changed {
		t.Fatal("second FetchExternal still reports changed: re-read storm")
	}
}

// Batch33: an on-disk file that grows past MaxOpenSize must never
// be pulled into RAM by the poller / reload / conflict paths.
func TestOversizeExternalNeverReadUnbounded(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(p, []byte("small\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(lt)
	d, err := m.Open("a.txt")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, bytes.Repeat([]byte("x"), MaxOpenSize+1), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.FetchExternal(d); ok {
		t.Fatal("FetchExternal(oversize) = changed, want skipped without a read")
	}
	if got := m.CheckSaveConflict(d); got != SaveChanged {
		t.Fatalf("CheckSaveConflict(oversize) = %v, want SaveChanged (cannot prove unchanged)", got)
	}
	if err := m.Reload(d); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("Reload(oversize) err = %v, want a too-large error", err)
	}
}

// Batch33: concurrent poller (FetchExternal/Docs) vs UI-thread
// Open/Close/Save must be race-free. Run with -race.
func TestManagerConcurrentPollVsEditRace(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a.txt", "b.txt", "c.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(lt)
	da, err := m.Open("a.txt")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 60 {
				_ = m.Docs()
				_, _ = m.FetchExternal(da)
				_, _ = m.Get("a.txt")
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 60 {
			for _, rel := range []string{"b.txt", "c.txt"} {
				if d, err := m.Open(rel); err == nil {
					m.Close(rel)
					_ = d
				}
			}
			_ = m.Save(da)
		}
	}()
	wg.Wait()
}

// Batch33: the exported DecodeText/EncodeText pair round-trips
// GBK CRLF and UTF-16LE BOM exactly (closed-file replace-all).
func TestDecodeEncodeTextExportedRoundTrip(t *testing.T) {
	gbk := gbkBytes(t, "你好 deep\r\n")
	text, meta, ok := DecodeText(gbk)
	if !ok || text != "你好 deep\n" {
		t.Fatalf("DecodeText(GBK) = %q ok=%v, want LF-normalized", text, ok)
	}
	if got := EncodeText(text, meta); !bytes.Equal(got, gbk) {
		t.Fatalf("EncodeText round-trip = % x, want original % x", got, gbk)
	}
	utf16 := utf16Bytes(t, textunicode.LittleEndian, "deep hi\r\n")
	text, meta, ok = DecodeText(utf16)
	if !ok || text != "deep hi\n" {
		t.Fatalf("DecodeText(UTF16) = %q ok=%v", text, ok)
	}
	if got := EncodeText(text, meta); !bytes.Equal(got, utf16) {
		t.Fatalf("EncodeText(UTF16) = % x, want % x", got, utf16)
	}
	// Truncated UTF-16 (odd byte count) reports ok=false so callers
	// skip rather than replace on empty text.
	if _, _, ok := DecodeText([]byte{0xFF, 0xFE, 'a'}); ok {
		t.Fatal("DecodeText(truncated UTF16) ok = true, want false")
	}
}

type readWithInfoTransport struct {
	transport.Transport
	statCalls         int
	readCalls         int
	readWithInfoCalls int
}

func (r *readWithInfoTransport) Stat(ctx context.Context, rel string) (transport.Info, error) {
	r.statCalls++
	return r.Transport.Stat(ctx, rel)
}

func (r *readWithInfoTransport) Read(ctx context.Context, rel string) ([]byte, error) {
	r.readCalls++
	return r.Transport.Read(ctx, rel)
}

func (r *readWithInfoTransport) ReadWithInfo(ctx context.Context, rel string, maxBytes int64) ([]byte, transport.Info, error) {
	r.readWithInfoCalls++
	info, err := r.Transport.Stat(ctx, rel)
	if err != nil {
		return nil, transport.Info{}, err
	}
	if info.IsDir || (maxBytes > 0 && info.Size > maxBytes) {
		return nil, info, nil
	}
	data, err := r.Transport.Read(ctx, rel)
	return data, info, err
}

func TestOpenUsesReadWithInfoAndOpenPreloaded(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.cu"), []byte("__global__ void k() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.cu"), []byte("int x = 1;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	rt := &readWithInfoTransport{Transport: lt}
	m := NewManager(rt)

	d, err := m.Open("a.cu")
	if err != nil || d == nil {
		t.Fatalf("Open(a.cu): d=%v err=%v", d, err)
	}
	if rt.readWithInfoCalls != 1 || rt.statCalls != 0 || rt.readCalls != 0 {
		t.Fatalf("Open calls: readWithInfo=%d stat=%d read=%d, want 1/0/0", rt.readWithInfoCalls, rt.statCalls, rt.readCalls)
	}

	data, info, err := m.FetchFile(context.Background(), "b.cu")
	if err != nil {
		t.Fatalf("FetchFile(b.cu): %v", err)
	}
	before := rt.readWithInfoCalls
	d2, err := m.OpenPreloaded("b.cu", data, info)
	if err != nil || d2 == nil || d2.Snapshot().String() != "int x = 1;\n" {
		t.Fatalf("OpenPreloaded(b.cu): d=%v err=%v", d2, err)
	}
	if rt.readWithInfoCalls != before {
		t.Fatalf("OpenPreloaded triggered extra transport I/O")
	}
}
