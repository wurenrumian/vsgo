package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/transport"
)

func keySet(keys []string) map[string]bool {
	set := make(map[string]bool, len(keys))
	for _, k := range keys {
		set[k] = true
	}
	return set
}

func readJSONKeys(t *testing.T, path string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("%s: %v (%s)", path, err, raw)
	}
	return doc
}

// The schema is the single source of truth for the Prefs group: it must
// cover exactly the thirty Prefs JSON keys of Settings — no missing,
// no unknown, no duplicates — and the folder whitelist must stay the
// nine Folder keys (themeMode, editorSoftWrap, editorTabSize,
// columnGuides, formatOnSave, organizeImportsOnSave, fixAllOnSave,
// editorStickyScroll, editorStickyScrollDepth).
func TestSettingsSchemaCoversPrefs(t *testing.T) {
	wantPrefs := []string{
		"themeMode", "editorSoftWrap", "editorTabSize",
		"editorFontSize", "uiFontSize", "uiFontFamily", "uiDensity", "sidebarHidden",
		"updatesAutoCheck", "updatesAutoDownload",
		"appIcon", "locale",
		"editorFontFamily", "editorFontWeight", "editorLineHeight",
		"editorFontFeatures", "columnGuides", "previewMermaid",
		"editorStickyScroll", "editorStickyScrollDepth", "editorMinimap",
		"formatOnSave", "organizeImportsOnSave", "fixAllOnSave",
		"confirmBeforeQuit", "restoreLastProject", "explorerAutoReveal", "scmAllBranches", "autoSave",
		"markdownPreviewMode",
		"searchOpenMode",
		"searchHistory",
	}
	structKeys := keySet(settingsJSONKeys())
	seen := map[string]bool{}
	for _, f := range settingsSchema {
		if seen[f.Key] {
			t.Errorf("schema key %q duplicated", f.Key)
		}
		seen[f.Key] = true
		if !structKeys[f.Key] {
			t.Errorf("schema key %q is not a Settings JSON key", f.Key)
		}
		switch f.Category {
		case settingsCategoryAppearance, settingsCategoryEditor, settingsCategoryWindow,
			settingsCategoryFonts, settingsCategoryGit, settingsCategoryGeneral:
		default:
			t.Errorf("schema key %q: unknown category %q", f.Key, f.Category)
		}
		if settingsRowHint(f.Key) == "" {
			t.Errorf("schema key %q: empty Hint", f.Key)
		}
	}
	if len(seen) != len(wantPrefs) {
		t.Fatalf("schema keys %v, want Prefs group %v", prefsKeys(), wantPrefs)
	}
	for _, k := range wantPrefs {
		if !seen[k] {
			t.Errorf("Prefs key %q missing from schema", k)
		}
	}

	wantFolder := map[string]bool{"themeMode": true, "editorSoftWrap": true, "editorTabSize": true, "columnGuides": true, "formatOnSave": true, "organizeImportsOnSave": true, "fixAllOnSave": true, "editorStickyScroll": true, "editorStickyScrollDepth": true}
	gotFolder := folderKeys()
	if len(gotFolder) != len(wantFolder) {
		t.Fatalf("folderKeys() = %v, want %v", gotFolder, wantFolder)
	}
	for _, k := range gotFolder {
		if !wantFolder[k] {
			t.Errorf("folderKeys() contains non-folder key %q", k)
		}
		if !isFolderKey(k) {
			t.Errorf("isFolderKey(%q) = false, want true", k)
		}
	}
	for _, k := range []string{
		"editorFontSize", "uiFontSize", "uiFontFamily", "uiDensity", "sidebarHidden", "appIcon",
		"editorFontFamily", "editorFontWeight", "editorLineHeight",
		"editorFontFeatures", "previewMermaid", "editorMinimap", "confirmBeforeQuit",
		"restoreLastProject", "explorerAutoReveal", "scmAllBranches", "autoSave",
		"updatesAutoCheck", "updatesAutoDownload",
		"markdownPreviewMode",
		"searchOpenMode",
		"searchHistory",
	} {
		if isFolderKey(k) {
			t.Errorf("isFolderKey(%q) = true, want false (window/user-level only)", k)
		}
	}

	theme, _ := fieldOf("themeMode")
	if len(theme.Options) != 3 || theme.Options[0] != "system" || theme.Options[1] != "dark" || theme.Options[2] != "light" {
		t.Errorf("themeMode options = %v, want [system dark light]", theme.Options)
	}
	for key, rng := range map[string][2]float64{
		"editorTabSize":           {0, 32},
		"editorFontSize":          {9, 24},
		"editorStickyScrollDepth": {1, 3},
		"uiFontSize":              {11, 16},
	} {
		f, ok := fieldOf(key)
		if !ok || f.Min != rng[0] || f.Max != rng[1] || f.Step != 1 {
			t.Errorf("%s schema = %+v, want number %v..%v step 1", key, f, rng[0], rng[1])
		}
	}

	wantState := map[string]bool{
		"sidebarWidth": true, "bottomPanelHeight": true, "zoom": true, "recent": true,
		"last": true, "sessions": true, "serverOverrides": true,
		"openProjects": true, "activeProject": true, "projectShortcuts": true,
		"trustedProjects": true, "windows": true,
		"lastRunVersion": true,
		"commandRecents": true,
	}
	gotState := stateSettingKeys()
	if len(gotState) != len(wantState) {
		t.Fatalf("stateSettingKeys() = %v, want %v", gotState, wantState)
	}
	for _, k := range gotState {
		if !wantState[k] {
			t.Errorf("stateSettingKeys() contains unexpected key %q", k)
		}
	}
}

