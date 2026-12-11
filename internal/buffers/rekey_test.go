package buffers

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/transport"
)

func rekeyManager(t *testing.T, files map[string]string) (*Manager, string) {
	t.Helper()
	dir := t.TempDir()
	for rel, text := range files {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	return NewManager(lt), dir
}

func TestRekeyPreservesDocAndBuffer(t *testing.T) {
	m, _ := rekeyManager(t, map[string]string{"sub/old.txt": "hi\n", "b.txt": "b\n"})
	d, err := m.Open("sub/old.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Open("b.txt"); err != nil {
		t.Fatal(err)
	}
	buf, st := d.Buffer, d.State
	d.SetLangOverride("python")
	d.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "x"})

	got, err := m.Rekey("sub/old.txt", "sub/new.md")
	if err != nil {
		t.Fatal(err)
	}
	if got != d || d.Buffer != buf || d.State != st {
		t.Fatal("Rekey must keep the same Doc/Buffer/State pointers")
	}
	if d.Rel != "sub/new.md" || d.State.Label != "sub/new.md" {
		t.Fatalf("Rel/Label = %q/%q, want sub/new.md", d.Rel, d.State.Label)
	}
	if want := m.Transport().RelURI("sub/new.md"); d.URI() != want {
		t.Fatalf("URI = %q, want %q", d.URI(), want)
	}
	if _, ok := m.Get("sub/old.txt"); ok {
		t.Fatal("old key must be gone")
	}
	if again, ok := m.Get("sub/new.md"); !ok || again != d {
		t.Fatal("new key must resolve to the same doc")
	}
	if byURI, ok := m.ByURI(m.Transport().RelURI("sub/new.md")); !ok || byURI != d {
		t.Fatal("ByURI(new) must resolve to the same doc")
	}
	if d.Snapshot().String() != "xhi\n" || !d.Buffer.Modified() {
		t.Fatalf("text/modified lost: %q modified=%v", d.Snapshot().String(), d.Buffer.Modified())
	}
	if d.LangOverride() != "python" {
		t.Fatalf("language override lost: %q", d.LangOverride())
	}
	docs := m.Docs()
	if len(docs) != 2 || docs[0] != d {
		t.Fatalf("open order must be preserved, got %v", docs)
	}
}

func TestRekeyRefuses(t *testing.T) {
	m, _ := rekeyManager(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n"})
	d, err := m.Open("a.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Open("b.txt"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ old, new string }{
		{"a.txt", "b.txt"},       // target already open
		{"missing.txt", "c.txt"}, // not open
		{"a.txt", "pic.png"},     // text -> image
		{"a.txt", KeyForExternal("C:/x/a.txt")},
		{KeyForExternal("C:/x/a.txt"), "c.txt"},
		{"a.txt", "untitled:1"},
		{"a.txt", "."},
	} {
		if _, err := m.Rekey(tc.old, tc.new); err == nil {
			t.Errorf("Rekey(%q,%q) succeeded, want error", tc.old, tc.new)
		}
		if d.Rel != "a.txt" {
			t.Fatalf("failed Rekey moved doc to %q", d.Rel)
		}
	}
	// Same-rel is a no-op success.
	if got, err := m.Rekey("a.txt", "a.txt"); err != nil || got != d {
		t.Fatalf("same-rel Rekey = %v,%v", got, err)
	}
}
