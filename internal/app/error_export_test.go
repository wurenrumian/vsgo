package app

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
)

func TestFormatErrorEntries(t *testing.T) {
	if got := formatErrorEntries(nil); got != "" {
		t.Fatalf("formatErrorEntries(nil) = %q, want empty", got)
	}
	at := time.Date(2026, 12, 12, 9, 30, 15, 0, time.Local)
	got := formatErrorEntries([]errorEntry{
		{At: at, Msg: "first boom"},
		{At: at.Add(time.Minute), Msg: "second boom"},
	})
	if !strings.HasSuffix(got, "\n") {
		t.Fatalf("formatted = %q, want trailing newline", got)
	}
	lines := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("formatted lines = %q, want 2 lines", got)
	}
	if lines[0] != "09:30:15 first boom" || lines[1] != "09:31:15 second boom" {
		t.Fatalf("formatted = %q, want HH:MM:SS lines", got)
	}
}

func TestExportErrorsWritesFile(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	var toasts []string
	a.toast = func(msg string) { toasts = append(toasts, msg) }

	target := filepath.Join(t.TempDir(), "out.txt")
	calls := 0
	var gotOpts mygo.SaveDialogOptions
	old := saveErrorDialog
	saveErrorDialog = func(opts mygo.SaveDialogOptions) (string, error) {
		calls++
		gotOpts = opts
		return target, nil
	}
	t.Cleanup(func() { saveErrorDialog = old })

	a.exportErrors()
	if calls != 0 {
		t.Fatalf("dialog calls = %d, want 0 for empty history", calls)
	}
	if !slices.ContainsFunc(toasts, func(m string) bool { return strings.Contains(m, "No errors") }) {
		t.Fatalf("toasts = %q, want No errors toast", toasts)
	}

	a.recordError("boom export")
	a.exportErrors()
	if calls != 1 {
		t.Fatalf("dialog calls = %d, want 1", calls)
	}
	if gotOpts.Title != "Export Errors" {
		t.Fatalf("dialog title = %q, want Export Errors", gotOpts.Title)
	}
	if !strings.HasSuffix(gotOpts.DefaultPath, ".txt") || !strings.Contains(filepath.Base(gotOpts.DefaultPath), "vsgo-errors-") {
		t.Fatalf("dialog DefaultPath = %q, want vsgo-errors-<ts>.txt", gotOpts.DefaultPath)
	}
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read exported: %v", err)
	}
	if !strings.Contains(string(data), "boom export") || !strings.HasSuffix(string(data), "\n") {
		t.Fatalf("exported = %q, want boom line with trailing newline", data)
	}
	if !slices.ContainsFunc(toasts, func(m string) bool { return strings.Contains(m, "Exported errors to "+target) }) {
		t.Fatalf("toasts = %q, want exported toast", toasts)
	}

	saveErrorDialog = func(mygo.SaveDialogOptions) (string, error) { return "", nil }
	a.exportErrors()
}

func TestOpenCrashLogFolder(t *testing.T) {
	t.Run("opens configured dir", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "cfg")
		t.Setenv("VSGO_SETTINGS", filepath.Join(dir, "settings.json"))
		a := New()
		closeAppOnCleanup(t, a)
		var toasts []string
		a.toast = func(msg string) { toasts = append(toasts, msg) }
		name, gotArgs := stubReveal(t)

		a.openCrashLogFolder()

		wantDir := filepath.Join(dir, "crashlogs")
		if st, err := os.Stat(wantDir); err != nil || !st.IsDir() {
			t.Fatalf("crashlog dir stat = %v, %v; want existing dir", st, err)
		}
		wantName, wantArgs := openDirCommandFor(runtime.GOOS, wantDir)
		if *name != wantName || !slices.Equal(*gotArgs, wantArgs) || !slices.Contains(*gotArgs, wantDir) {
			t.Fatalf("open cmd = %q %v, want %q %v", *name, *gotArgs, wantName, wantArgs)
		}
		if runtime.GOOS == "windows" && *name != "explorer" {
			t.Fatalf("windows open cmd = %q, want explorer", *name)
		}
		if !slices.Contains(toasts, wantDir) {
			t.Fatalf("toasts = %q, want crashlog dir", toasts)
		}
	})

	t.Run("disabled without settings path", func(t *testing.T) {
		t.Setenv("VSGO_SETTINGS", "")
		a := New()
		closeAppOnCleanup(t, a)
		var toasts []string
		a.toast = func(msg string) { toasts = append(toasts, msg) }
		_, gotArgs := stubReveal(t)

		if !a.runCommandByID("workbench.action.openCrashLogFolder") {
			t.Fatal("openCrashLogFolder command missing")
		}
		if len(*gotArgs) != 0 {
			t.Fatalf("reveal args = %v, want no launch when disabled", *gotArgs)
		}
		if !slices.ContainsFunc(toasts, func(m string) bool { return strings.Contains(m, "disabled") }) {
			t.Fatalf("toasts = %q, want disabled toast", toasts)
		}
	})
}

func TestExportErrorsButtonExists(t *testing.T) {
	a, tt := openTreeApp(t)
	target := filepath.Join(t.TempDir(), "panel-export.txt")
	old := saveErrorDialog
	saveErrorDialog = func(mygo.SaveDialogOptions) (string, error) { return target, nil }
	t.Cleanup(func() { saveErrorDialog = old })

	a.recordError("panel boom")
	a.showErrors.Set(true)
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("Export…") {
		t.Fatalf("Export button missing; texts=%q", tt.Texts())
	}
	if err := tt.Click("Export…"); err != nil {
		t.Fatalf("click Export: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(100 * time.Millisecond)
	data, err := os.ReadFile(target)
	if err != nil || !strings.Contains(string(data), "panel boom") {
		t.Fatalf("panel export = %q, %v; want panel boom", data, err)
	}
}
