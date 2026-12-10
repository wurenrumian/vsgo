package app

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/procutil"
)

// Command is one entry of the command registry (T-0016): a stable
// VS Code-style ID, a palette title, an optional category for fuzzy
// search, the default keybinding as structured modifiers+key, and
// the action. This registry is the single source for defaults:
// View registers ui.Shortcut from these fields (see View), the
// palette/menus render hints via KeybindingText, and
// keybindings.json rows dispatch through Run. DefaultKey == 0
// means no default chord. EditorHandled marks a chord the
// framework editor already binds natively (see revealDefinition):
// the fields still record the real key for display and for B2's
// occupancy table, but the View registration loop skips it so the
// editor's own handling is never double-registered or preempted.
type Command struct {
	ID       string
	Title    string
	Category string
	// DefaultMods/DefaultKey are the default chord (ui.Cmd is Ctrl
	// off macOS); DefaultKey == 0 means no default chord.
	DefaultMods ui.Modifiers
	DefaultKey  ui.Key
	// EditorHandled: the framework editor binds this chord
	// natively; display-only in the registry, never loop-registered.
	EditorHandled bool
	Run           func()
}

// KeybindingText renders the default chord as menus/palette show
// it, via the framework generator (ui.ShortcutText: "Ctrl+Shift+P"
// off macOS, symbol form on macOS). "" when there is no default.
func (c Command) KeybindingText() string {
	if c.DefaultKey == 0 {
		return ""
	}
	return ui.ShortcutText(c.DefaultMods, c.DefaultKey)
}

// commandKeyText is KeybindingText by registry ID ("" if unknown):
// the one way tooltip/menu hints in the chrome get a chord, so no
// hand-written keybinding string can drift from the registry.
func (a *App) commandKeyText(id string) string {
	c, ok := a.commandByID(id)
	if !ok {
		return ""
	}
	return c.KeybindingText()
}

