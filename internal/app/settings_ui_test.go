package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/transport"
)

// writeFolderSettings writes dir/.vsgo/settings.json with content.
func writeFolderSettings(t *testing.T, dir, content string) {
	t.Helper()
	p := filepath.Join(dir, ".vsgo", "settings.json")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// recordingTransport proves the folder settings read goes through the
// project's Transport (the remote-safe path) rather than os.ReadFile.
type recordingTransport struct {
	*transport.Local
	reads []string
}

func (r *recordingTransport) Read(ctx context.Context, rel string) ([]byte, error) {
	r.reads = append(r.reads, rel)
	return r.Local.Read(ctx, rel)
}

func (r *recordingTransport) readCount(rel string) int {
	n := 0
	for _, got := range r.reads {
		if got == rel {
			n++
		}
	}
	return n
}

// T-0018 schemaVersion: a hand-written v1 file (no schemaVersion) loads
// with the same field semantics, saves as the current version, and
// re-reads unchanged.
func TestSettingsSchemaVersionRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), "settings.json")
	old := `{
		"themeMode": "dark",
		"zoom": 1.25
	}`
	if err := os.WriteFile(p, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	got := loadSettings(p)
	if got.SchemaVersion != settingsSchemaVersion {
		t.Errorf("in-memory schemaVersion = %d, want %d", got.SchemaVersion, settingsSchemaVersion)
	}
	if got.ThemeMode != "dark" || got.Zoom != 1.25 {
		t.Fatalf("v1 fields changed: theme=%q zoom=%v", got.ThemeMode, got.Zoom)
	}
	if err := saveSettingsFile(p, got); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if v, _ := doc["schemaVersion"].(float64); int(v) != settingsSchemaVersion {
		t.Fatalf("saved schemaVersion = %v, want %d (file %s)", doc["schemaVersion"], settingsSchemaVersion, raw)
	}
	again := loadSettings(p)
	if again.ThemeMode != "dark" || again.Zoom != 1.25 || again.SchemaVersion != settingsSchemaVersion {
		t.Fatalf("re-read = %+v, want theme dark zoom 1.25 schema %d", again, settingsSchemaVersion)
	}
}

// A file from a newer build is loaded tolerantly: known fields survive
// normalization, unknown fields are dropped, and saving stamps CURRENT.
func TestSettingsNewerSchemaTolerated(t *testing.T) {
	p := filepath.Join(t.TempDir(), "settings.json")
	future := `{"schemaVersion": 99, "themeMode": "light", "futureKnob": true}`
	if err := os.WriteFile(p, []byte(future), 0o644); err != nil {
		t.Fatal(err)
	}
	got := loadSettings(p)
	if got.ThemeMode != "light" {
		t.Errorf("themeMode = %q, want light from a newer file", got.ThemeMode)
	}
	if got.SchemaVersion != settingsSchemaVersion {
		t.Errorf("schemaVersion in memory = %d, want %d", got.SchemaVersion, settingsSchemaVersion)
	}
}

// A folder's .vsgo/settings.json overrides the subset through the
// project Transport; the editor preferences reach newly opened docs.
func TestFolderSettingsOverrideLocal(t *testing.T) {
	p := tempSettingsFile(t)
	if err := saveSettingsFile(p, Settings{ThemeMode: "light", EditorTabSize: 6}); err != nil {
		t.Fatal(err)
	}
	dir := writeTreeFixture(t)
	writeFolderSettings(t, dir, `{"themeMode":"dark","editorSoftWrap":true,"editorTabSize":3}`)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	rec := &recordingTransport{Local: lt}

	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(rec)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)

	if got := a.effectiveThemeMode(); got != "dark" {
		t.Fatalf("effective theme = %q, want dark from folder", got)
	}
	if !a.folder.hasSoftWrap || !a.folder.hasTabSize {
		t.Fatalf("folder presence = %+v, want softWrap and tabSize set", a.folder)
	}
	if rec.readCount(folderSettingsRel) == 0 {
		t.Fatalf("folder settings not read through Transport; reads = %v", rec.reads)
	}
	doc := a.openRel("src/top.go", nil, false)
	if doc == nil {
		t.Fatal("openRel returned nil")
	}
	if !doc.State.SoftWrap || doc.State.TabSize != 3 {
		t.Fatalf("doc prefs = wrap %v tab %d, want true/3 from folder", doc.State.SoftWrap, doc.State.TabSize)
	}

	// Switching to a project without folder settings restores the user
	// values.
	dir2 := writeTreeFixture(t)
	lt2, err := transport.NewLocal(dir2)
	if err != nil {
		t.Fatal(err)
	}
	a.openProject(lt2)
	if got := a.effectiveThemeMode(); got != "light" {
		t.Fatalf("effective theme after switch = %q, want user light", got)
	}
	if a.folder.hasTheme || a.folder.hasSoftWrap || a.folder.hasTabSize {
		t.Fatalf("folder prefs leaked across projects: %+v", a.folder)
	}
	if got := a.effectiveTabSize(); got != 6 {
		t.Fatalf("user tab size after switch = %d, want 6", got)
	}
}

