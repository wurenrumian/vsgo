package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/transport"
)

func mustParseModel(t *testing.T, a *App, content string) keybindingModel {
	t.Helper()
	m, err := parseKeybindingModel([]byte(content), a.validCommandIDs())
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestParseKeybindingChord(t *testing.T) {
	tests := []struct {
		key   string
		want  []chordPart
		isBad bool
	}{
		{"ctrl+shift+p", []chordPart{{ui.Ctrl | ui.Shift, ui.KeyP}}, false},
		{"ctrl+k ctrl+s", []chordPart{{ui.Ctrl, ui.KeyK}, {ui.Ctrl, ui.KeyS}}, false},
		{"ctrl+k  ctrl+s", []chordPart{{ui.Ctrl, ui.KeyK}, {ui.Ctrl, ui.KeyS}}, false},
		{"f12", []chordPart{{0, ui.KeyF12}}, false},
		{"ctrl+k ctrl+s ctrl+x", nil, true},
		{"ctrl+banana", nil, true},
		{"ctrl+k banana", nil, true},
		{"", nil, true},
	}
	for _, tc := range tests {
		got, ok := parseKeybindingChord(tc.key)
		if tc.isBad {
			if ok {
				t.Errorf("parseKeybindingChord(%q) ok, want fail", tc.key)
			}
			continue
		}
		if !ok || len(got) != len(tc.want) {
			t.Fatalf("parseKeybindingChord(%q) = %v,%v want %v", tc.key, got, ok, tc.want)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("parseKeybindingChord(%q)[%d] = %+v want %+v", tc.key, i, got[i], tc.want[i])
			}
		}
	}
}

func TestKeybindingModelClassification(t *testing.T) {
	a := New()
	content := `[
		{"key": "ctrl+shift+p", "command": "workbench.action.showCommands"},
		{"key": "ctrl+k ctrl+s", "command": "workbench.action.quickOpen"},
		{"key": "ctrl+alt+t", "command": "editor.toggleComment"},
		{"key": "ctrl+k ctrl+l", "command": "editor.action.toggleFold"},
		{"key": "f9", "command": "-editor.find"},
		{"key": "ctrl+shift+e", "command": "-workbench.view.explorer"},
		{"key": "ctrl+alt+f", "command": "workbench.action.findInFiles", "when": "editorTextFocus"},
		{"key": "f6", "command": "workbench.view.explorer", "args": {"x": 1}},
		{"key": "ctrl+9", "command": "no.such.command"},
		{"key": "ctrl+8", "command": "editor.bogus"},
		{"key": "ctrl+k ctrl+s ctrl+x", "command": "workbench.view.search"},
		{"key": "ctrl+banana", "command": "workbench.view.explorer"},
		{"key": "f10", "command": "editor.action.rename"}
	]`
	m := mustParseModel(t, a, content)
	want := []kbRowClass{
		kbClassAppSingle, kbClassAppTwo, kbClassEditor, kbClassEditor,
		kbClassEditor, kbClassAppSingle, kbClassUnrecognized,
		kbClassUnrecognized, kbClassUnrecognized, kbClassUnrecognized,
		kbClassUnrecognized, kbClassUnrecognized, kbClassAppSingle,
	}
	if len(m.Rows) != len(want) {
		t.Fatalf("rows = %d want %d", len(m.Rows), len(want))
	}
	for i, w := range want {
		if m.Rows[i].Class != w {
			t.Errorf("row %d class = %d want %d (%s)", i, m.Rows[i].Class, w, m.Rows[i].Entry.Command)
		}
		if m.Rows[i].Index != i {
			t.Errorf("row %d Index = %d", i, m.Rows[i].Index)
		}
	}
	if m.AppSingleCount != 3 || m.AppTwoCount != 1 || m.EditorCount != 3 || m.UnrecognizedCount != 6 {
		t.Errorf("counts = %+v want single3 two1 editor3 unrec6", m)
	}
	// Editor rows carry the framework command; the registry's
	// editor.action.rename stays an app row (pre-B2 dispatch).
	if m.Rows[2].EditorCommand != editor.ToggleComment || m.Rows[2].EditorName != "toggleComment" {
		t.Errorf("row2 editor = %v/%q want toggleComment", m.Rows[2].EditorCommand, m.Rows[2].EditorName)
	}
	if !m.Rows[4].Remove || m.Rows[4].EditorCommand != editor.Find {
		t.Errorf("row4 = remove=%v cmd=%v want remove find", m.Rows[4].Remove, m.Rows[4].EditorCommand)
	}
	if m.Rows[12].CommandID != "editor.action.rename" {
		t.Errorf("row12 CommandID = %q want registry rename", m.Rows[12].CommandID)
	}
	// Raw bytes preserved per row.
	if !strings.Contains(string(m.Rows[0].Raw), `"workbench.action.showCommands"`) {
		t.Errorf("row0 Raw = %q", m.Rows[0].Raw)
	}
}

