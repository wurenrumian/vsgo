package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/transport"
)

// Editor font size: load clamps out-of-range to 0, a persisted value
// reaches a reopened doc's State, and the panel stepper persists.
func TestEditorFontSizeSetting(t *testing.T) {
	for _, tc := range []struct {
		json string
		want int
	}{
		{`{"editorFontSize":30}`, 0},
		{`{"editorFontSize":5}`, 0},
		{`{"editorFontSize":15}`, 15},
		{`{}`, 0},
	} {
		p := filepath.Join(t.TempDir(), "settings.json")
		if err := os.WriteFile(p, []byte(tc.json), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := loadSettings(p).EditorFontSize; got != tc.want {
			t.Errorf("load %s: EditorFontSize = %d, want %d", tc.json, got, tc.want)
		}
	}

	// Reopen: a fresh App over the same settings file applies the
	// size in wireEditor.
	p := tempSettingsFile(t)
	if err := saveSettingsFile(p, Settings{EditorFontSize: 17, SidebarWidth: 264}); err != nil {
		t.Fatal(err)
	}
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
	doc := a.openRel("src/top.go", nil, false)
	if doc == nil {
		t.Fatal("openRel returned nil")
	}
	if got := doc.State.Font.Size; got != 17 {
		t.Fatalf("doc font size = %v, want 17", got)
	}

	// Panel stepper: "+" from 17 persists 18 and applies live.
	tt.Key(ui.Cmd, ui.KeyComma)
	tt.Advance(200 * time.Millisecond)
	if err := tt.Click("Editor category"); err != nil {
		t.Fatalf("click Editor category: %v", err)
	}
	tt.Advance(100 * time.Millisecond)
	if !tt.HasText("Editor Font Size") {
		t.Fatalf("font size row missing; texts=%q", tt.Texts())
	}
	if err := tt.Click("Editor Font Size increase"); err != nil {
		t.Fatalf("click editor font increase: %v", err)
	}
	if !pollUntil(tt, func() bool { return loadSettings(p).EditorFontSize == 18 }) {
		t.Fatalf("persisted font size = %d, want 18", loadSettings(p).EditorFontSize)
	}
	if got := doc.State.Font.Size; got != 18 {
		t.Fatalf("open doc font size after step = %v, want 18", got)
	}
}
