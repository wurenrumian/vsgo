package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/transport"
)

// skipIfNoGopls gates the real-gopls integration tests below (the
// lsp package's integration test uses the same LookPath skip). It is
// also the explicit opt-in to real language servers under test.
func skipIfNoGopls(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping real-gopls integration test in -short mode")
	}
	if _, err := exec.LookPath("gopls"); err != nil {
		t.Skip("gopls not on PATH")
	}
	enableTestLSP(t)
}

// enableTestLSP opts this test into real language servers, restoring
// the test default (disabled) afterwards.
func enableTestLSP(t *testing.T) {
	t.Helper()
	testLSPEnabled.Store(true)
	t.Cleanup(func() { testLSPEnabled.Store(false) })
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