// commandList is the registry: every user action that already has a
// handler, under its VS Code command ID. DefaultMods/DefaultKey are
// the single source for the ui.Shortcut registrations View loops
// over below (ui.Cmd is Ctrl off macOS); entries without a default
// chord leave DefaultKey zero. Audit notes (B1, 2026-12-10):
//   - findInFiles and view.search run the identical action
//     (setActivity "search"); only view.search owns the
//     Cmd+Shift+F default so the registration loop stays unique.
//     Both IDs stay for keybindings.json compatibility (a user row
//     can still bind either ID to its own chord).
//   - revealDefinition's F12 is bound natively by the framework
//     editor (DefaultBindings: F12 -> GoToDefinition, routed to
//     gotoDefinition via wireEditor's OnDefinition), so it is
//     EditorHandled: recorded for display/B2, never registered here.
//   - navigateBack/Forward (Alt+Left/Right) share their chords with
//     the editor's word/subword motion; the focused editor takes
//     those keys first (engine key chain runs before shortcuts), so
//     the window-level registration only fires outside the editor —
//     exactly the pre-registry View behavior, preserved.
//   - openSettings' chord action is toggleSettings (the old View
//     registration), so Run toggles: with the panel closed (the
//     palette's normal case) identical to openSettings, and the
//     chord still closes an open panel instead of re-opening it.
func (a *App) commandList() []Command {
	revealDef := func() {
		if d := a.activeDoc(); d != nil {
			a.gotoDefinition(d, d.State.Cursor())
		}
	}
	findRefs := func() {
		if d := a.activeDoc(); d != nil {
			a.findReferences(d, d.State.Cursor())
		}
	}
	return []Command{
		{ID: "workbench.action.quickOpen", Title: "Quick Open File…", Category: "File", DefaultMods: ui.Cmd, DefaultKey: ui.KeyP,
			Run: func() { a.openFilesPicker() }},
		{ID: "workbench.action.showCommands", Title: "Show Command Palette", Category: "Workbench", DefaultMods: ui.Cmd | ui.Shift, DefaultKey: ui.KeyP,
			Run: func() { a.openCommandsPicker() }},
		// No default chord: view.search owns Cmd+Shift+F (both run
		// setActivity "search"); see the audit note above.
		{ID: "workbench.action.findInFiles", Title: "Find in Files", Category: "Search",
			Run: func() { a.setActivity("search") }},
		{ID: "workbench.action.files.openFolder", Title: "Open Folder…", Category: "File",
			Run: func() { a.openFolder() }},
		// Explicit local escape hatch from a remote session:
		// openFolder dispatches to the remote browser while a
		// remote marker is present, so leaving for a local folder
		// needs its own command.
		{ID: "workbench.action.files.openLocalFolder", Title: "Open Local Folder…", Category: "File",
			Run: func() { a.openLocalFolder() }},
		{ID: "workbench.action.remote.showConnectionDialog", Title: "Connect to SSH…", Category: "Remote",
			Run: func() { a.sshOpen.Set(!a.sshOpen.Peek()) }},
		// Remote session (T-0025): no default chord on purpose; the
		// palette and the status-bar chip / banner buttons reach them.
		{ID: "workbench.action.remote.disconnect", Title: "Remote: Disconnect from SSH Host", Category: "Remote",
			Run: func() { a.remoteDisconnect() }},
		{ID: "workbench.action.remote.reconnect", Title: "Remote: Reconnect to SSH Host", Category: "Remote",
			Run: func() { a.remoteReconnect() }},
		{ID: "workbench.action.remote.closeRemote", Title: "Remote: Close Remote Window", Category: "Remote",
			Run: func() { a.clearRemoteProject() }},
		{ID: "workbench.view.explorer", Title: "View: Show Explorer", Category: "View", DefaultMods: ui.Cmd | ui.Shift, DefaultKey: ui.KeyE,
			Run: func() { a.setActivity("explorer") }},
		{ID: "workbench.view.search", Title: "View: Show Search", Category: "View", DefaultMods: ui.Cmd | ui.Shift, DefaultKey: ui.KeyF,
			Run: func() { a.setActivity("search") }},
		{ID: "workbench.view.scm", Title: "View: Show Source Control", Category: "View", DefaultMods: ui.Cmd | ui.Shift, DefaultKey: ui.KeyG,
			Run: func() { a.setActivity("git") }},
		{ID: "git.fetch", Title: "Git: Fetch From All Remotes", Category: "Git",
			Run: func() { a.gitFetch() }},
		{ID: "git.pull", Title: "Git: Pull (Fast-Forward)", Category: "Git",
			Run: func() { a.gitPull() }},
		{ID: "git.push", Title: "Git: Push", Category: "Git",
			Run: func() { a.gitPush() }},
		{ID: "git.checkout", Title: "Git: Switch Branch…", Category: "Git",
			Run: func() {
				a.setActivity("git")
				if !a.branchPanel.Peek() {
					a.toggleBranchPanel()
				}
			}},
		{ID: "git.blame", Title: "Git: Blame Current File", Category: "Git",
			Run: func() { a.blameCurrentFile() }},
		// EditorHandled: the framework editor binds F12 natively
		// (DefaultBindings GoToDefinition -> wireEditor
		// OnDefinition -> gotoDefinition); registering a window
		// Shortcut too would be dead in the editor and newly fire
		// outside it. See EditorHandled on Command.
		{ID: "editor.action.revealDefinition", Title: "Go to Definition", Category: "Editor", DefaultKey: ui.KeyF12, EditorHandled: true,
			Run: revealDef},
		{ID: "editor.action.referenceSearch", Title: "Find All References", Category: "Editor", DefaultMods: ui.Shift, DefaultKey: ui.KeyF12,
			Run: findRefs},
		{ID: "workbench.action.showDocumentSymbols", Title: "Go to Symbol in File…", Category: "Editor", DefaultMods: ui.Cmd | ui.Shift, DefaultKey: ui.KeyO,
			Run: func() { a.OpenOutline() }},
		{ID: "editor.action.rename", Title: "Rename Symbol", Category: "Editor", DefaultKey: ui.KeyF2,
			Run: func() { a.BeginRename() }},
		{ID: "editor.action.formatDocument", Title: "Format Document", Category: "Editor", DefaultMods: ui.Shift | ui.Alt, DefaultKey: ui.KeyF,
			Run: func() { a.FormatActive() }},
		{ID: "editor.action.markdownPreview", Title: "Markdown: Preview", Category: "Editor",
			Run: func() { a.toggleMarkdownPreview() }},
		{ID: "workbench.action.revealInExplorer", Title: "File: Reveal in Explorer", Category: "File",
			Run: func() { a.revealInExplorer() }},
		{ID: "editor.action.toggleWordWrap", Title: "View: Toggle Word Wrap", Category: "Editor", DefaultMods: ui.Alt, DefaultKey: ui.KeyZ,
			Run: func() { a.toggleWordWrap() }},
		{ID: "workbench.action.files.save", Title: "Save File", Category: "File", DefaultMods: ui.Cmd, DefaultKey: ui.KeyS,
			Run: func() { a.SaveActive() }},
		{ID: "workbench.action.closeActiveEditor", Title: "Close Active Editor", Category: "File", DefaultMods: ui.Cmd, DefaultKey: ui.KeyW,
			Run: func() {
				if rel := a.activeRel.Peek(); rel != "" {
					a.CloseDoc(rel)
				}
			}},
		// T-0040: openLinePicker existed (status-bar Ln/Col click);
		// Ctrl+G is its chord (explicit ui.Ctrl: macOS Cmd+G is the
		// editor's FindNext, Ctrl+G stays Go to Line there too).
		{ID: "workbench.action.gotoLine", Title: "Go to Line/Column…", Category: "Editor", DefaultMods: ui.Ctrl, DefaultKey: ui.KeyG,
			Run: func() { a.openLinePicker() }},
		// T-0040: the manual sidebar toggle already exists as
		// setSidebarVisible (settings panel path: noteManualSidebar +
		// persisted sidebarHidden + signal sync in applySettingsKey);
		// toggleSidebarManual reuses that chain verbatim.
		{ID: "workbench.action.toggleSidebarVisibility", Title: "View: Toggle Primary Side Bar", Category: "View", DefaultMods: ui.Cmd, DefaultKey: ui.KeyB,
			Run: func() { a.toggleSidebarManual() }},
		// T-0040: no default chord (VS Code's Ctrl+K S is a chord the
		// window layer cannot register, spike §1); palette-reachable.
		{ID: "workbench.action.files.saveAll", Title: "Save All", Category: "File",
			Run: func() { a.saveAllDocs() }},
		{ID: "workbench.action.toggleTheme", Title: "Preferences: Toggle Theme", Category: "View",
			Run: func() { a.toggleTheme() }},
		// Run toggles (see audit note): the chord's old View action
		// was toggleSettings; openSettings alone would stop the
		// chord closing an open panel.
		{ID: "workbench.action.openSettings", Title: "Preferences: Open Settings", Category: "Preferences", DefaultMods: ui.Cmd, DefaultKey: ui.KeyComma,
			Run: func() { a.toggleSettings() }},
		{ID: "workbench.action.openFolderSettings", Title: "Open Folder Settings (.vsgo/settings.json)", Category: "Preferences",
			Run: func() { a.openFolderSettings() }},
		{ID: "workbench.action.openUserSettings", Title: "Open User Settings (settings.json)", Category: "Preferences",
			Run: func() { a.openUserSettingsFile() }},
		{ID: "workbench.action.openKeybindings", Title: "Preferences: Open Keyboard Shortcuts", Category: "Preferences",
			Run: func() { a.openKeybindingsPage() }},
		{ID: "workbench.action.openKeybindingsFile", Title: "Preferences: Open Keyboard Shortcuts (JSON)", Category: "Preferences",
			Run: func() { a.openKeybindingsFile() }},
		{ID: "workbench.action.zoomIn", Title: "Zoom In", Category: "View", DefaultMods: ui.Cmd, DefaultKey: ui.KeyEqual,
			Run: func() { a.zoomBy(1) }},
		{ID: "workbench.action.zoomOut", Title: "Zoom Out", Category: "View", DefaultMods: ui.Cmd, DefaultKey: ui.KeyMinus,
			Run: func() { a.zoomBy(-1) }},
		{ID: "workbench.action.zoomReset", Title: "Reset Zoom", Category: "View", DefaultMods: ui.Cmd, DefaultKey: ui.Key0,
			Run: func() { a.resetZoom() }},
		{ID: "workbench.action.showErrors", Title: "View: Show Errors", Category: "View",
			Run: func() { a.toggleErrors() }},
		// B1 gap-fill: these chords were registered in View without
		// a registry entry; now named commands (palette + user
		// keybindings.json rows can reach them too).
		{ID: "workbench.action.navigateBack", Title: "Go Back", Category: "Editor", DefaultMods: ui.Alt, DefaultKey: ui.KeyLeft,
			Run: func() { a.jumpBy(-1) }},
		{ID: "workbench.action.navigateForward", Title: "Go Forward", Category: "Editor", DefaultMods: ui.Alt, DefaultKey: ui.KeyRight,
			Run: func() { a.jumpBy(1) }},
		{ID: "workbench.action.toggleProblemsPanel", Title: "View: Show Problems", Category: "View", DefaultMods: ui.Cmd | ui.Shift, DefaultKey: ui.KeyM,
			Run: func() { a.toggleProblems() }},
	}
}

// commandByID finds a registry entry by ID.
func (a *App) commandByID(id string) (Command, bool) {
	for _, c := range a.commandList() {
		if c.ID == id {
			return c, true
		}
	}
	return Command{}, false
}

// runCommandByID runs the registry entry id, reporting whether it exists.
func (a *App) runCommandByID(id string) bool {
	c, ok := a.commandByID(id)
	if !ok || c.Run == nil {
		return false
	}
	c.Run()
	return true
}

