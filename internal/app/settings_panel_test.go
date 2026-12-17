package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"vsgo/internal/transport"
)

// openPanelProjectApp opens a tree project with a temporary user
// settings file (and an optional folder settings body) and returns
// the app, tester, user settings path and project dir.
func openPanelProjectApp(t *testing.T, folderBody string) (*App, *ui.Tester, string, string) {
	t.Helper()
	return openPanelProjectAppUser(t, folderBody, nil)
}

// openPanelProjectAppUser is openPanelProjectApp with preset user
// settings written before New (direct setUserPref calls from a test
// goroutine would trip ui.Current in theme bindings).
func openPanelProjectAppUser(t *testing.T, folderBody string, user *Settings) (*App, *ui.Tester, string, string) {
	t.Helper()
	p := tempSettingsFile(t)
	if user != nil {
		if err := saveSettingsFile(p, *user); err != nil {
			t.Fatal(err)
		}
	}
	dir := writeTreeFixture(t)
	if folderBody != "" {
		writeFolderSettings(t, dir, folderBody)
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1200, 800)
	t.Cleanup(tt.Close)
	tt.Advance(200 * time.Millisecond)
	return a, tt, p, dir
}

func panelOpen(t *testing.T, tt *ui.Tester) {
	t.Helper()
	tt.Key(ui.Cmd, ui.KeyComma)
	tt.Advance(200 * time.Millisecond)
}

func panelClick(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatalf("click %q: %v; texts=%q", label, err, tt.Texts())
	}
	tt.Advance(120 * time.Millisecond)
}

// readFolderFileJSON parses the project's .vsgo/settings.json.
func readFolderFileJSON(t *testing.T, dir string) map[string]json.RawMessage {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, ".vsgo", "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("folder settings malformed: %v (%s)", err, data)
	}
	return m
}

// Folder scope: editing columnGuides writes the folder file through
// the project Transport; the user file is untouched for that key.
func TestSettingsPanelFolderScopeEditsColumnGuides(t *testing.T) {
	_, tt, p, dir := openPanelProjectApp(t, "")
	panelOpen(t, tt)
	panelClick(t, tt, "Folder")
	panelClick(t, tt, "Editor category")
	if !tt.HasText("Column Guides") {
		t.Fatalf("columnGuides row missing in folder scope; texts=%q", tt.Texts())
	}
	if err := tt.Focus("Column Guides value"); err != nil {
		t.Fatalf("focus columnGuides field: %v", err)
	}
	tt.Type("80, 100")
	tt.Key(0, ui.KeyEnter)
	tt.Advance(200 * time.Millisecond)

	m := readFolderFileJSON(t, dir)
	var guides []int
	if raw, ok := m["columnGuides"]; !ok {
		t.Fatalf("folder file lacks columnGuides: %v", m)
	} else if err := json.Unmarshal(raw, &guides); err != nil {
		t.Fatal(err)
	}
	if len(guides) != 2 || guides[0] != 80 || guides[1] != 100 {
		t.Fatalf("folder columnGuides = %v, want [80 100]", guides)
	}
	if got := loadSettings(p).ColumnGuides; len(got) != 0 {
		t.Fatalf("user columnGuides = %v, want untouched (empty)", got)
	}
}

// Folder scope shows only schema Folder=true keys: the Editor
// category loses Editor Font Size, the Window category (and Zoom)
// disappear from the rail entirely.
func TestSettingsPanelFolderScopeOnlyFolderKeys(t *testing.T) {
	_, tt, _, _ := openPanelProjectApp(t, "")
	panelOpen(t, tt)
	panelClick(t, tt, "Folder")
	panelClick(t, tt, "Editor category")
	for _, want := range []string{"Word Wrap", "Tab Size", "Column Guides"} {
		if !tt.HasText(want) {
			t.Fatalf("%q missing in folder scope; texts=%q", want, tt.Texts())
		}
	}
	for _, absent := range []string{"Editor Font Size", "editorFontSize", "Window category", "Window: Zoom"} {
		if tt.HasText(absent) {
			t.Fatalf("%q must not show in folder scope; texts=%q", absent, tt.Texts())
		}
	}
}

