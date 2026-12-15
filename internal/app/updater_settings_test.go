package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

type updaterStub struct {
	avail       string
	last        time.Time
	checks      int
	autoCheck   bool
	autoDl      bool
	changeFn    func()
	installedFn func()
	openedURL   string
}

func stubUpdater(t *testing.T, avail string, last time.Time) *updaterStub {
	t.Helper()
	st := &updaterStub{avail: avail, last: last}
	oldCheck, oldAvail, oldLast := updaterCheckNowFn, updaterAvailableFn, updaterLastCheckFn
	oldSetC, oldSetD := updaterSetChecksFn, updaterSetDownloadsFn
	oldGetC, oldGetD := updaterAutoChecksFn, updaterAutoDownloadsFn
	oldOnCh, oldOnInst, oldOpen := updaterOnChangeFn, updaterOnInstalledFn, updaterOpenURLFn
	updaterCheckNowFn = func() bool { st.checks++; return true }
	updaterAvailableFn = func() string { return st.avail }
	updaterLastCheckFn = func() time.Time { return st.last }
	updaterSetChecksFn = func(on bool) { st.autoCheck = on }
	updaterSetDownloadsFn = func(on bool) { st.autoDl = on }
	updaterAutoChecksFn = func() (bool, bool) { return st.autoCheck, true }
	updaterAutoDownloadsFn = func() (bool, bool) { return st.autoDl, true }
	updaterOnChangeFn = func(fn func()) func() { st.changeFn = fn; return func() {} }
	updaterOnInstalledFn = func(fn func()) func() { st.installedFn = fn; return func() {} }
	updaterOpenURLFn = func(url string) { st.openedURL = url }
	t.Cleanup(func() {
		updaterCheckNowFn, updaterAvailableFn, updaterLastCheckFn = oldCheck, oldAvail, oldLast
		updaterSetChecksFn, updaterSetDownloadsFn = oldSetC, oldSetD
		updaterAutoChecksFn, updaterAutoDownloadsFn = oldGetC, oldGetD
		updaterOnChangeFn, updaterOnInstalledFn, updaterOpenURLFn = oldOnCh, oldOnInst, oldOpen
	})
	return st
}

// The two opt-ins are Prefs (settings.json only); lastRunVersion is State.
func TestUpdatePrefsRoundTripSplit(t *testing.T) {
	p := filepath.Join(t.TempDir(), "settings.json")
	want := Settings{UpdatesAutoCheck: true, UpdatesAutoDownload: true, LastRunVersion: "1.1.0"}
	if err := saveSettingsFile(p, want); err != nil {
		t.Fatal(err)
	}
	got := loadSettings(p)
	if !got.UpdatesAutoCheck || !got.UpdatesAutoDownload || got.LastRunVersion != "1.1.0" {
		t.Fatalf("round-trip lost update fields: %+v", got)
	}
	prefsData, _ := os.ReadFile(p)
	stateData, _ := os.ReadFile(statePathFor(p))
	for _, k := range []string{`"updatesAutoCheck"`, `"updatesAutoDownload"`} {
		if !strings.Contains(string(prefsData), k) {
			t.Errorf("settings.json missing %s: %s", k, prefsData)
		}
		if strings.Contains(string(stateData), k) {
			t.Errorf("state.json must not carry Prefs key %s: %s", k, stateData)
		}
	}
	if !strings.Contains(string(stateData), `"lastRunVersion"`) || strings.Contains(string(prefsData), `"lastRunVersion"`) {
		t.Errorf("lastRunVersion partition wrong: prefs=%s state=%s", prefsData, stateData)
	}
	// Absent keys load as the manual-by-default off state.
	got = loadSettings(filepath.Join(t.TempDir(), "settings.json"))
	if got.UpdatesAutoCheck || got.UpdatesAutoDownload {
		t.Errorf("defaults not manual-off: %+v", got)
	}
}

