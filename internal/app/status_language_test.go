package app

import (
	"testing"
	"time"
)

// --- 2. Clickable status-bar language + command ---
func TestStatusBarLanguageClickOpensPicker(t *testing.T) {
	a, tt := openViewsApp(t, writeViewsFixture(t))
	// main.go's language id is "go", shown in the status bar.
	a.openRel("main.go", nil, false)
	tt.Advance(200 * time.Millisecond)
	if !tt.HasText("go") {
		t.Fatalf("language text missing; texts=%q", tt.Texts())
	}
	if err := tt.Click("go"); err != nil {
		t.Fatalf("click language: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(150 * time.Millisecond)
	if !a.pickerOpen.Peek() {
		t.Fatal("language click did not open the picker")
	}
	if got := a.pickerEffectiveMode(); got != "language" {
		t.Fatalf("picker mode = %q, want language", got)
	}
}

func TestChangeLanguageModeCommand(t *testing.T) {
	a, _, _ := openBatch20App(t, map[string]string{"s.py": "x = 1\n"})
	// No active file: toasts "No active file", opens nothing.
	gotToast := ""
	a.toast = func(msg string) { gotToast = msg }
	if !a.runCommandByID("editor.action.changeLanguageMode") {
		t.Fatal("editor.action.changeLanguageMode not registered")
	}
	if gotToast != "No active file" {
		t.Fatalf("toast = %q, want %q", gotToast, "No active file")
	}
	if a.pickerOpen.Peek() {
		t.Fatal("picker opened with no active file")
	}
	a.openRel("s.py", nil, false)
	a.runCommandByID("editor.action.changeLanguageMode")
	if !a.pickerOpen.Peek() || a.pickerEffectiveMode() != "language" {
		t.Fatalf("command did not open language picker: open=%v mode=%q",
			a.pickerOpen.Peek(), a.pickerEffectiveMode())
	}
}
