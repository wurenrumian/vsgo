package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vsgo/internal/buffers"
	"vsgo/internal/lsp"
)

// T-0032③: a definition landing outside the project (but on this
// machine) opens a read-only external doc instead of the historical
// refusal — content right, caret on the landing line/col, no LSP
// wiring (no wired flag, no completion/hover callbacks), and Save
// refuses without touching the bytes. A second jump to the same
// abs reuses the same *Doc. Project-internal jumps still land.
func TestJumpToLocationOutsideProjectOpensExternalReadonly(t *testing.T) {
	a, tt := openTreeApp(t)

	outside := t.TempDir()
	content := "package std\n\nfunc Target() {}\n"
	abs := filepath.Join(outside, "pkg.go")
	if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	uri := a.proj.T.AbsURI(abs)
	extAbs, ok := a.proj.T.AbsFromURI(uri)
	if !ok {
		t.Fatalf("precondition: AbsFromURI(%q) not ok", uri)
	}

	var toasts []string
	a.toast = func(m string) { toasts = append(toasts, m) }

	// Line 2 (0-based) is "func Target() {}"; UTF-16 col 5 = 'T'.
	a.jumpToLocation(lsp.Location{URI: uri, Line: 2, Character: 5})
	tt.Advance(150 * time.Millisecond)

	key := buffers.KeyForExternal(extAbs)
	d, ok := a.bufs.Get(key)
	if !ok || d == nil {
		t.Fatalf("external doc not open under key %q; docs=%v", key, a.bufs.Docs())
	}
	if !d.External() || d.Abs != extAbs {
		t.Fatalf("doc Abs=%q External=%v, want %q/true", d.Abs, d.External(), extAbs)
	}
	if d.Buffer.String() != content {
		t.Fatalf("external buffer = %q, want %q", d.Buffer.String(), content)
	}
	if a.activeDoc() != d {
		t.Fatal("external doc is not the active doc")
	}
	if pos := d.State.CursorPos(); pos.Line != 2 || pos.Col != 5 {
		t.Fatalf("caret = %+v, want line 2 col 5", pos)
	}
	// Read-only surface + no LSP wiring: the observable seams are
	// State.ReadOnly (framework mount option), the absent wired
	// flag, and the nil completion/hover callbacks wireEditor
	// would have installed.
	if !d.State.ReadOnly {
		t.Error("external editor State.ReadOnly = false, want true")
	}
	if a.wired[d.Rel] {
		t.Error("a.wired[external] = true, want unwired")
	}
	if d.State.OnCompletion != nil || d.State.OnHover != nil || d.State.OnDefinition != nil {
		t.Error("external doc has LSP callbacks wired, want nil")
	}
	if len(a.mru) > 0 && a.mru[0] == d.Rel {
		t.Error("external key entered the MRU front")
	}
	if d.State.DiffBase != nil {
		t.Error("external doc has a git DiffBase, want nil")
	}

	// Save refuses (toast) and the bytes on disk are untouched.
	a.SaveActive()
	tt.Advance(50 * time.Millisecond)
	found := false
	for _, m := range toasts {
		if strings.Contains(m, "outside the project and read-only") {
			found = true
		}
	}
	if !found {
		t.Fatalf("save refusal toast not seen; toasts=%q", toasts)
	}
	if got, _ := os.ReadFile(abs); string(got) != content {
		t.Fatalf("external file after save attempt = %q, want unchanged", got)
	}
	if err := a.bufs.Save(d); err == nil {
		t.Fatal("bufs.Save(external) err = nil, want ErrExternalReadonly")
	}

	// Second jump to a different line of the same abs: same *Doc.
	toasts = nil
	a.jumpToLocation(lsp.Location{URI: uri, Line: 0, Character: 0})
	tt.Advance(100 * time.Millisecond)
	d2, _ := a.bufs.Get(key)
	if d2 != d {
		t.Fatal("second jump created a new doc, want same *Doc")
	}
	if pos := d.State.CursorPos(); pos.Line != 0 {
		t.Fatalf("caret after second jump line = %d, want 0", pos.Line)
	}

	// Project-internal jump regression: deep.go line 2, col 5.
	a.jumpToLocation(lsp.Location{URI: a.proj.T.RelURI("src/sub/deep.go"), Line: 2, Character: 5})
	tt.Advance(100 * time.Millisecond)
	proj, ok := a.bufs.Get("src/sub/deep.go")
	if !ok || proj.External() {
		t.Fatalf("project doc missing/external: ok=%v doc=%+v", ok, proj)
	}
	if a.activeDoc() != proj {
		t.Fatal("project doc is not active after internal jump")
	}
	if pos := proj.State.CursorPos(); pos.Line != 2 || pos.Col != 5 {
		t.Fatalf("project caret = %+v, want line 2 col 5", pos)
	}
	if proj.State.ReadOnly {
		t.Error("project doc became ReadOnly, want editable")
	}

	// A URI belonging to neither this project nor this machine
	// still gets the historical refusal and opens nothing new.
	before := len(a.bufs.Docs())
	toasts = nil
	a.jumpToLocation(lsp.Location{URI: "https://example.com/x.go", Line: 0, Character: 0})
	if len(a.bufs.Docs()) != before {
		t.Fatal("foreign URI opened a doc, want refusal only")
	}
	found = false
	for _, m := range toasts {
		if strings.Contains(m, "definition is outside the project") {
			found = true
		}
	}
	if !found {
		t.Fatalf("foreign-URI refusal toast not seen; toasts=%q", toasts)
	}
}
