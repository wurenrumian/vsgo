package app

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/locales"
	"vsgo/internal/transport"
)

func countCmd(items []pickItem, id string) int {
	n := 0
	for _, it := range items {
		if it.CmdID == id {
			n++
		}
	}
	return n
}

// Empty-query command palette: executed commands lead, labelled Recent, each once.
func TestCommandsPickerRecentsTopAndQueryUnaffected(t *testing.T) {
	a, tt := openTreeApp(t)
	if !a.runCommandByID("workbench.view.search") {
		t.Fatal("runCommandByID(search) = false")
	}
	if !a.runCommandByID("workbench.view.search") {
		t.Fatal("runCommandByID(search) second = false")
	}
	if !a.runCommandByID("workbench.view.explorer") {
		t.Fatal("runCommandByID(explorer) = false")
	}
	wantRecents := []string{"workbench.view.explorer", "workbench.view.search"}
	if !slices.Equal(a.settings.CommandRecents, wantRecents) {
		t.Fatalf("recents = %v, want %v (deduped, newest first)", a.settings.CommandRecents, wantRecents)
	}
	if !slices.Contains(stateSettingKeys(), "commandRecents") {
		t.Errorf("commandRecents must persist via the state partition; stateKeys=%v", stateSettingKeys())
	}
	if slices.Contains(prefsKeys(), "commandRecents") {
		t.Errorf("commandRecents must not be a prefs/schema key; prefsKeys=%v", prefsKeys())
	}
	if a.runCommandByID("workbench.action.showCommands") == false {
		t.Fatal("runCommandByID(showCommands) = false")
	}
	if slices.Contains(a.settings.CommandRecents, "workbench.action.showCommands") {
		t.Errorf("picker opener recorded as recent: %v", a.settings.CommandRecents)
	}
	a.closePicker()
	tt.Advance(100 * time.Millisecond)

	a.openCommandsPicker()
	tt.Advance(150 * time.Millisecond)
	items := a.pickerItems.Peek()
	if len(items) != len(a.commandList()) {
		t.Fatalf("empty-query items = %d, want %d (registry, each once)", len(items), len(a.commandList()))
	}
	if items[0].CmdID != "workbench.view.explorer" || items[1].CmdID != "workbench.view.search" {
		t.Fatalf("top items = %+v / %+v, want explorer then search", items[0], items[1])
	}
	if !items[0].RecentGroup || items[0].Sub != locales.PickerRecent() {
		t.Errorf("top row not labelled recent: %+v", items[0])
	}
	for _, id := range wantRecents {
		if n := countCmd(items, id); n != 1 {
			t.Errorf("cmd %s appears %d times, want 1", id, n)
		}
	}
	labelled := false
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, locales.PickerRecent()) {
			labelled = true
		}
	}
	if !labelled {
		t.Errorf("Recent label not rendered; texts=%q", tt.Texts())
	}

	tt.Type("show search")
	tt.Advance(150 * time.Millisecond)
	items = a.pickerItems.Peek()
	if len(items) == 0 || items[0].CmdID != "workbench.view.search" {
		t.Fatalf("query items = %+v, want Show Search first", items)
	}
	if items[0].RecentGroup {
		t.Errorf("query result carries the recents label: %+v", items[0])
	}
	if n := countCmd(items, "workbench.view.search"); n != 1 {
		t.Errorf("search appears %d times in query results, want 1", n)
	}
}

// Session MRU persists per project: Recent survives the JSON round-trip
// and a cold restore keeps the previous order ahead of restored opens.
func TestRecentFilesPersistInSession(t *testing.T) {
	a, tt := openTreeApp(t)
	a.openRel("README.md", nil, false)
	a.openRel("src/top.go", nil, false)
	a.saveSessionSoon()
	want := []string{"src/top.go", "README.md"}
	key := a.currentSessionKey()
	if got := a.settings.Sessions[key].Recent; !slices.Equal(got, want) {
		t.Fatalf("session Recent = %v, want %v", got, want)
	}
	raw, err := json.Marshal(a.settings)
	if err != nil {
		t.Fatal(err)
	}
	var back Settings
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if got := back.Sessions[key].Recent; !slices.Equal(got, want) {
		t.Fatalf("JSON round-trip Recent = %v, want %v", got, want)
	}
	a.mru = nil
	a.mruVer.Update(func(v int) int { return v + 1 })
	a.restoreSession()
	tt.Advance(100 * time.Millisecond)
	if got := a.mru; !slices.Equal(got, want) {
		t.Fatalf("restored mru = %v, want %v", got, want)
	}
}

