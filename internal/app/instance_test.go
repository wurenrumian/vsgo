package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/buffers"
)

// T-0057/A1: a launch hand-off before the first View queues the
// project+files; the first View opens the project and then every
// in-project file (last one active).
func TestOpenLaunchPathsQueuesBeforeFirstView(t *testing.T) {
	dir := writeTreeFixture(t)
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenLaunchPaths(dir, []string{
		filepath.Join(dir, "src", "top.go"),
		filepath.Join(dir, "README.md"),
	})
	tt := ui.NewTester(a.View, 1100, 750)
	tt.Advance(200 * time.Millisecond)
	if got := a.projectName.Peek(); got != filepath.Clean(dir) {
		t.Fatalf("projectName = %q, want %q", got, filepath.Clean(dir))
	}
	if got := a.activeRel.Peek(); got != "README.md" {
		t.Fatalf("activeRel = %q, want README.md (last launch file)", got)
	}
	if n := len(a.tabs.Peek()); n != 2 {
		t.Fatalf("tabs = %d, want 2 launch files", n)
	}
	if len(a.pendingFiles) != 0 {
		t.Fatalf("pendingFiles not consumed: %v", a.pendingFiles)
	}
}

// The hand-off wins over last-session restore (view.go runs
// restoreLastProject before the pending block): a saved local Last
// must not overwrite the launched project.
func TestOpenLaunchPathsBeatsLastSessionRestore(t *testing.T) {
	p := tempSettingsFile(t)
	lastDir := writeTreeFixture(t)
	if err := saveSettingsFile(p, Settings{
		SidebarWidth: 300,
		Last:         &RecentProject{Kind: "local", Path: filepath.Clean(lastDir)},
	}); err != nil {
		t.Fatal(err)
	}
	dir := writeTreeFixture(t)
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenLaunchPaths(dir, []string{filepath.Join(dir, "README.md")})
	tt := ui.NewTester(a.View, 1100, 750)
	tt.Advance(200 * time.Millisecond)
	if got := a.projectName.Peek(); got != filepath.Clean(dir) {
		t.Fatalf("projectName = %q, want launched %q, not last session %q",
			got, filepath.Clean(dir), filepath.Clean(lastDir))
	}
	if got := a.activeRel.Peek(); got != "README.md" {
		t.Fatalf("activeRel = %q, want README.md", got)
	}
}

// Running instance (the OnSecondInstance path): a same-root launch
// opens files without reopening the project; an out-of-project file
// opens read-only in the active window (D-17); a different root
// replaces the project.
func TestOpenLaunchPathsRunningInstance(t *testing.T) {
	dir := writeTreeFixture(t)
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenLaunchPaths(dir, nil)
	tt := ui.NewTester(a.View, 1100, 750)
	tt.Advance(200 * time.Millisecond)

	a.OpenLaunchPaths(dir, []string{filepath.Join(dir, "src", "sub", "deep.go")})
	if got := a.activeRel.Peek(); got != "src/sub/deep.go" {
		t.Fatalf("activeRel = %q, want src/sub/deep.go", got)
	}

	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.OpenLaunchPaths("", []string{outside})
	if _, ok := a.bufs.Get(buffers.KeyForExternal(outside)); !ok {
		t.Fatalf("out-of-project file not opened read-only: %v", a.bufs.Docs())
	}
	if got := a.projectName.Peek(); got != filepath.Clean(dir) {
		t.Fatalf("out-of-project file changed project to %q, want %q", got, filepath.Clean(dir))
	}

	other := writeTreeFixture(t)
	a.OpenLaunchPaths(other, []string{filepath.Join(other, "README.md")})
	if got := a.projectName.Peek(); got != filepath.Clean(other) {
		t.Fatalf("projectName = %q, want replaced project %q", got, filepath.Clean(other))
	}
	if got := a.activeRel.Peek(); got != "README.md" {
		t.Fatalf("activeRel = %q, want README.md in new project", got)
	}
}
