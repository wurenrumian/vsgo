package app

import (
	"crypto/sha256"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// pollSettingsWatch pumps the tester (which drains the postRun queue
// the watcher posts applies to) until cond holds, capped at 5s: the
// fsnotify path is wall-clock (80ms settle + event latency), so a
// poll, not a fixed advance, is the honest wait. The generous cap
// only stretches failure detection; success returns as soon as the
// condition holds (2s proved tight on loaded CI runners).
func pollSettingsWatch(tt *ui.Tester, cond func() bool) bool {
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(20 * time.Millisecond)
		tt.Advance(50 * time.Millisecond)
	}
	return cond()
}

// newWatchedApp builds an App on a temp settings file (VSGO_SETTINGS,
// never the real config) with the watcher running, and stops it at
// cleanup via closeAppOnCleanup.
func newWatchedApp(t *testing.T) (*App, *ui.Tester, string) {
	t.Helper()
	p := tempSettingsFile(t)
	a := New()
	closeAppOnCleanup(t, a)
	a.startSettingsWatch() // already started by New; must be idempotent
	tt := ui.NewTester(a.View, 1100, 750)
	tt.Advance(200 * time.Millisecond)
	return a, tt, p
}

func writeSettingsJSON(t *testing.T, p, content string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// An external edit to the prefs file applies without opening the
// settings panel: a.settings and the themeMode signal both update.
func TestSettingsWatchExternalEditApplies(t *testing.T) {
	a, tt, p := newWatchedApp(t)
	if a.hub == nil || !a.hub.isWatching() {
		t.Fatal("watcher not started")
	}
	writeSettingsJSON(t, p, `{"themeMode":"dark","editorTabSize":7,"sidebarWidth":264}`)
	if !pollSettingsWatch(tt, func() bool {
		return a.settings.ThemeMode == "dark" && a.settings.EditorTabSize == 7 && a.themeMode.Peek() == "dark"
	}) {
		t.Fatalf("external edit not applied in 2s: settings=%+v themeMode signal=%q",
			a.settings, a.themeMode.Peek())
	}
}

// Bad JSON is ignored (old values kept, hash not advanced): a later
// valid save still applies.
func TestSettingsWatchBadJSONKeepsOldValues(t *testing.T) {
	a, tt, p := newWatchedApp(t)
	writeSettingsJSON(t, p, `{"themeMode":"dark","editorTabSize":7,"sidebarWidth":264}`)
	if !pollSettingsWatch(tt, func() bool { return a.settings.EditorTabSize == 7 }) {
		t.Fatal("valid edit did not apply; cannot test bad-JSON path")
	}
	writeSettingsJSON(t, p, `{"themeMode":`)
	// Give the watcher its settle window plus margin, pumping the
	// queue, then confirm nothing moved.
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		tt.Advance(50 * time.Millisecond)
	}
	if a.settings.ThemeMode != "dark" || a.settings.EditorTabSize != 7 || a.themeMode.Peek() != "dark" {
		t.Fatalf("bad JSON swallowed old values: settings=%+v signal=%q", a.settings, a.themeMode.Peek())
	}
	writeSettingsJSON(t, p, `{"themeMode":"light","editorTabSize":3,"sidebarWidth":264}`)
	if !pollSettingsWatch(tt, func() bool {
		return a.settings.ThemeMode == "light" && a.settings.EditorTabSize == 3 && a.themeMode.Peek() == "light"
	}) {
		t.Fatalf("valid edit after bad JSON not applied: settings=%+v signal=%q", a.settings, a.themeMode.Peek())
	}
}

// Our own save must not echo: after saveSettings lands on disk the
// watcher sees its own write. Judgment criteria: over a 1s pumped
// window the themeMode signal and a.settings stay put, settingsMod
// never regresses, and the watcher is still alive afterwards (a
// subsequent external edit applies) — i.e. no apply-loop and no dead
// goroutine.
func TestSettingsWatchSelfWriteNoEcho(t *testing.T) {
	a, tt, _ := newWatchedApp(t)
	a.settings.ThemeMode = "dark"
	a.themeMode.Set("dark") // as the theme toggle does before saving
	a.saveSettings()
	modAfterSave := a.settingsMod
	if modAfterSave.IsZero() {
		t.Fatal("saveSettings did not record settingsMod")
	}
	deadline := time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		tt.Advance(50 * time.Millisecond)
		if a.settingsMod.Before(modAfterSave) {
			t.Fatalf("settingsMod regressed: %v -> %v", modAfterSave, a.settingsMod)
		}
	}
	if a.themeMode.Peek() != "dark" || a.settings.ThemeMode != "dark" {
		t.Fatalf("self-write disturbed state: settings=%+v signal=%q", a.settings, a.themeMode.Peek())
	}
	// Still alive: an external edit applies after the self-write.
	writeSettingsJSON(t, a.settingsFile, `{"themeMode":"light","sidebarWidth":264}`)
	if !pollSettingsWatch(tt, func() bool { return a.themeMode.Peek() == "light" }) {
		t.Fatal("watcher dead after self-write: external edit did not apply")
	}
}

// With settings disabled (settingsFile == "") starting the watcher
// is a no-op, and a started watcher's stop is idempotent.
func TestSettingsWatchEmptyPathNoop(t *testing.T) {
	a := &App{}
	a.startSettingsWatch()
	if a.hub != nil && a.hub.isWatching() {
		t.Fatal("watcher started with empty settingsFile")
	}
	a.stopSettingsWatch()

	p := tempSettingsFile(t)
	b := &App{settingsFile: p}
	b.startSettingsWatch()
	if b.hub == nil || !b.hub.isWatching() {
		t.Fatal("watcher not started for temp settings file")
	}
	b.startSettingsWatch()
	b.stopSettingsWatch()
	b.stopSettingsWatch()
	if b.hub.isWatching() {
		t.Fatal("watcher still running after stop")
	}
}

