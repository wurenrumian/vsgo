package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/lsp"
	"vsgo/internal/transport"
)

func TestStickyPinsFromLSPSymbols(t *testing.T) {
	src := "class Service:\n    def run(self):\n        x = 1\n        return x\n"
	buf := editor.NewBuffer(src)
	syms := []lsp.Symbol{
		{Name: "Service", Kind: 5, Line: 0, EndLine: 3},
		{Name: "run", Kind: 6, Line: 1, EndLine: 3, Depth: 1},
	}
	pins := stickyPinsFromSymbols(syms, buf.Snapshot(), 2, 2)
	if len(pins) != 2 {
		t.Fatalf("len(pins) = %d, want 2: %+v", len(pins), pins)
	}
	if pins[0].line != 0 || pins[0].text != "class Service:" {
		t.Fatalf("pin[0] = %+v, want line 0 class Service:", pins[0])
	}
	if pins[1].line != 1 || pins[1].text != "def run(self):" {
		t.Fatalf("pin[1] = %+v, want line 1 def run(self):", pins[1])
	}
}

func TestInsertSpacesForDocRespectsGoTabs(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "app.py"), []byte("x = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := New()
	defer a.disposeForClose()
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a.openProject(lt)
	dGo := a.openRel("main.go", nil, true)
	dPy := a.openRel("app.py", nil, true)
	if insertSpacesForDoc(dGo) {
		t.Fatal("Go should format with tabs (insertSpaces=false)")
	}
	if !insertSpacesForDoc(dPy) {
		t.Fatal("Python should format with spaces (insertSpaces=true)")
	}
}

func TestDocumentHighlightsPaintTextBackgrounds(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\nvar x = 1\nvar y = x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := New()
	defer a.disposeForClose()
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a.openProject(lt)
	d := a.openRel("main.go", nil, true)
	done := make(chan struct{})
	a.docHLSource = func(_ context.Context, _ string, _ int) ([]lsp.DocumentHighlight, error) {
		defer close(done)
		return []lsp.DocumentHighlight{
			{Start: 17, End: 18, Kind: 3},
			{Start: 31, End: 32, Kind: 2},
		}, nil
	}
	tk := a.docHLGen.Next()
	posted := make(chan func(), 1)
	a.postMu.Lock()
	a.post = func(fn func()) { posted <- fn }
	a.postMu.Unlock()
	a.fetchDocHighlights(d, d.State, tk)
	<-done
	apply := <-posted
	apply()
	if len(d.State.TextBackgrounds) != 2 {
		t.Fatalf("TextBackgrounds = %d, want 2", len(d.State.TextBackgrounds))
	}
	applyDocHighlights(d.State, nil)
	if len(d.State.TextBackgrounds) != 0 {
		t.Fatalf("TextBackgrounds not cleared: %d", len(d.State.TextBackgrounds))
	}
}
