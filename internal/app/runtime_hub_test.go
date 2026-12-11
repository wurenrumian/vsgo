package app

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func newSharedHubApps(t *testing.T) (hub *runtimeHub, a1, a2 *App, tt1, tt2 *ui.Tester, p string) {
	t.Helper()
	p = tempSettingsFile(t)
	hub = NewRuntimeHub(p)
	a1 = NewWithHub(hub)
	closeAppOnCleanup(t, a1)
	a2 = NewWithHub(hub)
	closeAppOnCleanup(t, a2)
	tt1 = ui.NewTester(a1.View, 1100, 750)
	tt1.Advance(200 * time.Millisecond)
	tt2 = ui.NewTester(a2.View, 1100, 750)
	tt2.Advance(200 * time.Millisecond)
	return hub, a1, a2, tt1, tt2, p
}

func pumpBoth(tt1, tt2 *ui.Tester) {
	tt1.Advance(100 * time.Millisecond)
	tt2.Advance(100 * time.Millisecond)
}

func TestRuntimeHubSharedPrefsSync(t *testing.T) {
	hub, a1, a2, tt1, tt2, _ := newSharedHubApps(t)
	if hub.windowCount() != 2 || !hub.isWatching() {
		t.Fatalf("hub windows=%d watching=%v, want 2/true", hub.windowCount(), hub.isWatching())
	}
	if err := a1.setUserPref("themeMode", json.RawMessage(`"dark"`)); err != nil {
		t.Fatal(err)
	}
	if err := a1.setUserPref("editorFontSize", json.RawMessage("22")); err != nil {
		t.Fatal(err)
	}
	if err := a1.setUserPref("editorSoftWrap", json.RawMessage("true")); err != nil {
		t.Fatal(err)
	}
	a1.settings.TrustedProjects = map[string]bool{"local|/p1": true}
	hub.publishPrefs(a1)
	pumpBoth(tt1, tt2)
	if a2.settings.ThemeMode != "dark" || a2.themeMode.Peek() != "dark" {
		t.Fatalf("a2 theme did not sync: settings=%q signal=%q", a2.settings.ThemeMode, a2.themeMode.Peek())
	}
	if a2.settings.EditorFontSize != 22 {
		t.Fatalf("a2 EditorFontSize = %d, want 22", a2.settings.EditorFontSize)
	}
	if a2.settings.EditorSoftWrap == nil || !*a2.settings.EditorSoftWrap {
		t.Fatalf("a2 EditorSoftWrap = %v, want true", a2.settings.EditorSoftWrap)
	}
	if !a2.settings.TrustedProjects["local|/p1"] {
		t.Fatalf("a2 TrustedProjects = %v, want local|/p1 trusted", a2.settings.TrustedProjects)
	}
}

func TestRuntimeHubWindowFieldsNotOverwritten(t *testing.T) {
	_, a1, a2, tt1, tt2, _ := newSharedHubApps(t)
	a2.settings.SidebarWidth = 321
	a2.settings.BottomPanelHeight = 260
	a2.settings.SidebarHidden = false
	a2.sidebarVisible.Set(true)
	a1.settings.SidebarHidden = true
	a1.settings.SidebarWidth = 200
	a1.settings.BottomPanelHeight = 150
	if err := a1.setUserPref("themeMode", json.RawMessage(`"dark"`)); err != nil {
		t.Fatal(err)
	}
	a1.saveSettings()
	pumpBoth(tt1, tt2)
	if a2.settings.SidebarWidth != 321 || a2.settings.BottomPanelHeight != 260 {
		t.Fatalf("a2 window sizes overwritten: w=%v h=%v, want 321/260", a2.settings.SidebarWidth, a2.settings.BottomPanelHeight)
	}
	if a2.settings.SidebarHidden {
		t.Fatal("a2 SidebarHidden overwritten by a1")
	}
	if !a2.sidebarVisible.Peek() {
		t.Fatal("a2 sidebarVisible overwritten by a1")
	}
	if a2.settings.ThemeMode != "dark" {
		t.Fatalf("a2 theme = %q, want dark (shared still syncs)", a2.settings.ThemeMode)
	}
	disk := loadSettings(a2.settingsFile)
	if disk.SidebarWidth != 321 && disk.SidebarWidth != 200 {
		t.Fatalf("disk SidebarWidth = %v, want one window's value", disk.SidebarWidth)
	}
}

