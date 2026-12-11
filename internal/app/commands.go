package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/egoist/mygo/ui"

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
//
// commandList returns the cached registry (built once per App).
func (a *App) commandList() []Command {
	if a.cmdCache == nil {
		a.cmdCache = a.buildCommandList()
		a.cmdByID = make(map[string]Command, len(a.cmdCache))
		for _, c := range a.cmdCache {
			a.cmdByID[c.ID] = c
		}
	}
	return a.cmdCache
}

func (a *App) buildCommandList() []Command {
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
		// T-0050 A4 tranche 1: open a second in-process window (a
		// skeleton welcome window owned by the same orchestrator;
		// window_orchestrator.go 定版). No default chord.
		{ID: "workbench.action.newWindow", Title: "Open New Window", Category: "Workbench",
			Run: func() { a.openNewWindow() }},
		// No default chord: view.search owns Cmd+Shift+F (both run
		// setActivity "search"); see the audit note above.
		{ID: "workbench.action.findInFiles", Title: "Find in Files", Category: "Search",
			Run: func() { a.setActivity("search") }},
		{ID: "workbench.action.files.openFolder", Title: "Open Folder…", Category: "File",
			Run: func() { a.openFolder() }},
		// T-0060: recents reachable while a project is open (the
		// welcome page list is gone then); no default chord.
		{ID: "workbench.action.openRecentProject", Title: "Open Recent Project…", Category: "File",
			Run: func() { a.openRecentPicker() }},
		// T-0061: activate resident project bundles by first-open
		// order (Ctrl+Alt+1..4; out-of-range is a no-op). They enter
		// the shortcuts page via the B3 auto-collect like every
		// registry row.
		{ID: "workbench.action.activateProject1", Title: "Project: Activate 1st Open Project", Category: "Workbench", DefaultMods: ui.Ctrl | ui.Alt, DefaultKey: ui.Key1,
			Run: func() { a.activateByIndex(0) }},
		{ID: "workbench.action.activateProject2", Title: "Project: Activate 2nd Open Project", Category: "Workbench", DefaultMods: ui.Ctrl | ui.Alt, DefaultKey: ui.Key2,
			Run: func() { a.activateByIndex(1) }},
		{ID: "workbench.action.activateProject3", Title: "Project: Activate 3rd Open Project", Category: "Workbench", DefaultMods: ui.Ctrl | ui.Alt, DefaultKey: ui.Key3,
			Run: func() { a.activateByIndex(2) }},
		{ID: "workbench.action.activateProject4", Title: "Project: Activate 4th Open Project", Category: "Workbench", DefaultMods: ui.Ctrl | ui.Alt, DefaultKey: ui.Key4,
			Run: func() { a.activateByIndex(3) }},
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
		// Trust mode (T-0065): no default chords; the title-bar
		// Trust button (restricted projects only) and these commands
		// flip the active project's mark (per-project, persisted).
		{ID: "workbench.action.trustProject", Title: "Trust Project", Category: "Workbench",
			Run: func() { a.trustActiveProject() }},
		{ID: "workbench.action.restrictProject", Title: "Restrict Project", Category: "Workbench",
			Run: func() { a.restrictActiveProject() }},
		{ID: "git.fetch", Title: "Git: Fetch From All Remotes", Category: "Git",
			Run: func() { a.gitFetch() }},
		{ID: "git.pull", Title: "Git: Pull (Fast-Forward)", Category: "Git",
			Run: func() { a.gitPull() }},
		{ID: "git.push", Title: "Git: Push", Category: "Git",
			Run: func() { a.gitPush() }},
		// Stash (T-0019 余项): no default chords (VS Code's stash
		// commands have none either). Apply/pop/drop list first
		// and pick an entry; an empty stash toasts "No stashes".
		{ID: "git.stash", Title: "Git: Stash Changes", Category: "Git",
			Run: func() { a.gitStash() }},
		{ID: "git.stashApply", Title: "Git: Apply Stash…", Category: "Git",
			Run: func() { a.gitStashPick(a.gitStashApply) }},
		{ID: "git.stashPop", Title: "Git: Pop Stash…", Category: "Git",
			Run: func() { a.gitStashPick(a.gitStashPop) }},
		{ID: "git.stashDrop", Title: "Git: Drop Stash…", Category: "Git",
			Run: func() { a.gitStashPick(a.gitStashDrop) }},
		{ID: "git.checkout", Title: "Git: Switch Branch…", Category: "Git",
			Run: func() {
				a.setActivity("git")
				if !a.gitState.branchPanel.Peek() {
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
		// T-0036: Cmd+F12 audit — the framework editor's
		// DefaultBindings bind only bare F12 (mac and pc tables,
		// GoToDefinition), and no registry entry owns Cmd+F12, so
		// Go to Implementation takes it as a plain (not
		// EditorHandled) window chord. Type/source definition
		// have no default chord (VS Code parity).
		{ID: "editor.action.goToTypeDefinition", Title: "Go to Type Definition", Category: "Editor",
			Run: func() {
				if d := a.activeDoc(); d != nil {
					a.gotoTypeDefinition(d, d.State.Cursor())
				}
			}},
		{ID: "editor.action.goToImplementation", Title: "Go to Implementation", Category: "Editor", DefaultMods: ui.Cmd, DefaultKey: ui.KeyF12,
			Run: func() {
				if d := a.activeDoc(); d != nil {
					a.gotoImplementation(d, d.State.Cursor())
				}
			}},
		{ID: "editor.action.goToSourceDefinition", Title: "Go to Source Definition", Category: "Editor",
			Run: func() {
				if d := a.activeDoc(); d != nil {
					a.gotoSourceDefinition(d, d.State.Cursor())
				}
			}},
		{ID: "workbench.action.showDocumentSymbols", Title: "Go to Symbol in File…", Category: "Editor", DefaultMods: ui.Cmd | ui.Shift, DefaultKey: ui.KeyO,
			Run: func() { a.OpenOutline() }},
		{ID: "editor.action.rename", Title: "Rename Symbol", Category: "Editor", DefaultKey: ui.KeyF2,
			Run: func() { a.BeginRename() }},
		{ID: "editor.action.formatDocument", Title: "Format Document", Category: "Editor", DefaultMods: ui.Shift | ui.Alt, DefaultKey: ui.KeyF,
			Run: func() { a.FormatActive() }},
		{ID: "editor.action.organizeImports", Title: "Organize Imports", Category: "Editor", DefaultMods: ui.Shift | ui.Alt, DefaultKey: ui.KeyO,
			Run: func() { a.OrganizeImportsActive() }},
		{ID: "editor.action.fixAll", Title: "Fix All", Category: "Editor",
			Run: func() { a.FixAllActive() }},
		{ID: "editor.action.markdownPreview", Title: "Markdown: Preview", Category: "Editor",
			Run: func() { a.toggleMarkdownPreview() }},
		// Batch25 W1 (T-0070 revised): Markdown preview in its own
		// tab (no default chord). The whole-pane toggle above keeps
		// its existing behavior and ID.
		{ID: "editor.action.markdownPreviewTab", Title: "Markdown: Open Preview in New Tab", Category: "Editor",
			Run: func() { a.openMarkdownPreviewTab() }},
		// Batch25 W1 (T-0022): split editor. Cmd+\ audit: free in
		// this registry; the framework editor binds only
		// Cmd+Shift+\ (MoveToBracket, keymap.go), so plain Cmd+\
		// reaches the window Shortcut (ui.KeyBackslash exists).
		{ID: "workbench.action.splitEditorRight", Title: "Split Editor Right", Category: "Editor", DefaultMods: ui.Cmd, DefaultKey: ui.KeyBackslash,
			Run: func() { a.splitEditorRight() }},
		{ID: "workbench.action.closeSplitEditor", Title: "Close Split Editor", Category: "Editor",
			Run: func() { a.closeSplitEditor() }},
		{ID: "workbench.action.focusFirstEditorGroup", Title: "Focus Left Editor Group", Category: "Editor",
			Run: func() { a.focusPane(0) }},
		{ID: "workbench.action.focusSecondEditorGroup", Title: "Focus Right Editor Group", Category: "Editor",
			Run: func() { a.focusPane(1) }},
		{ID: "workbench.action.revealInExplorer", Title: "File: Reveal in Explorer", Category: "File",
			Run: func() { a.revealInExplorer() }},
		{ID: "editor.action.toggleWordWrap", Title: "View: Toggle Word Wrap", Category: "Editor", DefaultMods: ui.Alt, DefaultKey: ui.KeyZ,
			Run: func() { a.toggleWordWrap() }},
		{ID: "workbench.action.files.save", Title: "Save File", Category: "File", DefaultMods: ui.Cmd, DefaultKey: ui.KeyS,
			Run: func() { a.SaveActive() }},
		// T-0040 saveAs: Cmd+Shift+S is free in the registry and
		// in the framework editor's DefaultBindings (audited), so
		// it takes the chord; local projects get the native save
		// dialog, remote ones the prompt panel (saveAs in
		// fileops.go).
		{ID: "workbench.action.files.saveAs", Title: "Save As…", Category: "File", DefaultMods: ui.Cmd | ui.Shift, DefaultKey: ui.KeyS,
			Run: func() { a.saveAs() }},
		{ID: "workbench.action.closeActiveEditor", Title: "Close Active Editor", Category: "File", DefaultMods: ui.Cmd, DefaultKey: ui.KeyW,
			Run: func() {
				pane := a.focusedPanePeek()
				// A Markdown preview tab showing in the focused
				// pane closes first (batch34 W1): Ctrl+W must not
				// fall through to the underlying .md source doc.
				if rel := a.panePreviewSig(pane).Peek(); rel != "" {
					a.closeMarkdownPreviewTab(rel)
					return
				}
				if rel := a.paneDocRelPeek(pane); rel != "" {
					a.CloseDoc(rel)
				}
			}},
		{ID: "workbench.action.closeEditorsToTheRight", Title: "Close Editors to the Right", Category: "File",
			Run: func() {
				if d := a.activeDoc(); d != nil {
					a.closeEditorsToTheRight(d.Rel)
				}
			}},
		{ID: "workbench.action.closeUnmodifiedEditors", Title: "Close Saved Editors", Category: "File",
			Run: func() { a.closeSavedEditors() }},
		{ID: "editor.action.changeLanguageMode", Title: "Change Language Mode", Category: "Editor",
			Run: func() { a.changeLanguageMode() }},
		// T-0040 tab cycling. Audit (batch20): ui.KeyTab exists;
		// the framework's focus traversal only takes bare Tab /
		// Shift+Tab (ui/input.go gates on Mods&^Shift == 0) and the
		// editor's DefaultBindings bind only bare Tab/Backtab, so
		// Ctrl+Tab and Ctrl+Shift+Tab reach the window Shortcut
		// unclaimed — plain registry chords, EditorHandled=false.
		// Order is the tab-bar order, deliberately not MRU.
		{ID: "workbench.action.nextEditor", Title: "Next Editor", Category: "File", DefaultMods: ui.Ctrl, DefaultKey: ui.KeyTab,
			Run: func() { a.stepEditor(1) }},
		{ID: "workbench.action.previousEditor", Title: "Previous Editor", Category: "File", DefaultMods: ui.Ctrl | ui.Shift, DefaultKey: ui.KeyTab,
			Run: func() { a.stepEditor(-1) }},
		// T-0040 reopen: Cmd+Shift+T is free in the registry and
		// the framework editor bindings (mac Ctrl+T Transpose is a
		// different chord), so it takes the default.
		{ID: "workbench.action.reopenClosedEditor", Title: "Reopen Closed Editor", Category: "File", DefaultMods: ui.Cmd | ui.Shift, DefaultKey: ui.KeyT,
			Run: func() { a.reopenClosedEditor() }},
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

// commandByID is an O(1) cache lookup by registry ID.
func (a *App) commandByID(id string) (Command, bool) {
	_ = a.commandList()
	c, ok := a.cmdByID[id]
	return c, ok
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
		if d.IsImage || d.External() || !d.Buffer.Modified() {
			continue
		}
		// saveDoc runs the save-time external-change guard per
		// doc, sequentially (never concurrent dialogs). A cancel
		// — or a Reload that cannot read, a Save As resolution, or
		// a failed write — aborts the rest of the batch; docs
		// already saved stay saved (no rollback).
		if !a.saveDoc(d) {
			return
		}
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
// loadKeybindingModel has no comment support), toasts the full path, and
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