// Presence: the folder only set the theme, so the user's TabSize and
// wrap choice stay in force (not reset to defaults).
func TestFolderSettingsPresenceKeepsUserValues(t *testing.T) {
	wrap := true
	p := tempSettingsFile(t)
	if err := saveSettingsFile(p, Settings{
		ThemeMode:      "light",
		EditorSoftWrap: &wrap,
		EditorTabSize:  6,
	}); err != nil {
		t.Fatal(err)
	}
	dir := writeTreeFixture(t)
	writeFolderSettings(t, dir, `{"themeMode":"dark"}`)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)

	if got := a.effectiveThemeMode(); got != "dark" {
		t.Fatalf("theme = %q, want folder dark", got)
	}
	if a.folder.hasSoftWrap || a.folder.hasTabSize {
		t.Fatalf("presence = %+v, want only theme present", a.folder)
	}
	if got := a.effectiveTabSize(); got != 6 {
		t.Fatalf("tab size = %d, want user 6", got)
	}
	if !a.effectiveSoftWrapOn() {
		t.Error("word wrap = off, want user true")
	}
}

// A malformed folder file is ignored: project opens on user values.
func TestFolderSettingsMalformedIgnored(t *testing.T) {
	// User theme light is the default; a broken folder file must not
	// leave a half-applied override.
	p := tempSettingsFile(t)
	if err := saveSettingsFile(p, Settings{ThemeMode: "light"}); err != nil {
		t.Fatal(err)
	}
	dir := writeTreeFixture(t)
	writeFolderSettings(t, dir, `{not json`)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(150 * time.Millisecond)
	if got := a.effectiveThemeMode(); got != "light" {
		t.Fatalf("theme = %q, want user light", got)
	}
	if a.folder.hasTheme {
		t.Fatalf("malformed folder file applied: %+v", a.folder)
	}
}

// openSettingsApp opens a tree project with a temporary user settings
// file and returns the app, tester and settings path.
func openSettingsApp(t *testing.T) (*App, *ui.Tester, string) {
	t.Helper()
	p := tempSettingsFile(t)
	dir := writeTreeFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)
	return a, tt, p
}

// Ctrl+, opens the panel; the category rail switches lists; the
// search box filters across categories; Esc closes.
func TestSettingsPanelShortcutSearchEsc(t *testing.T) {
	a, tt, _ := openSettingsApp(t)

	tt.Key(ui.Cmd, ui.KeyComma)
	tt.Advance(200 * time.Millisecond)
	if !a.settingsOpen.Peek() {
		t.Fatal("Ctrl+, did not open the settings panel")
	}
	// The rail lists the schema categories; the panel opens on the
	// first one (Appearance: Theme).
	for _, want := range []string{"Settings", "Appearance category", "Editor category", "Window category", "Theme", "Color theme."} {
		if !tt.HasText(want) {
			t.Fatalf("%q missing from panel; texts=%q", want, tt.Texts())
		}
	}
	if tt.HasText("User scope:") {
		t.Fatalf("redundant User scope footer text still rendered; texts=%q", tt.Texts())
	}
	if err := tt.Click("Editor category"); err != nil {
		t.Fatalf("click Editor category: %v", err)
	}
	tt.Advance(100 * time.Millisecond)
	for _, want := range []string{"Word Wrap", "Tab Size"} {
		if !tt.HasText(want) {
			t.Fatalf("%q missing from Editor category; texts=%q", want, tt.Texts())
		}
	}
	if err := tt.Click("Window category"); err != nil {
		t.Fatalf("click Window category: %v", err)
	}
	tt.Advance(100 * time.Millisecond)
	if !tt.HasText("Window: Zoom") {
		t.Fatalf("zoom row missing from Window category; texts=%q", tt.Texts())
	}
	// Reopen so the search field holds focus again (clicking the
	// rail moved it), then filter across categories.
	tt.Key(0, ui.KeyEscape)
	tt.Advance(100 * time.Millisecond)
	tt.Key(ui.Cmd, ui.KeyComma)
	tt.Advance(150 * time.Millisecond)

	tt.Type("zoom")
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("Window: Zoom") {
		t.Fatalf("zoom row filtered out; texts=%q", tt.Texts())
	}
	if tt.HasText("Word Wrap") {
		t.Fatalf("non-matching row still shown; texts=%q", tt.Texts())
	}

	tt.Key(0, ui.KeyEscape)
	tt.Advance(150 * time.Millisecond)
	if a.settingsOpen.Peek() {
		t.Fatal("Esc did not close the settings panel")
	}
}

