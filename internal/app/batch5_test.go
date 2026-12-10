package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/lsp"
)

// T-0032①: location rows are "basename:line" (":col" when a line
// holds several places or the result is references), deduped by
// (path, line, col), with the directory as Sub — project-relative
// inside, absolute outside. The full file:// URI never titles a row.
func TestLocationPickItemsLabelsDedupeAndDirs(t *testing.T) {
	a, _ := openTreeApp(t)
	uriToRel := a.proj.T.URIToRel
	relURI := func(rel string) string { return a.proj.T.RelURI(rel) }
	outURI := a.proj.T.AbsURI("/outside/pkg/strings.go")

	locs := []lsp.Location{
		{URI: relURI("src/sub/deep.go"), Line: 2, Character: 5},
		{URI: relURI("src/sub/deep.go"), Line: 2, Character: 10}, // same line: gets a column
		{URI: relURI("src/sub/deep.go"), Line: 2, Character: 5},  // exact duplicate: dropped
		{URI: relURI("src/top.go"), Line: 0, Character: 0},
		{URI: relURI("README.md"), Line: 0, Character: 3},
		{URI: outURI, Line: 41, Character: 7},
	}
	items := locationPickItems(locs, false, uriToRel)
	if len(items) != 5 {
		t.Fatalf("items = %d, want 5 after dedupe: %+v", len(items), items)
	}
	want := []struct{ title, sub, rel string }{
		{"deep.go:3:6", "src/sub", "src/sub/deep.go"},
		{"deep.go:3:11", "src/sub", "src/sub/deep.go"},
		{"top.go:1", "src", "src/top.go"},
		{"README.md:1", ".", "README.md"},
		{"strings.go:42", "/outside/pkg", ""},
	}
	for i, w := range want {
		it := items[i]
		if it.Title != w.title || it.Sub != w.sub || it.Rel != w.rel {
			t.Errorf("row %d = {Title:%q Sub:%q Rel:%q}, want {%q %q %q}", i, it.Title, it.Sub, it.Rel, w.title, w.sub, w.rel)
		}
		if it.Loc == nil {
			t.Errorf("row %d: Loc nil, choosing it must jump", i)
		}
	}
	// References: every row carries its column, even a lone one.
	refs := locationPickItems(locs[:1], true, uriToRel)
	if len(refs) != 1 || refs[0].Title != "deep.go:3:6" {
		t.Errorf("references row = %+v, want deep.go:3:6", refs)
	}
	// The app wiring (project transport) agrees with the helper,
	// and the outside row keeps Rel empty so jumpToLocation's
	// outside-project refusal (③, unchanged) still owns it.
	a.openLocationsPicker(locs)
	if len(a.locItems) != 5 || a.locItems[4].Title != "strings.go:42" || a.locItems[4].Sub != "/outside/pkg" {
		t.Errorf("locItems = %+v", a.locItems)
	}
	a.closePicker()
}