// Inherit removes the folder key (the row falls back to the user
// value) and the Inherit button disappears with it.
func TestSettingsPanelFolderInheritDeletesKey(t *testing.T) {
	_, tt, _, dir := openPanelProjectApp(t, `{"columnGuides":[80]}`)
	panelOpen(t, tt)
	panelClick(t, tt, "Folder")
	panelClick(t, tt, "Editor category")
	if !tt.HasText("Column Guides inherit") {
		t.Fatalf("Inherit button missing for folder-set key; texts=%q", tt.Texts())
	}
	panelClick(t, tt, "Column Guides inherit")
	m := readFolderFileJSON(t, dir)
	if _, ok := m["columnGuides"]; ok {
		t.Fatalf("columnGuides still in folder file after Inherit: %v", m)
	}
	if tt.HasText("Column Guides inherit") {
		t.Fatalf("Inherit button still shown after inheriting; texts=%q", tt.Texts())
	}
}

// Reset appears only for a modified user key, restores the default
// (null) and disappears again; an Undo toast is offered.
func TestSettingsPanelResetOnlyWhenModified(t *testing.T) {
	_, tt, p, _ := openPanelProjectApp(t, "")
	panelOpen(t, tt)
	panelClick(t, tt, "Editor category")
	if tt.HasText("Tab Size reset") {
		t.Fatalf("reset shown for unmodified Tab Size; texts=%q", tt.Texts())
	}
	panelClick(t, tt, "Tab Size increase")
	if !pollUntil(tt, func() bool { return loadSettings(p).EditorTabSize == 5 }) {
		t.Fatalf("tab size after increase = %d, want 5", loadSettings(p).EditorTabSize)
	}
	if !tt.HasText("Tab Size reset") {
		t.Fatalf("reset missing after modifying Tab Size; texts=%q", tt.Texts())
	}
	panelClick(t, tt, "Tab Size reset")
	if !pollUntil(tt, func() bool { return loadSettings(p).EditorTabSize == 0 }) {
		t.Fatalf("tab size after reset = %d, want 0 (default)", loadSettings(p).EditorTabSize)
	}
	if tt.HasText("Tab Size reset") {
		t.Fatalf("reset still shown after restoring default; texts=%q", tt.Texts())
	}
	if !tt.HasText("Reset Tab Size (editorTabSize)") {
		t.Fatalf("undo toast missing after reset; texts=%q", tt.Texts())
	}
}

// Reset sits to the left of the row control (not trailing after it)
// while the control column keeps its right edge aligned.
func TestSettingsPanelResetLeftOfControl(t *testing.T) {
	_, tt, _, _ := openPanelProjectAppUser(t, "", &Settings{EditorTabSize: 5})
	panelOpen(t, tt)
	panelClick(t, tt, "Editor category")
	reset, ok := tt.Find("Tab Size reset")
	if !ok {
		t.Fatalf("Tab Size reset missing; texts=%q", tt.Texts())
	}
	dec, ok := tt.Find("Tab Size decrease")
	if !ok {
		t.Fatalf("Tab Size decrease missing; texts=%q", tt.Texts())
	}
	inc, ok := tt.Find("Tab Size increase")
	if !ok {
		t.Fatalf("Tab Size increase missing; texts=%q", tt.Texts())
	}
	if reset.X+reset.W > dec.X {
		t.Fatalf("reset at x=%v..%v is not left of control x=%v..%v", reset.X, reset.X+reset.W, dec.X, inc.X+inc.W)
	}
	if mid := func(r ui.Rect) float32 { return r.Y + r.H/2 }; absf(mid(reset)-mid(dec)) > 1.5 {
		t.Fatalf("reset centerY=%v != control centerY=%v", mid(reset), mid(dec))
	}
}

// Search matches hint words (multi-word AND), the json key, and the
// category name; results group cross-category under headers.
func TestSettingsPanelSearchMatchesHintKeyCategory(t *testing.T) {
	_, tt, _, _ := openPanelProjectApp(t, "")

	search := func(q string) {
		t.Helper()
		// Close any open panel first so panelOpen reopens with a
		// reset query and the search field focused; the caller
		// asserts while the panel is still open.
		tt.Key(0, ui.KeyEscape)
		tt.Advance(80 * time.Millisecond)
		panelOpen(t, tt)
		tt.Type(q)
		tt.Advance(150 * time.Millisecond)
	}

	search("long lines") // hint words of editorSoftWrap, both must hit
	if !tt.HasText("Word Wrap") {
		t.Fatalf("hint search missed Word Wrap")
	}
	search("editorTabSize") // json key
	if !tt.HasText("Tab Size") {
		t.Fatalf("key search missed Tab Size")
	}
	search("window") // category name (UI Font Size matches only via category)
	if !tt.HasText("UI Font Size") || !tt.HasText("Window: Zoom") {
		t.Fatalf("category search missed window rows; texts=%q", tt.Texts())
	}
	search("font size") // multi-word AND across both font-size rows
	if !tt.HasText("Editor Font Size") || !tt.HasText("UI Font Size") {
		t.Fatalf("multi-word search missed font size rows; texts=%q", tt.Texts())
	}
	if tt.HasText("Tab Size") {
		t.Fatalf("multi-word search leaked Tab Size; texts=%q", tt.Texts())
	}
}

