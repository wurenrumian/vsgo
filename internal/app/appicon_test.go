package app

import (
	"bytes"
	"encoding/json"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// T-0031: the appIcon pref defaults to A3 through every load path
// (missing file, missing key, unknown ID), round-trips through the
// Prefs partition, and normalizes on the panel write path.
func TestAppIconDefaultAndRoundTrip(t *testing.T) {
	if got := defaultSettings().AppIcon; got != "a3" {
		t.Fatalf("defaultSettings AppIcon = %q, want a3", got)
	}
	for _, tc := range []struct{ name, json, want string }{
		{"missing key", `{}`, "a3"},
		{"explicit default", `{"appIcon":"a3"}`, "a3"},
		{"candidate", `{"appIcon":"b3"}`, "b3"},
		{"steel", `{"appIcon":"steel-blue-code"}`, "steel-blue-code"},
		{"unknown", `{"appIcon":"nope"}`, "a3"},
		{"empty", `{"appIcon":""}`, "a3"},
		{"path-like", `{"appIcon":"assets/icon-candidates/a1-cyan.png"}`, "a3"},
	} {
		p := filepath.Join(t.TempDir(), "settings.json")
		if err := os.WriteFile(p, []byte(tc.json), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := loadSettings(p).AppIcon; got != tc.want {
			t.Errorf("%s: load AppIcon = %q, want %q", tc.name, got, tc.want)
		}
	}
	// Missing file entirely.
	if got := loadSettings(filepath.Join(t.TempDir(), "absent.json")).AppIcon; got != "a3" {
		t.Errorf("absent file AppIcon = %q, want a3", got)
	}

	// Round-trip: lands in the Prefs file only, never state.json.
	p := filepath.Join(t.TempDir(), "settings.json")
	if err := saveSettingsFile(p, Settings{AppIcon: "a5"}); err != nil {
		t.Fatal(err)
	}
	if v, _ := readJSONKeys(t, p)["appIcon"]; v != "a5" {
		t.Errorf("settings.json appIcon = %v, want a5", v)
	}
	if _, ok := readJSONKeys(t, statePathFor(p))["appIcon"]; ok {
		t.Error("appIcon leaked into state.json")
	}
	if got := loadSettings(p).AppIcon; got != "a5" {
		t.Errorf("re-read AppIcon = %q, want a5", got)
	}

	// Panel write path: unknown IDs normalize to the default.
	a := &App{}
	if err := a.setUserPref("appIcon", jsonStringRaw("bogus")); err != nil {
		t.Fatal(err)
	}
	if a.settings.AppIcon != "a3" {
		t.Errorf("setUserPref bogus AppIcon = %q, want a3", a.settings.AppIcon)
	}
	if err := a.setUserPref("appIcon", json.RawMessage("null")); err != nil {
		t.Fatal(err)
	}
	if a.settings.AppIcon != "a3" || !a.isPrefDefault("appIcon") {
		t.Errorf("reset AppIcon = %q default=%v, want a3 true", a.settings.AppIcon, a.isPrefDefault("appIcon"))
	}
}

// T-0031: user-level only — schema Folder=false, folder files may
// not set it, and the folder scope of the panel hides the row.
func TestAppIconFolderScopeExcluded(t *testing.T) {
	f, ok := fieldOf("appIcon")
	if !ok {
		t.Fatal("appIcon missing from schema")
	}
	if f.Folder || isFolderKey("appIcon") {
		t.Errorf("appIcon folder = %v isFolderKey, want false/false", f.Folder)
	}
	if f.Kind != settingsKindEnum || f.Category != settingsCategoryAppearance {
		t.Errorf("appIcon schema = kind %q category %q, want enum/appearance", f.Kind, f.Category)
	}
	fp, err := parseFolderPrefs([]byte(`{"appIcon":"b1","themeMode":"dark"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !fp.hasTheme {
		t.Fatalf("folder prefs = %+v, want theme honored (control)", fp)
	}
	a := &App{}
	for _, r := range a.rowsForScope(panelScopeFolder) {
		if r.Key() == "appIcon" {
			t.Error("appIcon row visible in folder scope")
		}
	}
	found := false
	for _, r := range a.rowsForScope(panelScopeUser) {
		if r.Key() == "appIcon" {
			found = true
		}
	}
	if !found {
		t.Error("appIcon row missing in user scope")
	}
}

// T-0031: enum options == candidate set, every candidate's bytes
// are a decodable square PNG at framework-usable size, and the
// default candidate is byte-identical to the historical embed.
func TestAppIconCandidatesComplete(t *testing.T) {
	f, _ := fieldOf("appIcon")
	if !slices.Equal(f.Options, appIconIDs()) {
		t.Fatalf("schema options %v != candidate IDs %v", f.Options, appIconIDs())
	}
	if len(appIconCandidates) != 11 {
		t.Fatalf("candidates = %d, want 11 (a1-a5, b1-b5, steel-blue-code)", len(appIconCandidates))
	}
	seen := map[string]bool{}
	for _, c := range appIconCandidates {
		if seen[c.ID] {
			t.Errorf("duplicate candidate %q", c.ID)
		}
		seen[c.ID] = true
		b := appIconBytes(c.ID)
		if len(b) == 0 {
			t.Errorf("%s: empty bytes", c.ID)
			continue
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(b))
		if err != nil {
			t.Errorf("%s: undecodable PNG: %v", c.ID, err)
			continue
		}
		if cfg.Width != cfg.Height || cfg.Width < 256 {
			t.Errorf("%s: %dx%d, want square >=256", c.ID, cfg.Width, cfg.Height)
		}
		if decodedAppIcon(c.ID) == nil {
			t.Errorf("%s: framework decode failed", c.ID)
		}
	}
	if !bytes.Equal(appIconBytes("a3"), appIconPNG) {
		t.Error("a3 bytes differ from the historical appicon.png embed")
	}
	// Embedded files on disk: 10 candidates beside the package
	// (a3 rides appicon.png); a missing file would silently pass
	// the bytes check above only if ReadFile failed open — it
	// cannot, embed.FS is compile-time checked.
	entries, err := appIconFS.ReadDir("appicons")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 10 {
		t.Errorf("appicons/ embedded files = %d, want 10", len(entries))
	}
}

// T-0031 runtime path: View applies the persisted icon to the
// windows seam at startup, the settings panel row changes the
// pref + reapplies live (brand signal follows), the write
// persists, and a reconstructed App comes up on the new icon.
func TestAppIconPanelPersistsAndApplies(t *testing.T) {
	p := tempSettingsFile(t)
	if err := saveSettingsFile(p, Settings{AppIcon: "a3"}); err != nil {
		t.Fatal(err)
	}

	var applied [][]byte
	restore := applyAppIconToWindows
	applyAppIconToWindows = func(png []byte) { applied = append(applied, slices.Clone(png)) }
	t.Cleanup(func() { applyAppIconToWindows = restore })

	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)

	// Startup: View pushed the persisted default (a3 bytes).
	if len(applied) == 0 || !bytes.Equal(applied[0], appIconBytes("a3")) {
		t.Fatalf("startup apply = %d calls, first-a3=%v", len(applied), len(applied) > 0 && bytes.Equal(applied[0], appIconBytes("a3")))
	}
	if got := a.effectiveAppIcon(); got != "a3" {
		t.Fatalf("effective = %q, want a3", got)
	}
	before := a.appIconSource()
	if before == nil {
		t.Fatal("brand source nil at startup")
	}

	// Panel row exists under Appearance search.
	tt.Key(ui.Cmd, ui.KeyComma)
	tt.Advance(200 * time.Millisecond)
	tt.Type("app icon")
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("App Icon") {
		t.Fatalf("app icon row missing; texts=%q", tt.Texts())
	}
	if !tt.HasText("appIcon") {
		t.Fatalf("appIcon JSON key missing from row; texts=%q", tt.Texts())
	}

	// Select b2 through the panel enum control.
	if err := tt.Click("App Icon select"); err != nil {
		t.Fatalf("open icon select: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	if err := tt.Click("Navy Code"); err != nil {
		t.Fatalf("choose b2: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(150 * time.Millisecond)

	if got := a.settings.AppIcon; got != "b2" {
		t.Fatalf("after select AppIcon = %q, want b2", got)
	}
	last := applied[len(applied)-1]
	if !bytes.Equal(last, appIconBytes("b2")) {
		t.Fatal("last window apply is not b2 bytes")
	}
	if sig := a.appIconSignal().Peek(); sig != "b2" {
		t.Fatalf("brand signal = %q, want b2", sig)
	}
	if got := a.appIconSource(); got == nil || got == before {
		t.Fatal("brand source did not change with the icon")
	}
	if !pollUntil(tt, func() bool { return loadSettings(p).AppIcon == "b2" }) {
		t.Fatalf("persisted appIcon = %q, want b2", loadSettings(p).AppIcon)
	}

	// Reconstruct over the same file: brand + startup apply are b2.
	applied = nil
	a2 := New()
	closeAppOnCleanup(t, a2)
	tt2 := ui.NewTester(a2.View, 1200, 800)
	tt2.Advance(200 * time.Millisecond)
	if got := a2.effectiveAppIcon(); got != "b2" {
		t.Fatalf("reconstructed effective = %q, want b2", got)
	}
	if len(applied) == 0 || !bytes.Equal(applied[0], appIconBytes("b2")) {
		t.Fatal("reconstructed startup apply is not b2 bytes")
	}
}
