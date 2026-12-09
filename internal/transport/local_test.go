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
	if err := lt.Write("sub dir/hello world.txt", []byte("hi")); err != nil {
		t.Fatal(err)
	}
	data, err := lt.Read("sub dir/hello world.txt")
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
	entries, err := lt.List("sub dir")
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
