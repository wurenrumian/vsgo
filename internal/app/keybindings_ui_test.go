package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// kbSeed exercises every row source: save = user row, explorer =
// unbound (remove row), findInFiles + view.search = user rows
// sharing one chord (True conflict), saveAll = two-part row only,
// plus one unrecognized row and one editor row for the footer
// counts. All writes land in the temp VSGO_KEYBINDINGS file.
const kbSeed = `[
	{"key": "ctrl+alt+s", "command": "workbench.action.files.save"},
	{"key": "ctrl+shift+e", "command": "-workbench.view.explorer"},
	{"key": "ctrl+alt+e", "command": "workbench.action.findInFiles"},
	{"key": "ctrl+alt+e", "command": "workbench.view.search"},
	{"key": "ctrl+k ctrl+s", "command": "workbench.action.files.saveAll"},
	{"key": "ctrl+shift+k", "command": "no.such.command"},
	{"key": "ctrl+alt+f", "command": "editor.find"}
]
`

func kbSeedApp(t *testing.T, seed string) (*App, *ui.Tester, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "keybindings.json")
	if err := os.WriteFile(path, []byte(seed), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VSGO_KEYBINDINGS", path)
	a, tt, _, _ := openPanelProjectApp(t, "")
	return a, tt, path
}

func kbOpenPage(t *testing.T, a *App, tt *ui.Tester) {
	t.Helper()
	a.openKeybindingsPage()
	tt.Advance(200 * time.Millisecond)
	if !a.kbPageOpen.Peek() {
		t.Fatal("keybindings page did not open")
	}
}

func kbFindRow(t *testing.T, rows []kbCommandRow, id string) kbCommandRow {
	t.Helper()
	for _, r := range rows {
		if r.Cmd.ID == id {
			return r
		}
	}
	t.Fatalf("row %q missing", id)
	return kbCommandRow{}
}

// The command opens the page (not the JSON file any more); the
// JSON reveal moved to its own command ID.
func TestOpenKeybindingsCommandOpensPage(t *testing.T) {
	a := New()
	c, ok := a.commandByID("workbench.action.openKeybindings")
	if !ok || c.Title != "Preferences: Open Keyboard Shortcuts" {
		t.Fatalf("openKeybindings = %+v ok=%v", c, ok)
	}
	cf, ok := a.commandByID("workbench.action.openKeybindingsFile")
	if !ok || cf.Title != "Preferences: Open Keyboard Shortcuts (JSON)" {
		t.Fatalf("openKeybindingsFile = %+v ok=%v", cf, ok)
	}
	if !a.runCommandByID("workbench.action.openKeybindings") {
		t.Fatal("runCommandByID(openKeybindings) = false")
	}
	if !a.kbPageOpen.Peek() {
		t.Fatal("openKeybindings command did not open the page")
	}
}

