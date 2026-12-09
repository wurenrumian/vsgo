package main

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/app"
)

// The shell view runs without a window in tests.
func TestShellView(t *testing.T) {
	a := app.New()
	tt := ui.NewTester(a.View, 1000, 700)
	if !tt.HasText("Open Folder…") {
		t.Errorf("toolbar missing; texts %q", tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("signals read once, outside any binding, at %v", u)
	}
}
