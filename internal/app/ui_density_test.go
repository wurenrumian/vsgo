package app

import (
	"crypto/sha256"
	"encoding/json"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestUIDensitySchemaField(t *testing.T) {
	f, ok := fieldOf("uiDensity")
	if !ok {
		t.Fatal("uiDensity missing from schema")
	}
	if f.Kind != settingsKindEnum || f.Folder {
		t.Errorf("uiDensity kind/folder = %q/%v, want enum/false", f.Kind, f.Folder)
	}
	if !slices.Equal(f.Options, []string{"", "comfortable", "compact"}) {
		t.Errorf("uiDensity options = %q, want [\"\" comfortable compact]", f.Options)
	}
	if f.Category != settingsCategoryWindow {
		t.Errorf("uiDensity category = %q, want %q", f.Category, settingsCategoryWindow)
	}
	if !slices.Contains(prefsKeys(), "uiDensity") {
		t.Errorf("prefsKeys missing uiDensity: %v", prefsKeys())
	}
	if got := settingsRowTitle("uiDensity"); got != "UI Density" {
		t.Errorf("uiDensity title = %q, want UI Density", got)
	}
}

func TestListRowHeightDensity(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	bases := []float32{26, 24, 22, 20}
	for _, d := range []string{"", "comfortable"} {
		a.settings.UiDensity = d
		for _, base := range bases {
			if got := a.listRowHeight(base); got != base {
				t.Errorf("density %q base %v = %v, want unchanged %v", d, base, got, base)
			}
		}
	}
	a.settings.UiDensity = "compact"
	want := map[float32]float32{26: 22, 24: 20, 22: 18, 20: 18}
	for base, w := range want {
		if got := a.listRowHeight(base); got != w {
			t.Errorf("compact base %v = %v, want %v", base, got, w)
		}
	}
	a.settings.UiDensity = "bogus"
	if got := a.listRowHeight(22); got != 22 {
		t.Errorf("unknown density base 22 = %v, want 22 (comfortable)", got)
	}
	// applyUIDensity syncs the signal other Dynamic views subscribe to.
	a.settings.UiDensity = "compact"
	a.applyUIDensity()
	if got := a.uiDensity.Peek(); got != "compact" {
		t.Errorf("uiDensity signal = %q, want compact", got)
	}
}

func TestSetUserPrefUIDensityPersists(t *testing.T) {
	_ = recordLocaleSeam(t)
	a, tt, p := openSettingsApp(t)
	if err := a.setUserPref("uiDensity", json.RawMessage(`"compact"`)); err != nil {
		t.Fatal(err)
	}
	if got := a.settings.UiDensity; got != "compact" {
		t.Fatalf("settings.UiDensity = %q, want compact", got)
	}
	if got := a.uiDensity.Peek(); got != "compact" {
		t.Fatalf("uiDensity signal = %q, want compact", got)
	}
	if !pollUntil(tt, func() bool { return loadSettings(p).UiDensity == "compact" }) {
		t.Fatalf("persisted uiDensity = %q, want compact", loadSettings(p).UiDensity)
	}
	if err := a.setUserPref("uiDensity", json.RawMessage(`"bogus"`)); err != nil {
		t.Fatal(err)
	}
	if got := a.settings.UiDensity; got != "" {
		t.Fatalf("unknown uiDensity normalized to %q, want \"\"", got)
	}
}

func TestUIDensityExternalReload(t *testing.T) {
	_ = recordLocaleSeam(t)
	a, tt, p := openSettingsApp(t)
	tt.Advance(50 * time.Millisecond)
	ext := a.settings
	ext.UiDensity = "compact"
	if err := saveSettingsFile(p, ext); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	a.applyWatchedSettings(loadSettings(p), sha256.Sum256(data))
	if got := a.settings.UiDensity; got != "compact" {
		t.Fatalf("after external reload UiDensity = %q, want compact", got)
	}
	if got := a.uiDensity.Peek(); got != "compact" {
		t.Fatalf("after external reload signal = %q, want compact", got)
	}
	if got := a.listRowHeight(26); got != 22 {
		t.Fatalf("after external reload tree row = %v, want 22", got)
	}
}

func TestUIDensityCompactTreeClick(t *testing.T) {
	_ = recordLocaleSeam(t)
	a, tt, _ := openSettingsApp(t)
	if got := a.listRowHeight(26); got != 26 {
		t.Fatalf("comfortable tree row = %v, want 26", got)
	}
	if err := a.setUserPref("uiDensity", json.RawMessage(`"compact"`)); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if got := a.listRowHeight(26); got != 22 {
		t.Fatalf("compact tree row = %v, want 22", got)
	}
	if err := tt.Click("src"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(50 * time.Millisecond)
	tt.Key(0, ui.KeyRight)
	tt.Advance(50 * time.Millisecond)
	if !tt.HasText("sub") {
		t.Fatalf("src did not expand in compact; texts=%q", tt.Texts())
	}
	if err := tt.Click("sub"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyRight)
	tt.Advance(50 * time.Millisecond)
	if err := tt.Click("deep.go"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if got := a.activeRel.Peek(); got != "src/sub/deep.go" {
		t.Fatalf("activeRel = %q, want src/sub/deep.go (compact click path broken)", got)
	}
}

func TestUIDensityPanelRowVisible(t *testing.T) {
	_ = recordLocaleSeam(t)
	_, tt, _ := openSettingsApp(t)
	tt.Key(ui.Cmd, ui.KeyComma)
	tt.Advance(200 * time.Millisecond)
	if err := tt.Click("Window category"); err != nil {
		t.Fatalf("Window category click: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(50 * time.Millisecond)
	if !tt.HasText("UI Density") || !tt.HasText("Row spacing in sidebars and lists.") {
		t.Fatalf("UI Density row missing from Window panel; texts=%q", tt.Texts())
	}
}