// The manual Zoom row steps through the zoom levels and resets to
// 100%; its title stays "Window: Zoom".
func TestSettingsPanelZoomStepper(t *testing.T) {
	_, tt, _, _ := openPanelProjectApp(t, "")
	panelOpen(t, tt)
	panelClick(t, tt, "Window category")
	if !tt.HasText("Window: Zoom") || !tt.HasText("100%") {
		t.Fatalf("zoom row missing at 100%%; texts=%q", tt.Texts())
	}
	panelClick(t, tt, "Window: Zoom increase")
	if !tt.HasText("110%") {
		t.Fatalf("zoom did not step to 110%%; texts=%q", tt.Texts())
	}
	panelClick(t, tt, "Window: Zoom reset")
	if !tt.HasText("100%") {
		t.Fatalf("zoom did not reset to 100%%; texts=%q", tt.Texts())
	}
}

// The fonts category carries the editorFontFamily select (the
// specialized text control with dropdown) and a separate fallback field.
func TestSettingsPanelFontFamilySelect(t *testing.T) {
	_, tt, _, _ := openPanelProjectApp(t, "")
	panelOpen(t, tt)
	panelClick(t, tt, "Fonts category")
	if !tt.HasText("Editor Font Family") {
		t.Fatalf("font family row missing; texts=%q", tt.Texts())
	}
	if !tt.HasText("System monospace") {
		t.Fatalf("font family default entry missing; texts=%q", tt.Texts())
	}
	if !tt.HasText("Editor Font Family fallback fonts") {
		t.Fatalf("font fallback field missing; texts=%q", tt.Texts())
	}
}

// Editor font stack edits: the primary family stays in the select and
// the fallback field commits the comma-separated tail without duplicating
// the primary family.
func TestSettingsPanelFontFamilyFallbackCommits(t *testing.T) {
	_, tt, p, _ := openPanelProjectAppUser(t, "", &Settings{EditorFontFamily: "Cascadia Mono"})
	panelOpen(t, tt)
	panelClick(t, tt, "Fonts category")
	if err := tt.Focus("Editor Font Family fallback fonts"); err != nil {
		t.Fatalf("focus fallback field: %v", err)
	}
	tt.Type("Consolas, monospace")
	tt.Key(0, ui.KeyEnter)
	if !pollUntil(tt, func() bool {
		return loadSettings(p).EditorFontFamily == "Cascadia Mono, Consolas, monospace"
	}) {
		t.Fatalf("stored font stack = %q, want fallback appended", loadSettings(p).EditorFontFamily)
	}
}

func TestFontStackSplitJoin(t *testing.T) {
	primary, fallback := splitFontStack("  Cascadia Mono ,  Consolas , monospace  ")
	if primary != "Cascadia Mono" || fallback != "Consolas, monospace" {
		t.Fatalf("splitFontStack = %q / %q", primary, fallback)
	}
	if got := joinFontStack(primary, " Consolas ,  monospace , "); got != "Cascadia Mono, Consolas, monospace" {
		t.Fatalf("joinFontStack = %q", got)
	}
	if got := joinFontStack("", "  "); got != "" {
		t.Fatalf("empty joinFontStack = %q", got)
	}
}

