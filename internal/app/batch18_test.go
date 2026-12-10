package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/transport"
)

// skipIfNoGopls gates the real-gopls integration tests below (the
// lsp package's integration test uses the same LookPath skip).
func skipIfNoGopls(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("gopls"); err != nil {
		t.Skip("gopls not on PATH")
	}
}

// openMissingImportFixture builds a tiny Go module whose main.go
// uses fmt without importing it, opens it as a project, and waits
// until gopls has published the undefined-fmt diagnostic (the
// server's copy is loaded, so code actions will see the problem).
func openMissingImportFixture(t *testing.T) (*App, *ui.Tester, string) {
	t.Helper()
	dir := tempDirRetry(t)
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module batch18fixture\n\ngo 1.23\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	src := "package main\n\nfunc main() {\n\tfmt.Println(\"hi\")\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)
	doc := a.openRel("main.go", nil, false)
	if doc == nil {
		t.Fatal("openRel main.go returned nil")
	}
	if !pollWall(tt, 30*time.Second, func() bool {
		for _, dg := range doc.Diagnostics() {
			if strings.Contains(dg.Message, "undefined: fmt") {
				return true
			}
		}
		return false
	}) {
		t.Fatalf("gopls never published undefined-fmt diagnostic; diags=%v buffer=%q",
			doc.Diagnostics(), doc.Buffer.String())
	}
	return a, tt, dir
}

// pollWall pumps the tester clock until cond holds or the wall
// deadline passes (pollUntil's fixed iteration count is too short
// for a cold gopls start).
func pollWall(tt *ui.Tester, within time.Duration, cond func() bool) bool {
	deadline := time.Now().Add(within)
	for {
		if cond() {
			return true
		}
		if time.Now().After(deadline) {
			return cond()
		}
		settleStep(tt)
	}
}

func diskContains(dir, rel, substr string) bool {
	b, err := os.ReadFile(filepath.Join(dir, rel))
	return err == nil && strings.Contains(string(b), substr)
}

// editor.action.organizeImports adds the missing import to the
// buffer (real gopls). Fix All has no equally constructible gopls
// sample here; its path shares this code (same request/apply) and
// is exercised as a save-chain step in the save test below only as
// "must not break the save".
func TestOrganizeImportsCommandAddsImport(t *testing.T) {
	skipIfShort(t)
	skipIfNoGopls(t)
	a, tt, _ := openMissingImportFixture(t)
	doc := a.openRel("main.go", nil, false)
	if doc == nil {
		t.Fatal("openRel main.go returned nil")
	}
	if !a.runCommandByID("editor.action.organizeImports") {
		t.Fatal("organizeImports command missing from registry")
	}
	if !pollWall(tt, 30*time.Second, func() bool {
		return strings.Contains(doc.Buffer.String(), "\"fmt\"")
	}) {
		t.Fatalf("buffer never gained the fmt import; buffer=%q", doc.Buffer.String())
	}
}

// With organizeImportsOnSave on, saveDoc's async chain organizes
// imports and the final plain save writes them to disk (disk
// content is the end proof, DidSave included via the plain tail).
func TestSaveChainOrganizeImportsOnSave(t *testing.T) {
	skipIfShort(t)
	skipIfNoGopls(t)
	a, tt, dir := openMissingImportFixture(t)
	doc := a.openRel("main.go", nil, false)
	if doc == nil {
		t.Fatal("openRel main.go returned nil")
	}
	tru := true
	a.settings.OrganizeImportsOnSave = &tru
	a.saveDoc(doc)
	if !pollWall(tt, 30*time.Second, func() bool {
		return diskContains(dir, "main.go", "\"fmt\"")
	}) {
		b, _ := os.ReadFile(filepath.Join(dir, "main.go"))
		t.Fatalf("disk main.go never gained the fmt import; disk=%q buffer=%q",
			string(b), doc.Buffer.String())
	}
	if !pollWall(tt, 10*time.Second, func() bool {
		return !a.saveChainInFlight[doc] && !doc.Buffer.Modified()
	}) {
		t.Fatal("save chain did not settle clean")
	}
}

// A document with no language server (Markdown) saves through the
// plain synchronous path even with all three switches on: the
// buffer lands on disk immediately, no chain, no error storm.
func TestSaveChainNoServerPlainSave(t *testing.T) {
	dir := writeTreeFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)

	tru := true
	a.settings.FormatOnSave = &tru
	a.settings.OrganizeImportsOnSave = &tru
	a.settings.FixAllOnSave = &tru

	doc := a.openRel("README.md", nil, false)
	if doc == nil {
		t.Fatal("openRel README.md returned nil")
	}
	end := len(doc.Buffer.String())
	doc.Buffer.Edit(editor.Edit{Start: end, End: end, Text: "\nchain-plain-save-marker\n"})
	a.saveDoc(doc)
	// Plain path is synchronous: no pumping needed to observe it.
	if a.saveChainInFlight[doc] {
		t.Fatal("no-server doc entered the async save chain")
	}
	if doc.Buffer.Modified() {
		t.Fatal("plain save left the buffer modified")
	}
	if !diskContains(dir, "README.md", "chain-plain-save-marker") {
		t.Fatal("marker never reached disk")
	}
}

// Folder (.vsgo/settings.json) save-chain prefs: explicit folder
// values win over the user value in both directions (the *bool
// has* path mirrors editorSoftWrap).
func TestSaveChainFolderPrefsOverride(t *testing.T) {
	fp, err := parseFolderPrefs([]byte(
		`{"organizeImportsOnSave": true, "formatOnSave": false}`))
	if err != nil {
		t.Fatal(err)
	}
	if !fp.hasOrganizeImportsOnSave || !fp.hasFormatOnSave {
		t.Fatalf("folder save prefs not recorded: %+v", fp)
	}
	tru, fls := true, false
	a := &App{folder: fp}
	a.settings.FormatOnSave = &tru          // user on, folder off -> off
	a.settings.OrganizeImportsOnSave = &fls // user off, folder on -> on
	a.settings.FixAllOnSave = &tru          // user only -> on
	if a.effectiveFormatOnSave() {
		t.Error("effectiveFormatOnSave = true, want folder false")
	}
	if !a.effectiveOrganizeImportsOnSave() {
		t.Error("effectiveOrganizeImportsOnSave = false, want folder true")
	}
	if !a.effectiveFixAllOnSave() {
		t.Error("effectiveFixAllOnSave = false, want user true")
	}
	b := &App{} // nothing set anywhere: all off (nil = false)
	if b.effectiveFormatOnSave() || b.effectiveOrganizeImportsOnSave() || b.effectiveFixAllOnSave() {
		t.Error("unset save prefs must all be false")
	}
	if !a.folderHas("organizeImportsOnSave") || !a.folderHas("formatOnSave") || a.folderHas("fixAllOnSave") {
		t.Error("folderHas mismatch for save-chain keys")
	}
}