func TestRuntimeHubSessionsAndRecentMerge(t *testing.T) {
	hub, a1, a2, tt1, tt2, p := newSharedHubApps(t)
	a1.settings.Sessions = map[string]Session{"local|/a": {Active: "a.go"}}
	a1.settings.RecordRecent(RecentProject{Kind: "local", Path: "/a"})
	a1.settings.Recent[0].LastOpened = 1000
	if a1.settings.Last != nil {
		a1.settings.Last.LastOpened = 1000
	}
	a1.saveSettings()
	pumpBoth(tt1, tt2)
	a2.settings.Sessions["local|/b"] = Session{Active: "b.go"}
	a2.settings.RecordRecent(RecentProject{Kind: "local", Path: "/b"})
	for i := range a2.settings.Recent {
		if a2.settings.Recent[i].Path == "/b" {
			a2.settings.Recent[i].LastOpened = 2000
		}
	}
	if a2.settings.Last != nil {
		a2.settings.Last.LastOpened = 2000
	}
	hub.publishState(a2)
	pumpBoth(tt1, tt2)
	for _, tc := range []struct {
		name string
		app  *App
	}{{"a1", a1}, {"a2", a2}} {
		if got := tc.app.settings.Sessions["local|/a"].Active; got != "a.go" {
			t.Fatalf("%s session a = %q, want a.go (sessions=%v)", tc.name, got, tc.app.settings.Sessions)
		}
		if got := tc.app.settings.Sessions["local|/b"].Active; got != "b.go" {
			t.Fatalf("%s session b = %q, want b.go", tc.name, got)
		}
		found := map[string]bool{}
		for _, r := range tc.app.settings.Recent {
			found[r.Path] = true
		}
		if !found["/a"] || !found["/b"] {
			t.Fatalf("%s Recent = %v, want both /a and /b", tc.name, tc.app.settings.Recent)
		}
		if tc.app.settings.Last == nil {
			t.Fatalf("%s Last = nil, want /b", tc.name)
		}
	}
	got := loadSettings(p)
	if len(got.Sessions) != 2 || got.Last == nil || got.Last.Path != "/b" {
		t.Fatalf("disk sessions=%v last=%+v, want both sessions + last /b", got.Sessions, got.Last)
	}
}

func TestRuntimeHubExternalEditAndSelfEcho(t *testing.T) {
	hub, a1, a2, tt1, tt2, p := newSharedHubApps(t)
	writeSettingsJSON(t, p, `{"themeMode":"light","editorTabSize":3}`)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if a1.settings.ThemeMode == "light" && a2.settings.ThemeMode == "light" {
			break
		}
		time.Sleep(20 * time.Millisecond)
		pumpBoth(tt1, tt2)
	}
	if a1.settings.ThemeMode != "light" || a2.settings.ThemeMode != "light" || a2.settings.EditorTabSize != 3 {
		t.Fatalf("external edit not broadcast to both: a1=%q a2=%q tab=%d", a1.settings.ThemeMode, a2.settings.ThemeMode, a2.settings.EditorTabSize)
	}
	// Self-write: hash armed, no echo disturbance, watcher still alive.
	a1.settings.ThemeMode = "dark"
	a1.saveSettings()
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if cur, ok := hub.hash.Load(); !ok || cur != sha256.Sum256(data) {
		t.Fatal("hub hash does not match self-written file; echo suppression not armed")
	}
	deadline = time.Now().Add(600 * time.Millisecond)
	for time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		pumpBoth(tt1, tt2)
	}
	if a1.settings.ThemeMode != "dark" || a2.settings.ThemeMode != "dark" {
		t.Fatalf("self-write disturbed state: a1=%q a2=%q", a1.settings.ThemeMode, a2.settings.ThemeMode)
	}
	writeSettingsJSON(t, p, `{"themeMode":"system","editorTabSize":4}`)
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if a1.settings.ThemeMode == "system" && a2.settings.EditorTabSize == 4 {
			break
		}
		time.Sleep(20 * time.Millisecond)
		pumpBoth(tt1, tt2)
	}
	if a1.settings.ThemeMode != "system" || a2.settings.EditorTabSize != 4 {
		t.Fatalf("watcher dead after self-write: a1=%q a2tab=%d", a1.settings.ThemeMode, a2.settings.EditorTabSize)
	}
}