// Bypass consistency: with the folder overriding wrap=true, the
// shared writer flips the FOLDER value to false and leaves the
// user preference untouched; Alt+Z (view wiring) flips it back.
func TestToggleWordWrapSettingFolderOverrides(t *testing.T) {
	a, tt, p, dir := openPanelProjectApp(t, `{"editorSoftWrap":true}`)
	if !a.folderHas("editorSoftWrap") {
		t.Fatal("folder override not loaded")
	}
	a.toggleWordWrapSetting()
	m := readFolderFileJSON(t, dir)
	if got := string(m["editorSoftWrap"]); got != "false" {
		t.Fatalf("folder editorSoftWrap after toggle = %s, want false (%v)", got, m)
	}
	if got := loadSettings(p).EditorSoftWrap; got != nil {
		t.Fatalf("user editorSoftWrap = %v, want untouched (nil)", *got)
	}
	if a.effectiveSoftWrapOn() {
		t.Fatal("effective wrap still on after folder toggle")
	}

	tt.Key(ui.Alt, ui.KeyZ)
	tt.Advance(150 * time.Millisecond)
	m = readFolderFileJSON(t, dir)
	if got := string(m["editorSoftWrap"]); got != "true" {
		t.Fatalf("folder editorSoftWrap after Alt+Z = %s, want true", got)
	}
}

// Bypass consistency for theme: folder-overridden, cycling writes
// the next step from the EFFECTIVE mode into the folder file and
// leaves the user mode alone.
func TestCycleThemeSettingFolderOverrides(t *testing.T) {
	a, _, p, dir := openPanelProjectAppUser(t, `{"themeMode":"dark"}`, &Settings{ThemeMode: "system", SidebarWidth: 264})
	a.cycleThemeSetting()
	m := readFolderFileJSON(t, dir)
	if got := string(m["themeMode"]); got != `"light"` {
		t.Fatalf("folder themeMode after cycle = %s, want light (next from effective dark)", got)
	}
	if got := loadSettings(p).ThemeMode; got != "system" {
		t.Fatalf("user themeMode = %q, want untouched system", got)
	}
}

// Modified filter: empty state with nothing modified, then only the
// modified row, then all rows again after toggling off.
func TestSettingsPanelModifiedFilterShowsOnlyModified(t *testing.T) {
	_, tt, _, _ := openPanelProjectApp(t, "")
	panelOpen(t, tt)
	panelClick(t, tt, "Modified")
	if !tt.HasText("No modified settings") {
		t.Fatalf("modified empty state missing; texts=%q", tt.Texts())
	}
	panelClick(t, tt, "Editor category")
	if !tt.HasText("No modified settings") || tt.HasText("Tab Size") {
		t.Fatalf("editor rows leaked into empty modified filter; texts=%q", tt.Texts())
	}
	panelClick(t, tt, "Modified")
	if !tt.HasText("Word Wrap") {
		t.Fatalf("rows missing after Modified off; texts=%q", tt.Texts())
	}
	panelClick(t, tt, "Tab Size increase")
	panelClick(t, tt, "Modified")
	if !tt.HasText("Tab Size") || tt.HasText("Word Wrap") {
		t.Fatalf("modified filter did not isolate Tab Size; texts=%q", tt.Texts())
	}
	panelClick(t, tt, "Modified")
	if !tt.HasText("Word Wrap") || tt.HasText("No modified settings") {
		t.Fatalf("rows not restored after Modified off; texts=%q", tt.Texts())
	}
}

// Modified rows keep the title column aligned: the indicator trails
// the title, and the rail carries only the visible count.
func TestSettingsPanelModifiedMarkersKeepTitleAlignment(t *testing.T) {
	_, tt, _, _ := openPanelProjectApp(t, "")
	panelOpen(t, tt)
	panelClick(t, tt, "Editor category")
	plain, ok := tt.Find("Word Wrap")
	if !ok {
		t.Fatalf("Word Wrap title missing; texts=%q", tt.Texts())
	}
	panelClick(t, tt, "Tab Size increase")
	modified, ok := tt.Find("Tab Size")
	if !ok {
		t.Fatalf("Tab Size title missing after edit; texts=%q", tt.Texts())
	}
	if modified.X != plain.X {
		t.Fatalf("modified title X=%v != unmodified X=%v; dot must not shift titles", modified.X, plain.X)
	}
}

// Search with no hits shows the empty state; Clear Search returns to
// the current category.
func TestSettingsPanelSearchNoResultsClearSearch(t *testing.T) {
	a, tt, _, _ := openPanelProjectApp(t, "")
	panelOpen(t, tt)
	panelClick(t, tt, "Editor category")
	tt.Key(0, ui.KeySlash)
	tt.Advance(120 * time.Millisecond)
	if !a.settingsInputEl.Focused() {
		t.Fatal("slash did not focus settings search")
	}
	tt.Type("zzzznope")
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("No matching settings") {
		t.Fatalf("search empty state missing; texts=%q", tt.Texts())
	}
	panelClick(t, tt, "Clear Search")
	if tt.HasText("No matching settings") || !tt.HasText("Word Wrap") {
		t.Fatalf("Clear Search did not restore Editor rows; texts=%q", tt.Texts())
	}
}

