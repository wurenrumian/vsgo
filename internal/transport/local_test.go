package transport

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestLocalRoundTrip(t *testing.T) {
	dir := t.TempDir()
	lt, err := NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := lt.MkdirAll("sub dir"); err != nil {
		t.Fatal(err)
	}
	if err := lt.Write(context.Background(), "sub dir/hello world.txt", []byte("hi")); err != nil {
		t.Fatal(err)
	}
	data, err := lt.Read(context.Background(), "sub dir/hello world.txt")
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "hi" {
		t.Errorf("read %q", data)
	}
	uri := lt.RelURI("sub dir/hello world.txt")
	if !strings.HasPrefix(uri, "file:///") || !strings.Contains(uri, "hello%20world.txt") {
		t.Errorf("uri = %q", uri)
	}
	rel, ok := lt.URIToRel(uri)
	if !ok || rel != "sub dir/hello world.txt" {
		t.Errorf("URIToRel(%q) = %q ok=%v", uri, rel, ok)
	}
	if _, ok := lt.URIToRel("file:///etc/passwd"); ok && runtime.GOOS != "windows" {
		t.Error("outside-root URI accepted")
	}
	if cleaned, err := CleanRel("../escape"); err == nil {
		t.Errorf("CleanRel(../escape) = %q, want error", cleaned)
	}
	entries, err := lt.List(context.Background(), "sub dir")
	if err != nil || len(entries) != 1 {
		t.Errorf("List = %v err=%v", entries, err)
	}
	// Atomic write leaves no temp files behind.
	leftovers, _ := filepath.Glob(filepath.Join(dir, "sub dir", ".vsgo-tmp-*"))
	if len(leftovers) > 0 {
		t.Errorf("temp leftovers %v", leftovers)
	}
}

func TestCleanRelValid(t *testing.T) {
	for in, want := range map[string]string{
		"": ".", ".": ".", "a/b.go": "a/b.go", "a/./b.go": "a/b.go", "a\\b.go": "a/b.go",
	} {
		got, err := CleanRel(in)
		if err != nil || got != want {
			t.Errorf("CleanRel(%q) = %q err=%v want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"../x", "a/../../x", "/abs", "C:/win"} {
		if _, err := CleanRel(bad); err == nil {
			t.Errorf("CleanRel(%q) accepted, want error", bad)
		}
	}
}

func TestLocalRun(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module x\n\ngo 1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lt, err := NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	out, err := lt.Run(context.Background(), ".", "go", "env", "GOROOT")
	if err != nil || len(out) == 0 {
		t.Errorf("Run go env: out=%q err=%v", out, err)
	}
	if !lt.LookPath("go") {
		t.Error("LookPath(go) = false")
	}
	if lt.LookPath("definitely-not-a-real-command-vsgo") {
		t.Error("LookPath(bogus) = true")
	}
}

// ③: ReadAbs reads outside the project root; directories and
// missing files error like Read does.
func TestLocalReadAbsOutsideRoot(t *testing.T) {
	root := t.TempDir()
	lt, err := NewLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	file := filepath.Join(outside, "std lib.go")
	if err := os.WriteFile(file, []byte("package std\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	data, err := lt.ReadAbs(file)
	if err != nil || string(data) != "package std\n" {
		t.Fatalf("ReadAbs = %q err=%v", data, err)
	}
	if _, err := lt.ReadAbs(outside); err == nil {
		t.Error("ReadAbs(dir) err = nil, want error")
	}
	if _, err := lt.ReadAbs(filepath.Join(outside, "missing.go")); err == nil {
		t.Error("ReadAbs(missing) err = nil, want error")
	}
}

// ③: AbsFromURI decodes file URIs to absolute OS paths with
// no root judgment (URIToRel keeps owning the inside-root call).
func TestLocalAbsFromURI(t *testing.T) {
	lt, err := NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// Round trip with a spaced name outside the root.
	abs := filepath.Join(t.TempDir(), "a b.go")
	uri := lt.AbsURI(abs)
	got, ok := lt.AbsFromURI(uri)
	if !ok || got != filepath.Clean(abs) {
		t.Errorf("AbsFromURI(%q) = %q ok=%v, want %q", uri, got, ok, abs)
	}
	// Literal platform forms (existing local_test guard style).
	if runtime.GOOS == "windows" {
		got, ok := lt.AbsFromURI("file:///E:/a%20b.go")
		if !ok || got != `E:\a b.go` {
			t.Errorf("AbsFromURI(windows form) = %q ok=%v, want E:\\a b.go", got, ok)
		}
	} else {
		got, ok := lt.AbsFromURI("file:///a%20b.go")
		if !ok || got != "/a b.go" {
			t.Errorf("AbsFromURI(posix form) = %q ok=%v, want /a b.go", got, ok)
		}
	}
	for _, bad := range []string{"https://example.com/x.go", "file:relative.go", "file://"} {
		if _, ok := lt.AbsFromURI(bad); ok {
			t.Errorf("AbsFromURI(%q) ok = true, want false", bad)
		}
	}
}

// Remove must never delete the project root: empty, root, escaping
// and absolute rels are refused and leave the tree intact, while a
// real child still removes normally.
func TestLocalRemoveRefusesRootAndEscapes(t *testing.T) {
	dir := t.TempDir()
	lt, err := NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "keep.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := lt.MkdirAll("sub"); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"", ".", "../escape", "/abs"} {
		if err := lt.Remove(context.Background(), rel); err == nil {
			t.Errorf("Remove(%q) = nil, want refusal error", rel)
		}
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("project root gone after refused removes: %v", err)
	}
	data, err := lt.Read(context.Background(), "keep.txt")
	if err != nil || string(data) != "keep" {
		t.Fatalf("keep.txt = %q err=%v, want intact", data, err)
	}
	if err := lt.Remove(context.Background(), "keep.txt"); err != nil {
		t.Fatalf("Remove(keep.txt): %v", err)
	}
	if err := lt.Remove(context.Background(), "sub"); err != nil {
		t.Fatalf("Remove(sub): %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "keep.txt")); !os.IsNotExist(err) {
		t.Errorf("keep.txt still present after real Remove (stat err=%v)", err)
	}
}

func TestLocalRenameRefusesRootAndEscapes(t *testing.T) {
	dir := t.TempDir()
	lt, err := NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{
		{"", "b.txt"},
		{".", "b.txt"},
		{"../escape", "b.txt"},
		{"/abs", "b.txt"},
		{"a.txt", ""},
		{"a.txt", "."},
		{"a.txt", "../escape"},
		{"a.txt", "/abs"},
	} {
		if err := lt.Rename(pair[0], pair[1]); err == nil {
			t.Errorf("Rename(%q, %q) = nil, want refusal error", pair[0], pair[1])
		}
	}
	if err := lt.Rename("a.txt", "b.txt"); err != nil {
		t.Fatalf("Rename(a.txt, b.txt): %v", err)
	}
	data, err := lt.Read(context.Background(), "b.txt")
	if err != nil || string(data) != "a" {
		t.Fatalf("b.txt = %q err=%v, want a", data, err)
	}
}
