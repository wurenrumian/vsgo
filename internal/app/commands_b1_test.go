package app

import (
	"runtime"
	"testing"

	"github.com/egoist/mygo/ui"
)

// B1 golden table: ID -> default chord (+ EditorHandled). The
// registry is the single source View registers from, so changing a
// default key must update this table in the same commit — drift is
// a red test. Chords are checked against the pre-B1 View
// registrations (the behavior truth source) plus the framework
// editor's native F12 (revealDefinition, EditorHandled).
func TestCommandDefaultChordsGolden(t *testing.T) {
	tabMods := ui.Alt
	if runtime.GOOS == "darwin" {
		tabMods = ui.Cmd
	}
	want := map[string]struct {
		mods          ui.Modifiers
		key           ui.Key
		editorHandled bool
	}{
		"workbench.action.quickOpen":               {ui.Cmd, ui.KeyP, false},
		"workbench.action.showCommands":            {ui.Cmd | ui.Shift, ui.KeyP, false},
		"workbench.view.explorer":                  {ui.Cmd | ui.Shift, ui.KeyE, false},
		"workbench.view.search":                    {ui.Cmd | ui.Shift, ui.KeyF, false},
		"workbench.view.scm":                       {ui.Cmd | ui.Shift, ui.KeyG, false},
		"editor.action.revealDefinition":           {0, ui.KeyF12, true},
		"editor.action.referenceSearch":            {ui.Shift, ui.KeyF12, false},
		"editor.action.goToTypeDefinition":         {0, 0, false},
		"editor.action.goToImplementation":         {ui.Cmd, ui.KeyF12, false},
		"editor.action.goToSourceDefinition":       {0, 0, false},
		"workbench.action.showDocumentSymbols":     {ui.Cmd | ui.Shift, ui.KeyO, false},
		"editor.action.rename":                     {0, ui.KeyF2, false},
		"editor.action.formatDocument":             {ui.Shift | ui.Alt, ui.KeyF, false},
		"editor.action.organizeImports":            {ui.Shift | ui.Alt, ui.KeyO, false},
		"workbench.action.zoomReset":               {ui.Cmd, ui.Key0, false},
		"workbench.action.files.save":              {ui.Cmd, ui.KeyS, false},
		"workbench.action.files.newUntitledFile":   {ui.Cmd, ui.KeyN, false},
		"workbench.action.openSettings":            {ui.Cmd, ui.KeyComma, false},
		"workbench.action.zoomIn":                  {ui.Cmd, ui.KeyEqual, false},
		"workbench.action.zoomOut":                 {ui.Cmd, ui.KeyMinus, false},
		"editor.action.toggleWordWrap":             {ui.Alt, ui.KeyZ, false},
		"workbench.action.navigateBack":            {ui.Alt, ui.KeyLeft, false},
		"workbench.action.navigateForward":         {ui.Alt, ui.KeyRight, false},
		"workbench.action.toggleProblemsPanel":     {ui.Cmd | ui.Shift, ui.KeyM, false},
		"workbench.action.closeActiveEditor":       {ui.Cmd, ui.KeyW, false},
		"workbench.action.gotoLine":                {ui.Ctrl, ui.KeyG, false},
		"workbench.action.toggleSidebarVisibility": {ui.Cmd, ui.KeyB, false},
		"workbench.action.activateProject1":        {ui.Ctrl | ui.Alt, ui.Key1, false},
		"workbench.action.activateProject2":        {ui.Ctrl | ui.Alt, ui.Key2, false},
		"workbench.action.activateProject3":        {ui.Ctrl | ui.Alt, ui.Key3, false},
		"workbench.action.activateProject4":        {ui.Ctrl | ui.Alt, ui.Key4, false},
		// Batch20 W1: stash four (T-0019 余项, no chords) and the
		// tab trio + saveAs (T-0040 余三项).
		"git.stash":                       {0, 0, false},
		"git.stashApply":                  {0, 0, false},
		"git.stashPop":                    {0, 0, false},
		"git.stashDrop":                   {0, 0, false},
		"workbench.action.replaceInFiles": {ui.Cmd | ui.Shift, ui.KeyH, false},
		"workbench.action.openNextRecentlyUsedEditorInGroup":     {ui.Ctrl, ui.KeyTab, false},
		"workbench.action.openPreviousRecentlyUsedEditorInGroup": {ui.Ctrl | ui.Shift, ui.KeyTab, false},
		"workbench.action.nextEditor":                            {ui.Ctrl, ui.KeyPageDown, false},
		"workbench.action.previousEditor":                        {ui.Ctrl, ui.KeyPageUp, false},
		"workbench.action.reopenClosedEditor":                    {ui.Cmd | ui.Shift, ui.KeyT, false},
		"workbench.action.files.saveAs":                          {ui.Cmd | ui.Shift, ui.KeyS, false},
		// Batch25 W1 split + Markdown preview tab.
		"workbench.action.splitEditorRight":                 {ui.Cmd, ui.KeyBackslash, false},
		"workbench.action.closeSplitEditor":                 {0, 0, false},
		"workbench.action.focusFirstEditorGroup":            {0, 0, false},
		"workbench.action.focusSecondEditorGroup":           {0, 0, false},
		"workbench.action.focusGroup1":                      {ui.Ctrl, ui.Key1, false},
		"workbench.action.focusGroup2":                      {ui.Ctrl, ui.Key2, false},
		"workbench.action.focusGroup3":                      {ui.Ctrl, ui.Key3, false},
		"workbench.action.focusGroup4":                      {ui.Ctrl, ui.Key4, false},
		"workbench.action.activateTab1":                     {tabMods, ui.Key1, false},
		"workbench.action.activateTab2":                     {tabMods, ui.Key2, false},
		"workbench.action.activateTab3":                     {tabMods, ui.Key3, false},
		"workbench.action.activateTab4":                     {tabMods, ui.Key4, false},
		"workbench.action.activateTab5":                     {tabMods, ui.Key5, false},
		"workbench.action.activateTab6":                     {tabMods, ui.Key6, false},
		"workbench.action.activateTab7":                     {tabMods, ui.Key7, false},
		"workbench.action.activateTab8":                     {tabMods, ui.Key8, false},
		"workbench.action.activateTab9":                     {tabMods, ui.Key9, false},
		"workbench.action.toggleEditorGroupLayout":          {ui.Shift | ui.Alt, ui.Key0, false},
		"workbench.action.openToSide":                       {ui.Ctrl, ui.KeyEnter, true},
		"editor.action.markdownPreviewTab":                  {0, 0, false},
		"editor.action.markdownPreview":                     {0, 0, false},
		"editor.action.markdownPreviewToSide":               {ui.Cmd | ui.Shift, ui.KeyV, false},
		"workbench.action.newWindow":                        {ui.Cmd | ui.Shift, ui.KeyN, false},
		"editor.action.nextMarker":                          {0, ui.KeyF8, false},
		"editor.action.prevMarker":                          {ui.Shift, ui.KeyF8, false},
		"workbench.action.files.copyPath":                   {ui.Shift | ui.Alt, ui.KeyC, false},
		"workbench.action.files.copyRelativePath":           {0, 0, false},
		"workbench.action.revealInOSFileManager":            {ui.Cmd | ui.Alt, ui.KeyR, false},
		"workbench.action.openRecentProject":                {ui.Cmd, ui.KeyR, false},
		"workbench.action.files.saveAll":                    {ui.Cmd | ui.Alt, ui.KeyS, false},
		"workbench.action.moveEditorToNextGroup":            {ui.Cmd | ui.Alt, ui.KeyRight, false},
		"workbench.action.moveEditorToPreviousGroup":        {ui.Cmd | ui.Alt, ui.KeyLeft, false},
		"workbench.action.moveTabLeftInGroup":               {ui.Cmd | ui.Shift, ui.KeyPageUp, false},
		"workbench.action.moveTabRightInGroup":              {ui.Cmd | ui.Shift, ui.KeyPageDown, false},
		"workbench.action.splitEditorLeft":                  {0, 0, false},
		"workbench.action.splitEditorUp":                    {0, 0, false},
		"workbench.action.toggleFullScreen":                 {0, ui.KeyF11, false},
		"workbench.action.activateLastTabInGroup":           {ui.Alt, ui.Key0, false},
		"git.stageActiveFile":                               {0, 0, false},
		"git.unstageActiveFile":                             {0, 0, false},
		"git.stageAll":                                      {0, 0, false},
		"git.unstageAll":                                    {0, 0, false},
		"git.commit":                                        {0, 0, false},
		"editor.action.insertCursorAtEndOfEachLineSelected": {ui.Shift | ui.Alt, ui.KeyI, false},
		"workbench.action.files.openFile":                   {ui.Cmd, ui.KeyO, false},
		"editor.action.quickFix":                            {ui.Cmd, ui.KeyPeriod, false},
		"editor.action.formatSelection":                     {0, 0, false},
		"workbench.action.showAllSymbols":                   {ui.Cmd, ui.KeyT, false},
		"editor.action.showHover":                           {0, 0, false},
	}
	a := New()
	cmds := a.commandList()
	byID := map[string]Command{}
	for _, c := range cmds {
		byID[c.ID] = c
	}
	for id, w := range want {
		c, ok := byID[id]
		if !ok {
			t.Errorf("golden command %q missing from registry", id)
			continue
		}
		if c.DefaultMods != w.mods || c.DefaultKey != w.key || c.EditorHandled != w.editorHandled {
			t.Errorf("%s chord = (%v,%v,editorHandled=%v), want (%v,%v,%v)",
				id, c.DefaultMods, c.DefaultKey, c.EditorHandled, w.mods, w.key, w.editorHandled)
		}
		if got, exp := c.KeybindingText(), ui.ShortcutText(w.mods, w.key); got != exp {
			t.Errorf("%s KeybindingText() = %q, want ui.ShortcutText %q", id, got, exp)
		}
	}
	// Reverse: no registry entry may carry a default chord outside
	// the golden table (findInFiles is the known zero-chord alias
	// of view.search), and chord-less entries render "".
	loopChords := map[[2]any]string{}
	for _, c := range cmds {
		if _, ok := want[c.ID]; !ok && c.DefaultKey != 0 {
			t.Errorf("%s has default chord (%v,%v) but is not in the golden table", c.ID, c.DefaultMods, c.DefaultKey)
		}
		if c.DefaultKey == 0 {
			if got := c.KeybindingText(); got != "" {
				t.Errorf("%s KeybindingText() = %q, want \"\" for no default chord", c.ID, got)
			}
			continue
		}
		if c.EditorHandled {
			continue // native editor chord: excluded from loop uniqueness
		}
		chord := [2]any{c.DefaultMods, c.DefaultKey}
		if prev, dup := loopChords[chord]; dup {
			t.Errorf("loop-registered chord %q claimed by both %s and %s", c.KeybindingText(), prev, c.ID)
		}
		loopChords[chord] = c.ID
	}
}

// The three component-level Escape bindings: owner order matters
// (later registration wins the shared chord), and the table must
// stay exactly the settings-panel / keybindings-page /
// markdown-preview triple View registers from.
func TestEscShortcutOccupancy(t *testing.T) {
	a := New()
	esc := a.escShortcutOccupancy()
	if len(esc) != 4 {
		t.Fatalf("escShortcutOccupancy() has %d entries, want 4", len(esc))
	}
	wantOwners := []string{"settingsPanel", "keybindingsPage", "markdownPreview", "diffView"}
	for i, e := range esc {
		if e.Owner != wantOwners[i] {
			t.Errorf("esc[%d].Owner = %q, want %q", i, e.Owner, wantOwners[i])
		}
		if e.Mods != 0 || e.Key != ui.KeyEscape {
			t.Errorf("esc[%d] chord = (%v,%v), want (0,KeyEscape)", i, e.Mods, e.Key)
		}
		if e.Run == nil {
			t.Errorf("esc[%d] (%s) has nil Run", i, e.Owner)
		}
	}
}