// toggleSidebarManual is the manual primary-sidebar toggle behind
// Ctrl+B / the palette (T-0040): it reuses setSidebarVisible, the
// settings panel's existing manual path, so noteManualSidebar
// (kills narrow auto-restore), the persisted sidebarHidden pref
// and the sidebarVisible signal sync all stay the one chain. The
// narrow-window auto-hide in applyNarrowSidebar is untouched.
func (a *App) toggleSidebarManual() {
	a.setSidebarVisible(!a.sidebarVisible.Peek())
}

// saveAllDocs saves every modified open doc through saveDoc (the
// per-doc path: LSP DidSave, git/search refresh). Nil bufs (no
// project yet) is a no-op. Clean and image docs are skipped, as
// VS Code's Save All only writes dirty files.
func (a *App) saveAllDocs() {
	if a.bufs == nil {
		return
	}
	for _, d := range a.bufs.Docs() {
		if d.IsImage || !d.Buffer.Modified() {
			continue
		}
		a.saveDoc(d)
	}
}

// pickItemsFromCommands adapts the registry to picker rows: the
// keybinding rides along for the row's right-aligned hint, and the
// search text folds in category and ID so "view search" finds it.
func pickItemsFromCommands(cmds []Command) []pickItem {
	items := make([]pickItem, 0, len(cmds))
	for _, c := range cmds {
		items = append(items, pickItem{
			ID:         "cmd:" + c.ID,
			Title:      c.Title,
			Keybinding: c.KeybindingText(),
			CmdID:      c.ID,
			Search:     c.Category + " " + c.Title + " " + c.ID,
		})
	}
	return items
}

// escShortcut is one component-level Escape binding: an owner name
// plus the chord and action View registers for it. These stay out
// of the command registry (component semantics, not commands) but
// are listed here so registration and B2's occupancy/conflict
// table share one data source and cannot drift.
type escShortcut struct {
	Owner string
	Mods  ui.Modifiers
	Key   ui.Key
	Run   func()
}

// escShortcutOccupancy lists the global Escape registrations, in
// registration order (later registration wins a shared chord in
// the framework, so order is part of the behavior): the settings
// panel first — a focused button consumes Escape before the card's
// OverlayShortcut, so the panel needs this global binding as the
// reliable path — then the Keyboard Shortcuts page (B3, same
// layered-before-markdown position; the page and the settings
// panel are mutually exclusive, so the pairing never stacks in
// practice), then the markdown preview close.
func (a *App) escShortcutOccupancy() []escShortcut {
	return []escShortcut{
		{Owner: "settingsPanel", Mods: 0, Key: ui.KeyEscape, Run: func() {
			if a.settingsOpen.Peek() {
				a.closeSettings()
			}
		}},
		{Owner: "keybindingsPage", Mods: 0, Key: ui.KeyEscape, Run: func() {
			if a.kbPageOpen.Peek() {
				a.closeKeybindingsPage()
			}
		}},
		{Owner: "markdownPreview", Mods: 0, Key: ui.KeyEscape, Run: func() {
			if a.mdPreview.Peek() {
				a.mdPreview.Set(false)
			}
		}},
	}
}

// --- keybindings.json (VS Code format, T-0016) ---

// keybindingFileEntry is one VS Code keybindings.json row. Args is
// parsed but deferred: registry commands take no arguments yet.
type keybindingFileEntry struct {
	Key     string          `json:"key"`
	Command string          `json:"command"`
	When    string          `json:"when,omitempty"`
	Args    json.RawMessage `json:"args,omitempty"`
}

// resolvedKeybinding is a validated binding ready to register as a
// ui.Shortcut. Remove marks a "-command" unbind row.
type resolvedKeybinding struct {
	Mods      ui.Modifiers
	Key       ui.Key
	CommandID string
	Remove    bool
}

// keybindingsPath resolves keybindings.json like settingsPath does
// (settings.go): $VSGO_KEYBINDINGS wins; otherwise the file sits
// next to settings.json, so a test that points $VSGO_SETTINGS at a
// temp file also scopes keybindings there; where settings are
// disabled (under `go test` without the env), there is none.
func keybindingsPath() string {
	if p := os.Getenv("VSGO_KEYBINDINGS"); p != "" {
		return p
	}
	sp := settingsPath()
	if sp == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(sp), "keybindings.json")
}

// --- keybinding model (B2) ---
//
// Framework spike (mygo v1.0.0-beta.9, conclusions):
//  1. ui.Shortcut is single-chord only: Shortcut(mods, key, fn)
//     (ui/input.go:121) stores one mods+key pair and shortcutFor
//     (ui/input.go:516) scans newest-first for an exact pair. No
//     sequence exists, and ui.KeyShortcut (ui/shortcutrecorder.go:21)
//     is likewise single. App-level two-part chords are therefore
//     parsed/classified/counted but NOT registered (no chord engine).
//  2. editor.Binding (ui/editor/keymap.go:188) carries ThenMods/
//     ThenKey: a two-part chord is ONE binding, and
//     DefaultBindings encodes e.g. Cmd+K Cmd+Z that way
//     (keymap.go macCodeBindings). Editor.* two-part rows register.
//  3. State.Bindings overlay: keymap.lookup (keymap.go:~355) tries
//     the app list before defaults; within a list the FIRST match
//     wins (a Then chord on the first key only sets `prefix` and
//     keeps scanning, so a later single on that key preempts it).

// chordPart is one segment of a VS Code key ("ctrl+k" in "ctrl+k ctrl+s").
type chordPart struct {
	Mods ui.Modifiers
	Key  ui.Key
}

// parseKeybindingChord splits a VS Code key on whitespace into 1-2
// segments, each parsed by parseKeybindingKey. More than two
// segments, or any segment failing, reports ok=false.
func parseKeybindingChord(key string) ([]chordPart, bool) {
	fields := strings.Fields(key)
	if len(fields) == 0 || len(fields) > 2 {
		return nil, false
	}
	parts := make([]chordPart, 0, len(fields))
	for _, f := range fields {
		mods, k, ok := parseKeybindingKey(f)
		if !ok {
			return nil, false
		}
		parts = append(parts, chordPart{Mods: mods, Key: k})
	}
	return parts, true
}

// kbRowClass is the classification of one keybindings.json row.
type kbRowClass int

const (
	kbClassAppSingle    kbRowClass = iota // app cmd, 1 part: registered as ui.Shortcut (incl. "-cmd")
	kbClassAppTwo                         // app cmd, 2 parts: parsed/counted, never registered (spike §1)
	kbClassEditor                         // framework editor.* cmd, 1-2 parts (incl. "-cmd"): -> State.Bindings
	kbClassUnrecognized                   // when/args/unknown/>2 parts/parse failure: counted, never applied
)

// keybindingRow is one file row: index, verbatim raw bytes (for
// format-preserving write-back), decoded entry, class, parsed chord.
type keybindingRow struct {
	Index         int
	Raw           json.RawMessage
	Entry         keybindingFileEntry
	Class         kbRowClass
	Parts         []chordPart // nil when unrecognized
	Remove        bool        // command had a "-" prefix
	CommandID     string      // command without "-", as written
	EditorCommand editor.Command
	EditorName    string // framework name (String()) for editor rows
}

