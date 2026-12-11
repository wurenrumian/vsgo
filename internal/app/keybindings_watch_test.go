package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func writeKeybindingsWatchFile(t *testing.T, p, content string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

const keybindingsWatchBinding = `[{"key":"ctrl+alt+s","command":"workbench.action.files.save"}]`

func TestKeybindingsWatchExternalEditReloads(t *testing.T) {
	a, tt, p := newWatchedApp(t)
	if a.hub == nil || !a.hub.isWatching() {
		t.Fatal("watcher not started")
	}
	kbPath := keybindingsPath()
	if want := filepath.Join(filepath.Dir(p), "keybindings.json"); kbPath != want {
		t.Fatalf("keybindingsPath() = %q, want %q", kbPath, want)
	}
	before := a.kbReloadVer.Peek()
	writeKeybindingsWatchFile(t, kbPath, keybindingsWatchBinding)
	if !pollSettingsWatch(tt, func() bool {
		return a.kbReloadVer.Peek() > before && len(a.kbModel.Rows) == 1 &&
			len(a.keybinds) == 1 && a.keybinds[0].CommandID == "workbench.action.files.save"
	}) {
		t.Fatalf("external keybindings edit not reloaded: ver %d->%d model=%+v keybinds=%+v",
			before, a.kbReloadVer.Peek(), a.kbModel, a.keybinds)
	}
}

func TestKeybindingsWatchOutsideSettingsDirReloads(t *testing.T) {
	_ = tempSettingsFile(t)
	kbPath := filepath.Join(t.TempDir(), "keybindings.json")
	t.Setenv("VSGO_KEYBINDINGS", kbPath)
	a := New()
	closeAppOnCleanup(t, a)
	if a.hub == nil || !a.hub.isWatching() {
		t.Fatal("watcher not started")
	}
	tt := ui.NewTester(a.View, 1100, 750)
	tt.Advance(200 * time.Millisecond)
	before := a.kbReloadVer.Peek()
	writeKeybindingsWatchFile(t, kbPath, keybindingsWatchBinding)
	if !pollSettingsWatch(tt, func() bool {
		return a.kbReloadVer.Peek() > before && len(a.kbModel.Rows) == 1 &&
			len(a.keybinds) == 1 && a.keybinds[0].CommandID == "workbench.action.files.save"
	}) {
		t.Fatalf("keybindings outside settings dir not reloaded: ver %d->%d model=%+v keybinds=%+v",
			before, a.kbReloadVer.Peek(), a.kbModel, a.keybinds)
	}
}

func TestKeybindingsWatchAfterStopNoReload(t *testing.T) {
	a, tt, _ := newWatchedApp(t)
	kbPath := keybindingsPath()
	a.stopSettingsWatch()
	if a.hub != nil && a.hub.isWatching() {
		t.Fatal("watcher stop not cleared")
	}
	before := a.kbReloadVer.Peek()
	writeKeybindingsWatchFile(t, kbPath, keybindingsWatchBinding)
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		tt.Advance(50 * time.Millisecond)
	}
	if got := a.kbReloadVer.Peek(); got != before {
		t.Fatalf("keybindings reloaded after stop: ver %d -> %d", before, got)
	}
}
