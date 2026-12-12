package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/bg"
	"vsgo/internal/buffers"
	"vsgo/internal/procutil"
)

// VS Code-style ID, a palette title, an optional category for fuzzy
type Command struct {
	ID          string
	Title       string
	Category    string
	DefaultMods ui.Modifiers
	DefaultKey  ui.Key
	// EditorHandled: the framework editor binds this chord
	EditorHandled bool
	Run           func()
}

// KeybindingText renders the default chord as menus/palette show
func (c Command) KeybindingText() string {
	if c.DefaultKey == 0 {
		return ""
	}
	return ui.ShortcutText(c.DefaultMods, c.DefaultKey)
}

// commandKeyText is KeybindingText by registry ID ("" if unknown):
// the one way tooltip/menu hints in the chrome get a chord, so no
func (a *App) commandKeyText(id string) string {
	c, ok := a.commandByID(id)
	if !ok {
		return ""
	}
	return c.KeybindingText()
}

// commandList is the registry: every user action that already has a
// handler, under its VS Code command ID. DefaultMods/DefaultKey are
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
			a.gotoDefinition(d, a.activeEditorOffset(d))
		}
	}
	findRefs := func() {
		if d := a.activeDoc(); d != nil {
			a.findReferences(d, a.activeEditorOffset(d))
		}
	}
	return []Command{
		{ID: "workbench.action.quickOpen", Title: "Quick Open File…", Category: "File", DefaultMods: ui.Cmd, DefaultKey: ui.KeyP,
			Run: func() { a.openFilesPicker() }},
		{ID: "workbench.action.showCommands", Title: "Show Command Palette", Category: "Workbench", DefaultMods: ui.Cmd | ui.Shift, DefaultKey: ui.KeyP,
			Run: func() { a.openCommandsPicker() }},
		{ID: "workbench.action.newWindow", Title: "Open New Window", Category: "Workbench",
			DefaultMods: ui.Cmd | ui.Shift, DefaultKey: ui.KeyN,
			Run: func() { a.openNewWindow() }},
		{ID: "workbench.action.findInFiles", Title: "Find in Files", Category: "Search",
			Run: func() { a.setActivity("search") }},
		{ID: "workbench.action.files.openFolder", Title: "Open Folder…", Category: "File",
			Run: func() { a.openFolder() }},
		{ID: "workbench.action.openRecentProject", Title: "Open Recent Project…", Category: "File",
			Run: func() { a.openRecentPicker() }},
		{ID: "workbench.action.activateProject1", Title: "Project: Activate 1st Open Project", Category: "Workbench", DefaultMods: ui.Ctrl | ui.Alt, DefaultKey: ui.Key1,
			Run: func() { a.activateByIndex(0) }},
		{ID: "workbench.action.activateProject2", Title: "Project: Activate 2nd Open Project", Category: "Workbench", DefaultMods: ui.Ctrl | ui.Alt, DefaultKey: ui.Key2,
			Run: func() { a.activateByIndex(1) }},
		{ID: "workbench.action.activateProject3", Title: "Project: Activate 3rd Open Project", Category: "Workbench", DefaultMods: ui.Ctrl | ui.Alt, DefaultKey: ui.Key3,
			Run: func() { a.activateByIndex(2) }},
		{ID: "workbench.action.activateProject4", Title: "Project: Activate 4th Open Project", Category: "Workbench", DefaultMods: ui.Ctrl | ui.Alt, DefaultKey: ui.Key4,
			Run: func() { a.activateByIndex(3) }},
		{ID: "workbench.action.files.openLocalFolder", Title: "Open Local Folder…", Category: "File",
			Run: func() { a.openLocalFolder() }},
		{ID: "workbench.action.remote.showConnectionDialog", Title: "Connect to SSH…", Category: "Remote",
			Run: func() { a.sshOpen.Set(!a.sshOpen.Peek()) }},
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
		{ID: "git.undoLastCommit", Title: "Git: Undo Last Commit (Soft)", Category: "Git",
			Run: func() { a.gitUndoLastCommit() }},
		{ID: "git.updateSubmodules", Title: "Git: Update All Submodules", Category: "Git",
			Run: func() { a.gitUpdateAllSubmodules() }},
		{ID: "git.addWorktree", Title: "Git: Add Worktree…", Category: "Git",
			Run: func() { a.gitAddWorktree() }},
		{ID: "editor.action.revealDefinition", Title: "Go to Definition", Category: "Editor", DefaultKey: ui.KeyF12, EditorHandled: true,
			Run: revealDef},
		{ID: "editor.action.referenceSearch", Title: "Find All References", Category: "Editor", DefaultMods: ui.Shift, DefaultKey: ui.KeyF12,
			Run: findRefs},
		{ID: "editor.action.goToTypeDefinition", Title: "Go to Type Definition", Category: "Editor",
			Run: func() {
				if d := a.activeDoc(); d != nil {
					a.gotoTypeDefinition(d, a.activeEditorOffset(d))
				}
			}},
		{ID: "editor.action.goToImplementation", Title: "Go to Implementation", Category: "Editor", DefaultMods: ui.Cmd, DefaultKey: ui.KeyF12,
			Run: func() {
				if d := a.activeDoc(); d != nil {
					a.gotoImplementation(d, a.activeEditorOffset(d))
				}
			}},
		{ID: "editor.action.goToSourceDefinition", Title: "Go to Source Definition", Category: "Editor",
			Run: func() {
				if d := a.activeDoc(); d != nil {
					a.gotoSourceDefinition(d, a.activeEditorOffset(d))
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
		{ID: "editor.action.markdownPreviewTab", Title: "Markdown: Open Preview in New Tab", Category: "Editor",
			Run: func() { a.openMarkdownPreviewTab() }},
		{ID: "workbench.action.splitEditorRight", Title: "Split Editor Right", Category: "Editor", DefaultMods: ui.Cmd, DefaultKey: ui.KeyBackslash,
			Run: func() { a.splitEditorRight() }},
		{ID: "workbench.action.splitEditorDown", Title: "Split Editor Down", Category: "Editor",
			Run: func() { a.splitEditorDown() }},
		{ID: "workbench.action.closeSplitEditor", Title: "Close Split Editor", Category: "Editor",
			Run: func() { a.closeSplitEditor() }},
		{ID: "workbench.action.closeEditorGroup", Title: "Close Editor Group", Category: "Editor",
			Run: func() { a.closeEditorGroup() }},
		{ID: "workbench.action.focusFirstEditorGroup", Title: "Focus Left Editor Group", Category: "Editor",
			Run: func() { a.focusPane(0) }},
		{ID: "workbench.action.focusSecondEditorGroup", Title: "Focus Right Editor Group", Category: "Editor",
			Run: func() { a.focusPane(1) }},
		{ID: "workbench.action.focusGroup1", Title: "Focus Editor Group 1", Category: "Editor", DefaultMods: ui.Ctrl, DefaultKey: ui.Key1,
			Run: func() { a.focusGroupIndex(0) }},
		{ID: "workbench.action.focusGroup2", Title: "Focus Editor Group 2", Category: "Editor", DefaultMods: ui.Ctrl, DefaultKey: ui.Key2,
			Run: func() { a.focusGroupIndex(1) }},
		{ID: "workbench.action.focusGroup3", Title: "Focus Editor Group 3", Category: "Editor", DefaultMods: ui.Ctrl, DefaultKey: ui.Key3,
			Run: func() { a.focusGroupIndex(2) }},
		{ID: "workbench.action.focusGroup4", Title: "Focus Editor Group 4", Category: "Editor", DefaultMods: ui.Ctrl, DefaultKey: ui.Key4,
			Run: func() { a.focusGroupIndex(3) }},
		{ID: "workbench.action.focusNextGroup", Title: "Focus Next Editor Group", Category: "Editor",
			Run: func() { a.focusNextGroup() }},
		{ID: "workbench.action.moveEditorToNextGroup", Title: "Move Editor to Next Group", Category: "Editor",
			Run: func() { a.moveActiveTabByGroup(1) }},
		{ID: "workbench.action.moveEditorToLeftGroup", Title: "Move Editor to Left Group", Category: "Editor",
			Run: func() { a.moveActiveTabDirection(-1) }},
		{ID: "workbench.action.moveEditorToRightGroup", Title: "Move Editor to Right Group", Category: "Editor",
			Run: func() { a.moveActiveTabDirection(1) }},
		{ID: "workbench.action.moveTabToWindow", Title: "Reopen Tab in Window…", Category: "Editor",
			Run: func() { a.openMoveTabWindowPicker() }},
		{ID: "workbench.action.moveEditorToNewWindow", Title: "Move Editor to New Window", Category: "Editor",
			Run: func() { a.moveActiveTabToEditorWindow() }},
		{ID: "workbench.action.toggleEditorGroupLayout", Title: "Toggle Editor Group Layout", Category: "Editor", DefaultMods: ui.Shift | ui.Alt, DefaultKey: ui.Key0,
			Run: func() { a.toggleEditorGroupLayout() }},
		{ID: "workbench.action.openToSide", Title: "Open Active File to the Side", Category: "Editor", DefaultMods: ui.Ctrl, DefaultKey: ui.KeyEnter, EditorHandled: true,
			Run: func() { a.openActiveToSide() }},
		{ID: "workbench.action.closeAllInGroup", Title: "Close All Editors in Group", Category: "Editor",
			Run: func() { a.closeAllInGroup(a.focusedGroupPeek()) }},
		{ID: "workbench.action.revealInExplorer", Title: "File: Reveal in Explorer", Category: "File",
			Run: func() { a.revealInExplorer() }},
		{ID: "editor.action.toggleWordWrap", Title: "View: Toggle Word Wrap", Category: "Editor", DefaultMods: ui.Alt, DefaultKey: ui.KeyZ,
			Run: func() { a.toggleWordWrap() }},
		{ID: "workbench.action.files.save", Title: "Save File", Category: "File", DefaultMods: ui.Cmd, DefaultKey: ui.KeyS,
			Run: func() { a.SaveActive() }},
		{ID: "workbench.action.files.newUntitledFile", Title: "New Untitled File", Category: "File", DefaultMods: ui.Cmd, DefaultKey: ui.KeyN,
			Run: func() { a.newUntitledFile() }},
		{ID: "workbench.action.files.saveAs", Title: "Save As…", Category: "File", DefaultMods: ui.Cmd | ui.Shift, DefaultKey: ui.KeyS,
			Run: func() { a.saveAs() }},
		{ID: "workbench.action.closeActiveEditor", Title: "Close Active Editor", Category: "File", DefaultMods: ui.Cmd, DefaultKey: ui.KeyW,
			Run: func() {
				if g := a.focusedGroupPeek(); g != nil {
					if t, ok := g.activeTab(); ok {
						a.closeTabInGroup(g, t.ID)
					}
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
		{ID: "workbench.action.closeAllEditors", Title: "Close All Editors", Category: "File",
			Run: func() { a.closeAllDocs() }},
		{ID: "editor.action.changeLanguageMode", Title: "Change Language Mode", Category: "Editor",
			Run: func() { a.changeLanguageMode() }},
		{ID: "workbench.action.nextEditor", Title: "Next Editor", Category: "File", DefaultMods: ui.Ctrl, DefaultKey: ui.KeyTab,
			Run: func() { a.stepEditor(1) }},
		{ID: "workbench.action.previousEditor", Title: "Previous Editor", Category: "File", DefaultMods: ui.Ctrl | ui.Shift, DefaultKey: ui.KeyTab,
			Run: func() { a.stepEditor(-1) }},
		{ID: "workbench.action.reopenClosedEditor", Title: "Reopen Closed Editor", Category: "File", DefaultMods: ui.Cmd | ui.Shift, DefaultKey: ui.KeyT,
			Run: func() { a.reopenClosedEditor() }},
		{ID: "workbench.action.gotoLine", Title: "Go to Line/Column…", Category: "Editor", DefaultMods: ui.Ctrl, DefaultKey: ui.KeyG,
			Run: func() { a.openLinePicker() }},
		{ID: "workbench.action.toggleSidebarVisibility", Title: "View: Toggle Primary Side Bar", Category: "View", DefaultMods: ui.Cmd, DefaultKey: ui.KeyB,
			Run: func() { a.toggleSidebarManual() }},
		{ID: "workbench.action.files.saveAll", Title: "Save All", Category: "File",
			Run: func() { a.saveAllDocs() }},
		{ID: "workbench.action.toggleTheme", Title: "Preferences: Toggle Theme", Category: "View",
			Run: func() { a.toggleTheme() }},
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
		{ID: "workbench.action.openCrashLogFolder", Title: "Help: Open Crash Log Folder", Category: "Help",
			Run: func() { a.openCrashLogFolder() }},
		// B1 gap-fill: these chords were registered in View without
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
func (a *App) toggleSidebarManual() {
	a.setSidebarVisible(!a.sidebarVisible.Peek())
}

// saveAllDocs saves every modified open doc through saveDoc (the
// per-doc path: LSP DidSave, git/search refresh). Nil bufs (no
func (a *App) saveAllDocs() {
	if a.bufs == nil {
		return
	}
	var untitled *buffers.Doc
	for _, d := range a.bufs.Docs() {
		if d.IsImage || d.External() || !d.Buffer.Modified() {
			continue
		}
		if d.Untitled() {
			if untitled == nil {
				untitled = d
			}
			continue
		}
		if !a.saveDoc(d) {
			return
		}
	}
	if untitled != nil {
		a.saveAsFor(untitled)
	}
}

// pickItemsFromCommands adapts the registry to picker rows: the
// keybinding rides along for the row's right-aligned hint, and the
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

// editorWindowHiddenCommands act on the host layout or windows, so the
// satellite editor window's command palette hides them.
var editorWindowHiddenCommands = map[string]bool{
	"workbench.action.newWindow": true, "workbench.action.closeSplitEditor": true,
	"workbench.action.closeEditorGroup": true, "workbench.action.moveTabToWindow": true,
	"workbench.action.toggleEditorGroupLayout": true, "workbench.action.closeAllInGroup": true,
	"workbench.action.closeActiveEditor": true, "workbench.action.closeEditorsToTheRight": true,
	"workbench.action.closeUnmodifiedEditors": true, "workbench.action.closeAllEditors": true,
	"workbench.action.openToSide": true, "workbench.action.nextEditor": true,
	"workbench.action.previousEditor": true, "workbench.action.reopenClosedEditor": true,
}

func editorWindowHiddenCommand(id string) bool {
	if editorWindowHiddenCommands[id] {
		return true
	}
	for _, p := range []string{"workbench.action.splitEditor", "workbench.action.focusGroup",
		"workbench.action.focusFirstEditorGroup", "workbench.action.focusSecondEditorGroup",
		"workbench.action.focusNextGroup", "workbench.action.moveEditor"} {
		if strings.HasPrefix(id, p) {
			return true
		}
	}
	return false
}

// pickerCommands is the command list for the picker: when the picker
// belongs to the editor window, layout/window commands are hidden.
func (a *App) pickerCommands() []Command {
	cmds := a.commandList()
	if a.pickerOwner == nil {
		return cmds
	}
	out := cmds[:0:0]
	for _, c := range cmds {
		if !editorWindowHiddenCommand(c.ID) {
			out = append(out, c)
		}
	}
	return out
}

// escShortcut is one component-level Escape binding: an owner name
type escShortcut struct {
	Owner string
	Mods  ui.Modifiers
	Key   ui.Key
	Run   func()
}

// escShortcutOccupancy lists the global Escape registrations, in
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
				a.setMarkdownPreview(false)
			}
		}},
	}
}

// openFolderSettings ensures .vsgo/settings.json exists through the
// project Transport (creating .vsgo/ and a "{}" file when missing) on a
// background goroutine; slow remote Stat/Mkdir/Write must not block the UI.
func (a *App) openFolderSettings() {
	if a.proj == nil || a.bufs == nil {
		a.toastError("Open a folder first to edit its .vsgo/settings.json.")
		return
	}
	if a.folderSettingsInFlight {
		return
	}
	a.folderSettingsInFlight = true
	t := a.proj.T
	bundle := a.activeBundle
	ctx := a.gitCtx()
	bg.Go(func() {
		created := false
		var err error
		if cerr := ctx.Err(); cerr != nil {
			err = cerr
		} else if _, serr := t.Stat(folderSettingsRel); serr != nil {
			if merr := t.MkdirAll(".vsgo"); merr != nil {
				err = merr
			} else if werr := t.Write(folderSettingsRel, []byte("{}")); werr != nil {
				err = werr
			} else {
				created = true
			}
		}
		a.postRun(func() {
			a.folderSettingsInFlight = false
			if a.proj == nil || a.proj.T != t || !a.bundleIsActive(bundle) {
				return
			}
			if err != nil {
				a.toastError(folderSettingsRel + ": " + err.Error())
				return
			}
			if created {
				a.invalidateTree()
			}
			a.openRel(folderSettingsRel, nil, false)
		})
	})
}

// startRevealCmd launches the OS file-manager reveal; a test seam
var startRevealCmd = func(name string, args ...string) error {
	return procutil.NoWindow(exec.Command(name, args...)).Start()
}

// revealCommandFor builds the platform reveal command for path:
// Windows explorer /select, macOS open -R, everything else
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

// openDirCommandFor builds the platform command that opens dir in a file manager.
func openDirCommandFor(goos, dir string) (string, []string) {
	switch goos {
	case "windows":
		return "explorer", []string{dir}
	case "darwin":
		return "open", []string{dir}
	default:
		return "xdg-open", []string{dir}
	}
}

// openCrashLogFolder creates (if needed) and opens CrashLogDir in a file manager.
func (a *App) openCrashLogFolder() {
	dir := CrashLogDir()
	if dir == "" {
		a.toastMsg("Crash logging is disabled.")
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		a.toastError("Open crash logs: " + err.Error())
		return
	}
	name, args := openDirCommandFor(runtime.GOOS, dir)
	if err := startRevealCmd(name, args...); err != nil {
		a.toastError("Open crash logs: " + err.Error())
		return
	}
	a.toastMsg(dir)
}

func (a *App) openUserSettingsFile() {
	a.revealLocalConfigFile(a.settingsFile, "{}")
}

func (a *App) openKeybindingsFile() {
	a.revealLocalConfigFile(keybindingsPath(), "[]")
}

// revealLocalConfigFile ensures the local config file exists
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