// keybindingModel is the parsed file: rows in file order plus counts.
type keybindingModel struct {
	Rows              []keybindingRow
	AppSingleCount    int
	AppTwoCount       int
	EditorCount       int
	UnrecognizedCount int
}

// editorFrameworkName resolves an editor.* ID to a framework editor
// command: strips "editor.action." or "editor.", then
// editor.CommandNamed. False when no editor prefix or no framework
// command (e.g. registry editor.action.rename stays an app row).
func editorFrameworkName(id string) (editor.Command, string, bool) {
	var name string
	switch {
	case strings.HasPrefix(id, "editor.action."):
		name = strings.TrimPrefix(id, "editor.action.")
	case strings.HasPrefix(id, "editor."):
		name = strings.TrimPrefix(id, "editor.")
	default:
		return editor.NoCommand, "", false
	}
	cmd, ok := editor.CommandNamed(name)
	if !ok || cmd == editor.NoCommand {
		return editor.NoCommand, "", false
	}
	return cmd, name, true
}

// canonicalEditorID is the one ID form for a framework editor command.
func canonicalEditorID(name string) string { return "editor." + name }

// classifyKeybindingRow: when/args -> unrecognized; bad/>2-part
// chord -> unrecognized; framework editor.* -> editor; registered
// app ID -> app single/two by parts; otherwise unrecognized.
// Registered editor.action.* IDs whose suffix is not a framework
// command fall through to app, preserving pre-B2 dispatch.
func classifyKeybindingRow(e keybindingFileEntry, valid map[string]bool) (kbRowClass, []chordPart, string, bool, editor.Command, string) {
	if strings.TrimSpace(e.When) != "" || (len(e.Args) > 0 && string(e.Args) != "null") {
		return kbClassUnrecognized, nil, "", false, editor.NoCommand, ""
	}
	id := strings.TrimSpace(e.Command)
	remove := strings.HasPrefix(id, "-")
	id = strings.TrimSpace(strings.TrimPrefix(id, "-"))
	if id == "" {
		return kbClassUnrecognized, nil, "", false, editor.NoCommand, ""
	}
	parts, ok := parseKeybindingChord(e.Key)
	if !ok {
		return kbClassUnrecognized, nil, id, remove, editor.NoCommand, ""
	}
	if cmd, name, isEditor := editorFrameworkName(id); isEditor {
		return kbClassEditor, parts, id, remove, cmd, name
	}
	if valid[id] {
		if len(parts) == 2 {
			return kbClassAppTwo, parts, id, remove, editor.NoCommand, ""
		}
		return kbClassAppSingle, parts, id, remove, editor.NoCommand, ""
	}
	return kbClassUnrecognized, nil, id, remove, editor.NoCommand, ""
}

// parseKeybindingModel parses file bytes into the model, keeping
// raw bytes and order. A row with undecodable fields is
// unrecognized; only a non-array file is an error.
func parseKeybindingModel(data []byte, valid map[string]bool) (keybindingModel, error) {
	var raws []json.RawMessage
	if err := json.Unmarshal(data, &raws); err != nil {
		return keybindingModel{}, err
	}
	m := keybindingModel{Rows: make([]keybindingRow, 0, len(raws))}
	for i, raw := range raws {
		row := keybindingRow{Index: i, Raw: append(json.RawMessage(nil), raw...), Class: kbClassUnrecognized}
		var e keybindingFileEntry
		if err := json.Unmarshal(raw, &e); err == nil {
			row.Entry = e
			class, parts, id, remove, ecmd, ename := classifyKeybindingRow(e, valid)
			row.Class, row.Parts, row.CommandID, row.Remove = class, parts, id, remove
			row.EditorCommand, row.EditorName = ecmd, ename
		}
		switch row.Class {
		case kbClassAppSingle:
			m.AppSingleCount++
		case kbClassAppTwo:
			m.AppTwoCount++
		case kbClassEditor:
			m.EditorCount++
		default:
			m.UnrecognizedCount++
		}
		m.Rows = append(m.Rows, row)
	}
	return m, nil
}

// loadKeybindingModel reads+parses path. Missing file/empty path
// yields an empty model, not an error.
func loadKeybindingModel(path string, valid map[string]bool) (keybindingModel, error) {
	if path == "" {
		return keybindingModel{}, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return keybindingModel{}, nil
		}
		return keybindingModel{}, err
	}
	return parseKeybindingModel(data, valid)
}

// loadKeybindings is the pre-B2 API kept for existing callers/tests:
// app single-chord rows the model honors (incl. "-cmd" unbinds), in
// file order. Editor/two-part rows never appear here. Note: args
// rows are now unrecognized instead of honored with args ignored
// (pre-B2 behavior), per the B2 classification spec.
func loadKeybindings(path string, valid map[string]bool) ([]resolvedKeybinding, error) {
	m, err := loadKeybindingModel(path, valid)
	if err != nil {
		return nil, err
	}
	var out []resolvedKeybinding
	for _, row := range m.Rows {
		if row.Class != kbClassAppSingle {
			continue
		}
		out = append(out, resolvedKeybinding{Mods: row.Parts[0].Mods, Key: row.Parts[0].Key, CommandID: row.CommandID, Remove: row.Remove})
	}
	return out, nil
}

// parseKeybindingKey parses one VS Code chord ("ctrl+shift+p",
// "f12", "shift+alt+f") into framework modifiers and key. "ctrl"
// stays ui.Ctrl (distinct from Cmd/⌘ on macOS, same key on Windows),
// "cmd"/"meta" is ui.Super. A space means a multi-chord sequence,
// which is deferred: ok=false.
func parseKeybindingKey(s string) (ui.Modifiers, ui.Key, bool) {
	s = strings.TrimSpace(s)
	if s == "" || strings.Contains(s, " ") {
		return 0, 0, false
	}
	parts := strings.Split(strings.ToLower(s), "+")
	var mods ui.Modifiers
	for _, p := range parts[:len(parts)-1] {
		switch p {
		case "ctrl", "control":
			mods |= ui.Ctrl
		case "shift":
			mods |= ui.Shift
		case "alt", "option":
			mods |= ui.Alt
		case "meta", "cmd", "super", "win":
			mods |= ui.Super
		default:
			return 0, 0, false
		}
	}
	key, ok := keybindingKeyName(parts[len(parts)-1])
	return mods, key, ok
}

