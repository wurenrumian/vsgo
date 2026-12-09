package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/transport"
)

func writeFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	src := "package main\n\n// 中文注释\nfunc helper() int { return 42 }\n\nfunc main() { _ = helper() }\n"
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module fixture\n\ngo 1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestOpenEditSave(t *testing.T) {
	dir := writeFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	// Stop gopls before TempDir cleanup: under `go test ./...` the
	// still-starting server can hold the fixture dir on Windows and
	// fail cleanup with "used by another process".
	t.Cleanup(func() {
		if a.lspCancel != nil {
			a.lspCancel()
		}
		if a.lspm != nil {
			a.lspm.Close()
		}
	})
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1100, 750)

	if !tt.HasText("main.go") {
		t.Errorf("file tree missing main.go; texts %q", tt.Texts())
	}
	doc := a.openRel("main.go", nil, false)
	if doc == nil {
		t.Fatal("openRel returned nil")
	}
	tt.Advance(200 * time.Millisecond) // let the editor mount and focus
	if tt.HasText("Open a folder, then open a file from the tree.") {
		t.Errorf("editor area still shows the placeholder; texts %q", tt.Texts())
	}
	if !strings.Contains(doc.Buffer.String(), "helper") {
		t.Fatalf("buffer missing fixture content: %q", doc.Buffer.String())
	}

	// Type at the caret (start of file) and check the buffer + dirty dot.
	tt.Type("// hi\n")
	if !strings.HasPrefix(doc.Buffer.String(), "// hi\npackage main") {
		t.Errorf("buffer after typing = %q...", doc.Buffer.String()[:40])
	}
	if !doc.Buffer.Modified() {
		t.Error("buffer should be modified after typing")
	}

	a.SaveActive()
	if doc.Buffer.Modified() {
		t.Error("buffer should be clean after save")
	}
	onDisk, err := os.ReadFile(filepath.Join(dir, "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(onDisk), "// hi\npackage main") {
		t.Errorf("saved file starts with %q", string(onDisk)[:40])
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("signals read once, outside any binding, at %v", u)
	}
}