func findEditorBinding(list []editor.Binding, mods ui.Modifiers, key ui.Key, thenMods ui.Modifiers, thenKey ui.Key, cmd editor.Command) bool {
	for _, b := range list {
		if b.Mods == mods && b.Key == key && b.ThenMods == thenMods && b.ThenKey == thenKey && b.Command == cmd {
			return true
		}
	}
	return false
}

func defaultBindingFor(cmd editor.Command) (editor.Binding, bool) {
	for _, b := range editor.DefaultBindings() {
		if b.Command == cmd {
			return b, true
		}
	}
	return editor.Binding{}, false
}

func TestTranslateEditorModel(t *testing.T) {
	a := New()
	def, ok := defaultBindingFor(editor.ToggleComment)
	if !ok {
		t.Fatal("no ToggleComment default")
	}
	// Rebind to a non-default chord: user binding present, every
	// default chord of the command unbound.
	m := mustParseModel(t, a, `[{"key": "ctrl+alt+t", "command": "editor.toggleComment"}]`)
	out := translateEditorModel(m.Rows, "windows")
	if !findEditorBinding(out, ui.Ctrl|ui.Alt, ui.KeyT, 0, 0, editor.ToggleComment) {
		t.Errorf("user binding missing: %+v", out)
	}
	dp := partsOfBinding(def)
	if !findEditorBinding(out, dp[0].Mods, dp[0].Key, thenModsOf(dp), thenKeyOf(dp), editor.NoCommand) {
		t.Errorf("default chord %+v not unbound: %+v", dp, out)
	}

	// User chord == default chord: no self-unbind.
	m2 := mustParseModel(t, a, `[{"key": "`+renderChord(dp)+`", "command": "editor.toggleComment"}]`)
	out2 := translateEditorModel(m2.Rows, "windows")
	if findEditorBinding(out2, dp[0].Mods, dp[0].Key, thenModsOf(dp), thenKeyOf(dp), editor.NoCommand) {
		t.Errorf("self-unbind emitted for default-equal chord: %+v", out2)
	}
	if !findEditorBinding(out2, dp[0].Mods, dp[0].Key, thenModsOf(dp), thenKeyOf(dp), editor.ToggleComment) {
		t.Errorf("default-equal user binding missing: %+v", out2)
	}

	// "-editor.find" unbinds only its own key.
	findDef, _ := defaultBindingFor(editor.Find)
	fp := partsOfBinding(findDef)
	m3 := mustParseModel(t, a, `[{"key": "`+renderChord(fp)+`", "command": "-editor.find"}]`)
	out3 := translateEditorModel(m3.Rows, "windows")
	if !findEditorBinding(out3, fp[0].Mods, fp[0].Key, 0, 0, editor.NoCommand) {
		t.Errorf("-editor.find unbind missing: %+v", out3)
	}
	for _, b := range out3 {
		if b.Command == editor.Find {
			t.Errorf("-editor.find emitted a Find binding: %+v", b)
		}
	}

	// Two-part editor row uses Then fields.
	m4 := mustParseModel(t, a, `[{"key": "ctrl+k ctrl+l", "command": "editor.toggleFold"}]`)
	out4 := translateEditorModel(m4.Rows, "windows")
	if !findEditorBinding(out4, ui.Ctrl, ui.KeyK, ui.Ctrl, ui.KeyL, editor.ToggleFold) {
		t.Errorf("two-part binding missing: %+v", out4)
	}

	// Reserved items: present by default, yielded to a user row.
	out5 := translateEditorModel(nil, "windows")
	if !findEditorBinding(out5, ui.Cmd, ui.KeyP, 0, 0, editor.NoCommand) {
		t.Errorf("Cmd+P reservation missing: %+v", out5)
	}
	if !findEditorBinding(out5, ui.Alt, ui.KeyZ, 0, 0, editor.NoCommand) {
		t.Errorf("Alt+Z reservation missing on windows: %+v", out5)
	}
	out6 := translateEditorModel(nil, "darwin")
	if findEditorBinding(out6, ui.Alt, ui.KeyZ, 0, 0, editor.NoCommand) {
		t.Errorf("Alt+Z reservation present on darwin: %+v", out6)
	}
	pKey := renderChord([]chordPart{{Mods: ui.Cmd, Key: ui.KeyP}})
	m7 := mustParseModel(t, a, `[{"key": "`+pKey+`", "command": "editor.find"}]`)
	out7 := translateEditorModel(m7.Rows, "windows")
	if findEditorBinding(out7, ui.Cmd, ui.KeyP, 0, 0, editor.NoCommand) {
		t.Errorf("Cmd+P reservation did not yield to user row: %+v", out7)
	}
	if !findEditorBinding(out7, ui.Cmd, ui.KeyP, 0, 0, editor.Find) {
		t.Errorf("user Cmd+P editor binding missing: %+v", out7)
	}
}

