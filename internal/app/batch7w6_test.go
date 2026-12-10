package app

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui/editor"
)

// previewMermaid gate: the same sample splits into a diagram chunk
// when rendering is on and into verbatim text (fences included, so
// the stock Markdown view shows a code block) when it is off.
func TestMermaidPreviewGateChunks(t *testing.T) {
	src := "# T\n\n```mermaid\nflowchart LR\n  A --> B\n```\n\nafter\n"
	on := splitMermaidChunksFor(src, true)
	var sawDiagram bool
	for _, c := range on {
		sawDiagram = sawDiagram || c.diagram
	}
	if !sawDiagram {
		t.Fatalf("render=true chunks have no diagram chunk: %+v", on)
	}
	off := splitMermaidChunksFor(src, false)
	var text strings.Builder
	for _, c := range off {
		if c.diagram {
			t.Fatalf("render=false chunks contain a diagram chunk: %+v", off)
		}
		text.WriteString(c.text)
	}
	for _, want := range []string{"```mermaid", "flowchart LR", "A --> B", "```", "after"} {
		if !strings.Contains(text.String(), want) {
			t.Errorf("render=false text missing %q in %q", want, text.String())
		}
	}
	// The legacy entry point keeps rendering on.
	if got := splitMermaidChunks(src); !got[1].diagram {
		t.Fatalf("splitMermaidChunks = %+v, want diagram chunk second", got)
	}
}

// The render cache key carries the switch state, so toggling the
// setting off and back on cannot serve a stale entry under the
// other state's key.
func TestMermaidCacheKeyIncludesPreviewSwitch(t *testing.T) {
	src := "flowchart LR\n  A --> B\n"
	on := mermaidCacheKey(false, true, src)
	off := mermaidCacheKey(false, false, src)
	if on == off {
		t.Fatalf("cache key ignores the preview switch: %q", on)
	}
	if mermaidCacheKey(false, true, src) != on {
		t.Fatal("cache key not stable for same inputs")
	}
	if mermaidCacheKey(true, true, src) == on {
		t.Fatal("cache key ignores theme")
	}
	if mermaidCacheKey(false, true, src+"x") == on {
		t.Fatal("cache key ignores source")
	}
}

func TestQuitNeedsExtraConfirm(t *testing.T) {
	cases := []struct {
		setting bool
		dirty   int
		want    bool
	}{
		{false, 0, false},
		{false, 2, false}, // dirty flow handles it, never an extra confirm
		{true, 0, true},
		{true, 3, false},
	}
	for _, c := range cases {
		if got := quitNeedsExtraConfirm(c.setting, c.dirty); got != c.want {
			t.Errorf("quitNeedsExtraConfirm(%v, %d) = %v, want %v", c.setting, c.dirty, got, c.want)
		}
	}
}

// confirmQuit wiring through the confirmDialog seam (no native
// dialog under test): clean tree + setting on asks once; setting
// off never asks; dirty docs ask per document (existing flow) and
// a cancel aborts.
func TestConfirmQuitPaths(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	var calls []string
	a.confirmDialog = func(msg, ok string) bool {
		calls = append(calls, msg)
		return false
	}
	if !a.confirmQuit() {
		t.Error("setting off, clean: confirmQuit = false, want true (no dialog, quit allowed)")
	}
	if len(calls) != 0 {
		t.Fatalf("setting off asked %v, want no dialogs", calls)
	}
	a.settings.ConfirmBeforeQuit = true
	if a.confirmQuit() {
		t.Error("setting on, clean, user cancels: confirmQuit = true, want false")
	}
	if len(calls) != 1 || !strings.Contains(calls[0], "Quit") {
		t.Fatalf("dialogs = %v, want one Quit confirm", calls)
	}
	a.confirmDialog = func(msg, ok string) bool { return true }
	if !a.confirmQuit() {
		t.Error("setting on, clean, user confirms: confirmQuit = false, want true")
	}

	// Dirty document: per-doc existing flow, cancel aborts.
	b, _ := openTreeApp(t)
	d := b.openRel("README.md", nil, false)
	if d == nil {
		t.Fatal("README.md did not open")
	}
	d.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "x"})
	b.settings.ConfirmBeforeQuit = true
	var dirtyCalls []string
	b.confirmDialog = func(msg, ok string) bool {
		dirtyCalls = append(dirtyCalls, msg)
		return false
	}
	if b.confirmQuit() {
		t.Error("dirty doc, user cancels discard: confirmQuit = true, want false")
	}
	if len(dirtyCalls) != 1 || !strings.Contains(dirtyCalls[0], "README.md") {
		t.Fatalf("dirty dialogs = %v, want one per-document confirm naming the file", dirtyCalls)
	}
	b.confirmDialog = func(msg, ok string) bool { return true }
	if !b.confirmQuit() {
		t.Error("dirty doc, user discards: confirmQuit = false, want true")
	}
}

