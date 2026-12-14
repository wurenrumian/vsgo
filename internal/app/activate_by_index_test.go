package app

import (
	"fmt"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestActivateShortcutByIndex(t *testing.T) {
	tempSettingsFile(t)
	a, tt := newBundleTesterApp(t, 1200)
	dir1 := bundleProjDir(t, "alpha", map[string]string{"a.txt": "a\n"})
	dir2 := bundleProjDir(t, "beta", map[string]string{"b.txt": "b\n"})
	a.settings.ProjectShortcuts = []RecentProject{
		{Kind: "local", Path: dir1},
		{Kind: "local", Path: dir2},
	}
	a.openProjectLocal(dir1)
	tt.Advance(150 * time.Millisecond)
	if a.activeBundle == nil || bundleDisplayName(a.activeBundle) != "alpha" {
		t.Fatalf("precondition: active = %+v, want alpha", a.activeBundle)
	}
	caps := a.sharedProjectCapsules()
	if len(caps) != 2 || caps[0].desc.Path != dir1 || caps[1].desc.Path != dir2 {
		t.Fatalf("capsules = %+v, want [dir1 dir2]", caps)
	}
	// Out of range: no side effect.
	first := a.activeBundle
	a.activateByIndex(9)
	a.activateByIndex(-1)
	if a.activeBundle != first {
		t.Fatal("out-of-range index changed the active bundle")
	}
	if !a.runCommandByID("workbench.action.activateProject2") {
		t.Fatal("activateProject2 not registered")
	}
	tt.Advance(200 * time.Millisecond)
	if a.activeBundle == nil || filepath.Clean(a.activeBundle.desc.Path) != filepath.Clean(dir2) {
		t.Fatalf("after command 2: active = %+v, want dir2 %q", a.activeBundle, dir2)
	}
	second := a.activeBundle
	a.activateByIndex(99)
	if a.activeBundle != second {
		t.Fatal("out-of-range index changed the active bundle after switch")
	}
}

func TestActivateTabByIndex(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("main.go", nil, false)
	a.openRel("note.md", nil, false)
	a.openRel("src/sub/deep.go", nil, false)
	tt.Advance(100 * time.Millisecond)
	g := a.focusedGroupPeek()
	if g == nil || len(g.Tabs) != 3 {
		t.Fatalf("precondition: focused group tabs = %+v, want 3", g)
	}
	wantMods := ui.Alt
	if runtime.GOOS == "darwin" {
		wantMods = ui.Cmd
	}
	keys := []ui.Key{ui.Key1, ui.Key2, ui.Key3, ui.Key4, ui.Key5, ui.Key6, ui.Key7, ui.Key8, ui.Key9}
	for i, k := range keys {
		id := fmt.Sprintf("workbench.action.activateTab%d", i+1)
		c, ok := a.commandByID(id)
		if !ok {
			t.Fatalf("%s not registered", id)
		}
		if c.DefaultMods != wantMods || c.DefaultKey != k {
			t.Errorf("%s chord = (%v,%v), want (%v,%v)", id, c.DefaultMods, c.DefaultKey, wantMods, k)
		}
	}
	if !a.runCommandByID("workbench.action.activateTab2") {
		t.Fatal("activateTab2 not registered")
	}
	tt.Advance(100 * time.Millisecond)
	if got := g.activeRel(); got != "note.md" {
		t.Fatalf("after Alt/Cmd+2: active = %q, want note.md (tabs=%+v)", got, g.Tabs)
	}
	// Out of range: no side effect.
	a.activateTabByIndex(9)
	a.activateTabByIndex(-1)
	if !a.runCommandByID("workbench.action.activateTab9") {
		t.Fatal("activateTab9 not registered")
	}
	tt.Advance(50 * time.Millisecond)
	if got := g.activeRel(); got != "note.md" {
		t.Fatalf("out-of-range changed active to %q, want note.md", got)
	}
}