func thenModsOf(parts []chordPart) ui.Modifiers {
	if len(parts) == 2 {
		return parts[1].Mods
	}
	return 0
}
func thenKeyOf(parts []chordPart) ui.Key {
	if len(parts) == 2 {
		return parts[1].Key
	}
	return 0
}

func findConflict(t *testing.T, a *App, mods ui.Modifiers, key ui.Key) keybindingConflict {
	t.Helper()
	want := chordDisplay([]chordPart{{Mods: mods, Key: key}})
	for _, c := range a.keybindingConflicts() {
		if c.Chord == want {
			return c
		}
	}
	t.Fatalf("no conflict for %q in %+v", want, a.keybindingConflicts())
	return keybindingConflict{}
}

func conflictHasSource(c keybindingConflict, src kbConflictSource) bool {
	for _, p := range c.Parties {
		if p.Source == src {
			return true
		}
	}
	return false
}

func TestKeybindingConflicts(t *testing.T) {
	a := New()
	// App default Alt+Left vs editor default Alt+Left (both platforms).
	c := findConflict(t, a, ui.Alt, ui.KeyLeft)
	if c.Kind != conflictEditorPriority {
		t.Errorf("Alt+Left kind = %d want EditorPriority (%+v)", c.Kind, c)
	}
	if !conflictHasSource(c, kbSourceDefault) || !conflictHasSource(c, kbSourceEditorDefault) {
		t.Errorf("Alt+Left parties = %+v want default+editorDefault", c.Parties)
	}

	// User row colliding with an app default (different command) -> True.
	// The registry default is ui.Cmd|Shift+E: the keybindings-file name
	// for ui.Cmd is "ctrl" off macOS and "cmd" on it (parse keeps
	// ui.Ctrl distinct from ui.Cmd there), so pick per-platform.
	modName := "ctrl"
	if runtime.GOOS == "darwin" {
		modName = "cmd"
	}
	a.kbModel = mustParseModel(t, a, fmt.Sprintf(`[
		{"key": %q, "command": "workbench.view.search"},
		{"key": "escape", "command": "workbench.view.search"}
	]`, modName+"+shift+e"))
	c2 := findConflict(t, a, ui.Cmd|ui.Shift, ui.KeyE)
	if c2.Kind != conflictTrue {
		t.Errorf("user-vs-default kind = %d want True (%+v)", c2.Kind, c2)
	}
	if !conflictHasSource(c2, kbSourceUser) || !conflictHasSource(c2, kbSourceDefault) {
		t.Errorf("user-vs-default parties = %+v want user+default", c2.Parties)
	}
	// Esc occupied by a user row -> True (layered esc pair + user).
	c3 := findConflict(t, a, 0, ui.KeyEscape)
	if c3.Kind != conflictTrue {
		t.Errorf("esc kind = %d want True (%+v)", c3.Kind, c3)
	}
	if !conflictHasSource(c3, kbSourceEsc) || !conflictHasSource(c3, kbSourceUser) {
		t.Errorf("esc parties = %+v want esc+user", c3.Parties)
	}
}

func readKBRows(t *testing.T, path string) []keybindingFileEntry {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	raws, err := readKeybindingRaws(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(raws) == 0 {
		return nil
	}
	_ = data
	var out []keybindingFileEntry
	for _, raw := range raws {
		var e keybindingFileEntry
		if err := json.Unmarshal(raw, &e); err != nil {
			t.Fatal(err)
		}
		out = append(out, e)
	}
	return out
}

func readKBRaws(t *testing.T, path string) []string {
	t.Helper()
	raws, err := readKeybindingRaws(path)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, len(raws))
	for i, r := range raws {
		out[i] = string(r)
	}
	return out
}