var keybindingNamedKeys = map[string]ui.Key{
	"enter": ui.KeyEnter, "return": ui.KeyEnter,
	"escape": ui.KeyEscape, "esc": ui.KeyEscape,
	"space": ui.KeySpace, "tab": ui.KeyTab,
	"backspace": ui.KeyBackspace,
	"delete":    ui.KeyDelete, "del": ui.KeyDelete,
	"insert": ui.KeyInsert,
	"home":   ui.KeyHome, "end": ui.KeyEnd,
	"pageup": ui.KeyPageUp, "pagedown": ui.KeyPageDown,
	"up": ui.KeyUp, "down": ui.KeyDown, "left": ui.KeyLeft, "right": ui.KeyRight,
	"minus": ui.KeyMinus, "-": ui.KeyMinus,
	"equal": ui.KeyEqual, "=": ui.KeyEqual,
	"comma": ui.KeyComma, ",": ui.KeyComma,
	"period": ui.KeyPeriod, ".": ui.KeyPeriod, "dot": ui.KeyPeriod,
	"slash": ui.KeySlash, "/": ui.KeySlash,
	"backslash": ui.KeyBackslash, "\\": ui.KeyBackslash,
	"semicolon": ui.KeySemicolon, ";": ui.KeySemicolon,
	"quote": ui.KeyQuote, "'": ui.KeyQuote,
	"bracketleft": ui.KeyBracketLeft, "[": ui.KeyBracketLeft,
	"bracketright": ui.KeyBracketRight, "]": ui.KeyBracketRight,
	"backquote": ui.KeyBackquote, "`": ui.KeyBackquote,
	"f1": ui.KeyF1, "f2": ui.KeyF2, "f3": ui.KeyF3, "f4": ui.KeyF4,
	"f5": ui.KeyF5, "f6": ui.KeyF6, "f7": ui.KeyF7, "f8": ui.KeyF8,
	"f9": ui.KeyF9, "f10": ui.KeyF10, "f11": ui.KeyF11, "f12": ui.KeyF12,
}

var (
	keybindingLetterKeys = []ui.Key{
		ui.KeyA, ui.KeyB, ui.KeyC, ui.KeyD, ui.KeyE, ui.KeyF, ui.KeyG,
		ui.KeyH, ui.KeyI, ui.KeyJ, ui.KeyK, ui.KeyL, ui.KeyM, ui.KeyN,
		ui.KeyO, ui.KeyP, ui.KeyQ, ui.KeyR, ui.KeyS, ui.KeyT, ui.KeyU,
		ui.KeyV, ui.KeyW, ui.KeyX, ui.KeyY, ui.KeyZ,
	}
	keybindingDigitKeys = []ui.Key{
		ui.Key0, ui.Key1, ui.Key2, ui.Key3, ui.Key4,
		ui.Key5, ui.Key6, ui.Key7, ui.Key8, ui.Key9,
	}
)

func keybindingKeyName(name string) (ui.Key, bool) {
	if k, ok := keybindingNamedKeys[name]; ok {
		return k, true
	}
	if len(name) == 1 {
		if i := strings.IndexByte("abcdefghijklmnopqrstuvwxyz", name[0]); i >= 0 {
			return keybindingLetterKeys[i], true
		}
		if i := strings.IndexByte("0123456789", name[0]); i >= 0 {
			return keybindingDigitKeys[i], true
		}
	}
	return 0, false
}

// validCommandIDs is the app registry ID set for classification.
func (a *App) validCommandIDs() map[string]bool {
	valid := map[string]bool{}
	for _, c := range a.commandList() {
		valid[c.ID] = true
	}
	return valid
}

// reloadKeybindings re-reads keybindings.json and re-applies it:
// tombstones for every previously registered app chord first
// (no-op ui.Shortcuts; the framework's newest-first scan makes
// them win over both defaults and the previous registration, so a
// chord dropped or moved by the edit stops firing), then the new
// app single-chord rows (a "-cmd" row is itself a no-op), then the
// editor translation is refreshed onto all open docs. The model
// snapshot and counters are replaced only on a successful parse.
// Must run inside a UI element context (the View body, or the
// reload Watch apply): ui.Shortcut requires one (see below).
func (a *App) reloadKeybindings() {
	m, err := loadKeybindingModel(keybindingsPath(), a.validCommandIDs())
	if err != nil {
		a.toastMsg("keybindings.json: " + err.Error())
		return
	}
	for _, old := range a.kbRegistered {
		ui.Shortcut(old.Mods, old.Key, func() {})
	}
	var entries []resolvedKeybinding
	for _, row := range m.Rows {
		if row.Class != kbClassAppSingle {
			continue
		}
		e := resolvedKeybinding{Mods: row.Parts[0].Mods, Key: row.Parts[0].Key, CommandID: row.CommandID, Remove: row.Remove}
		entries = append(entries, e)
		if e.Remove {
			ui.Shortcut(e.Mods, e.Key, func() {})
			continue
		}
		ui.Shortcut(e.Mods, e.Key, func() { a.runCommandByID(e.CommandID) })
	}
	a.keybinds = entries
	a.kbRegistered = append([]resolvedKeybinding(nil), entries...)
	a.kbModel = m
	a.keybindingUnrecognizedCount = m.UnrecognizedCount
	a.keybindingAppTwoCount = m.AppTwoCount
	a.keybindingEditorCount = m.EditorCount
	a.refreshEditorBindings()
}

// registerKeybindings is the first-call wrapper kept for the View
// call site (unchanged): a DynamicOn keyed by kbReloadVer applies
// the model. Re-runs happen only when the version bumps (reload
// requests), inside the dynamic's group context — the one place
// ui.Shortcut can be made outside the initial View pass: a plain
// Context.Post runs with the engine root context (parent 0) and
// ui.Shortcut panics there, and a Watch apply captured the view
// root context whose parent is 0 by apply time. The group's
// previous registrations are disposed on re-run; reload's
// tombstones additionally cover any registration that outlives it.
func (a *App) registerKeybindings() {
	if a.kbWatchWired {
		return
	}
	a.kbWatchWired = true
	ui.DynamicOn(func() int { return a.kbReloadVer.Get() }, func(int) {
		a.reloadKeybindings()
	})
}

// requestKeybindingsReload schedules a model re-read+re-register
// (the DynamicOn in registerKeybindings re-runs). Safe to call
// from a watcher goroutine after posting to the UI thread, and
// from tests.
func (a *App) requestKeybindingsReload() {
	if a.kbReloadVer == nil {
		return
	}
	a.kbReloadVer.Update(func(v int) int { return v + 1 })
}

// bindingFromParts builds an editor.Binding from 1-2 chord parts.
func bindingFromParts(parts []chordPart, cmd editor.Command) editor.Binding {
	b := editor.Binding{Mods: parts[0].Mods, Key: parts[0].Key, Command: cmd}
	if len(parts) == 2 {
		b.ThenMods, b.ThenKey = parts[1].Mods, parts[1].Key
	}
	return b
}

// partsOfBinding is bindingFromParts' inverse for a default binding.
func partsOfBinding(b editor.Binding) []chordPart {
	parts := []chordPart{{Mods: b.Mods, Key: b.Key}}
	if b.ThenKey != 0 {
		parts = append(parts, chordPart{Mods: b.ThenMods, Key: b.ThenKey})
	}
	return parts
}

