package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/transport"
)

// The nine batch-7 fields round-trip through the split files: Prefs
// keys land in settings.json only, never in state.json.
func TestSettingsNewFieldsRoundTripSplit(t *testing.T) {
	p := filepath.Join(t.TempDir(), "settings.json")
	want := Settings{
		SidebarWidth:       264,
		EditorFontFamily:   "Maple Mono",
		EditorFontWeight:   700,
		EditorLineHeight:   1.8,
		EditorFontFeatures: "calt=0, liga=0",
		ColumnGuides:       []int{80, 100},
		PreviewMermaid:     new(false),
		ConfirmBeforeQuit:  true,
		RestoreLastProject: new(false),
		ScmAllBranches:     true,
	}
	if err := saveSettingsFile(p, want); err != nil {
		t.Fatal(err)
	}
	got := loadSettings(p)
	if got.EditorFontFamily != "Maple Mono" || got.EditorFontWeight != 700 ||
		got.EditorLineHeight != 1.8 || got.EditorFontFeatures != "calt=0, liga=0" ||
		!slices.Equal(got.ColumnGuides, []int{80, 100}) ||
		got.PreviewMermaid == nil || *got.PreviewMermaid ||
		!got.ConfirmBeforeQuit ||
		got.RestoreLastProject == nil || *got.RestoreLastProject ||
		!got.ScmAllBranches {
		t.Errorf("round-trip lost new fields: %+v", got)
	}
	prefsData, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	stateData, err := os.ReadFile(statePathFor(p))
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"editorFontFamily", "editorFontWeight", "editorLineHeight",
		"editorFontFeatures", "columnGuides", "previewMermaid", "confirmBeforeQuit",
		"restoreLastProject", "scmAllBranches"} {
		if !contains(string(prefsData), `"`+k+`"`) {
			t.Errorf("settings.json missing %q: %s", k, prefsData)
		}
		if contains(string(stateData), `"`+k+`"`) {
			t.Errorf("state.json must not carry Prefs key %q: %s", k, stateData)
		}
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// Out-of-range weight/line-height collapse to the 0 sentinel;
// columnGuides are cleaned (drop <=0, sort, dedupe).
func TestSettingsNewFieldsNormalization(t *testing.T) {
	cases := []struct {
		name       string
		json       string
		wantWeight int
		wantLH     float32
		wantGuides []int
	}{
		{"weight too high", `{"editorFontWeight":1000}`, 0, 0, nil},
		{"weight negative", `{"editorFontWeight":-5}`, 0, 0, nil},
		{"weight ok", `{"editorFontWeight":600}`, 600, 0, nil},
		{"lh too high", `{"editorLineHeight":3.5}`, 0, 0, nil},
		{"lh too low", `{"editorLineHeight":0.5}`, 0, 0, nil},
		{"lh ok", `{"editorLineHeight":2.25}`, 0, 2.25, nil},
		{"guides cleaned", `{"columnGuides":[100,0,80,80,-5,100]}`, 0, 0, []int{80, 100}},
		{"guides empty", `{"columnGuides":[]}`, 0, 0, nil},
	}
	for _, tc := range cases {
		p := filepath.Join(t.TempDir(), "settings.json")
		if err := os.WriteFile(p, []byte(tc.json), 0o644); err != nil {
			t.Fatal(err)
		}
		got := loadSettings(p)
		if got.EditorFontWeight != tc.wantWeight || got.EditorLineHeight != tc.wantLH ||
			!slices.Equal(got.ColumnGuides, tc.wantGuides) {
			t.Errorf("%s: got weight=%d lh=%v guides=%v, want %d/%v/%v",
				tc.name, got.EditorFontWeight, got.EditorLineHeight, got.ColumnGuides,
				tc.wantWeight, tc.wantLH, tc.wantGuides)
		}
	}
}

func TestMonoFallback(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", ""},
		{"   ", ""},
		{"monospace", "monospace"},
		{"Monospace", "Monospace"},
		{`"monospace"`, `"monospace"`},
		{"'Maple Mono', monospace", "'Maple Mono', monospace"},
		{"Maple Mono", "Maple Mono, monospace"},
		{"  Maple Mono  ", "Maple Mono, monospace"},
		{"Maple Mono, Consolas", "Maple Mono, Consolas, monospace"},
		{"system-ui", "system-ui"},
		{"Fira Code, ui-monospace", "Fira Code, ui-monospace"},
		{"serif", "serif"},
	}
	for _, tc := range cases {
		if got := monoFallback(tc.in); got != tc.want {
			t.Errorf("monoFallback(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	// Stored value is never rewritten; only the effective view gains the tail.
	a := &App{settings: Settings{EditorFontFamily: "Maple Mono"}}
	if got := a.effectiveFontFamily(); got != "Maple Mono, monospace" {
		t.Errorf("effectiveFontFamily = %q, want tail added", got)
	}
	if a.settings.EditorFontFamily != "Maple Mono" {
		t.Errorf("stored family rewritten: %q", a.settings.EditorFontFamily)
	}
}

func TestParseFolderPrefsColumnGuides(t *testing.T) {
	fp, err := parseFolderPrefs([]byte(`{"columnGuides":[100,80,80,0]}`))
	if err != nil {
		t.Fatal(err)
	}
	if !fp.hasColumnGuides || !slices.Equal(fp.ColumnGuides, []int{80, 100}) {
		t.Errorf("folder guides = %+v, want has [80 100]", fp)
	}

	fp, err = parseFolderPrefs([]byte(`{"columnGuides":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	if !fp.hasColumnGuides || len(fp.ColumnGuides) != 0 {
		t.Errorf("folder [] guides = %+v, want has=true empty", fp)
	}
	// Effective: folder [] hides the user value.
	a := &App{settings: Settings{ColumnGuides: []int{80}}, folder: fp}
	if got := a.effectiveColumnGuides(); len(got) != 0 {
		t.Errorf("effectiveColumnGuides with folder [] = %v, want empty", got)
	}

	// Bad type drops only the guides field, theme survives.
	fp, err = parseFolderPrefs([]byte(`{"themeMode":"dark","columnGuides":"wide"}`))
	if err != nil {
		t.Fatal(err)
	}
	if fp.hasColumnGuides || !fp.hasTheme || fp.ThemeMode != "dark" {
		t.Errorf("bad guides poisoned parse: %+v, want theme kept, guides dropped", fp)
	}
}

func TestEffectiveTriStateHelpers(t *testing.T) {
	cases := []struct {
		name string
		s    Settings
	}{
		{"nil", Settings{}},
		{"true", Settings{PreviewMermaid: new(true), RestoreLastProject: new(true)}},
		{"false", Settings{PreviewMermaid: new(false), RestoreLastProject: new(false)}},
	}
	want := []bool{true, true, false}
	for i, tc := range cases {
		a := &App{settings: tc.s}
		if a.effectivePreviewMermaid() != want[i] {
			t.Errorf("%s: effectivePreviewMermaid = %v, want %v", tc.name, a.effectivePreviewMermaid(), want[i])
		}
		if a.restoreLastEnabled() != want[i] {
			t.Errorf("%s: restoreLastEnabled = %v, want %v", tc.name, a.restoreLastEnabled(), want[i])
		}
	}
}

// The five font/ruler prefs land on an open doc's State via
// applyEditorPrefs, and clearing the guides hides them again.
func TestApplyEditorPrefsFontFields(t *testing.T) {
	tempSettingsFile(t)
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
	d := a.openRel("src/top.go", nil, false)
	if d == nil || d.State == nil {
		t.Fatal("openRel returned no wired doc")
	}
	a.settings.EditorFontFamily = "Maple Mono"
	a.settings.EditorFontWeight = 700
	a.settings.EditorLineHeight = 1.8
	a.settings.EditorFontFeatures = "calt=0"
	a.settings.ColumnGuides = []int{80, 100}
	a.applyEditorPrefs()
	if d.State.Font.Family != "Maple Mono, monospace" || d.State.Font.Weight != 700 ||
		d.State.Font.Features != "calt=0" || d.State.LineHeight != 1.8 ||
		!slices.Equal(d.State.WrapGuides, []int{80, 100}) {
		t.Fatalf("state after apply: font=%+v lh=%v guides=%v",
			d.State.Font, d.State.LineHeight, d.State.WrapGuides)
	}
	a.settings.ColumnGuides = nil
	a.applyEditorPrefs()
	if len(d.State.WrapGuides) != 0 {
		t.Fatalf("cleared guides still shown: %v", d.State.WrapGuides)
	}
}

func TestApplyEditorFontToDiffState(t *testing.T) {
	a := &App{settings: Settings{
		EditorFontSize: 17, EditorFontFamily: "Maple Mono",
		EditorFontWeight: 600, EditorFontFeatures: "liga=0", EditorLineHeight: 1.6,
	}}
	ds := &editor.DiffState{}
	a.applyEditorFontToDiffState(ds)
	if ds.Font.Family != "Maple Mono, monospace" || ds.Font.Size != 17 ||
		ds.Font.Weight != 600 || ds.Font.Features != "liga=0" || ds.LineHeight != 1.6 {
		t.Fatalf("diff state font = %+v lh=%v", ds.Font, ds.LineHeight)
	}
}

func TestSetUserPrefAndDefaults(t *testing.T) {
	tempSettingsFile(t)
	a := New()
	closeAppOnCleanup(t, a)

	if !a.isPrefDefault("editorFontWeight") || !a.isPrefDefault("sidebarHidden") ||
		!a.isPrefDefault("previewMermaid") || a.isPrefDefault("bogusKey") {
		t.Fatal("fresh app: expected defaults (unknown key is not default)")
	}
	if got := string(a.prefJSONValue("editorFontWeight")); got != "null" {
		t.Fatalf("prefJSONValue unset = %s, want null", got)
	}

	if err := a.setUserPref("editorFontWeight", json.RawMessage(`700`)); err != nil {
		t.Fatal(err)
	}
	if a.settings.EditorFontWeight != 700 || a.isPrefDefault("editorFontWeight") ||
		string(a.prefJSONValue("editorFontWeight")) != "700" {
		t.Fatalf("after set 700: weight=%d default=%v json=%s",
			a.settings.EditorFontWeight, a.isPrefDefault("editorFontWeight"), a.prefJSONValue("editorFontWeight"))
	}
	// Out of range normalizes back to the 0 sentinel (= default).
	if err := a.setUserPref("editorFontWeight", json.RawMessage(`1000`)); err != nil {
		t.Fatal(err)
	}
	if a.settings.EditorFontWeight != 0 || !a.isPrefDefault("editorFontWeight") {
		t.Fatalf("weight 1000 not normalized: %d default=%v", a.settings.EditorFontWeight, a.isPrefDefault("editorFontWeight"))
	}
	// Decode failure errors without changing state; unknown keys error.
	if err := a.setUserPref("editorFontWeight", json.RawMessage(`"heavy"`)); err == nil {
		t.Fatal("string weight accepted, want error")
	}
	if a.settings.EditorFontWeight != 0 {
		t.Fatalf("failed decode changed state: %d", a.settings.EditorFontWeight)
	}
	if err := a.setUserPref("bogusKey", json.RawMessage(`1`)); err == nil {
		t.Fatal("unknown key accepted, want error")
	}
	// Guides are cleaned on set.
	if err := a.setUserPref("columnGuides", json.RawMessage(`[100,0,80,80]`)); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(a.settings.ColumnGuides, []int{80, 100}) {
		t.Fatalf("guides after set = %v, want [80 100]", a.settings.ColumnGuides)
	}
	// *bool: false is a real (non-default) value; null resets to nil.
	if err := a.setUserPref("previewMermaid", json.RawMessage(`false`)); err != nil {
		t.Fatal(err)
	}
	if a.settings.PreviewMermaid == nil || *a.settings.PreviewMermaid || a.isPrefDefault("previewMermaid") {
		t.Fatalf("previewMermaid false not recorded: %+v default=%v", a.settings.PreviewMermaid, a.isPrefDefault("previewMermaid"))
	}
	if err := a.setUserPref("previewMermaid", json.RawMessage(`null`)); err != nil {
		t.Fatal(err)
	}
	if a.settings.PreviewMermaid != nil || !a.isPrefDefault("previewMermaid") {
		t.Fatal("previewMermaid null did not reset to nil default")
	}
	// Side effects: themeMode and sidebarHidden hit their signals.
	if err := a.setUserPref("themeMode", json.RawMessage(`"dark"`)); err != nil {
		t.Fatal(err)
	}
	if a.themeMode.Peek() != "dark" {
		t.Fatalf("themeMode signal = %q, want dark", a.themeMode.Peek())
	}
	if err := a.setUserPref("sidebarHidden", json.RawMessage(`true`)); err != nil {
		t.Fatal(err)
	}
	if a.sidebarVisible.Peek() {
		t.Fatal("sidebarVisible still true after sidebarHidden=true")
	}
}

func TestFolderPrefWriteReadRoundTrip(t *testing.T) {
	tempSettingsFile(t)
	dir := writeTreeFixture(t)
	vsgoDir := filepath.Join(dir, ".vsgo")
	if err := os.MkdirAll(vsgoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vsgoDir, "settings.json"),
		[]byte(`{"custom":{"x":1},"editorTabSize":3}`), 0o644); err != nil {
		t.Fatal(err)
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)

	if err := a.setFolderPref("columnGuides", json.RawMessage(`[120,90]`)); err != nil {
		t.Fatal(err)
	}
	if !a.folderHas("columnGuides") || !slices.Equal(a.effectiveColumnGuides(), []int{90, 120}) {
		t.Fatalf("folder guides after set: has=%v eff=%v", a.folderHas("columnGuides"), a.effectiveColumnGuides())
	}
	data, err := os.ReadFile(filepath.Join(vsgoDir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	var custom map[string]int
	if err := json.Unmarshal(m["custom"], &custom); err != nil || custom["x"] != 1 {
		t.Fatalf("unknown key not preserved: %s (%v)", data, err)
	}
	if _, ok := m["columnGuides"]; !ok {
		t.Fatalf("columnGuides missing from folder file: %s", data)
	}

	if err := a.clearFolderPref("columnGuides"); err != nil {
		t.Fatal(err)
	}
	if a.folderHas("columnGuides") {
		t.Fatal("columnGuides still has after clear")
	}
	data, err = os.ReadFile(filepath.Join(vsgoDir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	m = nil
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	if _, ok := m["columnGuides"]; ok {
		t.Fatalf("columnGuides still in folder file after clear: %s", data)
	}
	custom = nil
	if err := json.Unmarshal(m["custom"], &custom); err != nil || custom["x"] != 1 {
		t.Fatalf("unknown key lost on clear: %s (%v)", data, err)
	}
}

// Without a project, folder pref writes error instead of touching disk.
func TestFolderPrefNoProjectErrors(t *testing.T) {
	tempSettingsFile(t)
	a := New()
	closeAppOnCleanup(t, a)
	if err := a.setFolderPref("columnGuides", json.RawMessage(`[80]`)); err == nil {
		t.Fatal("setFolderPref without project accepted, want error")
	}
	if err := a.clearFolderPref("columnGuides"); err == nil {
		t.Fatal("clearFolderPref without project accepted, want error")
	}
}

// restoreLastProject=false skips the startup restore (welcome page only).
func TestRestoreLastProjectDisabledSkipsRestore(t *testing.T) {
	p := tempSettingsFile(t)
	dir := writeTreeFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := saveSettingsFile(p, Settings{
		SidebarWidth:       300,
		Last:               &RecentProject{Kind: "local", Path: lt.RootAbs()},
		RestoreLastProject: new(false),
	}); err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1000, 700)
	tt.Advance(200 * time.Millisecond)
	if a.projectName.Peek() != "" || tt.HasText("src") {
		t.Fatalf("restoreLastProject=false still restored: project=%q texts=%q",
			a.projectName.Peek(), tt.Texts())
	}
}

// Schema rows for the new number fields carry the pinned ranges.
func TestSettingsNewSchemaRows(t *testing.T) {
	w, _ := fieldOf("editorFontWeight")
	if w.Category != settingsCategoryFonts || w.Kind != settingsKindNumber ||
		w.Min != 100 || w.Max != 900 || w.Step != 100 || w.Folder {
		t.Errorf("editorFontWeight row = %+v", w)
	}
	lh, _ := fieldOf("editorLineHeight")
	if lh.Category != settingsCategoryFonts || lh.Min != 1 || lh.Max != 3 || lh.Step != 0.05 || lh.Folder {
		t.Errorf("editorLineHeight row = %+v", lh)
	}
	cg, _ := fieldOf("columnGuides")
	if cg.Category != settingsCategoryEditor || cg.Kind != settingsKindList || !cg.Folder {
		t.Errorf("columnGuides row = %+v", cg)
	}
	for key, cat := range map[string]string{
		"scmAllBranches": settingsCategoryGit, "confirmBeforeQuit": settingsCategoryGeneral,
		"restoreLastProject": settingsCategoryGeneral, "previewMermaid": settingsCategoryEditor,
	} {
		f, _ := fieldOf(key)
		if f.Category != cat || f.Folder || settingsRowHint(key) == "" {
			t.Errorf("%s row = %+v, want category %s folder=false hint", key, f, cat)
		}
	}
}