func TestRuntimeHubKeybindingsFanout(t *testing.T) {
	_, a1, a2, tt1, tt2, p := newSharedHubApps(t)
	kbPath := filepath.Join(filepath.Dir(p), "keybindings.json")
	before1, before2 := a1.kbReloadVer.Peek(), a2.kbReloadVer.Peek()
	writeKeybindingsWatchFile(t, kbPath, keybindingsWatchBinding)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if a1.kbReloadVer.Peek() > before1 && a2.kbReloadVer.Peek() > before2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
		pumpBoth(tt1, tt2)
	}
	if a1.kbReloadVer.Peek() <= before1 || a2.kbReloadVer.Peek() <= before2 {
		t.Fatalf("keybindings reload fanout missing: a1 %d->%d a2 %d->%d", before1, a1.kbReloadVer.Peek(), before2, a2.kbReloadVer.Peek())
	}
}

func TestRuntimeHubUnregisterStopsBroadcast(t *testing.T) {
	hub, a1, a2, tt1, tt2, _ := newSharedHubApps(t)
	hub.unregister(a2)
	if hub.contains(a2) || hub.windowCount() != 1 {
		t.Fatalf("after unregister: contains=%v count=%d, want false/1", hub.contains(a2), hub.windowCount())
	}
	if err := a1.setUserPref("themeMode", json.RawMessage(`"dark"`)); err != nil {
		t.Fatal(err)
	}
	a1.saveSettings()
	pumpBoth(tt1, tt2)
	if a2.settings.ThemeMode == "dark" {
		t.Fatal("unregistered a2 received broadcast")
	}
	hub.unregister(a1)
	if hub.isWatching() {
		t.Fatal("watcher still running after last window unregistered")
	}
	if hub.windowCount() != 0 {
		t.Fatalf("hub leaked windows: %d", hub.windowCount())
	}
}

func TestRuntimeHubConcurrentSavesNoLoss(t *testing.T) {
	_, a1, a2, tt1, tt2, p := newSharedHubApps(t)
	a1.settings.Sessions = map[string]Session{}
	a2.settings.Sessions = map[string]Session{}
	a1.settings.TrustedProjects = map[string]bool{}
	a2.settings.TrustedProjects = map[string]bool{}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := range 20 {
			a1.settings.EditorFontSize = 10 + i%10
			a1.settings.Sessions["local|/a"] = Session{Active: fmt.Sprintf("a%d.go", i)}
			a1.settings.TrustedProjects["local|/a"] = true
			a1.saveSettings()
		}
	}()
	go func() {
		defer wg.Done()
		for i := range 20 {
			a2.settings.EditorTabSize = 3 + i%5
			a2.settings.Sessions["local|/b"] = Session{Active: fmt.Sprintf("b%d.go", i)}
			a2.settings.TrustedProjects["local|/b"] = true
			a2.saveSettings()
		}
	}()
	wg.Wait()
	pumpBoth(tt1, tt2)
	got := loadSettings(p)
	if got.Sessions["local|/a"].Active == "" || got.Sessions["local|/b"].Active == "" {
		t.Fatalf("disk sessions lost under concurrency: %v", got.Sessions)
	}
	if !got.TrustedProjects["local|/a"] || !got.TrustedProjects["local|/b"] {
		t.Fatalf("disk trusted lost: %v", got.TrustedProjects)
	}
	if got.EditorFontSize == 0 || got.EditorTabSize == 0 {
		t.Fatalf("disk prefs lost: font=%d tab=%d", got.EditorFontSize, got.EditorTabSize)
	}
}
