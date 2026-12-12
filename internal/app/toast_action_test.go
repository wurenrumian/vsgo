package app

import (
	"os"
	"path/filepath"
	"testing"
)

// Unified notice channel: toastWithAction prefers ToastAction and
// falls back to plain toast when toastAction is nil (headless tests).
func TestToastWithActionDispatchAndFallback(t *testing.T) {
	a := New()
	var actions []string
	var plain []string
	a.toast = func(m string) { plain = append(plain, m) }
	a.toastAction = func(msg, label string, fn func()) {
		actions = append(actions, msg+"|"+label)
		fn()
	}
	ran := false
	a.toastWithAction("deleted", "Undo", func() { ran = true })
	if len(actions) != 1 || actions[0] != "deleted|Undo" {
		t.Fatalf("toastAction calls = %q, want one Undo action", actions)
	}
	if !ran {
		t.Fatal("toast action fn was not invoked by the capture")
	}
	if len(plain) != 0 {
		t.Fatalf("plain toast used despite toastAction: %q", plain)
	}

	a.toastAction = nil
	a.toastWithAction("deleted again", "Undo", func() { ran = false })
	if len(plain) != 1 || plain[0] != "deleted again" {
		t.Fatalf("fallback plain toasts = %q", plain)
	}

	// Suppressed rate-limited repeats are neither toasted nor recorded.
	a.toastRateLimited("boom")
	a.toastRateLimited("boom")
	if a.errorCount() != 1 {
		t.Fatalf("errorCount = %d, want 1 (shown once, recorded once)", a.errorCount())
	}
}

// Crash notice offers Open Crash Log and still marks the log seen.
func TestCrashNoticeOffersOpenCrashLog(t *testing.T) {
	dir := t.TempDir()
	crash := filepath.Join(dir, "crash-x.log")
	if err := os.WriteFile(crash, []byte("panic: boom\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := New()
	var label string
	a.toastAction = func(msg, l string, fn func()) { label = l }
	a.NotifyCrashLogSoon(crash)
	a.consumeCrashNotice() // postRun inline (a.post nil)
	if label != "Open Crash Log" {
		t.Fatalf("crash notice action = %q, want Open Crash Log", label)
	}
	if _, err := os.Stat(crash + ".seen"); err != nil {
		t.Fatalf(".seen marker missing: %v", err)
	}
}