// The header subtitle must not carry a static tooltip repeating its
// own text: hovering it past the tooltip delay shows no duplicate
// bubble (TooltipTruncated only fires when the line is actually cut,
// which it is not at this width).
func TestSettingsPanelHeaderSubtitleNoTooltipBubble(t *testing.T) {
	a, tt, _, _ := openPanelProjectApp(t, "")
	panelOpen(t, tt)
	panelClick(t, tt, "Editor category")
	sub := a.panelHeaderSubtitle()
	if sub == "" || !tt.HasExactText(sub) {
		t.Fatalf("header subtitle %q not shown; texts=%q", sub, tt.Texts())
	}
	count := 0
	for _, x := range tt.Texts() {
		if x == sub {
			count++
		}
	}
	if err := tt.Hover(sub); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	after := 0
	for _, x := range tt.Texts() {
		if x == sub {
			after++
		}
	}
	if count != 1 || after != 1 {
		t.Fatalf("subtitle tooltip bubble duplicated text: before=%d after=%d; texts=%q", count, after, tt.Texts())
	}
}

// Search with no hits echoes the query in the empty state; Clear
// Search restores the current category.
func TestSettingsPanelSearchEmptyStateEchoesQuery(t *testing.T) {
	a, tt, _, _ := openPanelProjectApp(t, "")
	panelOpen(t, tt)
	panelClick(t, tt, "Editor category")
	tt.Key(0, ui.KeySlash)
	tt.Advance(120 * time.Millisecond)
	if !a.settingsInputEl.Focused() {
		t.Fatal("slash did not focus settings search")
	}
	tt.Type("zzzznope")
	tt.Advance(150 * time.Millisecond)
	if !tt.HasExactText(`No matching settings: "zzzznope"`) {
		t.Fatalf("search empty state does not echo query; texts=%q", tt.Texts())
	}
	panelClick(t, tt, "Clear Search")
	if tt.HasText("zzzznope") || !tt.HasText("Word Wrap") {
		t.Fatalf("Clear Search did not restore Editor rows; texts=%q", tt.Texts())
	}
}

// Open settings.json: User scope reveals the user file, Folder scope
// opens the project's .vsgo/settings.json document.
func TestSettingsPanelOpenSettingsJSONUserScope(t *testing.T) {
	_, tt, p, _ := openPanelProjectApp(t, "")
	name, gotArgs := stubReveal(t)
	panelOpen(t, tt)
	panelClick(t, tt, "Open settings.json")
	wantName, wantArgs := revealCommandFor(runtime.GOOS, p)
	if *name != wantName || !reflect.DeepEqual(*gotArgs, wantArgs) {
		t.Fatalf("reveal = %q %v, want %q %v", *name, *gotArgs, wantName, wantArgs)
	}
}

func TestSettingsPanelOpenSettingsJSONFolderScope(t *testing.T) {
	a, tt, _, _ := openPanelProjectApp(t, "")
	panelOpen(t, tt)
	panelClick(t, tt, "Folder")
	panelClick(t, tt, "Open settings.json")
	deadline := time.Now().Add(5 * time.Second)
	for {
		settleStep(tt)
		if _, ok := a.bufs.Get(folderSettingsRel); ok && a.activeRel.Peek() == folderSettingsRel {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("folder settings never opened; tabs=%v", a.tabs.Peek())
		}
	}
}

func TestPanelOpenSettingsDisabledStates(t *testing.T) {
	a, _, _, _ := openPanelProjectApp(t, "")
	if a.panelOpenSettingsDisabled(panelScopeUser) {
		t.Fatal("user open disabled with a settings file path set")
	}
	a.activeBundle.trusted = false
	if !a.panelOpenSettingsDisabled(panelScopeFolder) {
		t.Fatal("folder open enabled for untrusted project")
	}
	a.activeBundle.trusted = true
	if a.panelOpenSettingsDisabled(panelScopeFolder) {
		t.Fatal("folder open disabled for trusted project")
	}
	b := New()
	closeAppOnCleanup(t, b)
	if !b.panelOpenSettingsDisabled(panelScopeFolder) {
		t.Fatal("folder open enabled without a project")
	}
}