func partsEqual(a, b []chordPart) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// reservedEditorBindings are the built-in editor reservations from
// wireEditor: Cmd+P stays with the file finder, and (off macOS)
// Alt+Z's framework wrap XOR stays out of the way of the window
// ui.Shortcut toggle. They yield to an explicit user editor row on
// the same chord (filtered in translateEditorModel).
func reservedEditorBindings(goos string) []editor.Binding {
	out := []editor.Binding{{Mods: ui.Cmd, Key: ui.KeyP, Command: editor.NoCommand}}
	if goos != "darwin" {
		out = append(out, editor.Binding{Mods: ui.Alt, Key: ui.KeyZ, Command: editor.NoCommand})
	}
	return out
}

// translateEditorModel converts editor-class rows into the
// State.Bindings overlay (pure; goos only selects the Alt+Z
// reservation):
//   - a normal row binds its chord to its editor command, and
//     every default chord of that command in DefaultBindings()
//     gets a NoCommand unbind — except a default chord identical
//     to the user's, which is not self-unbound;
//   - a "-cmd" row binds only its own chord to NoCommand;
//   - reserved bindings come first but are dropped when a user
//     editor row claims the same chord (lookup is first-match, so
//     a surviving reservation would shadow the user row).
//
// Rows keep file order after the reservations. Two-part rows use
// ThenMods/ThenKey. Duplicate default unbinds are emitted once.
func translateEditorModel(rows []keybindingRow, goos string) []editor.Binding {
	defaults := editor.DefaultBindings()
	var out []editor.Binding
	claimed := map[string]bool{}
	for _, row := range rows {
		if row.Class != kbClassEditor {
			continue
		}
		claimed[chordMapKey(row.Parts)] = true
	}
	for _, rb := range reservedEditorBindings(goos) {
		if !claimed[chordMapKey(partsOfBinding(rb))] {
			out = append(out, rb)
		}
	}
	unbound := map[string]bool{}
	for _, row := range rows {
		if row.Class != kbClassEditor {
			continue
		}
		if row.Remove {
			out = append(out, bindingFromParts(row.Parts, editor.NoCommand))
			continue
		}
		out = append(out, bindingFromParts(row.Parts, row.EditorCommand))
		for _, def := range defaults {
			if def.Command != row.EditorCommand {
				continue
			}
			dp := partsOfBinding(def)
			if partsEqual(dp, row.Parts) {
				continue
			}
			k := chordMapKey(dp)
			if unbound[k] || claimed[k] {
				continue
			}
			unbound[k] = true
			out = append(out, bindingFromParts(dp, editor.NoCommand))
		}
	}
	return out
}

// chordMapKey normalizes a parsed chord for map grouping.
func chordMapKey(parts []chordPart) string {
	var sb strings.Builder
	for _, p := range parts {
		fmt.Fprintf(&sb, "%d:%d ", int(p.Mods), int(p.Key))
	}
	return sb.String()
}

// chordDisplay renders a normalized chord for B3/conflict output.
func chordDisplay(parts []chordPart) string {
	texts := make([]string, len(parts))
	for i, p := range parts {
		texts[i] = ui.ShortcutText(p.Mods, p.Key)
	}
	return strings.Join(texts, " ")
}

// editorBindings is the current overlay for a doc's State.
func (a *App) editorBindings() []editor.Binding {
	return translateEditorModel(a.kbModel.Rows, runtime.GOOS)
}

// refreshEditorBindings reassigns the overlay on every open doc
// (nil bufs before a project opens is a no-op) and on the live
// diff state, whose sides take DiffState.Bindings rather than a
// doc State's.
func (a *App) refreshEditorBindings() {
	bindings := a.editorBindings()
	if a.bufs != nil {
		for _, d := range a.bufs.Docs() {
			d.State.Bindings = bindings
		}
	}
	if a.diffState != nil {
		a.diffState.Bindings = bindings
	}
}

// --- format-preserving write-back (B2 API; B3 owns the UI callers) ---

// readKeybindingRaws reads path as raw rows. A missing file yields
// no rows; a file that is not a JSON array is an error and is
// never overwritten by the writers below.
func readKeybindingRaws(path string) ([]json.RawMessage, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var raws []json.RawMessage
	if err := json.Unmarshal(data, &raws); err != nil {
		return nil, err
	}
	return raws, nil
}

