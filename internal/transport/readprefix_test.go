package transport

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLocalReadPrefix(t *testing.T) {
	dir := t.TempDir()
	lt, err := NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	content := []byte("0123456789abcdef")
	if err := os.WriteFile(filepath.Join(dir, "f.txt"), content, 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := lt.ReadPrefix("f.txt", 5)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "01234" {
		t.Errorf("ReadPrefix(5) = %q, want %q", got, "01234")
	}
	got, err = lt.ReadPrefix("f.txt", 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(content) {
		t.Errorf("short read = %q, want whole file %q", got, content)
	}
	if got, err := lt.ReadPrefix("f.txt", 0); err != nil || len(got) != 0 {
		t.Errorf("ReadPrefix(0) = %q, %v; want empty, nil", got, err)
	}
	if _, err := lt.ReadPrefix("missing.txt", 5); err == nil {
		t.Error("ReadPrefix(missing) err = nil, want error")
	}
	// File on disk untouched.
	if b, _ := os.ReadFile(filepath.Join(dir, "f.txt")); string(b) != string(content) {
		t.Errorf("file changed: %q", b)
	}
}