func TestPanelRowModifiedManualRows(t *testing.T) {
	a, _, _, _ := openPanelProjectApp(t, "")
	var zoomRow, kbRow settingsRow
	for _, r := range a.allSettingsRows() {
		switch {
		case r.ManualZoom:
			zoomRow = r
		case r.ManualKeybindings:
			kbRow = r
		}
	}
	if a.panelRowModified(zoomRow, panelScopeUser) {
		t.Fatal("zoom at 0 sentinel reported modified")
	}
	a.settings.Zoom = 1.25
	if !a.panelRowModified(zoomRow, panelScopeUser) {
		t.Fatal("zoom 1.25 not reported modified")
	}
	a.settings.Zoom = 1
	if a.panelRowModified(zoomRow, panelScopeUser) {
		t.Fatal("zoom 1 reported modified")
	}
	if a.panelRowModified(kbRow, panelScopeUser) {
		t.Fatal("keybindings row modified with empty keybindings.json")
	}
	a.kbModel = keybindingModel{Rows: []keybindingRow{{}}}
	if !a.panelRowModified(kbRow, panelScopeUser) {
		t.Fatal("keybindings row not modified with a keybindings.json row")
	}
	if a.panelRowModified(kbRow, panelScopeFolder) {
		t.Fatal("keybindings row modified in folder scope")
	}
}

// The scope segmented control lives in the content header: Folder
// edits land in the folder file (user file untouched for that key),
// and switching back to User restores the user scope.
func TestSettingsPanelScopeSegmentedInHeaderWritesScope(t *testing.T) {
	a, tt, p, dir := openPanelProjectApp(t, "")
	panelOpen(t, tt)
	if !tt.HasText("User") || !tt.HasText("Folder") {
		t.Fatalf("scope segmented missing from header; texts=%q", tt.Texts())
	}
	panelClick(t, tt, "Folder")
	if got := a.panelState().scope.Peek(); got != 1 {
		t.Fatalf("scope after Folder click = %d, want 1 (folder)", got)
	}
	panelClick(t, tt, "Editor category")
	panelClick(t, tt, "Tab Size increase")
	m := readFolderFileJSON(t, dir)
	if got := string(m["editorTabSize"]); got != "5" {
		t.Fatalf("folder editorTabSize = %s, want 5", got)
	}
	if got := loadSettings(p).EditorTabSize; got != 0 {
		t.Fatalf("user editorTabSize = %d, want untouched 0", got)
	}
	panelClick(t, tt, "User")
	if got := a.panelState().scope.Peek(); got != 0 {
		t.Fatalf("scope after User click = %d, want 0 (user)", got)
	}
}

// Without a project the Folder segment is present but disabled:
// clicking it must not enter folder scope.
func TestSettingsPanelFolderScopeDisabledWithoutProject(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)
	panelOpen(t, tt)
	if !tt.HasText("Folder") {
		t.Fatalf("disabled Folder segment missing; texts=%q", tt.Texts())
	}
	_ = tt.Click("Folder")
	tt.Advance(150 * time.Millisecond)
	if got := a.panelState().scope.Peek(); got != 0 {
		t.Fatalf("scope entered folder without a project: %d", got)
	}
	if !a.panelFolderScopeDisabled() {
		t.Fatal("folder scope not reported disabled without a project")
	}
}