// T-0032②: Esc closes the picker (and the settings panel) even
// when the keyboard focus is not in its Filter/search field —
// the framework OverlayShortcut path, not the field's OnKey.
// The Filter-local Esc and arrows/Enter keep working (the
// focused element takes its keys before the overlay shortcut).
func TestPickerAndSettingsEscapeWithoutFilterFocus(t *testing.T) {
	a, tt := openTreeApp(t)
	a.openRel("src/sub/deep.go", nil, false)
	tt.Advance(150 * time.Millisecond)

	locs := []lsp.Location{
		{URI: a.proj.T.RelURI("src/sub/deep.go"), Line: 2, Character: 0},
		{URI: a.proj.T.RelURI("src/top.go"), Line: 0, Character: 0},
	}
	a.openLocationsPicker(locs)
	tt.Advance(100 * time.Millisecond)
	if !a.pickerOpen.Peek() {
		t.Fatal("picker did not open")
	}
	// Focus somewhere that is not the Filter: back in the editor
	// (the user clicked into it while the card floats). The
	// framework gives the key to the focused element first and
	// the overlay shortcut what it leaves (ui/inputmore.go) —
	// the editor leaves Escape, a focused button does not —
	// so this is the realistic "focus left the Filter" case.
	a.editorEl.Focus()
	tt.Advance(50 * time.Millisecond)
	if !a.editorEl.Focused() || a.pickerInputEl.Focused() {
		t.Fatalf("precondition: editorFocused=%v filterFocused=%v, want editor only",
			a.editorEl.Focused(), a.pickerInputEl.Focused())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(100 * time.Millisecond)
	if a.pickerOpen.Peek() {
		t.Fatal("Esc outside the Filter did not close the picker")
	}

	// Filter-local Esc still closes (reopen: focus returns to it).
	a.openLocationsPicker(locs)
	tt.Advance(100 * time.Millisecond)
	tt.Key(0, ui.KeyEscape)
	tt.Advance(100 * time.Millisecond)
	if a.pickerOpen.Peek() {
		t.Fatal("Esc in the Filter did not close the picker")
	}

	// Tree-focused Escape closes too (focus on a list row).
	a.openLocationsPicker(locs)
	tt.Advance(100 * time.Millisecond)
	if err := tt.Focus("src"); err != nil {
		t.Fatalf("focus tree row: %v", err)
	}
	if a.pickerInputEl.Focused() {
		t.Fatal("precondition: Filter still focused")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(100 * time.Millisecond)
	if a.pickerOpen.Peek() {
		t.Fatal("Esc with tree focus did not close the picker")
	}

	// Settings panel: same pattern.
	a.openSettings()
	tt.Advance(100 * time.Millisecond)
	if !a.settingsOpen.Peek() {
		t.Fatal("settings did not open")
	}
	a.editorEl.Focus()
	tt.Advance(50 * time.Millisecond)
	if !a.editorEl.Focused() || a.settingsInputEl.Focused() {
		t.Fatalf("precondition: editorFocused=%v settingsFocused=%v, want editor only",
			a.editorEl.Focused(), a.settingsInputEl.Focused())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(100 * time.Millisecond)
	if a.settingsOpen.Peek() {
		t.Fatal("Esc outside the settings field did not close the panel")
	}
}

// T-0033: the Explorer header is the project row plus its hover
// icon bar (new file/folder, refresh, collapse all) — the old
// always-visible text row (New File / New Folder / Reveal /
// Refresh / Collapse) is gone, and the icons are wired: Collapse
// really collapses.
func TestExplorerHoverIconBar(t *testing.T) {
	a, tt := openTreeApp(t)
	tips := []string{
		"New File in the selected folder",
		"New Folder in the selected folder",
		"Refresh Explorer (re-read the tree and git status)",
		"Collapse All Folders",
	}
	for _, tip := range tips {
		if _, ok := tt.Find(tip); !ok {
			t.Errorf("explorer icon %q not found; texts=%q", tip, tt.Texts())
		}
	}
	for _, gone := range []string{"New File", "New Folder", "Reveal", "Refresh", "Collapse"} {
		if tt.HasExactText(gone) {
			t.Errorf("old Explorer text button %q still shown; texts=%q", gone, tt.Texts())
		}
	}
	// Wired, not decorative: collapse clears the expanded folders.
	// (Expand by clicking, as a user does: writing treeOpen from
	// the test goroutine re-renders folder icons outside a
	// window context.)
	if err := tt.Click("src"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(50 * time.Millisecond)
	if !a.treeOpen.Has("src") {
		t.Fatalf("precondition: src not expanded; texts=%q", tt.Texts())
	}
	if err := tt.Hover("Collapse All Folders"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Collapse All Folders"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if a.treeOpen.Has("src") {
		t.Error("Collapse All icon did not collapse the tree")
	}
	// Reveal left the header but stays on its command.
	if _, ok := a.commandByID("workbench.action.revealInExplorer"); !ok {
		t.Error("workbench.action.revealInExplorer command missing")
	}
}