func TestUpdaterPrefsNormalizeNullResets(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	if err := a.setUserPref("updatesAutoCheck", []byte("true")); err != nil {
		t.Fatal(err)
	}
	if !a.settings.UpdatesAutoCheck {
		t.Fatal("updatesAutoCheck not set")
	}
	if err := a.setUserPref("updatesAutoCheck", []byte("null")); err != nil {
		t.Fatal(err)
	}
	if a.settings.UpdatesAutoCheck {
		t.Fatal("null did not reset updatesAutoCheck to default off")
	}
	if err := a.setUserPref("updatesAutoCheck", []byte(`"yes"`)); err == nil {
		t.Fatal("non-bool value accepted for updatesAutoCheck")
	}
}

func TestSettingsPanelUpdateRowsDependencyAndCheckNow(t *testing.T) {
	st := stubUpdater(t, "", time.Time{})
	a, tt, _ := openSettingsApp(t)
	panelOpen(t, tt)
	panelClick(t, tt, "Window category")
	for _, want := range []string{"Check for Updates Automatically", "Download Updates Automatically", "Last Checked", "Last checked: Never", "Check for Updates Now"} {
		if !tt.HasText(want) {
			t.Fatalf("%q missing in Window category; texts=%q", want, tt.Texts())
		}
	}
	// Download toggle is inert while automatic checks are off.
	_ = tt.Click("Download Updates Automatically toggle")
	tt.Advance(150 * time.Millisecond)
	if a.settings.UpdatesAutoDownload {
		t.Fatal("download enabled while automatic checks off")
	}
	// Enabling checks wires the plugin seam and unlocks download.
	panelClick(t, tt, "Check for Updates Automatically toggle")
	tt.Advance(150 * time.Millisecond)
	if !a.settings.UpdatesAutoCheck || !st.autoCheck {
		t.Fatalf("autoCheck not applied: settings=%v seam=%v", a.settings.UpdatesAutoCheck, st.autoCheck)
	}
	panelClick(t, tt, "Download Updates Automatically toggle")
	tt.Advance(150 * time.Millisecond)
	if !a.settings.UpdatesAutoDownload || !st.autoDl {
		t.Fatalf("autoDownload not applied: settings=%v seam=%v", a.settings.UpdatesAutoDownload, st.autoDl)
	}
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Advance(100 * time.Millisecond)
	tt.Type("updatesCheckNow")
	tt.Advance(150 * time.Millisecond)
	panelClick(t, tt, "Check for Updates Now")
	if st.checks != 1 {
		t.Fatalf("CheckForUpdates seam calls = %d, want 1", st.checks)
	}
	if !tt.HasText("Checking…") {
		t.Fatalf("checking state not shown; texts=%q", tt.Texts())
	}
	// OnChange (check finished) clears the checking state.
	if st.changeFn == nil {
		t.Fatal("OnChange not subscribed")
	}
	st.changeFn()
	tt.Advance(150 * time.Millisecond)
	if a.updateCheckingSig().Peek() {
		t.Fatal("checking state not cleared by OnChange")
	}
}

func TestSettingsPanelOpenShowsNoTooltipBubble(t *testing.T) {
	_, tt, _ := openSettingsApp(t)
	panelOpen(t, tt)
	tt.Advance(400 * time.Millisecond)
	// The shortcut lives in the placeholder once; a bubble would
	// duplicate the exact text.
	n := 0
	for _, x := range tt.Texts() {
		if x == "Search settings (Ctrl+F or /)" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("search shortcut text count = %d, want 1 (placeholder only); texts=%q", n, tt.Texts())
	}
	// Typing still lands in the focused search field.
	tt.Type("zoom")
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("Window: Zoom") {
		t.Fatalf("search did not filter after open; texts=%q", tt.Texts())
	}
	// Ctrl+F and Esc still work.
	tt.Key(0, ui.KeyEscape)
	tt.Advance(100 * time.Millisecond)
	tt.Key(ui.Cmd, ui.KeyComma)
	tt.Advance(150 * time.Millisecond)
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Advance(100 * time.Millisecond)
	tt.Type("theme")
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("Theme") {
		t.Fatalf("Ctrl+F did not refocus search; texts=%q", tt.Texts())
	}
}

func TestStatusBarUpdateBadgeAvailsAndClicks(t *testing.T) {
	st := stubUpdater(t, "2.0.0", time.Time{})
	_, tt := openViewsApp(t, writeViewsFixture(t))
	tt.Advance(200 * time.Millisecond)
	if !tt.HasExactText("↑ v2.0.0") {
		t.Fatalf("update badge missing; texts=%q", tt.Texts())
	}
	if err := tt.Click("↑ v2.0.0"); err != nil {
		t.Fatalf("click badge: %v; texts=%q", err, tt.Texts())
	}
	if st.checks != 1 {
		t.Fatalf("badge click seam calls = %d, want 1", st.checks)
	}
}

