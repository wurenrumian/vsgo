package app

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/transport"
)

func tempSettingsFile(t *testing.T) string {
	t.Helper()
	// Retry-deleting removal (not stock t.TempDir): debounced
	// saveSettings writes from a still-living app instance can
	// land during RemoveAll and fail cleanup with "directory not
	// empty" on Ubuntu CI. Registered first, so LIFO runs it last,
	// after closeAppOnCleanup stops the writers.
	p := filepath.Join(tempDirRetry(t), "settings.json")
	t.Setenv("VSGO_SETTINGS", p)
	return p
}

func TestSettingsSaveLoadRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), "settings.json")
	want := Settings{
		ThemeMode:    "dark",
		SidebarWidth: 312,
		Recent:       []RecentProject{{Kind: "local", Path: "/tmp/proj"}},
		Last:         &RecentProject{Kind: "local", Path: "/tmp/proj"},
		Sessions:     map[string]Session{"local|/tmp/proj": {OpenFiles: []string{"a.go"}, Active: "a.go"}},
	}
	if err := saveSettingsFile(p, want); err != nil {
		t.Fatal(err)
	}
	got := loadSettings(p)
	if got.ThemeMode != "dark" || got.SidebarWidth != 312 {
		t.Errorf("loaded %+v, want theme dark width 312", got)
	}
	if len(got.Recent) != 1 || got.Last == nil || got.Last.Path != "/tmp/proj" {
		t.Errorf("recents lost: %+v", got)
	}
	if ses := got.Sessions["local|/tmp/proj"]; ses.Active != "a.go" {
		t.Errorf("session lost: %+v", got.Sessions)
	}
}

// Opening a project records it as most-recent + last, on disk.
func TestRecentRecordedOnOpen(t *testing.T) {
	p := tempSettingsFile(t)
	dir := writeTreeFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1000, 700)
	tt.Advance(200 * time.Millisecond)

	got := loadSettings(p)
	if len(got.Recent) != 1 || got.Recent[0].Path != lt.RootAbs() {
		t.Fatalf("recent = %+v, want [%s]", got.Recent, lt.RootAbs())
	}
	if got.Last == nil || got.Last.Path != lt.RootAbs() {
		t.Fatalf("last = %+v", got.Last)
	}
}

// With a saved Last project and no VSGO_PROJECT, startup reopens it.
func TestRestoreLastLocalProject(t *testing.T) {
	p := tempSettingsFile(t)
	dir := writeTreeFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := saveSettingsFile(p, Settings{
		SidebarWidth: 300,
		Last:         &RecentProject{Kind: "local", Path: lt.RootAbs()},
	}); err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	if a.sidebarW.Peek() != 300 {
		t.Fatalf("sidebar width = %v, want 300 from settings", a.sidebarW.Peek())
	}
	tt := ui.NewTester(a.View, 1000, 700)
	tt.Advance(200 * time.Millisecond)
	if !tt.HasText("src") {
		t.Fatalf("restored project tree missing; texts=%q project=%q", tt.Texts(), a.projectName.Peek())
	}
}

// A saved per-project session (tabs, active file, expanded folders)
// is given back on reopen.
func TestSessionRestored(t *testing.T) {
	p := tempSettingsFile(t)
	dir := writeTreeFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := saveSettingsFile(p, Settings{
		SidebarWidth: 264,
		Last:         &RecentProject{Kind: "local", Path: lt.RootAbs()},
		Sessions: map[string]Session{
			projectKeyFor(lt): {
				OpenFiles: []string{"src/top.go"},
				Active:    "src/top.go",
				Expanded:  []string{"src"},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1000, 700)
	tt.Advance(300 * time.Millisecond)
	if got := a.activeRel.Peek(); got != "src/top.go" {
		t.Fatalf("activeRel = %q, want src/top.go (session not restored)", got)
	}
	if !a.treeOpen.PeekHas("src") {
		t.Error("src not expanded from session")
	}
}

// Toggling the theme writes it to the settings file.
func TestThemeTogglePersists(t *testing.T) {
	p := tempSettingsFile(t)
	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 900, 600)
	tt.Advance(100 * time.Millisecond)
	if err := tt.Click("Toggle Theme"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if got := loadSettings(p).ThemeMode; got != "dark" {
		t.Fatalf("persisted themeMode = %q, want dark", got)
	}
}
