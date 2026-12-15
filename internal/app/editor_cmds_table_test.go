package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// Drift guard: the title table key set must equal the framework
// command enumeration (all named commands except "none"), in both
// directions — a framework upgrade that adds/renames/removes a
// command turns this red until the table is updated. Every command
// with a platform default in DefaultBindings() must be covered too.
func TestEditorCommandTitlesCoverFramework(t *testing.T) {
	want := map[string]bool{}
	for _, c := range allEditorFrameworkCommands() {
		want[c.String()] = true
	}
	if len(want) == 0 {
		t.Fatal("framework command enumeration is empty")
	}
	for name := range want {
		fn, ok := editorCommandTitleFns[name]
		if !ok {
			t.Errorf("title table missing framework command %q", name)
			continue
		}
		if fn() == "" {
			t.Errorf("title table entry %q is empty", name)
		}
	}
	for name := range editorCommandTitleFns {
		if !want[name] {
			t.Errorf("title table has %q, not a framework command", name)
		}
	}
	seen := map[string]bool{}
	for _, b := range editor.DefaultBindings() {
		seen[b.Command.String()] = true
	}
	for name := range seen {
		if _, ok := editorCommandTitleFns[name]; !ok {
			t.Errorf("DefaultBindings command %q missing from title table", name)
		}
	}
	for i := 1; i <= 9; i++ {
		name := "foldLevel" + string(rune('0'+i))
		if title := editorCommandTitle(name); title == "" {
			t.Errorf("fold level title %q missing", name)
		}
	}
	if got := editorCommandTitle("toggleSoftWrap"); got != "Toggle Word Wrap" {
		t.Errorf("toggleSoftWrap en title = %q, want Toggle Word Wrap", got)
	}
	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1200, 800)
	defer tt.SetLocale("")
	tt.SetLocale("zh-Hans")
	if got := editorCommandTitle("toggleSoftWrap"); got != "切换自动换行" {
		t.Errorf("toggleSoftWrap zh-Hans title = %q, want 切换自动换行", got)
	}
}