// writeKeybindingRaws writes rows as a JSON array, splicing each
// surviving row's raw bytes verbatim (json.MarshalIndent would
// reformat RawMessage interiors and break byte preservation). New
// rows are compact objects. The result is a plain JSON array —
// Go's standard library cannot parse VS Code's comments, so no
// comment header is written.
func writeKeybindingRaws(path string, rows []json.RawMessage) error {
	var sb strings.Builder
	if len(rows) == 0 {
		sb.WriteString("[]\n")
	} else {
		sb.WriteString("[\n")
		for i, raw := range rows {
			if i > 0 {
				sb.WriteString(",\n")
			}
			sb.WriteString("\t")
			sb.WriteString(strings.TrimSpace(string(raw)))
		}
		sb.WriteString("\n]\n")
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return os.WriteFile(path, []byte(sb.String()), 0o644)
}

// resolveKeybindingTarget canonicalizes a write-back target ID:
// framework editor commands become "editor.<name>" (the
// editor.action. alias accepted); registry IDs pass through.
func (a *App) resolveKeybindingTarget(cmdID string) (canonical string, isEditor bool, err error) {
	cmdID = strings.TrimSpace(cmdID)
	if cmdID == "" || strings.HasPrefix(cmdID, "-") {
		return "", false, fmt.Errorf("invalid command ID %q", cmdID)
	}
	if _, name, ok := editorFrameworkName(cmdID); ok {
		return canonicalEditorID(name), true, nil
	}
	if a.validCommandIDs()[cmdID] {
		return cmdID, false, nil
	}
	return "", false, fmt.Errorf("unknown command %q", cmdID)
}

// rowBelongsTo reports whether a classified row is a user row of
// the canonical target: recognized app/editor rows (including
// "-cmd" unbinds and two-part app rows) match by canonical ID.
// Unrecognized rows belong to no command and are never deleted.
func rowBelongsTo(row keybindingRow, canonical string) bool {
	if row.Class == kbClassUnrecognized {
		return false
	}
	if row.Class == kbClassEditor {
		return canonicalEditorID(row.EditorName) == canonical
	}
	return row.CommandID == canonical
}

// filterKeybindingRaws drops rows belonging to canonical from the
// raw list, keeping every survivor byte-identical and in order.
func (a *App) filterKeybindingRaws(raws []json.RawMessage, canonical string) ([]json.RawMessage, error) {
	data, err := json.Marshal(raws)
	if len(raws) == 0 {
		data = []byte("[]")
	}
	if err != nil {
		return nil, err
	}
	// Classify over a marshaled copy — RawMessage bytes themselves
	// are untouched, only the decoded view is used for matching.
	// (raws as a whole always re-marshals; classification reads it.)
	m, err := parseKeybindingModel(data, a.validCommandIDs())
	if err != nil {
		return nil, err
	}
	if len(m.Rows) != len(raws) {
		return nil, fmt.Errorf("keybindings.json: row count mismatch")
	}
	out := make([]json.RawMessage, 0, len(raws))
	for i, raw := range raws {
		if rowBelongsTo(m.Rows[i], canonical) {
			continue
		}
		out = append(out, raw)
	}
	return out, nil
}

func newKeybindingRowRaw(key, command string) (json.RawMessage, error) {
	return json.Marshal(keybindingFileEntry{Key: key, Command: command})
}

// setUserKeybinding replaces all of a command's user rows with one
// {key, command} row appended at the end (format-preserving).
// chord must parse as 1-2 parts. It writes the file only; callers
// re-apply via reloadKeybindings under a UI context.
func (a *App) setUserKeybinding(cmdID, chord string) error {
	path := keybindingsPath()
	if path == "" {
		return fmt.Errorf("keybindings.json path unavailable (settings disabled)")
	}
	canonical, _, err := a.resolveKeybindingTarget(cmdID)
	if err != nil {
		return err
	}
	if _, ok := parseKeybindingChord(chord); !ok {
		return fmt.Errorf("unparsable keybinding chord %q", chord)
	}
	raws, err := readKeybindingRaws(path)
	if err != nil {
		return err
	}
	raws, err = a.filterKeybindingRaws(raws, canonical)
	if err != nil {
		return err
	}
	raw, err := newKeybindingRowRaw(strings.TrimSpace(chord), canonical)
	if err != nil {
		return err
	}
	return writeKeybindingRaws(path, append(raws, raw))
}

// resetUserKeybinding deletes a command's user rows. When the
// command has a default chord (registry DefaultKey for app
// commands; any DefaultBindings chord for editor commands) a
// "-cmd" unbind row per default chord is appended so the default
// stays off; a chord-less app command gets nothing appended.
func (a *App) resetUserKeybinding(cmdID string) error {
	path := keybindingsPath()
	if path == "" {
		return fmt.Errorf("keybindings.json path unavailable (settings disabled)")
	}
	canonical, isEditor, err := a.resolveKeybindingTarget(cmdID)
	if err != nil {
		return err
	}
	raws, err := readKeybindingRaws(path)
	if err != nil {
		return err
	}
	raws, err = a.filterKeybindingRaws(raws, canonical)
	if err != nil {
		return err
	}
	var defaults [][]chordPart
	if isEditor {
		_, name, _ := editorFrameworkName(cmdID)
		cmd, _ := editor.CommandNamed(name)
		for _, b := range editor.DefaultBindings() {
			if b.Command == cmd {
				defaults = append(defaults, partsOfBinding(b))
			}
		}
	} else if c, ok := a.commandByID(canonical); ok && c.DefaultKey != 0 {
		defaults = append(defaults, []chordPart{{Mods: c.DefaultMods, Key: c.DefaultKey}})
	}
	for _, parts := range defaults {
		key := renderChord(parts)
		if key == "" {
			continue // unrenderable default key: nothing to unbind by name
		}
		raw, err := newKeybindingRowRaw(key, "-"+canonical)
		if err != nil {
			return err
		}
		raws = append(raws, raw)
	}
	return writeKeybindingRaws(path, raws)
}

// renderChord renders parsed parts back to a VS Code key string
// ("ctrl+shift+p", "ctrl+k ctrl+s"). "" when a key has no name.
func renderChord(parts []chordPart) string {
	segs := make([]string, 0, len(parts))
	for _, p := range parts {
		name, ok := canonicalKeyName(p.Key)
		if !ok {
			return ""
		}
		var seg []string
		if p.Mods&ui.Ctrl != 0 {
			seg = append(seg, "ctrl")
		}
		if p.Mods&ui.Super != 0 {
			seg = append(seg, "cmd")
		}
		if p.Mods&ui.Alt != 0 {
			seg = append(seg, "alt")
		}
		if p.Mods&ui.Shift != 0 {
			seg = append(seg, "shift")
		}
		seg = append(seg, name)
		segs = append(segs, strings.Join(seg, "+"))
	}
	return strings.Join(segs, " ")
}

var canonicalKeyNames = map[ui.Key]string{
	ui.KeyEnter: "enter", ui.KeyEscape: "escape", ui.KeySpace: "space",
	ui.KeyTab: "tab", ui.KeyBackspace: "backspace", ui.KeyDelete: "delete",
	ui.KeyInsert: "insert", ui.KeyHome: "home", ui.KeyEnd: "end",
	ui.KeyPageUp: "pageup", ui.KeyPageDown: "pagedown",
	ui.KeyUp: "up", ui.KeyDown: "down", ui.KeyLeft: "left", ui.KeyRight: "right",
	ui.KeyMinus: "minus", ui.KeyEqual: "equal", ui.KeyComma: "comma",
	ui.KeyPeriod: "period", ui.KeySlash: "slash", ui.KeyBackslash: "backslash",
	ui.KeySemicolon: "semicolon", ui.KeyQuote: "quote",
	ui.KeyBracketLeft: "bracketleft", ui.KeyBracketRight: "bracketright",
	ui.KeyBackquote: "backquote",
	ui.KeyF1:        "f1", ui.KeyF2: "f2", ui.KeyF3: "f3", ui.KeyF4: "f4",
	ui.KeyF5: "f5", ui.KeyF6: "f6", ui.KeyF7: "f7", ui.KeyF8: "f8",
	ui.KeyF9: "f9", ui.KeyF10: "f10", ui.KeyF11: "f11", ui.KeyF12: "f12",
}

func canonicalKeyName(k ui.Key) (string, bool) {
	if name, ok := canonicalKeyNames[k]; ok {
		return name, true
	}
	for i, lk := range keybindingLetterKeys {
		if lk == k {
			return string(rune('a' + i)), true
		}
	}
	for i, dk := range keybindingDigitKeys {
		if dk == k {
			return string(rune('0' + i)), true
		}
	}
	return "", false
}

// --- conflict occupancy table (B2 data; B3 renders it) ---

// kbConflictKind is the conflict tier for one chord.
type kbConflictKind int

const (
	// conflictTrue: two or more distinct app-side bindings share
	// the chord and registration/load order picks the winner.
	conflictTrue kbConflictKind = iota
	// conflictEditorPriority: one app-side binding shares the
	// chord with editor-side bindings; while the editor is
	// focused the editor binding wins, elsewhere the app one does.
	conflictEditorPriority
)

// kbConflictSource marks where a party's chord comes from.
type kbConflictSource string

const (
	kbSourceDefault       kbConflictSource = "default"       // registry default (loop-registered or EditorHandled)
	kbSourceUser          kbConflictSource = "user"          // current keybindings.json model row
	kbSourceEditorDefault kbConflictSource = "editorDefault" // editor.DefaultBindings()
	kbSourceEsc           kbConflictSource = "esc"           // escShortcutOccupancy() component
)

// keybindingConflictParty is one side of a chord conflict.
// EditorSide is true for editor-default and editor-user parties.
type keybindingConflictParty struct {
	ID         string
	Source     kbConflictSource
	EditorSide bool
	Remove     bool // user "-cmd" unbind row
}

// keybindingConflict is one occupied chord with ≥2 parties the
// rules below report. Chord is the display text (ShortcutText
// chain, space-joined for two-part chords).
type keybindingConflict struct {
	Chord   string
	Kind    kbConflictKind
	Parties []keybindingConflictParty
}

// keybindingConflicts builds the occupancy table from: registry
// defaults (loop-registered plus EditorHandled), the Esc
// component bindings, every editor.DefaultBindings() chord, and
// the current model's user rows (app single/two and editor).
// Chords group by their parsed parts (single-part structurally,
// two-part by both segments). Rules, in order:
//  1. ≥2 distinct app-side IDs (default/user/esc parties) → True,
//     except a group whose app side is only Esc components (the
//     intentional layered settings/markdown Escape pair);
//  2. exactly 1 app-side ID plus ≥1 editor-side party with a
//     different ID → EditorPriority;
//  3. otherwise (editor-internal, or a lone party) → no conflict.
//
// Output is sorted by chord text for determinism.
func (a *App) keybindingConflicts() []keybindingConflict {
	type group struct {
		parts   []chordPart
		parties []keybindingConflictParty
	}
	groups := map[string]*group{}
	order := []string{}
	add := func(parts []chordPart, p keybindingConflictParty) {
		k := chordMapKey(parts)
		g, ok := groups[k]
		if !ok {
			g = &group{parts: parts}
			groups[k] = g
			order = append(order, k)
		}
		for _, q := range g.parties {
			if q == p {
				return // exact duplicate party
			}
		}
		g.parties = append(g.parties, p)
	}
	for _, c := range a.commandList() {
		if c.DefaultKey == 0 {
			continue
		}
		add([]chordPart{{Mods: c.DefaultMods, Key: c.DefaultKey}}, keybindingConflictParty{ID: c.ID, Source: kbSourceDefault})
	}
	for _, e := range a.escShortcutOccupancy() {
		add([]chordPart{{Mods: e.Mods, Key: e.Key}}, keybindingConflictParty{ID: e.Owner, Source: kbSourceEsc})
	}
	for _, b := range editor.DefaultBindings() {
		name := b.Command.String()
		add(partsOfBinding(b), keybindingConflictParty{ID: canonicalEditorID(name), Source: kbSourceEditorDefault, EditorSide: true})
	}
	for _, row := range a.kbModel.Rows {
		switch row.Class {
		case kbClassAppSingle, kbClassAppTwo:
			add(row.Parts, keybindingConflictParty{ID: row.CommandID, Source: kbSourceUser, Remove: row.Remove})
		case kbClassEditor:
			add(row.Parts, keybindingConflictParty{ID: canonicalEditorID(row.EditorName), Source: kbSourceUser, EditorSide: true, Remove: row.Remove})
		}
	}
	var out []keybindingConflict
	for _, k := range order {
		g := groups[k]
		appIDs := map[string]bool{}
		allEsc := true
		hasEditor := false
		for _, p := range g.parties {
			if p.EditorSide {
				hasEditor = true
				continue
			}
			appIDs[p.ID] = true
			if p.Source != kbSourceEsc {
				allEsc = false
			}
		}
		var kind kbConflictKind
		switch {
		case len(appIDs) >= 2 && !allEsc:
			kind = conflictTrue
		case len(appIDs) == 1 && hasEditor:
			kind = conflictEditorPriority
		default:
			continue
		}
		out = append(out, keybindingConflict{Chord: chordDisplay(g.parts), Kind: kind, Parties: g.parties})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Chord < out[j].Chord })
	return out
}

