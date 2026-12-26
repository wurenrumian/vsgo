package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/transport"
)

func TestRestrictedModeScheduleDocHighlightsDoesNotToast(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VSGO_SETTINGS", filepath.Join(t.TempDir(), "settings.json"))
	a := New()
	t.Cleanup(func() { a.destroyAllBundles() })
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a.openProjectIntent(lt, trustIntentRestore)
	if a.activeTrusted() {
		t.Fatal("expected restricted project under trustIntentRestore")
	}
	d := a.openRel("main.go", nil, false)
	if d == nil {
		t.Fatal("openRel failed")
	}
	toasts := 0
	a.toast = func(string) { toasts++ }
	a.toastAction = func(string, string, func()) { toasts++ }
	a.scheduleDocHighlights(d, d.State)
	a.fetchDocHighlights(d, d.State, a.docHLGen.Next())
	if toasts != 0 {
		t.Fatalf("restricted doc highlights emitted %d toast(s), want 0", toasts)
	}
}

func TestKBCountsMemoUpdatesOnOverride(t *testing.T) {
	t.Setenv("VSGO_SETTINGS", filepath.Join(t.TempDir(), "settings.json"))
	kbPath := filepath.Join(t.TempDir(), "keybindings.json")
	t.Setenv("VSGO_KEYBINDINGS", kbPath)
	a := New()
	t.Cleanup(func() { a.destroyAllBundles() })
	tt := ui.NewTester(a.View, 1280, 800)
	t.Cleanup(tt.Close)
	a.initKBCaches()
	before := a.kbCountsCached()
	if err := os.WriteFile(kbPath, []byte(`[{"key":"ctrl+shift+k","command":"workbench.action.showCommands"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	a.requestKeybindingsReload()
	tt.Frame()
	after := a.kbCountsCached()
	if after.Custom != before.Custom+1 {
		t.Fatalf("kbCountsCached().Custom = %d, want %d (before=%+v after=%+v)", after.Custom, before.Custom+1, before, after)
	}
}

func TestReplaceSkipsReadOnlyBuffer(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ro.txt"), []byte("hello world\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VSGO_SETTINGS", filepath.Join(t.TempDir(), "settings.json"))
	a := New()
	t.Cleanup(func() { a.destroyAllBundles() })
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a.openProject(lt)
	d := a.openRel("ro.txt", nil, false)
	if d == nil {
		t.Fatal("openRel failed")
	}
	d.State.ReadOnly = true
	a.search.query.Set("hello")
	a.search.replace.Set("goodbye")
	a.search.results.Set([]searchHit{{ID: "h1", Rel: "ro.txt", Line: 1, Text: "hello world"}})
	a.ReplaceSearchHit("h1")
	if got := d.Buffer.String(); got != "hello world\n" {
		t.Fatalf("read-only buffer mutated to %q", got)
	}
}