func TestDeleteFilePrunesRecentFiles(t *testing.T) {
	a, tt := openTreeApp(t)
	a.openRel("README.md", nil, false)
	a.openRel("src/top.go", nil, false)
	a.openRel("src/sub/deep.go", nil, false)
	a.saveSessionSoon()

	// Deleting a single file prunes it from MRU and persisted Session.Recent.
	a.performDelete("README.md", false, false)
	if !pollUntil(tt, func() bool { return !slices.Contains(a.mru, "README.md") }) {
		t.Fatalf("deleted README.md remained in mru: %v", a.mru)
	}
	key := a.currentSessionKey()
	if slices.Contains(a.settings.Sessions[key].Recent, "README.md") {
		t.Fatalf("deleted README.md remained in Session.Recent: %v", a.settings.Sessions[key].Recent)
	}

	// Pruning a deleted directory drops all descendants while keeping order.
	a.pruneMRU("src/sub")
	want := []string{"src/top.go"}
	if !slices.Equal(a.mru, want) {
		t.Fatalf("mru after folder prune = %v, want %v", a.mru, want)
	}
	if got := a.settings.Sessions[key].Recent; !slices.Equal(got, want) {
		t.Fatalf("Session.Recent after folder prune = %v, want %v", got, want)
	}
}

// Cap 10 keeps the newest, drop the rest.
func TestCommandRecentsCap(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	var ids []string
	for _, c := range a.commandList() {
		if !pickerOpenerCommands[c.ID] {
			ids = append(ids, c.ID)
		}
	}
	for _, id := range ids[:15] {
		a.noteCommandRecent(id)
	}
	got := a.settings.CommandRecents
	if len(got) != 10 {
		t.Fatalf("recents len = %d, want cap 10: %v", len(got), got)
	}
	if got[0] != ids[14] || got[len(got)-1] != ids[5] {
		t.Fatalf("recents = %v, want newest first %q..%q", got, ids[14], ids[5])
	}
	a.noteCommandRecent(ids[14])
	if len(a.settings.CommandRecents) != 10 || a.settings.CommandRecents[0] != ids[14] {
		t.Fatalf("re-push newest changed list: %v", a.settings.CommandRecents)
	}
}

// Empty-query files picker: session MRU still in the project leads (labelled), the rest follows once; a query ignores the section.
func TestFilesPickerRecentsTopAndQueryUnaffected(t *testing.T) {
	dir := writeFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1100, 750)
	tt.Advance(100 * time.Millisecond)

	a.mru = []string{"gone.go", "main.go"}
	a.mruVer.Update(func(v int) int { return v + 1 })
	a.openFilesPicker()
	if !pollUntil(tt, func() bool { return a.fileCandsVer.Peek() > 0 }) {
		t.Fatalf("candidates never arrived; fileCands=%v", a.fileCands)
	}
	tt.Advance(100 * time.Millisecond)

	items := a.pickerItems.Peek()
	if len(items) == 0 {
		t.Fatalf("picker items empty; texts=%q", tt.Texts())
	}
	if items[0].Rel != "main.go" || !items[0].RecentGroup || items[0].Sub != locales.PickerRecent() {
		t.Fatalf("first item = %+v, want main.go labelled recent", items[0])
	}
	counts := map[string]int{}
	for _, it := range items {
		counts[it.Rel]++
	}
	if counts["gone.go"] != 0 {
		t.Errorf("ghost MRU gone.go listed: %v", items)
	}
	for rel, n := range counts {
		if n != 1 {
			t.Errorf("file %s appears %d times, want 1: %+v", rel, n, items)
		}
	}
	if len(items) != len(a.fileCands) {
		t.Errorf("items = %d, want all candidates once (%d): %+v", len(items), len(a.fileCands), items)
	}
	if !tt.HasText(locales.PickerRecent()) {
		t.Errorf("Recent label not rendered; texts=%q", tt.Texts())
	}

	tt.Type("go.m")
	tt.Advance(100 * time.Millisecond)
	items = a.pickerItems.Peek()
	if len(items) == 0 || items[0].Rel != "go.mod" {
		t.Fatalf("query items = %+v, want go.mod first", items)
	}
	for _, it := range items {
		if it.RecentGroup {
			t.Errorf("query result carries the recents label: %+v", it)
		}
	}
}
