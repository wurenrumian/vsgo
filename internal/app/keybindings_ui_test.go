package app

import (
	"fmt"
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
	if !tt.HasText("User") {
		t.Fatalf("user source pill missing; texts=%q", tt.Texts())
	}
	a.kbPageQuery.Set("show explorer")
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("Unbound") {
		t.Fatalf("unbound source pill missing; texts=%q", tt.Texts())
	}
	a.kbPageQuery.Set(def.Cmd.ID)
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("Built-in editor shortcut") {
		t.Fatalf("EditorHandled note missing; texts=%q", tt.Texts())
	}
	a.kbPageQuery.Set("")
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("1 unrecognized") || !tt.HasText("1 unsupported two-part") {
		t.Fatalf("footer diagnostic warning missing; texts=%q", tt.Texts())
	}
	if tt.HasText("hot reload is deferred") {
		t.Fatalf("removed dev note still shown; texts=%q", tt.Texts())
	}
	if !tt.HasText("Open JSON") {
		t.Fatalf("Open JSON button missing; texts=%q", tt.Texts())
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
	if !pollUntil(tt, func() bool {
		return kbFindRow(t, a.buildKbRows(), "workbench.action.findInFiles").Source == kbSrcDefault
	}) {
		t.Errorf("after reset source = %v, want default", kbFindRow(t, a.buildKbRows(), "workbench.action.findInFiles").Source)
	}
}

func TestKeybindingAsyncWritesSerialize(t *testing.T) {
	a, tt, path := kbSeedApp(t, `[]`)
	a.setUserKeybindingAsync("workbench.action.files.saveAll", "ctrl+alt+j")
	a.setUserKeybindingAsync("workbench.action.findInFiles", "ctrl+alt+k")
	if !pollUntil(tt, func() bool {
		var saveAll, find bool
		for _, r := range readKBRows(t, path) {
			saveAll = saveAll || (r.Key == "ctrl+alt+j" && r.Command == "workbench.action.files.saveAll")
			find = find || (r.Key == "ctrl+alt+k" && r.Command == "workbench.action.findInFiles")
		}
		return saveAll && find
	}) {
		t.Fatalf("async keybinding writes lost a row: %+v", readKBRows(t, path))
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
	if !pollUntil(tt, func() bool {
		for _, r := range a.buildKbRows() {
			if r.Cmd.ID == "workbench.action.files.saveAll" && r.Source == kbSrcUser &&
				len(r.Parts) == 1 && r.Parts[0].Mods == ui.Ctrl|ui.Alt && r.Parts[0].Key == ui.KeyJ {
				return true
			}
		}
		return false
	}) {
		t.Fatalf("keybinding model did not reload; rows=%+v", readKBRows(t, path))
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
	tt.Advance(50 * time.Millisecond)
	if a.kbRecordingID.Peek() != "workbench.action.files.saveAll" {
		t.Fatalf("re-recording id = %q", a.kbRecordingID.Peek())
	}
	tt.Key(ui.Ctrl|ui.Alt, ui.KeyE)
	tt.Advance(100 * time.Millisecond)
	for _, r := range readKBRows(t, path) {
		if r.Key == "ctrl+alt+e" && r.Command == "workbench.action.files.saveAll" {
			t.Fatal("Validate allowed a chord owned by another command")
		}
	}
	if a.kbRecordingID.Peek() != "workbench.action.files.saveAll" {
		t.Fatalf("recording did not continue after refused chord: %q", a.kbRecordingID.Peek())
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
	if a.kbListEl == nil {
		t.Fatal("virtualized list not mounted")
	}
	a.kbPageQuery.Set("explorer")
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("Unassigned") || !tt.HasText("Unbound") {
		t.Fatalf("By Key view missing Unassigned section; texts=%q", tt.Texts())
	}
	a.kbPageQuery.Set("save all")
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("Conflict") || !tt.HasText("Save All") {
		t.Fatalf("By Key view missing conflict/unassigned rows; texts=%q", tt.Texts())
	}
	a.kbPageQuery.Set("")
	tt.Advance(150 * time.Millisecond)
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
	if !tt.HasText("No shortcuts match") || !tt.HasText("Clear search") {
		t.Fatalf("empty state missing; texts=%q", tt.Texts())
	}
	if err := tt.Click("Clear search"); err != nil {
		t.Fatalf("click Clear search: %v; texts=%q", err, tt.Texts())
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
		if tt.HasText("unrecognized") || tt.HasText("unsupported two-part") || tt.HasText("hot reload") {
			t.Fatalf("clean keybindings page should not show diagnostic footer; texts=%q", tt.Texts())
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
		if !pollUntil(tt, func() bool {
			return !a.kbHasOverrides()
		}) {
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

// Column header, keycap chips, per-row Source, and search by bound key.
func TestKeybindingsPageColumnsKeycapsAndSearchByKey(t *testing.T) {
	a, tt, _ := kbSeedApp(t, kbSeed)
	kbOpenPage(t, a, tt)
	for _, want := range []string{"Command", "Keybinding", "Source", "Ctrl", "Alt", "S", "Default", "User"} {
		if !tt.HasText(want) {
			t.Fatalf("missing %q; texts=%q", want, tt.Texts())
		}
	}
	// ctrl+alt matches save (user), findInFiles/view.search (the
	// conflict pair), editor.find, and — since the command batch — the
	// new Save All default.
	a.kbPageQuery.Set("ctrl+alt")
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("Save File") {
		t.Fatalf("search by key wrong; texts=%q", tt.Texts())
	}
	a.kbScrollToID("workbench.action.findInFiles")
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("Find in Files") {
		t.Fatalf("search by key scrolled row missing; texts=%q", tt.Texts())
	}
	// A chord only the seed binds narrows to that single row.
	a.kbPageQuery.Set("ctrl+shift+e")
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("View: Show Explorer") || tt.HasText("Save File") {
		t.Fatalf("search by chord wrong; texts=%q", tt.Texts())
	}
	if want := fmt.Sprintf("%d commands", len(a.kbFilteredUnified())); !tt.HasText(want) {
		t.Fatalf("header count %q not synced; texts=%q", want, tt.Texts())
	}
}

// Recording shows the press-keys hint; Esc cancels the recording
// only, the page stays open.
func TestKeybindingsPageRecordingHintAndEsc(t *testing.T) {
	a, tt, _ := kbSeedApp(t, kbSeed)
	kbOpenPage(t, a, tt)
	a.kbPageQuery.Set("save all")
	tt.Advance(150 * time.Millisecond)
	if err := tt.Click("Save All shortcut"); err != nil {
		t.Fatalf("click recorder: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(100 * time.Millisecond)
	if a.kbRecordingID.Peek() != "workbench.action.files.saveAll" {
		t.Fatalf("recording id = %q", a.kbRecordingID.Peek())
	}
	if !tt.HasText("Press keys… (Esc to cancel)") {
		t.Fatalf("recording hint missing; texts=%q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(100 * time.Millisecond)
	if a.kbRecordingID.Peek() != "" || !a.kbPageOpen.Peek() {
		t.Fatalf("Esc: recording=%q pageOpen=%v", a.kbRecordingID.Peek(), a.kbPageOpen.Peek())
	}
}

// Remove on a user row clears it back to the default; Remove on a
// default row writes a "-cmd" unbind; Reset then restores the default.
func TestKeybindingsPageRemoveAndReset(t *testing.T) {
	a, tt, path := kbSeedApp(t, kbSeed)
	kbOpenPage(t, a, tt)
	a.kbPageQuery.Set("find in files")
	tt.Advance(150 * time.Millisecond)
	if err := tt.Click("Find in Files remove"); err != nil {
		t.Fatalf("click remove: %v; texts=%q", err, tt.Texts())
	}
	ok := pollUntil(tt, func() bool {
		for _, r := range readKBRows(t, path) {
			if strings.Contains(r.Command, "workbench.action.findInFiles") {
				return false
			}
		}
		return true
	})
	if !ok {
		t.Fatalf("remove did not drop the user row; rows=%+v", readKBRows(t, path))
	}
	if !pollUntil(tt, func() bool {
		return kbFindRow(t, a.buildKbRows(), "workbench.action.findInFiles").Source == kbSrcDefault
	}) {
		t.Errorf("after remove source = %v, want default", kbFindRow(t, a.buildKbRows(), "workbench.action.findInFiles").Source)
	}
	// Default-only command: Remove unbinds it, Reset brings it back.
	cmd, found := a.commandByID("workbench.action.quickOpen")
	if !found {
		t.Fatal("quickOpen command missing")
	}
	a.kbPageQuery.Set("quick open")
	tt.Advance(150 * time.Millisecond)
	if err := tt.Click(cmd.Title + " remove"); err != nil {
		t.Fatalf("click quickOpen remove: %v; texts=%q", err, tt.Texts())
	}
	ok = pollUntil(tt, func() bool {
		for _, r := range readKBRows(t, path) {
			if r.Command == "-workbench.action.quickOpen" {
				return true
			}
		}
		return false
	})
	if !ok {
		t.Fatalf("remove did not write unbind row; rows=%+v", readKBRows(t, path))
	}
	if !pollUntil(tt, func() bool {
		return kbFindRow(t, a.buildKbRows(), "workbench.action.quickOpen").Source == kbSrcUnbound
	}) {
		t.Fatalf("after unbind source = %v, want unbound", kbFindRow(t, a.buildKbRows(), "workbench.action.quickOpen").Source)
	}
	if err := tt.Click(cmd.Title + " reset"); err != nil {
		t.Fatalf("click quickOpen reset: %v; texts=%q", err, tt.Texts())
	}
	if !pollUntil(tt, func() bool {
		return kbFindRow(t, a.buildKbRows(), "workbench.action.quickOpen").Source == kbSrcDefault
	}) {
		t.Errorf("after reset source = %v, want default", kbFindRow(t, a.buildKbRows(), "workbench.action.quickOpen").Source)
	}
}

// The footer conflict count toggles a conflicts-only filter; the
// header count follows, and toggling again restores all rows.
func TestKeybindingsPageConflictFilterToggle(t *testing.T) {
	a, tt, _ := kbSeedApp(t, kbSeed)
	kbOpenPage(t, a, tt)
	label := fmt.Sprintf("%d conflicts", kbCounts(a.kbUnifiedAll()).Conflicts)
	if err := tt.Click(label); err != nil {
		t.Fatalf("click conflicts count: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(150 * time.Millisecond)
	if !a.kbOnlyConflicts.Peek() {
		t.Fatal("conflicts-only filter not on")
	}
	for _, r := range a.kbFilteredUnified() {
		if !r.conflicted() {
			t.Fatalf("conflicts-only filter kept %q", r.ID)
		}
	}
	a.kbScrollToID("workbench.action.findInFiles")
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("Find in Files") {
		t.Fatalf("conflicts-only filter missing conflict row; texts=%q", tt.Texts())
	}
	if err := tt.Click(label); err != nil {
		t.Fatalf("click conflicts count off: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(150 * time.Millisecond)
	a.kbScrollToID("workbench.action.quickOpen")
	tt.Advance(150 * time.Millisecond)
	if a.kbOnlyConflicts.Peek() || !tt.HasText("Save File") {
		t.Fatalf("filter off failed: on=%v texts=%q", a.kbOnlyConflicts.Peek(), tt.Texts())
	}
}

// Arrow keys move the row selection; Enter starts recording there.
func TestKeybindingsPageKeyboardNavEnterRecords(t *testing.T) {
	a, tt, _ := kbSeedApp(t, kbSeed)
	kbOpenPage(t, a, tt)
	rows := a.kbFilteredUnified()
	if len(rows) == 0 {
		t.Fatal("no rows")
	}
	tt.Key(0, ui.KeyDown)
	tt.Advance(100 * time.Millisecond)
	if got := a.kbSelID.Peek(); got != rows[0].ID {
		t.Fatalf("after Down sel=%q want %q", got, rows[0].ID)
	}
	tt.Key(0, ui.KeyDown)
	tt.Advance(100 * time.Millisecond)
	want := rows[1].ID
	if got := a.kbSelID.Peek(); got != want {
		t.Fatalf("after Down x2 sel=%q want %q", got, want)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Advance(100 * time.Millisecond)
	if got := a.kbRecordingID.Peek(); got != want {
		t.Fatalf("Enter recording=%q want %q", got, want)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(100 * time.Millisecond)
	if a.kbRecordingID.Peek() != "" || !a.kbPageOpen.Peek() {
		t.Fatalf("Esc cancel: recording=%q pageOpen=%v", a.kbRecordingID.Peek(), a.kbPageOpen.Peek())
	}
}

// Wide (1350px) and narrow (600px) layout check: the Source column
// aligns to the same right inset as the header close button and the
// footer Close button (no trailing dead gutter), footer buttons share
// height 28 and align vertically with the footer count text, and
// hovering a row does not change its height or shift its Source cell.
func TestKeybindingsPageLayoutAlignmentAndHoverNoReflow(t *testing.T) {
	checkRightEdge := func(t *testing.T, width, height float32) {
		t.Helper()
		path := filepath.Join(t.TempDir(), "keybindings.json")
		if err := os.WriteFile(path, []byte(kbSeed), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Setenv("VSGO_KEYBINDINGS", path)
		a := New()
		closeAppOnCleanup(t, a)
		tt := ui.NewTester(a.View, width, height)
		t.Cleanup(tt.Close)
		tt.Advance(150 * time.Millisecond)
		kbOpenPage(t, a, tt)

		closeHdr, ok := tt.Find("Close Keyboard Shortcuts")
		if !ok {
			t.Fatal("header close button missing")
		}
		closeFtr, ok := tt.Find("Close")
		if !ok {
			t.Fatal("footer Close button missing")
		}
		resetAll, ok := tt.Find("Reset All")
		if !ok {
			t.Fatal("footer Reset All button missing")
		}
		conflictsLabel := fmt.Sprintf("%d conflicts", kbCounts(a.kbUnifiedAll()).Conflicts)
		conflictsBtn, ok := tt.Find(conflictsLabel)
		if !ok {
			t.Fatalf("footer conflicts button %q missing", conflictsLabel)
		}
		countsText, ok := tt.Find("kb-footer-counts")
		if !ok {
			t.Fatal("footer counts text missing")
		}
		rows := a.kbFilteredUnified()
		if len(rows) == 0 {
			t.Fatal("no rows")
		}
		firstID := rows[0].ID
		rowBefore, ok := tt.Find("kb-row:" + firstID)
		if !ok {
			t.Fatalf("first row %q missing", firstID)
		}
		srcBefore, ok := tt.Find("kb-src:" + firstID)
		if !ok {
			t.Fatalf("first row source %q missing", firstID)
		}

		hdrRight := closeHdr.X + closeHdr.W
		ftrRight := closeFtr.X + closeFtr.W
		srcRight := srcBefore.X + srcBefore.W
		if d := hdrRight - ftrRight; d < -2 || d > 2 {
			t.Errorf("width=%.0f: header close right=%.1f != footer Close right=%.1f", width, hdrRight, ftrRight)
		}
		if d := srcRight - ftrRight; d < -2 || d > 2 {
			t.Errorf("width=%.0f: row Source right=%.1f != footer Close right=%.1f (trailing gutter?)", width, srcRight, ftrRight)
		}
		for name, r := range map[string]ui.Rect{
			"conflicts": conflictsBtn, "Reset All": resetAll, "Close": closeFtr,
		} {
			if r.H < 27.5 || r.H > 28.5 {
				t.Errorf("width=%.0f: footer %s height=%.1f, want 28", width, name, r.H)
			}
		}
		mid := func(r ui.Rect) float32 { return r.Y + r.H/2 }
		if d := mid(conflictsBtn) - mid(closeFtr); d < -1.5 || d > 1.5 {
			t.Errorf("width=%.0f: conflicts centerY=%.1f != Close centerY=%.1f", width, mid(conflictsBtn), mid(closeFtr))
		}
		if d := mid(countsText) - mid(conflictsBtn); d < -2 || d > 2 {
			t.Errorf("width=%.0f: counts text centerY=%.1f != conflicts centerY=%.1f", width, mid(countsText), mid(conflictsBtn))
		}

		// Hovering the first row must not alter its height or Source x.
		tt.MoveTo(ui.Point{X: rowBefore.X + rowBefore.W/2, Y: rowBefore.Y + rowBefore.H/2})
		tt.Advance(50 * time.Millisecond)
		rowAfter, _ := tt.Find("kb-row:" + firstID)
		srcAfter, _ := tt.Find("kb-src:" + firstID)
		if rowAfter.H != rowBefore.H || srcAfter.X != srcBefore.X || srcAfter.W != srcBefore.W {
			t.Errorf("width=%.0f: hover triggered reflow: rowH %.1f->%.1f src (%.1f,%.1f)->(%.1f,%.1f)",
				width, rowBefore.H, rowAfter.H, srcBefore.X, srcBefore.W, srcAfter.X, srcAfter.W)
		}
	}
	t.Run("wide-1350", func(t *testing.T) { checkRightEdge(t, 1350, 820) })
	t.Run("narrow-600", func(t *testing.T) { checkRightEdge(t, 600, 560) })
}