func TestStatusBarNoUpdateBadgeWhenNone(t *testing.T) {
	stubUpdater(t, "", time.Time{})
	_, tt := openViewsApp(t, writeViewsFixture(t))
	tt.Advance(200 * time.Millisecond)
	if tt.HasText("↑ v") {
		t.Fatalf("badge shown with no available version; texts=%q", tt.Texts())
	}
}

func TestUpdaterConsumeNoticeOnce(t *testing.T) {
	st := stubUpdater(t, "", time.Time{})
	a, tt := openViewsApp(t, writeViewsFixture(t))
	a.SetAppVersion("1.2.0")
	a.settings.LastRunVersion = "1.1.0"
	a.consumeUpdateNotice()
	tt.Advance(200 * time.Millisecond)
	if a.settings.LastRunVersion != "1.2.0" {
		t.Fatalf("lastRunVersion = %q, want 1.2.0", a.settings.LastRunVersion)
	}
	if !tt.HasText("Updated to v1.2.0") {
		t.Fatalf("updated notice missing; texts=%q", tt.Texts())
	}
	// Second launch at the same version: no repeat (state persisted).
	a.consumeUpdateNotice()
	tt.Advance(100 * time.Millisecond)
	if st.openedURL != "" {
		t.Fatalf("unexpected URL opened: %s", st.openedURL)
	}
	// Fresh-install bookkeeping: empty prev records without toasting.
	b, tt2 := openViewsApp(t, writeViewsFixture(t))
	b.SetAppVersion("1.2.0")
	b.settings.LastRunVersion = ""
	b.consumeUpdateNotice()
	tt2.Advance(100 * time.Millisecond)
	if tt2.HasText("Updated to v1.2.0") {
		t.Fatalf("first-ever launch toasted an update; texts=%q", tt2.Texts())
	}
	if b.settings.LastRunVersion != "1.2.0" {
		t.Fatalf("lastRunVersion not recorded: %q", b.settings.LastRunVersion)
	}
}

func TestUpdaterSyncsBackUnlocksOnErrorAndInstalledBadge(t *testing.T) {
	st := stubUpdater(t, "1.6.0", time.Time{})
	a, tt := openViewsApp(t, writeViewsFixture(t))
	a.InitUpdater()
	tt.Advance(100 * time.Millisecond)

	// Native updater window toggles AutomaticChecks/AutomaticDownloads -> OnChange syncs back.
	st.autoCheck = true
	st.autoDl = true
	st.changeFn()
	tt.Advance(100 * time.Millisecond)
	if !a.settings.UpdatesAutoCheck || !a.settings.UpdatesAutoDownload {
		t.Fatalf("OnChange did not sync back updater prefs: %+v", a.settings)
	}

	// ErrorDetail immediately clears Checking state and records into Errors panel.
	a.checkForUpdatesNow()
	if !a.updateCheckingSig().Peek() {
		t.Fatal("checking state not set")
	}
	if detail := a.RecordUpdaterError(errors.New("manifest 503")); detail != "manifest 503" {
		t.Fatalf("RecordUpdaterError detail = %q, want manifest 503", detail)
	}
	tt.Advance(100 * time.Millisecond)
	if a.updateCheckingSig().Peek() {
		t.Fatal("RecordUpdaterError did not clear Checking state immediately")
	}
	if len(a.errorEntries.Peek()) == 0 {
		t.Fatal("RecordUpdaterError did not record error in Errors panel")
	}

	// Available badge starts as "↑ v1.6.0" and flips to "↻ v1.6.0" on OnInstalled.
	if !tt.HasText("↑ v1.6.0") {
		t.Fatalf("available badge missing; texts=%q", tt.Texts())
	}
	st.installedFn()
	tt.Advance(100 * time.Millisecond)
	if !tt.HasText("↻ v1.6.0") {
		t.Fatalf("installed badge missing; texts=%q", tt.Texts())
	}
}