func TestKeybindingWritebackRoundTrip(t *testing.T) {
	a := New()
	path := filepath.Join(t.TempDir(), "keybindings.json")
	seed := "[\n" +
		"\t{\"key\": \"ctrl+alt+f\", \"command\": \"workbench.action.findInFiles\", \"when\": \"editorTextFocus\"},\n" +
		"\t{\"key\":  \"ctrl+k  ctrl+s\",   \"command\": \"no.such.command\"},\n" +
		"\t{\"key\": \"f6\", \"command\": \"workbench.view.explorer\", \"args\": {\"x\": 1}},\n" +
		"\t{\"key\": \"ctrl+shift+e\", \"command\": \"workbench.view.explorer\"},\n" +
		"\t{\"key\": \"ctrl+shift+e\", \"command\": \"-workbench.view.explorer\"},\n" +
		"\t{\"key\": \"ctrl+9\", \"command\": \"workbench.view.search\"}\n" +
		"]\n"
	if err := os.WriteFile(path, []byte(seed), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VSGO_KEYBINDINGS", path)

	if err := a.setUserKeybinding("workbench.view.explorer", "ctrl+alt+e"); err != nil {
		t.Fatal(err)
	}
	raws := readKBRaws(t, path)
	wantKept := []string{
		`{"key": "ctrl+alt+f", "command": "workbench.action.findInFiles", "when": "editorTextFocus"}`,
		`{"key":  "ctrl+k  ctrl+s",   "command": "no.such.command"}`,
		`{"key": "f6", "command": "workbench.view.explorer", "args": {"x": 1}}`,
		`{"key": "ctrl+9", "command": "workbench.view.search"}`,
	}
	if len(raws) != len(wantKept)+1 {
		t.Fatalf("rows after set = %d want %d: %q", len(raws), len(wantKept)+1, raws)
	}
	for i, w := range wantKept {
		if raws[i] != w {
			t.Errorf("row %d = %q want byte-identical %q", i, raws[i], w)
		}
	}
	rows := readKBRows(t, path)
	last := rows[len(rows)-1]
	if last.Key != "ctrl+alt+e" || last.Command != "workbench.view.explorer" {
		t.Errorf("appended row = %+v", last)
	}

	// Reset the app command: its user rows are deleted and NOTHING
	// is appended — with no user row left, resolution falls back to
	// the default chord (Cmd+Shift+E), which is what "reset" means.
	// (Regression: an earlier semantics appended a "-cmd" unbind
	// for the default chord, leaving the command chord-less.)
	if err := a.resetUserKeybinding("workbench.view.explorer"); err != nil {
		t.Fatal(err)
	}
	rows = readKBRows(t, path)
	raws = readKBRaws(t, path)
	if len(raws) != len(wantKept) {
		t.Errorf("rows after reset = %d want %d (only preserved rows): %q", len(raws), len(wantKept), raws)
	}
	for i, w := range wantKept {
		if raws[i] != w {
			t.Errorf("after reset row %d changed: %q want %q", i, raws[i], w)
		}
	}
	for _, r := range rows {
		// The preserved args row names explorer too (unrecognized
		// rows belong to no command); only a recognized user row
		// (no args/when) with the set chord must be gone, and no
		// -cmd unbind row may be appended.
		if r.Command == "workbench.view.explorer" && r.Key == "ctrl+alt+e" {
			t.Errorf("reset left user row %+v", r)
		}
		if r.Command == "-workbench.view.explorer" {
			t.Errorf("reset appended unbind row %+v; reset must restore the default, not unbind it", r)
		}
	}

	// Chord-less app command: reset appends nothing.
	before := readKBRows(t, path)
	if err := a.resetUserKeybinding("workbench.action.files.saveAll"); err != nil {
		t.Fatal(err)
	}
	after := readKBRows(t, path)
	if len(after) != len(before) {
		t.Errorf("saveAll reset changed rows %d -> %d", len(before), len(after))
	}

	// Editor command round trip: set then reset deletes the user
	// rows and appends nothing (framework defaults live again).
	if err := a.setUserKeybinding("editor.find", "ctrl+alt+f"); err != nil {
		t.Fatal(err)
	}
	if err := a.resetUserKeybinding("editor.action.find"); err != nil {
		t.Fatal(err)
	}
	rows = readKBRows(t, path)
	for _, r := range rows {
		if r.Command == "editor.find" || r.Command == "editor.action.find" {
			t.Errorf("editor reset left user row %+v", r)
		}
		if strings.HasPrefix(r.Command, "-editor.") {
			t.Errorf("editor reset appended unbind row %+v; reset must restore framework defaults", r)
		}
	}

	// Bad inputs and a corrupt file are errors; corrupt file intact.
	if err := a.setUserKeybinding("no.such.command", "ctrl+a"); err == nil {
		t.Error("unknown command accepted")
	}
	if err := a.setUserKeybinding("workbench.view.search", "ctrl+banana"); err == nil {
		t.Error("bad chord accepted")
	}
	bad := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(bad, []byte("not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VSGO_KEYBINDINGS", bad)
	if err := a.setUserKeybinding("workbench.view.search", "ctrl+a"); err == nil {
		t.Error("corrupt file accepted")
	}
	if data, _ := os.ReadFile(bad); string(data) != "not json" {
		t.Errorf("corrupt file overwritten: %q", data)
	}

	// Missing file (and parent dir) is created as a plain array.
	missing := filepath.Join(t.TempDir(), "sub", "keybindings.json")
	t.Setenv("VSGO_KEYBINDINGS", missing)
	if err := a.setUserKeybinding("workbench.view.search", "ctrl+alt+9"); err != nil {
		t.Fatal(err)
	}
	rows = readKBRows(t, missing)
	if len(rows) != 1 || rows[0].Command != "workbench.view.search" {
		t.Errorf("created file rows = %+v", rows)
	}
	if data, _ := os.ReadFile(missing); !strings.HasPrefix(string(data), "[") || strings.Contains(string(data), "//") {
		t.Errorf("created file = %q want plain JSON array, no comments", data)
	}
}

func TestReloadKeybindingsTombstone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keybindings.json")
	if err := os.WriteFile(path, []byte(`[{"key": "ctrl+alt+e", "command": "workbench.view.search"}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VSGO_KEYBINDINGS", path)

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

	tt.Key(ui.Ctrl|ui.Alt, ui.KeyE)
	tt.Advance(150 * time.Millisecond)
	if got := a.activity.Peek(); got != "search" {
		t.Fatalf("activity = %q after initial Ctrl+Alt+E, want search", got)
	}

	// Move the binding to Ctrl+Alt+G and reload under a UI context.
	if err := os.WriteFile(path, []byte(`[{"key": "ctrl+alt+g", "command": "workbench.view.search"}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	a.activity.Set("explorer")
	a.requestKeybindingsReload()
	tt.Advance(200 * time.Millisecond)
	if len(a.keybinds) != 1 || a.keybinds[0].Key != ui.KeyG {
		t.Fatalf("keybinds after reload = %+v want Ctrl+Alt+G search", a.keybinds)
	}

	// Old chord: tombstone no-op wins over the first registration.
	tt.Key(ui.Ctrl|ui.Alt, ui.KeyE)
	tt.Advance(150 * time.Millisecond)
	if got := a.activity.Peek(); got != "explorer" {
		t.Fatalf("activity = %q after tombstoned Ctrl+Alt+E, want explorer", got)
	}
	// New chord fires.
	tt.Key(ui.Ctrl|ui.Alt, ui.KeyG)
	tt.Advance(150 * time.Millisecond)
	if got := a.activity.Peek(); got != "search" {
		t.Fatalf("activity = %q after reloaded Ctrl+Alt+G, want search", got)
	}
}

func TestToggleSidebarManualReusesChain(t *testing.T) {
	a := New()
	if !a.sidebarVisible.Peek() {
		t.Fatal("sidebar initially hidden, want visible")
	}
	a.toggleSidebarManual()
	if a.sidebarVisible.Peek() {
		t.Error("sidebar still visible after toggle")
	}
	if !a.settings.SidebarHidden {
		t.Error("toggle did not persist sidebarHidden")
	}
	if a.sidebarAutoHidden {
		t.Error("manual toggle left autoHidden set")
	}
	a.toggleSidebarManual()
	if !a.sidebarVisible.Peek() || a.settings.SidebarHidden {
		t.Error("second toggle did not restore sidebar")
	}
}