// parseFolderPrefs honors exactly the schema Folder keys, with the
// historical presence and value-cleaning semantics.
func TestParseFolderPrefsUsesSchemaFolderKeys(t *testing.T) {
	fp, err := parseFolderPrefs([]byte(
		`{"themeMode":"dark","editorSoftWrap":true,"editorTabSize":3,` +
			`"editorFontSize":20,"uiFontSize":15,"sidebarHidden":true,"zoom":2}`))
	if err != nil {
		t.Fatal(err)
	}
	if !fp.HasTheme || fp.ThemeMode != "dark" || !fp.HasSoftWrap || !fp.SoftWrap || !fp.HasTabSize || fp.TabSize != 3 {
		t.Errorf("folder prefs = %+v, want dark/wrap/3", fp)
	}

	fp, err = parseFolderPrefs([]byte(`{"themeMode":"bogus","editorTabSize":99}`))
	if err != nil {
		t.Fatal(err)
	}
	if fp.HasTheme || fp.HasTabSize {
		t.Errorf("invalid folder values kept: %+v, want both dropped", fp)
	}
}

// Hand-written v3 split files load fully, and a save writes Prefs only
// to settings.json (plus schemaVersion) and State only to state.json.
func TestSettingsSplitRoundTrip(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(p, []byte(`{
		"schemaVersion": 3,
		"themeMode": "dark",
		"editorTabSize": 4,
		"editorFontSize": 18,
		"uiFontSize": 14,
		"sidebarHidden": true
	}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePathFor(p), []byte(`{
		"sidebarWidth": 300,
		"zoom": 1.5,
		"recent": [{"kind": "local", "path": "/tmp/proj"}],
		"last": {"kind": "local", "path": "/tmp/proj"},
		"sessions": {"local|/tmp/proj": {
			"openFiles": ["a.go"], "active": "a.go",
			"cursors": {"a.go": {"line": 2, "col": 3}},
			"scrolls": {"a.go": 7}
		}},
		"serverOverrides": {"gopls": "/usr/bin/gopls"},
		"openProjects": [{"kind": "local", "path": "/tmp/proj"}],
		"projectShortcuts": [{"kind": "local", "path": "/tmp/proj"}],
		"trustedProjects": {"local|/tmp/proj": true},
		"lastRunVersion": "1.1.0",
		"commandRecents": ["workbench.view.search"],
		"activeProject": "local|/tmp/proj"
	}`), 0o644); err != nil {
		t.Fatal(err)
	}

	got := loadSettings(p)
	if got.SchemaVersion != settingsSchemaVersion {
		t.Errorf("schemaVersion = %d, want %d", got.SchemaVersion, settingsSchemaVersion)
	}
	if got.ThemeMode != "dark" || got.EditorTabSize != 4 || got.EditorFontSize != 18 || got.UiFontSize != 14 || !got.SidebarHidden {
		t.Errorf("prefs lost: %+v", got)
	}
	if got.SidebarWidth != 300 || got.Zoom != 1.5 {
		t.Errorf("state window fields lost: width=%v zoom=%v", got.SidebarWidth, got.Zoom)
	}
	if len(got.Recent) != 1 || got.Last == nil || got.Last.Path != "/tmp/proj" {
		t.Errorf("recents lost: %+v", got)
	}
	ses := got.Sessions["local|/tmp/proj"]
	if ses.Active != "a.go" || ses.Cursors["a.go"] != (FileCursor{Line: 2, Col: 3}) || ses.Scrolls["a.go"] != 7 {
		t.Errorf("session lost: %+v", got.Sessions)
	}
	if got.ServerOverrides["gopls"] != "/usr/bin/gopls" {
		t.Errorf("serverOverrides lost: %+v", got.ServerOverrides)
	}
	if got.LastRunVersion != "1.1.0" {
		t.Errorf("lastRunVersion lost: %q", got.LastRunVersion)
	}
	if len(got.CommandRecents) != 1 || got.CommandRecents[0] != "workbench.view.search" {
		t.Errorf("commandRecents lost: %v", got.CommandRecents)
	}

	if err := saveSettingsFile(p, got); err != nil {
		t.Fatal(err)
	}
	prefsDoc := readJSONKeys(t, p)
	for k := range prefsDoc {
		if k != "schemaVersion" && !prefsKeySet()[k] {
			t.Errorf("settings.json key %q is not a Prefs key (keys %v)", k, prefsDoc)
		}
	}
	if v, _ := prefsDoc["schemaVersion"].(float64); int(v) != settingsSchemaVersion {
		t.Errorf("saved schemaVersion = %v, want %d", prefsDoc["schemaVersion"], settingsSchemaVersion)
	}
	stateDoc := readJSONKeys(t, statePathFor(p))
	for k := range stateDoc {
		if prefsKeySet()[k] || k == "schemaVersion" {
			t.Errorf("state.json key %q belongs in settings.json (keys %v)", k, stateDoc)
		}
	}
	for _, k := range stateSettingKeys() {
		if _, ok := stateDoc[k]; !ok {
			t.Errorf("state.json missing State key %q (keys %v)", k, stateDoc)
		}
	}
	again := loadSettings(p)
	if again.ThemeMode != "dark" || again.Zoom != 1.5 || again.Sessions["local|/tmp/proj"].Scrolls["a.go"] != 7 {
		t.Errorf("re-read lost fields: %+v", again)
	}
}

// A pre-v3 single file (State keys inside settings.json, no state.json
// beside it) loads intact; the first save separates the two files
// without losing anything.
func TestSettingsV2SingleFileMigration(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "settings.json")
	old := `{
		"schemaVersion": 2,
		"themeMode": "light",
		"editorTabSize": 8,
		"sidebarWidth": 288,
		"zoom": 1.25,
		"recent": [{"kind": "local", "path": "/tmp/old"}],
		"last": {"kind": "local", "path": "/tmp/old"},
		"sessions": {"local|/tmp/old": {
			"openFiles": ["b.go"], "active": "b.go",
			"cursors": {"b.go": {"line": 5, "col": 1}},
			"scrolls": {"b.go": 4}
		}},
		"serverOverrides": {"pyright": "/opt/pyright"}
	}`
	if err := os.WriteFile(p, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}

	got := loadSettings(p)
	if got.SchemaVersion != settingsSchemaVersion || got.ThemeMode != "light" || got.EditorTabSize != 8 {
		t.Fatalf("v2 prefs changed: %+v", got)
	}
	if got.SidebarWidth != 288 || got.Zoom != 1.25 || len(got.Recent) != 1 || got.Last == nil || got.Last.Path != "/tmp/old" {
		t.Fatalf("v2 state lost on load: %+v", got)
	}
	if ses := got.Sessions["local|/tmp/old"]; ses.Cursors["b.go"] != (FileCursor{Line: 5, Col: 1}) || ses.Scrolls["b.go"] != 4 {
		t.Fatalf("v2 session cursor/scroll lost: %+v", got.Sessions)
	}
	if got.ServerOverrides["pyright"] != "/opt/pyright" {
		t.Fatalf("v2 serverOverrides lost: %+v", got.ServerOverrides)
	}

	if err := saveSettingsFile(p, got); err != nil {
		t.Fatal(err)
	}
	prefsDoc := readJSONKeys(t, p)
	for _, k := range []string{"sidebarWidth", "zoom", "recent", "last", "sessions", "serverOverrides"} {
		if _, ok := prefsDoc[k]; ok {
			t.Errorf("settings.json still carries State key %q after migration save", k)
		}
	}
	stateDoc := readJSONKeys(t, statePathFor(p))
	for _, k := range []string{"sidebarWidth", "zoom", "recent", "last", "sessions", "serverOverrides"} {
		if _, ok := stateDoc[k]; !ok {
			t.Errorf("state.json missing State key %q after migration save (keys %v)", k, stateDoc)
		}
	}
	again := loadSettings(p)
	if again.ThemeMode != "light" || again.Zoom != 1.25 || again.Sessions["local|/tmp/old"].Cursors["b.go"].Line != 5 {
		t.Errorf("re-read after migration lost fields: %+v", again)
	}
}

// A snapshot records caret + first visible line per wired doc, and a
// fresh app restores both through the pending path.
func TestSessionCursorScrollSnapshotRestore(t *testing.T) {
	tempSettingsFile(t) // VSGO_SETTINGS -> temp file; never the real user settings
	dir := tempDirRetry(t)
	var b strings.Builder
	for i := range 200 {
		fmt.Fprintf(&b, "line %d content here\n", i)
	}
	if err := os.WriteFile(filepath.Join(dir, "big.go"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}

	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1000, 700)
	tt.Advance(200 * time.Millisecond)
	d := a.openRel("big.go", nil, false)
	if d == nil || d.State == nil {
		t.Fatalf("big.go did not open with an editor State: %+v", d)
	}
	tt.Advance(100 * time.Millisecond)
	d.State.GoTo(editor.Pos{Line: 120, Col: 5})
	d.State.ScrollTo(100)
	tt.Advance(50 * time.Millisecond)
	a.saveSessionSoon()

	ses, ok := a.settings.Sessions[a.projectKey]
	if !ok {
		t.Fatalf("no session snapshot under %q", a.projectKey)
	}
	if got := ses.Cursors["big.go"]; got != (FileCursor{Line: 120, Col: 5}) {
		t.Fatalf("snapshot cursor = %+v, want {120 5}", got)
	}
	if got := ses.Scrolls["big.go"]; got != 100 {
		t.Fatalf("snapshot scroll = %d, want 100", got)
	}
	a.saveSettings() // flush synchronously; saveSessionSoon's timer is debounced

	a2 := New()
	closeAppOnCleanup(t, a2)
	tt2 := ui.NewTester(a2.View, 1000, 700)
	tt2.Advance(300 * time.Millisecond)
	d2 := a2.activeDoc()
	if d2 == nil || d2.Rel != "big.go" {
		t.Fatalf("restored active doc = %+v, want big.go", d2)
	}
	if pos := d2.State.CursorPos(); pos.Line != 120 || pos.Col != 5 {
		t.Errorf("restored cursor = %v, want line 120 col 5", pos)
	}
	if first, _ := d2.State.VisibleLines(); first != 100 {
		t.Errorf("restored first visible line = %d, want 100", first)
	}
	if _, ok := a2.pendingGoto["big.go"]; ok {
		t.Error("pendingGoto for big.go not consumed on mount")
	}

}
