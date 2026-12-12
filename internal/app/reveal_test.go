package app

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"time"
)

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
	a, tt := openTreeApp(t)
	waitOpen := func() {
		deadline := time.Now().Add(5 * time.Second)
		for {
			settleStep(tt)
			if _, ok := a.bufs.Get(folderSettingsRel); ok && a.activeRel.Peek() == folderSettingsRel {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("folder settings never opened; tabs=%v", a.tabs.Peek())
			}
		}
	}
	if !a.runCommandByID("workbench.action.openFolderSettings") {
		t.Fatal("openFolderSettings command missing")
	}
	waitOpen()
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
	waitOpen()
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
