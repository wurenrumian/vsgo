package gitsvc

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"vsgo/internal/transport"
)

func TestFileListInSubdirectory(t *testing.T) {
	repo := t.TempDir()
	gitRun(t, repo, "init", "-q")
	sub := filepath.Join(repo, "sub", "pkg")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "root.txt"), []byte("r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "a.go"), []byte("package pkg\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(t, repo, "add", ".")
	gitRun(t, repo, "commit", "-qm", "init")
	if err := os.WriteFile(filepath.Join(sub, "b.go"), []byte("package pkg\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	lt, err := transport.NewLocal(sub)
	if err != nil {
		t.Fatal(err)
	}
	svc := New(lt)
	files, ok := svc.FileList(t.Context())
	if !ok {
		t.Fatal("FileList returned ok=false")
	}
	if !slices.Contains(files, "a.go") || !slices.Contains(files, "b.go") {
		t.Fatalf("FileList(sub) = %v, want a.go and b.go", files)
	}
	if slices.Contains(files, "root.txt") {
		t.Fatalf("FileList(sub) leaked parent file: %v", files)
	}
}