// Editing theme and word wrap in the panel applies immediately and
// persists through VSGO_SETTINGS (the temp file, never the real config).
func TestSettingsPanelEditsPersist(t *testing.T) {
	skipIfShort(t)
	a, tt, p := openSettingsApp(t)
	doc := a.openRel("src/top.go", nil, false)
	if doc == nil {
		t.Fatal("openRel returned nil")
	}

	tt.Key(ui.Cmd, ui.KeyComma)
	tt.Advance(200 * time.Millisecond)
	if err := tt.Click("Dark"); err != nil {
		t.Fatalf("click theme Dark option: %v", err)
	}
	tt.Advance(100 * time.Millisecond)
	if !pollUntil(tt, func() bool { return loadSettings(p).ThemeMode == "dark" }) {
		t.Fatalf("persisted themeMode = %q, want dark", loadSettings(p).ThemeMode)
	}
	if err := tt.Click("Follow System"); err != nil {
		t.Fatalf("click theme Follow System option: %v", err)
	}
	tt.Advance(100 * time.Millisecond)
	if !pollUntil(tt, func() bool { return loadSettings(p).ThemeMode == "system" }) {
		t.Fatalf("persisted themeMode = %q, want system", loadSettings(p).ThemeMode)
	}

	if err := tt.Click("Editor category"); err != nil {
		t.Fatalf("click Editor category: %v", err)
	}
	tt.Advance(100 * time.Millisecond)
	if err := tt.Click("Word Wrap toggle"); err != nil {
		t.Fatalf("click word wrap switch: %v", err)
	}
	if !pollUntil(tt, func() bool {
		got := loadSettings(p)
		return got.EditorSoftWrap != nil && *got.EditorSoftWrap
	}) {
		got := loadSettings(p).EditorSoftWrap
		t.Fatalf("persisted editorSoftWrap = %v, want true", got)
	}
	if !doc.State.SoftWrap {
		t.Error("open doc did not pick up the panel's word wrap")
	}
}

// A folder-overridden row is labelled "folder" and its control is
// disabled: clicking it does not write the user's settings file.
func TestSettingsPanelFolderRowDisabled(t *testing.T) {
	p := tempSettingsFile(t)
	if err := saveSettingsFile(p, Settings{ThemeMode: "light", SidebarWidth: 264}); err != nil {
		t.Fatal(err)
	}
	dir := writeTreeFixture(t)
	writeFolderSettings(t, dir, `{"themeMode":"dark"}`)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)

	tt.Key(ui.Cmd, ui.KeyComma)
	tt.Advance(200 * time.Millisecond)
	if !tt.HasText("folder") {
		t.Fatalf("folder source badge missing; texts=%q", tt.Texts())
	}
	if !tt.HasText("Dark") {
		t.Fatalf("effective theme control missing; texts=%q", tt.Texts())
	}
	if err := tt.Click("Dark"); err != nil {
		t.Fatalf("click disabled theme control: %v", err)
	}
	tt.Advance(100 * time.Millisecond)
	settle(t, tt) // a wrongly scheduled debounced save is bg-counted; settle cannot return while it is pending
	if got := loadSettings(p).ThemeMode; got != "light" {
		t.Fatalf("disabled folder row wrote user themeMode = %q, want light", got)
	}
}

// The sidebar row folds and restores the sidebar, persisting the
// window-level preference.
func TestSettingsPanelSidebarToggle(t *testing.T) {
	a, tt, p := openSettingsApp(t)
	tt.Key(ui.Cmd, ui.KeyComma)
	tt.Advance(200 * time.Millisecond)

	if err := tt.Click("Window category"); err != nil {
		t.Fatalf("click Window category: %v", err)
	}
	tt.Advance(100 * time.Millisecond)
	if err := tt.Click("Sidebar toggle"); err != nil {
		t.Fatalf("click sidebar switch: %v", err)
	}
	if !pollUntil(tt, func() bool { return loadSettings(p).SidebarHidden }) {
		t.Fatal("sidebarHidden not persisted")
	}
	if a.sidebarVisible.Peek() {
		t.Fatal("sidebar still visible after toggle")
	}
	if err := tt.Click("Sidebar toggle"); err != nil {
		t.Fatalf("click sidebar switch again: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	if !a.sidebarVisible.Peek() {
		t.Fatal("sidebar not restored")
	}
}

// Opening the panel notices an externally modified user settings file
// (mtime recorded at load/save) and reloads it: the fsnotify MVP.
func TestSettingsPanelReloadsExternalChange(t *testing.T) {
	a, tt, p := openSettingsApp(t)

	tt.Key(ui.Cmd, ui.KeyComma)
	tt.Advance(150 * time.Millisecond)
	tt.Key(0, ui.KeyEscape)
	tt.Advance(150 * time.Millisecond)

	if err := saveSettingsFile(p, Settings{ThemeMode: "dark", SidebarWidth: 264}); err != nil {
		t.Fatal(err)
	}

	tt.Key(ui.Cmd, ui.KeyComma)
	tt.Advance(300 * time.Millisecond)
	if got := a.themeMode.Peek(); got != "dark" {
		t.Fatalf("themeMode = %q after external edit, want dark", got)
	}
	if got := a.settings.ThemeMode; got != "dark" {
		t.Fatalf("settings.ThemeMode = %q after external edit, want dark", got)
	}
}
