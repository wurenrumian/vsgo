package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// A crash log handed over by main (NotifyCrashLogSoon) is toasted
// once on the first View and renamed "<name>.seen" afterwards, so
// the scan in main (latestUnseenCrashLog) will not offer it again
// on the next launch.
func TestCrashNoticeToastedOnceAndMarkedSeen(t *testing.T) {
	dir := t.TempDir()
	crash := filepath.Join(dir, "crash-20260102-030405.log")
	if err := os.WriteFile(crash, []byte("panic: boom\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := New()
	a.NotifyCrashLogSoon(crash)
	tt := ui.NewTester(a.View, 1000, 700)
	tt.Advance(100 * time.Millisecond)

	if a.pendingCrashLog != "" {
		t.Fatalf("pendingCrashLog = %q, want consumed", a.pendingCrashLog)
	}
	if _, err := os.Stat(crash); !os.IsNotExist(err) {
		t.Fatalf("original crash log still present (err=%v), want renamed away", err)
	}
	seen := crash + ".seen"
	if _, err := os.Stat(seen); err != nil {
		t.Fatalf(".seen marker missing: %v", err)
	}
	found := false
	for _, txt := range tt.Texts() {
		if txt == "vsgo crashed last run; crash log: "+crash {
			found = true
		}
	}
	if !found {
		t.Fatalf("crash notice toast not visible; texts %q", tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("signals read once, outside any binding, at %v", u)
	}
}

// CrashLogDir derives from the settings path: $VSGO_SETTINGS in
// tests points both at the same temp tree; without it (bare
// go test) crash logging is disabled rather than touching the
// real user config.
func TestCrashLogDirFromSettingsPath(t *testing.T) {
	root := t.TempDir()
	settings := filepath.Join(root, "cfg", "settings.json")
	t.Setenv("VSGO_SETTINGS", settings)
	if got, want := CrashLogDir(), filepath.Join(root, "cfg", "crashlogs"); got != want {
		t.Fatalf("CrashLogDir = %q, want %q", got, want)
	}
	t.Setenv("VSGO_SETTINGS", "")
	if got := CrashLogDir(); got != "" {
		t.Fatalf("CrashLogDir without settings = %q, want \"\" (disabled under test)", got)
	}
}
