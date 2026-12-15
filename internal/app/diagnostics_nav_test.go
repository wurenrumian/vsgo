package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/transport"
)

func TestGotoDiagnosticMultiFileWrapsAcrossAllFiles(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"a.go": "package a\nvar a = 1\n",
		"b.go": "package b\nvar b = 2\n",
		"c.go": "package c\nvar c = 3\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	a := New()
	defer a.disposeForClose()
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a.openProject(lt)

	da := a.openRel("a.go", nil, true)
	db := a.openRel("b.go", nil, true)
	dc := a.openRel("c.go", nil, true)
	da.SetDiagnostics([]editor.Diagnostic{{Start: 10, End: 15, Severity: editor.SeverityError, Message: "err a"}})
	db.SetDiagnostics([]editor.Diagnostic{{Start: 10, End: 15, Severity: editor.SeverityError, Message: "err b"}})
	dc.SetDiagnostics([]editor.Diagnostic{{Start: 10, End: 15, Severity: editor.SeverityError, Message: "err c"}})
	a.recountDiagnostics()

	// Start at b.go at its diagnostic offset; F8 must reach c.go, not wrap back to a.go.
	a.openRel("b.go", nil, true)
	db.State.GoTo(editor.Pos{Line: 1, Col: 0})
	a.gotoDiagnostic(+1)
	if got := a.activeRel.Peek(); got != "c.go" {
		t.Fatalf("F8 from b.go landed on %q, want c.go", got)
	}
	// F8 from c.go wraps to a.go.
	a.gotoDiagnostic(+1)
	if got := a.activeRel.Peek(); got != "a.go" {
		t.Fatalf("F8 from c.go landed on %q, want a.go", got)
	}
	// Shift+F8 from a.go wraps backward to c.go.
	a.gotoDiagnostic(-1)
	if got := a.activeRel.Peek(); got != "c.go" {
		t.Fatalf("Shift+F8 from a.go landed on %q, want c.go", got)
	}
}