// Ctrl+F and / focus the full-width search field; the filtered
// count and the rail's per-category visible counts follow the query;
// the empty state offers Clear Search and restores the list.
func TestSettingsPanelSearchFocusCountsAndEmptyState(t *testing.T) {
	a, tt, _, _ := openPanelProjectApp(t, "")
	panelOpen(t, tt)
	if !a.settingsInputEl.Focused() {
		t.Fatal("search field not focused on open")
	}
	if !tt.HasText("Search settings (Ctrl+F or /)") {
		t.Fatalf("search placeholder missing; texts=%q", tt.Texts())
	}
	tt.Type("font size")
	tt.Advance(150 * time.Millisecond)
	if got := a.panelHeaderSubtitle(); got != "2 settings" {
		t.Fatalf("subtitle after search = %q, want %q", got, "2 settings")
	}
	if !tt.HasText("Editor Font Size") || !tt.HasText("UI Font Size") || tt.HasText("Tab Size") {
		t.Fatalf("search results wrong; texts=%q", tt.Texts())
	}
	counts := map[string]int{}
	for _, cat := range []string{settingsCategoryEditor, settingsCategoryWindow, settingsCategoryFonts} {
		counts[cat] = a.panelCategoryCount(cat, panelScopeUser)
	}
	if counts[settingsCategoryEditor] != 1 || counts[settingsCategoryWindow] != 1 || counts[settingsCategoryFonts] != 0 {
		t.Fatalf("rail visible counts = %v, want editor=1 window=1 fonts=0", counts)
	}
	// Defocus, then / refocuses; Ctrl+F refocuses too.
	if err := tt.Focus("Editor category"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Advance(120 * time.Millisecond)
	if !a.settingsInputEl.Focused() {
		t.Fatal("Ctrl+F did not focus settings search")
	}
	if err := tt.Focus("Editor category"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeySlash)
	tt.Advance(120 * time.Millisecond)
	if !a.settingsInputEl.Focused() {
		t.Fatal("/ did not focus settings search")
	}
	panelClick(t, tt, "Editor category")
	// Empty state with Clear Search, then restore.
	a.settingsQuery.Set("")
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Advance(120 * time.Millisecond)
	tt.Type("zzzznope")
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("No matching settings") || !tt.HasText("Clear Search") {
		t.Fatalf("empty search state missing Clear Search; texts=%q", tt.Texts())
	}
	panelClick(t, tt, "Clear Search")
	if tt.HasText("No matching settings") || !tt.HasText("Word Wrap") {
		t.Fatalf("Clear Search did not restore rows; texts=%q", tt.Texts())
	}
}

// Rail keyboard navigation: Down/Up move the category selection,
// Enter confirms it.
func TestSettingsPanelRailKeyboardNavigation(t *testing.T) {
	a, tt, _, _ := openPanelProjectApp(t, "")
	panelOpen(t, tt)
	if err := tt.Focus("Appearance category"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyDown)
	tt.Advance(150 * time.Millisecond)
	if got := a.panelState().cat.Peek(); got != settingsCategoryFonts {
		t.Fatalf("cat after Down = %q, want %q; texts=%q", got, settingsCategoryFonts, tt.Texts())
	}
	if !tt.HasText("Editor Font Family") {
		t.Fatalf("fonts rows missing after Down; texts=%q", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Advance(120 * time.Millisecond)
	if got := a.panelState().cat.Peek(); got != settingsCategoryFonts {
		t.Fatalf("cat after Enter = %q, want %q", got, settingsCategoryFonts)
	}
	tt.Key(0, ui.KeyUp)
	tt.Advance(150 * time.Millisecond)
	if got := a.panelState().cat.Peek(); got != settingsCategoryAppearance {
		t.Fatalf("cat after Up = %q, want %q; texts=%q", got, settingsCategoryAppearance, tt.Texts())
	}
}

// The App Icon enum shows friendly labels (default = the a3
// candidate), never the bare IDs, in trigger and popup.
func TestSettingsPanelAppIconFriendlyLabel(t *testing.T) {
	if got := settingsEnumLabel("appIcon", "a3"); got == "A3" || got == "a3" || got == "" {
		t.Fatalf("appIcon a3 label = %q, want a friendly name", got)
	}
	if got := settingsEnumLabel("appIcon", "b2"); got == "B2" || got == "b2" || got == "" {
		t.Fatalf("appIcon b2 label = %q, want a friendly name", got)
	}
	_, tt, _, _ := openPanelProjectApp(t, "")
	panelOpen(t, tt)
	tt.Type("app icon")
	tt.Advance(150 * time.Millisecond)
	if tt.HasExactText("A3") || tt.HasExactText("a3") {
		t.Fatalf("bare app icon ID shown; texts=%q", tt.Texts())
	}
	if !tt.HasText(settingsEnumLabel("appIcon", "a3")) {
		t.Fatalf("friendly default icon label missing; texts=%q", tt.Texts())
	}
	panelClick(t, tt, "App Icon select")
	if !tt.HasText("Navy Code") || tt.HasExactText("B2") || tt.HasExactText("b2") {
		t.Fatalf("icon popup labels wrong; texts=%q", tt.Texts())
	}
}