// The prefs-equality short-circuit compares all six Prefs fields,
// with *bool compared by value (two distinct pointers to true are
// equal; nil vs &false are not).
func TestSettingsPrefsEqual(t *testing.T) {
	tr, tr2 := true, true
	f := false
	base := Settings{ThemeMode: "dark", EditorTabSize: 4, EditorFontSize: 13, UiFontSize: 13, EditorSoftWrap: &tr}
	cases := []struct {
		name string
		b    Settings
		want bool
	}{
		{"identical values, distinct *bool", Settings{ThemeMode: "dark", EditorTabSize: 4, EditorFontSize: 13, UiFontSize: 13, EditorSoftWrap: &tr2}, true},
		{"theme differs", Settings{ThemeMode: "light", EditorTabSize: 4, EditorFontSize: 13, UiFontSize: 13, EditorSoftWrap: &tr}, false},
		{"tab size differs", Settings{ThemeMode: "dark", EditorTabSize: 8, EditorFontSize: 13, UiFontSize: 13, EditorSoftWrap: &tr}, false},
		{"editor font differs", Settings{ThemeMode: "dark", EditorTabSize: 4, EditorFontSize: 14, UiFontSize: 13, EditorSoftWrap: &tr}, false},
		{"ui font differs", Settings{ThemeMode: "dark", EditorTabSize: 4, EditorFontSize: 13, UiFontSize: 14, EditorSoftWrap: &tr}, false},
		{"sidebarHidden differs", Settings{ThemeMode: "dark", EditorTabSize: 4, EditorFontSize: 13, UiFontSize: 13, SidebarHidden: true, EditorSoftWrap: &tr}, false},
		{"softWrap value differs", Settings{ThemeMode: "dark", EditorTabSize: 4, EditorFontSize: 13, UiFontSize: 13, EditorSoftWrap: &f}, false},
		{"softWrap set vs unset", Settings{ThemeMode: "dark", EditorTabSize: 4, EditorFontSize: 13, UiFontSize: 13}, false},
	}
	for _, tc := range cases {
		if got := settingsPrefsEqual(base, tc.b); got != tc.want {
			t.Errorf("%s: settingsPrefsEqual = %v, want %v", tc.name, got, tc.want)
		}
	}
	if !settingsPrefsEqual(Settings{}, Settings{}) {
		t.Error("zero vs zero: want equal (both softWrap nil)")
	}
}

// Batch33: an external settings.json edit applies Prefs only —
// live State (pending in the debounced save) survives, and only
// the Prefs merge snapshot advances.
func TestApplyWatchedSettingsPreservesState(t *testing.T) {
	a, _, _ := newWatchedApp(t)
	a.stopSettingsWatch() // direct-call test: no watcher goroutine races below
	a.settings.SidebarWidth = 300
	a.settings.Sessions = map[string]Session{"k": {Active: "x.go"}}
	a.settings.ServerOverrides = map[string]string{"h": "ws"}
	a.settings.Recent = []RecentProject{{Path: "/tmp/p1"}}
	writeSettingsJSON(t, a.settingsFile, `{"themeMode":"dark","editorTabSize":7,"sidebarWidth":264}`)
	data, err := os.ReadFile(a.settingsFile)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(data)
	loaded := loadSettings(a.settingsFile)
	a.applyWatchedSettings(loaded, hash)
	if a.settings.ThemeMode != "dark" || a.settings.EditorTabSize != 7 {
		t.Fatalf("Prefs not applied: %+v", a.settings)
	}
	if a.settings.SidebarWidth != 300 {
		t.Fatalf("State clobbered: SidebarWidth = %v, want preserved 300", a.settings.SidebarWidth)
	}
	if len(a.settings.Sessions) != 1 || a.settings.Sessions["k"].Active != "x.go" {
		t.Fatalf("Sessions clobbered: %+v", a.settings.Sessions)
	}
	if len(a.settings.ServerOverrides) != 1 || a.settings.ServerOverrides["h"] != "ws" {
		t.Fatalf("ServerOverrides clobbered: %+v", a.settings.ServerOverrides)
	}
	if len(a.settings.Recent) != 1 || a.settings.Recent[0].Path != "/tmp/p1" {
		t.Fatalf("Recent clobbered: %+v", a.settings.Recent)
	}
}

// Batch33: reloadSettingsIfChanged merges Prefs only and advances
// the Prefs snapshot (external edits are never local dirty keys).
func TestReloadSettingsIfChangedPreservesStateAndAdvancesPrefsSnap(t *testing.T) {
	a, _, _ := newWatchedApp(t)
	a.stopSettingsWatch()
	a.settings.SidebarWidth = 300
	a.settings.Sessions = map[string]Session{"k": {Active: "y.go"}}
	writeSettingsJSON(t, a.settingsFile, `{"themeMode":"light","sidebarWidth":264}`)
	a.settingsMod = time.Time{}
	a.reloadSettingsIfChanged()
	if a.settings.ThemeMode != "light" {
		t.Fatalf("Prefs not applied: %+v", a.settings)
	}
	if a.settings.SidebarWidth != 300 || len(a.settings.Sessions) != 1 {
		t.Fatalf("State clobbered: width=%v sessions=%+v", a.settings.SidebarWidth, a.settings.Sessions)
	}
	prefs := canonicalRawMapForTest(a.hub.snapshotPrefs())
	if !strings.Contains(prefs, `"light"`) {
		t.Fatalf("Prefs snapshot not advanced: %s", prefs)
	}
}