// --- open-settings commands (batch7-W6) ---
//
// Folder settings live inside the project, so they open through the
// normal project-relative buffer channel (a remote project's file is
// a remote file). User settings / keybindings are absolute local
// paths outside the project: buffers only models project-relative
// documents (external documents are T-0032③), so those two reveal
// the file in the OS file manager for an external editor; the
// settings watcher reloads on external change, and keybindings are
// re-read at startup. The full path always toasts for manual opening.

// openFolderSettings ensures .vsgo/settings.json exists through the
// project Transport (creating .vsgo/ and a "{}" file when missing),
// then opens it as an editable document, focusing the existing tab
// when already open (openRel semantics).
func (a *App) openFolderSettings() {
	if a.proj == nil || a.bufs == nil {
		a.toastError("Open a folder first to edit its .vsgo/settings.json.")
		return
	}
	t := a.proj.T
	if _, err := t.Stat(folderSettingsRel); err != nil {
		if merr := t.MkdirAll(".vsgo"); merr != nil {
			a.toastError(folderSettingsRel + ": " + merr.Error())
			return
		}
		if werr := t.Write(folderSettingsRel, []byte("{}")); werr != nil {
			a.toastError(folderSettingsRel + ": " + werr.Error())
			return
		}
		a.invalidateTree()
	}
	a.openRel(folderSettingsRel, nil, false)
}

// startRevealCmd launches the OS file-manager reveal; a test seam
// like recycleBin (fileops.go) so tests never spawn a real explorer.
var startRevealCmd = func(name string, args ...string) error {
	return procutil.NoWindow(exec.Command(name, args...)).Start()
}

// revealCommandFor builds the platform reveal command for path:
// Windows explorer /select, macOS open -R, everything else
// xdg-open of the containing directory. Pure; tested per goos.
func revealCommandFor(goos, path string) (string, []string) {
	switch goos {
	case "windows":
		return "explorer", []string{"/select," + path}
	case "darwin":
		return "open", []string{"-R", path}
	default:
		return "xdg-open", []string{filepath.Dir(path)}
	}
}

func (a *App) openUserSettingsFile() {
	a.revealLocalConfigFile(a.settingsFile, "{}")
}

func (a *App) openKeybindingsFile() {
	a.revealLocalConfigFile(keybindingsPath(), "[]")
}

// revealLocalConfigFile ensures the local config file exists
// (creating its directory and a minimal empty document when absent:
// "{}" for settings.json, "[]" for keybindings.json — plain JSON,
// loadKeybindings has no comment support), toasts the full path, and
// reveals it via the OS file manager. Failures toast, never crash.
func (a *App) revealLocalConfigFile(path, emptyContent string) {
	if path == "" {
		a.toastError("No settings file path is configured.")
		return
	}
	if _, err := os.Stat(path); err != nil {
		if !os.IsNotExist(err) {
			a.toastError(path + ": " + err.Error())
			return
		}
		if merr := os.MkdirAll(filepath.Dir(path), 0o755); merr != nil {
			a.toastError(path + ": " + merr.Error())
			return
		}
		if werr := os.WriteFile(path, []byte(emptyContent), 0o644); werr != nil {
			a.toastError(path + ": " + werr.Error())
			return
		}
	}
	name, args := revealCommandFor(runtime.GOOS, path)
	a.toastMsg(path)
	if err := startRevealCmd(name, args...); err != nil {
		a.toastError("reveal " + path + ": " + err.Error())
	}
}
