package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func kbUnifiedFixture(id, title, cat string, mods ui.Modifiers, key ui.Key) kbUnifiedRow {
	parts := []chordPart{{Mods: mods, Key: key}}
	return kbUnifiedRow{ID: id, Title: title, Category: cat, Parts: parts, ChordText: chordDisplay(parts)}
}

func TestKbByKeySortOrder(t *testing.T) {
	rows := []kbUnifiedRow{
		kbUnifiedFixture("b.shift", "Beta", "File", ui.Shift, ui.KeyA),
		kbUnifiedFixture("z.ctrl", "Zeta", "File", ui.Ctrl, ui.KeyA),
		kbUnifiedFixture("a.ctrl", "Alpha", "File", ui.Ctrl, ui.KeyA),
		kbUnifiedFixture("b.ctrl", "Bravo", "File", ui.Ctrl, ui.KeyB),
		kbUnifiedFixture("a.alt", "Aardvark", "File", ui.Alt, ui.KeyA),
		kbUnifiedFixture("none", "Plain", "File", 0, ui.KeyA),
		{ID: "unassigned.z", Title: "Zulu"},
		{ID: "unassigned.a", Title: "Anna"},
	}
	assigned, unassigned := kbByKeyRows(rows)
	var got []string
	for _, r := range assigned {
		got = append(got, r.ID)
	}
	want := []string{"a.ctrl", "z.ctrl", "b.ctrl", "a.alt", "b.shift", "none"}
	if len(got) != len(want) {
		t.Fatalf("assigned = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("assigned = %v, want %v (ctrl before alt/shift/plain, key, then title)", got, want)
		}
	}
	if len(unassigned) != 2 || unassigned[0].ID != "unassigned.a" || unassigned[1].ID != "unassigned.z" {
		t.Fatalf("unassigned = %+v, want Anna then Zulu at end", unassigned)
	}
	for _, r := range unassigned {
		if r.Parts != nil {
			t.Fatalf("unassigned row carries parts: %+v", r)
		}
	}
}

func TestKbUnifiedConflictAcrossAppAndEditor(t *testing.T) {
	parts := []chordPart{{Mods: ui.Ctrl | ui.Alt, Key: ui.KeyE}}
	appRows := []kbCommandRow{
		{Cmd: Command{ID: "workbench.action.findInFiles", Title: "Find in Files", Category: "Search"},
			Parts: parts, ChordText: chordDisplay(parts), Source: kbSrcUser},
		{Cmd: Command{ID: "workbench.action.files.save", Title: "Save File", Category: "File"},
			Parts: []chordPart{{Mods: ui.Ctrl, Key: ui.KeyS}}, ChordText: "Ctrl+S"},
	}
	edRows := []editorKbRow{
		{ID: "editor.find", Title: "Find", Parts: parts, ChordText: chordDisplay(parts), Source: kbSrcUser},
	}
	rows := kbUnifiedRows(appRows, edRows)
	conflicted := map[string]bool{}
	for _, r := range rows {
		if len(r.ConflictTitles) >= 2 {
			conflicted[r.ID] = true
		}
	}
	if !conflicted["workbench.action.findInFiles"] || !conflicted["editor.find"] || conflicted["workbench.action.files.save"] {
		t.Fatalf("conflicted = %v, rows=%+v", conflicted, rows)
	}
	if c := kbCounts(rows); c.Conflicts != 1 || c.Custom != 2 || c.Total != 3 {
		t.Fatalf("counts = %+v, want total3 custom2 conflicts1", c)
	}
}

func TestKbFilterMatchesTitleIDCategoryAndKey(t *testing.T) {
	rows := []kbUnifiedRow{
		kbUnifiedFixture("workbench.action.files.save", "Save File", "File", ui.Ctrl|ui.Alt, ui.KeyS),
		kbUnifiedFixture("workbench.view.search", "Search", "View", ui.Ctrl|ui.Shift, ui.KeyF),
	}
	cases := []struct {
		query string
		id    string
	}{
		{"save", "workbench.action.files.save"},
		{"workbench.view.search", "workbench.view.search"},
		{"view", "workbench.view.search"},
		{"ctrl+alt+s", "workbench.action.files.save"},
		{"ctrl+shift", "workbench.view.search"},
	}
	for _, tc := range cases {
		got := kbFilterUnified(rows, matchWords(tc.query))
		if len(got) != 1 || got[0].ID != tc.id {
			t.Fatalf("query %q -> %+v, want only %s", tc.query, got, tc.id)
		}
	}
	if got := kbFilterUnified(rows, matchWords("nomatch")); len(got) != 0 {
		t.Fatalf("nomatch query -> %v, want empty", got)
	}
}
func TestKbKeyCapLabels(t *testing.T) {
	got := kbKeyCapLabels(chordPart{Mods: ui.Ctrl | ui.Shift, Key: ui.KeyV})
	want := []string{"Ctrl", "Shift", "V"}
	if len(got) != len(want) {
		t.Fatalf("labels = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("labels = %v, want %v", got, want)
		}
	}
	if got := kbKeyCapName(ui.KeyF12); got != "F12" {
		t.Errorf("F12 cap = %q, want F12", got)
	}
	if got := kbKeyCapName(ui.KeySpace); got != "Space" {
		t.Errorf("Space cap = %q, want Space", got)
	}
}

func TestKbGroupByCategoryStable(t *testing.T) {

	rows := []kbUnifiedRow{
		{ID: "a", Category: "File"},
		{ID: "b", Category: "View"},
		{ID: "c", Category: "File"},
		{ID: "d", Category: "Editor"},
	}
	groups := kbGroupByCategory(rows)
	if len(groups) != 3 || groups[0].Category != "File" || groups[1].Category != "View" || groups[2].Category != "Editor" {
		t.Fatalf("groups = %+v", groups)
	}
	if len(groups[0].Rows) != 2 || groups[0].Rows[0].ID != "a" || groups[0].Rows[1].ID != "c" {
		t.Fatalf("file group = %+v, want stable a,c", groups[0].Rows)
	}
}