func TestRevealCommandFor(t *testing.T) {
	p := filepath.Join("cfg", "settings.json")
	cases := []struct {
		goos     string
		wantName string
		wantArgs []string
	}{
		{"windows", "explorer", []string{"/select," + p}},
		{"darwin", "open", []string{"-R", p}},
		{"linux", "xdg-open", []string{filepath.Dir(p)}},
		{"freebsd", "xdg-open", []string{filepath.Dir(p)}},
	}
	for _, c := range cases {
		name, args := revealCommandFor(c.goos, p)
		if name != c.wantName || !reflect.DeepEqual(args, c.wantArgs) {
			t.Errorf("revealCommandFor(%q) = %q %v, want %q %v", c.goos, name, args, c.wantName, c.wantArgs)
		}
	}
}

// stubReveal swaps the OS reveal launcher for a recorder.
func stubReveal(t *testing.T) (name *string, args *[]string) {
	t.Helper()
	old := startRevealCmd
	var n string
	var a []string
	startRevealCmd = func(cmd string, as ...string) error {
		n, a = cmd, as
		return nil
	}
	t.Cleanup(func() { startRevealCmd = old })
	return &n, &a
}

func TestRevealLocalConfigFilesCreateAndReveal(t *testing.T) {
	dir := t.TempDir()
	a := New()
	closeAppOnCleanup(t, a)
	name, gotArgs := stubReveal(t)

	settings := filepath.Join(dir, "cfg", "settings.json")
	a.settingsFile = settings
	a.openUserSettingsFile()
	data, err := os.ReadFile(settings)
	if err != nil || string(data) != "{}" {
		t.Fatalf("settings.json = %q, %v; want {} created", data, err)
	}
	wantName, wantArgs := revealCommandFor(runtime.GOOS, settings)
	if *name != wantName || !reflect.DeepEqual(*gotArgs, wantArgs) {
		t.Fatalf("reveal = %q %v, want %q %v", *name, *gotArgs, wantName, wantArgs)
	}

	kb := filepath.Join(dir, "keys", "keybindings.json")
	t.Setenv("VSGO_KEYBINDINGS", kb)
	a.openKeybindingsFile()
	data, err = os.ReadFile(kb)
	if err != nil || string(data) != "[]" {
		t.Fatalf("keybindings.json = %q, %v; want [] created", data, err)
	}
	wantName, wantArgs = revealCommandFor(runtime.GOOS, kb)
	if *name != wantName || !reflect.DeepEqual(*gotArgs, wantArgs) {
		t.Fatalf("reveal = %q %v, want %q %v", *name, *gotArgs, wantName, wantArgs)
	}

	// A failing launcher only toasts (recorded error), never panics.
	startRevealCmd = func(string, ...string) error { return errors.New("boom") }
	a.openKeybindingsFile()
}

func TestOpenFolderSettingsCreatesAndOpens(t *testing.T) {
	a, _ := openTreeApp(t)
	if !a.runCommandByID("workbench.action.openFolderSettings") {
		t.Fatal("openFolderSettings command missing")
	}
	p := filepath.Join(a.proj.T.RootAbs(), ".vsgo", "settings.json")
	data, err := os.ReadFile(p)
	if err != nil || string(data) != "{}" {
		t.Fatalf(".vsgo/settings.json = %q, %v; want {} via Transport", data, err)
	}
	d, ok := a.bufs.Get(folderSettingsRel)
	if !ok {
		t.Fatalf("folder settings doc not open; tabs=%v", a.tabs.Peek())
	}
	if a.activeRel.Peek() != folderSettingsRel {
		t.Fatalf("activeRel = %q, want folder settings focused", a.activeRel.Peek())
	}
	// Second run focuses the same doc instead of duplicating it.
	a.openFolderSettings()
	if d2, _ := a.bufs.Get(folderSettingsRel); d2 != d {
		t.Fatal("second openFolderSettings did not focus the existing doc")
	}
}

func TestOpenFolderSettingsNoProject(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	a.openFolderSettings() // must toast, not crash
	if a.bufs != nil {
		t.Fatal("no-project openFolderSettings created buffers")
	}
}
