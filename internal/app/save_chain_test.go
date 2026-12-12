package app

import (
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
	"vsgo/internal/transport"
)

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

// --- Fix 5 (save chain, gopls): closed mid-chain, late apply, recheck ---
func s1ChainFixture(t *testing.T) (*App, *ui.Tester, *buffers.Doc, string) {
	t.Helper()
	skipIfShort(t)
	skipIfNoGopls(t)
	a, tt, dir := openMissingImportFixture(t)
	doc := a.openRel("main.go", nil, false)
	if doc == nil {
		t.Fatal("main.go did not open")
	}
	tru := true
	a.settings.FormatOnSave = &tru
	return a, tt, doc, dir
}

// Close the doc while the async save chain is in flight: finish()
// must skip the write entirely (pre-fix it saved the closed doc).
func TestSaveChainClosedMidChainSkipsWrite(t *testing.T) {
	a, tt, doc, dir := s1ChainFixture(t)
	doc.Buffer.Set("package main\n\nfunc main() {}\n\n// chain-closed-marker\n")
	if !a.saveDoc(doc) {
		t.Fatal("saveDoc refused")
	}
	// Close before any tester pump: the chain's apply/finish
	// postRuns stay queued behind this close.
	a.closeDocNow("main.go")
	if !pollWall(tt, 15*time.Second, func() bool { return !a.saveChainInFlight[doc] }) {
		t.Fatal("save chain never finished")
	}
	if diskContains(dir, "main.go", "chain-closed-marker") {
		t.Error("closed-mid-chain doc was written to disk")
	}
}

// Shrink the step timeout and never pump the tester while the chain
// runs: the applyEdits handoff times out (aborted), finish plain-
// saves the user's text, and the late queued apply must NOT format
// the buffer afterwards.
func TestSaveChainLateApplyAfterTimeoutDoesNotEdit(t *testing.T) {
	a, tt, doc, dir := s1ChainFixture(t)
	old := saveStepTimeout
	saveStepTimeout = 300 * time.Millisecond
	defer func() { saveStepTimeout = old }()
	unformatted := "package main\n\nfunc  main( ) {}\n"
	doc.Buffer.Set(unformatted)
	if !a.saveDoc(doc) {
		t.Fatal("saveDoc refused")
	}
	// Let the chain time out against the unpumped tester queue.
	time.Sleep(1200 * time.Millisecond)
	if !pollWall(tt, 15*time.Second, func() bool { return !a.saveChainInFlight[doc] }) {
		t.Fatal("save chain never finished")
	}
	tt.Advance(200 * time.Millisecond)
	if got := doc.Buffer.String(); got != unformatted {
		t.Fatalf("late applyEdits edited buffer after timeout: %q", got)
	}
	b, err := os.ReadFile(filepath.Join(dir, "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != unformatted {
		t.Fatalf("disk = %q, want the plain-saved unformatted buffer", b)
	}
}

// External change lands while the chain is in flight: finish() must
// re-run CheckSaveConflict (dialog stubbed to Cancel here) instead
// of blindly overwriting the newer disk text.
func TestSaveChainFinishRechecksConflict(t *testing.T) {
	a, tt, doc, dir := s1ChainFixture(t)
	var asked atomic.Int64
	a.saveConflictDialog = func(string) int {
		asked.Add(1)
		return saveConflictCancel
	}
	doc.Buffer.Set("package main\n\nfunc main() {}\n\n// local-chain-edit\n")
	if !a.saveDoc(doc) {
		t.Fatal("saveDoc refused")
	}
	// External write after the chain head check, before finish.
	external := "package main\n\n// external-writer-won\n"
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(external), 0o644); err != nil {
		t.Fatal(err)
	}
	if !pollWall(tt, 15*time.Second, func() bool { return !a.saveChainInFlight[doc] }) {
		t.Fatal("save chain never finished")
	}
	if asked.Load() == 0 {
		t.Error("finish() never re-checked the save conflict (no dialog)")
	}
	b, err := os.ReadFile(filepath.Join(dir, "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != external {
		t.Fatalf("finish() overwrote external disk text: %q", b)
	}
	if !doc.Buffer.Modified() {
		t.Error("cancelled finish should leave the buffer dirty")
	}
}
