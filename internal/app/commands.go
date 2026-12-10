package app

import (
	"encoding/json"
	"github.com/egoist/mygo/ui"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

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
		{ID: "workbench.action.closeActiveEditor", Title: "Close Active Editor", Category: "File",
			Run: func() {
				if rel := a.activeRel.Peek(); rel != "" {
					a.CloseDoc(rel)
				}
			}},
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
		{ID: "workbench.action.openKeybindings", Title: "Open Keyboard Shortcuts (keybindings.json)", Category: "Preferences",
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
// reliable path — then the markdown preview close.
func (a *App) escShortcutOccupancy() []escShortcut {
	return []escShortcut{
		{Owner: "settingsPanel", Mods: 0, Key: ui.KeyEscape, Run: func() {
			if a.settingsOpen.Peek() {
				a.closeSettings()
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

// loadKeybindings parses a VS Code-format keybindings file and keeps
// the rows this build can honor: single-chord keys ("ctrl+shift+p")
// naming a registered command. Deferred, deliberately skipped rather
// than half-applied: rows with a `when` clause (no context-key
// system yet), multi-chord sequences ("ctrl+k ctrl+s" — a space in
// the key), rows naming unknown commands, and `args` (commands take
// none yet). A "-command" row unbinds the key.
func loadKeybindings(path string, valid map[string]bool) ([]resolvedKeybinding, error) {
	if path == "" {
		return nil, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var raw []keybindingFileEntry
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	var out []resolvedKeybinding
	for _, e := range raw {
		if strings.TrimSpace(e.When) != "" {
			continue // deferred: no when-clause evaluation
		}
		mods, key, ok := parseKeybindingKey(e.Key)
		if !ok {
			continue // deferred: chords and unparsable keys
		}
		id := strings.TrimSpace(e.Command)
		remove := strings.HasPrefix(id, "-")
		id = strings.TrimSpace(strings.TrimPrefix(id, "-"))
		if id == "" || !valid[id] {
			continue
		}
		out = append(out, resolvedKeybinding{Mods: mods, Key: key, CommandID: id, Remove: remove})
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

// registerKeybindings loads keybindings.json and registers each
// honoured row as a ui.Shortcut dispatching into the registry. It
// runs after the default shortcuts in View: the framework takes the
// last matching shortcut (shortcutFor scans newest first), and the
// focused element still gets the key before any shortcut, so editor
// keys are never swallowed by a binding the editor itself takes.
// A "-command" row registers a no-op for its chord, which likewise
// wins over the default. The resolved rows are kept on the App for
// tests and future UI.
func (a *App) registerKeybindings() {
	valid := map[string]bool{}
	for _, c := range a.commandList() {
		valid[c.ID] = true
	}
	entries, err := loadKeybindings(keybindingsPath(), valid)
	if err != nil {
		a.toastMsg("keybindings.json: " + err.Error())
		return
	}
	a.keybinds = entries
	for _, e := range entries {
		e := e
		if e.Remove {
			ui.Shortcut(e.Mods, e.Key, func() {})
			continue
		}
		ui.Shortcut(e.Mods, e.Key, func() { a.runCommandByID(e.CommandID) })
	}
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