// Scrim click-outside closes, a click inside the card does not,
// and Esc closes even with focus on a plain button (the global
// escShortcutOccupancy path, not the search field's OnKey).
func TestKeybindingsPageDismiss(t *testing.T) {
	a, tt, _ := kbSeedApp(t, kbSeed)
	kbOpenPage(t, a, tt)
	// Tester is 1200x800; the card is 760x560 centered
	// (x220..980, y120..680). (24,24) is scrim.
	tt.ClickAt(ui.Point{X: 24, Y: 24})
	tt.Advance(100 * time.Millisecond)
	if a.kbPageOpen.Peek() {
		t.Fatal("click outside the card did not close the page")
	}
	kbOpenPage(t, a, tt)
	tt.ClickAt(ui.Point{X: 600, Y: 650})
	tt.Advance(100 * time.Millisecond)
	if !a.kbPageOpen.Peek() {
		t.Fatal("click inside the card closed the page")
	}
	// Filter to one row so its Reset button is reachable, focus
	// it, then Esc must close via the global binding.
	a.kbPageQuery.Set("find in files")
	tt.Advance(150 * time.Millisecond)
	if err := tt.Focus("Find in Files reset"); err != nil {
		t.Fatalf("focus reset button: %v; texts=%q", err, tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(150 * time.Millisecond)
	if a.kbPageOpen.Peek() {
		t.Fatal("Esc from button focus did not close the page")
	}
}
func TestSettingsWindowKeybindingsButton(t *testing.T) {
	a, tt, _, _ := openPanelProjectApp(t, "")
	panelOpen(t, tt)
	panelClick(t, tt, "Window category")
	// The Window category now has enough rows that the button can sit
	// below the fold at some font metrics; scroll the content first.
	tt.Scroll(ui.Point{X: 700, Y: 500}, 0, 900)
	tt.Advance(150 * time.Millisecond)
	if err := tt.Click("Keyboard Shortcuts…"); err != nil {
		t.Fatalf("click Keyboard Shortcuts…: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(150 * time.Millisecond)
	if !a.kbPageOpen.Peek() {
		t.Fatal("settings Window button did not open the page")
	}
	if a.settingsOpen.Peek() {
		t.Fatal("settings panel still open under the page")
	}
}

// Row sources, the two-part note, EditorHandled, the True
// conflict pair, footer counts, and search filtering — all
// derived from the seeded model.
func TestKeybindingsPageRowsAndFilter(t *testing.T) {
	a, tt, _ := kbSeedApp(t, kbSeed)
	kbOpenPage(t, a, tt)

	rows := a.buildKbRows()
	save := kbFindRow(t, rows, "workbench.action.files.save")
	if save.Source != kbSrcUser || save.ChordText != ui.ShortcutText(ui.Ctrl|ui.Alt, ui.KeyS) {
		t.Errorf("save row = source %v chord %q", save.Source, save.ChordText)
	}
	explorer := kbFindRow(t, rows, "workbench.view.explorer")
	if explorer.Source != kbSrcUnbound || explorer.Parts != nil {
		t.Errorf("explorer row = source %v parts %v", explorer.Source, explorer.Parts)
	}
	if want := a.commandKeyText("workbench.view.explorer"); explorer.Placeholder != want {
		t.Errorf("explorer placeholder = %q, want default %q", explorer.Placeholder, want)
	}
	saveAll := kbFindRow(t, rows, "workbench.action.files.saveAll")
	if !saveAll.TwoPart {
		t.Error("saveAll row missing two-part note flag")
	}
	for _, id := range []string{"workbench.action.findInFiles", "workbench.view.search"} {
		r := kbFindRow(t, rows, id)
		if r.Conflict == nil || r.Conflict.Kind != conflictTrue {
			t.Errorf("%s conflict = %+v, want True", id, r.Conflict)
		}
	}
	def := kbFindRow(t, rows, "editor.action.revealDefinition")
	if !def.Cmd.EditorHandled || def.Source != kbSrcDefault {
		t.Errorf("revealDefinition row = handled %v source %v", def.Cmd.EditorHandled, def.Source)
	}
	if !tt.HasText("User") || !tt.HasText("Unbound") {
		t.Fatalf("source pills missing; texts=%q", tt.Texts())
	}
	if !tt.HasText("1 unrecognized rows") || !tt.HasText("1 two-part app rows") || !tt.HasText("1 editor bindings") {
		t.Fatalf("footer counts missing; texts=%q", tt.Texts())
	}
	if !tt.HasText("Handled natively by the editor") {
		t.Fatalf("EditorHandled note missing; texts=%q", tt.Texts())
	}

	a.kbPageQuery.Set("save all")
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("Save All") || tt.HasText("Save File") {
		t.Fatalf("search filter wrong; texts=%q", tt.Texts())
	}
}

// Reset on the chord-less findInFiles user row removes its row
// from the file (B2: nothing appended) and the row returns to
// the default source after the reload frame.
func TestKeybindingsPageResetWritesFile(t *testing.T) {
	a, tt, path := kbSeedApp(t, kbSeed)
	kbOpenPage(t, a, tt)
	a.kbPageQuery.Set("find in files")
	tt.Advance(150 * time.Millisecond)
	if err := tt.Click("Find in Files reset"); err != nil {
		t.Fatalf("click reset: %v; texts=%q", err, tt.Texts())
	}
	ok := pollUntil(tt, func() bool {
		rows := readKBRows(t, path)
		for _, r := range rows {
			if strings.Contains(r.Command, "workbench.action.findInFiles") {
				return false
			}
		}
		return true
	})
	if !ok {
		t.Fatalf("reset did not drop the user row; file rows=%+v", readKBRows(t, path))
	}
	tt.Advance(150 * time.Millisecond)
	if r := kbFindRow(t, a.buildKbRows(), "workbench.action.findInFiles"); r.Source != kbSrcDefault {
		t.Errorf("after reset source = %v, want default", r.Source)
	}
}

// Full recording flow through the Tester: click the recorder,
// press Ctrl+Alt+J, the chord lands in keybindings.json via
// formatChordForFile + setUserKeybinding. A chord another
// command effectively owns is refused by Validate and recording
// continues until Esc cancels.
func TestKeybindingsPageRecording(t *testing.T) {
	a, tt, path := kbSeedApp(t, kbSeed)
	kbOpenPage(t, a, tt)
	a.kbPageQuery.Set("save all")
	tt.Advance(150 * time.Millisecond)
	if err := tt.Click("Save All shortcut"); err != nil {
		t.Fatalf("click recorder: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(50 * time.Millisecond)
	if a.kbRecordingID.Peek() != "workbench.action.files.saveAll" {
		t.Fatalf("recording id = %q", a.kbRecordingID.Peek())
	}
	tt.Key(ui.Ctrl|ui.Alt, ui.KeyJ)
	ok := pollUntil(tt, func() bool {
		for _, r := range readKBRows(t, path) {
			if r.Key == "ctrl+alt+j" && r.Command == "workbench.action.files.saveAll" {
				return true
			}
		}
		return false
	})
	if !ok {
		t.Fatalf("recorded chord not written; rows=%+v", readKBRows(t, path))
	}
	tt.Advance(100 * time.Millisecond)
	if a.kbRecordingID.Peek() != "" {
		t.Fatalf("recording id after capture = %q", a.kbRecordingID.Peek())
	}
	// Ctrl+Alt+E is effectively view.search's (and findInFiles'):
	// Validate refuses, nothing is written, Esc cancels.
	if err := tt.Click("Save All shortcut"); err != nil {
		t.Fatalf("re-click recorder: %v", err)
	}
	tt.Key(ui.Ctrl|ui.Alt, ui.KeyE)
	tt.Advance(100 * time.Millisecond)
	for _, r := range readKBRows(t, path) {
		if r.Key == "ctrl+alt+e" && r.Command == "workbench.action.files.saveAll" {
			t.Fatal("Validate allowed a chord owned by another command")
		}
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(100 * time.Millisecond)
	if a.kbRecordingID.Peek() != "" || !a.kbPageOpen.Peek() {
		t.Fatalf("Esc cancel: recording=%q pageOpen=%v", a.kbRecordingID.Peek(), a.kbPageOpen.Peek())
	}
}

// formatChordForFile must be parseKeybindingKey's inverse:
// exact strings for the fixed mapping, round-trip equality for
// every combination including the awkward keys.
func TestFormatChordForFileRoundTrip(t *testing.T) {
	cmdWord := "ctrl"
	if ui.Cmd == ui.Super {
		cmdWord = "cmd"
	}
	cases := []struct {
		mods ui.Modifiers
		key  ui.Key
		want string
	}{
		{ui.Ctrl | ui.Alt, ui.KeyJ, "ctrl+alt+j"},
		{ui.Super | ui.Shift, ui.KeyK, "cmd+shift+k"},
		{ui.Ctrl | ui.Super | ui.Alt | ui.Shift, ui.KeyComma, "ctrl+cmd+alt+shift+comma"},
		{ui.Alt | ui.Shift, ui.KeyF, "alt+shift+f"},
		{0, ui.KeyF12, "f12"},
		{0, ui.KeyEscape, "escape"},
		{ui.Cmd, ui.KeyComma, cmdWord + "+comma"},
		{ui.Ctrl, ui.Key0, "ctrl+0"},
		{0, ui.KeySpace, "space"},
	}
	for _, c := range cases {
		got := formatChordForFile(c.mods, c.key)
		if got != c.want {
			t.Errorf("formatChordForFile(%v,%v) = %q, want %q", c.mods, c.key, got, c.want)
		}
		mods, key, ok := parseKeybindingKey(got)
		if !ok || mods != c.mods || key != c.key {
			t.Errorf("round-trip %q = (%v,%v,%v), want (%v,%v,true)", got, mods, key, ok, c.mods, c.key)
		}
	}
	if got := formatChordForFile(0, ui.KeyUnknown); got != "" {
		t.Errorf("unknown key formatted as %q, want \"\"", got)
	}
}

func TestKeybindingsPageViewToggleSwitchesRows(t *testing.T) {
	a, tt, _ := kbSeedApp(t, kbSeed)
	kbOpenPage(t, a, tt)
	if !tt.HasText("By Command") || !tt.HasText("By Key") {
		t.Fatalf("view switch missing; texts=%q", tt.Texts())
	}
	if tt.HasText("Unassigned") {
		t.Fatalf("By Command view shows Unassigned section")
	}
	if !tt.HasText("Conflict") {
		t.Fatalf("By Command view missing Conflict label; texts=%q", tt.Texts())
	}
	if err := tt.Click("By Key"); err != nil {
		t.Fatalf("click By Key: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(150 * time.Millisecond)
	if a.kbViewSig().Peek() != 1 {
		t.Fatalf("view after toggle = %d, want 1 (By Key)", a.kbViewSig().Peek())
	}
	if !tt.HasText("Unassigned") {
		t.Fatalf("By Key view missing Unassigned section; texts=%q", tt.Texts())
	}
	if !tt.HasText("Conflict") || !tt.HasText("Save All") {
		t.Fatalf("By Key view missing conflict/unassigned rows; texts=%q", tt.Texts())
	}
	if err := tt.Click("By Command"); err != nil {
		t.Fatalf("click By Command: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(150 * time.Millisecond)
	if a.kbViewSig().Peek() != 0 || tt.HasText("Unassigned") {
		t.Fatalf("back to By Command: view=%d texts=%q", a.kbViewSig().Peek(), tt.Texts())
	}
}

func TestKeybindingsPageEmptyStateClearSearch(t *testing.T) {
	a, tt, _ := kbSeedApp(t, kbSeed)
	kbOpenPage(t, a, tt)
	a.kbPageQuery.Set("zzzznope")
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("No shortcuts match") || !tt.HasText("Clear Search") {
		t.Fatalf("empty state missing; texts=%q", tt.Texts())
	}
	if err := tt.Click("Clear Search"); err != nil {
		t.Fatalf("click Clear Search: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(150 * time.Millisecond)
	if a.kbPageQuery.Peek() != "" || tt.HasText("No shortcuts match") {
		t.Fatalf("search not cleared: query=%q texts=%q", a.kbPageQuery.Peek(), tt.Texts())
	}
}

func TestKeybindingsPageResetAll(t *testing.T) {
	t.Run("disabled without overrides", func(t *testing.T) {
		a, tt, _ := kbSeedApp(t, `[]`)
		calls := 0
		a.confirmDialog = func(string, string) bool { calls++; return true }
		kbOpenPage(t, a, tt)
		if a.kbHasOverrides() {
			t.Fatal("empty seed reports overrides")
		}
		_ = tt.Click("Reset All")
		tt.Advance(100 * time.Millisecond)
		if calls != 0 {
			t.Fatalf("Reset All with no overrides asked confirm %d times", calls)
		}
	})
	t.Run("confirm clears overrides", func(t *testing.T) {
		a, tt, path := kbSeedApp(t, kbSeed)
		answer := false
		calls := 0
		a.confirmDialog = func(string, string) bool { calls++; return answer }
		kbOpenPage(t, a, tt)
		if !a.kbHasOverrides() {
			t.Fatal("seeded app reports no overrides")
		}
		if err := tt.Click("Reset All"); err != nil {
			t.Fatalf("click Reset All: %v; texts=%q", err, tt.Texts())
		}
		tt.Advance(150 * time.Millisecond)
		if calls != 1 || !a.kbHasOverrides() {
			t.Fatalf("cancelled Reset All: calls=%d hasOverrides=%v", calls, a.kbHasOverrides())
		}
		answer = true
		if err := tt.Click("Reset All"); err != nil {
			t.Fatalf("click Reset All (confirm): %v; texts=%q", err, tt.Texts())
		}
		ok := pollUntil(tt, func() bool {
			for _, r := range readKBRows(t, path) {
				if r.Command == "workbench.action.files.save" || r.Command == "editor.find" {
					return false
				}
			}
			return true
		})
		if !ok {
			t.Fatalf("Reset All did not clear overrides; rows=%+v", readKBRows(t, path))
		}
		tt.Advance(200 * time.Millisecond)
		if a.kbHasOverrides() {
			t.Fatalf("overrides remain after Reset All: %v", a.kbOverrideIDs())
		}
		kept := false
		for _, r := range readKBRows(t, path) {
			if r.Command == "no.such.command" {
				kept = true
			}
		}
		if !kept {
			t.Fatalf("unrecognized row lost by Reset All; rows=%+v", readKBRows(t, path))
		}
	})
}
