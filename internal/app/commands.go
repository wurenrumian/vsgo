package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/bg"
	"vsgo/internal/buffers"
	"vsgo/internal/locales"
	"vsgo/internal/procutil"
	isettings "vsgo/internal/settings"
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

// commandList returns the cached command registry for this App.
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
	// Alt+1..9 jumps to a tab; macOS uses Cmd (ui.Cmd is Super there,
	// Ctrl elsewhere, which would collide with Ctrl+1..4 focusGroup).
	tabMods := ui.Alt
	if runtime.GOOS == "darwin" {
		tabMods = ui.Cmd
	}
	return []Command{
		{ID: "workbench.action.quickOpen", Title: locales.CommandWorkbenchActionQuickOpen(), Category: "File", DefaultMods: ui.Cmd, DefaultKey: ui.KeyP,
			Run: func() { a.openFilesPicker() }},
		{ID: "workbench.action.showCommands", Title: locales.CommandWorkbenchActionShowCommands(), Category: "Workbench", DefaultMods: ui.Cmd | ui.Shift, DefaultKey: ui.KeyP,
			Run: func() { a.openCommandsPicker() }},
		{ID: "workbench.action.newWindow", Title: locales.CommandWorkbenchActionNewWindow(), Category: "Workbench",
			DefaultMods: ui.Cmd | ui.Shift, DefaultKey: ui.KeyN,
			Run: func() { a.openNewWindow() }},
		{ID: "workbench.action.findInFiles", Title: locales.CommandWorkbenchActionFindInFiles(), Category: "Search",
			Run: func() { a.revealActivity("search") }},
		{ID: "workbench.action.replaceInFiles", Title: locales.CommandWorkbenchActionReplaceInFiles(), Category: "Search", DefaultMods: ui.Cmd | ui.Shift, DefaultKey: ui.KeyH,
			Run: func() { a.showReplaceInFiles() }},
		{ID: "workbench.action.files.openFile", Title: locales.CommandWorkbenchActionFilesOpenFile(), Category: "File", DefaultMods: ui.Cmd, DefaultKey: ui.KeyO,
			Run: func() { a.openFileDialogAction() }},
		{ID: "workbench.action.files.openFolder", Title: locales.CommandWorkbenchActionFilesOpenFolder(), Category: "File",
			Run: func() { a.openFolder() }},
		{ID: "workbench.action.openRecentProject", Title: locales.CommandWorkbenchActionOpenRecentProject(), Category: "File", DefaultMods: ui.Cmd, DefaultKey: ui.KeyR,
			Run: func() { a.openRecentPicker() }},
		{ID: "workbench.action.activateProject1", Title: locales.CommandWorkbenchActionActivateProject1(), Category: "Workbench", DefaultMods: ui.Ctrl | ui.Alt, DefaultKey: ui.Key1,
			Run: func() { a.activateByIndex(0) }},
		{ID: "workbench.action.activateProject2", Title: locales.CommandWorkbenchActionActivateProject2(), Category: "Workbench", DefaultMods: ui.Ctrl | ui.Alt, DefaultKey: ui.Key2,
			Run: func() { a.activateByIndex(1) }},
		{ID: "workbench.action.activateProject3", Title: locales.CommandWorkbenchActionActivateProject3(), Category: "Workbench", DefaultMods: ui.Ctrl | ui.Alt, DefaultKey: ui.Key3,
			Run: func() { a.activateByIndex(2) }},
		{ID: "workbench.action.activateProject4", Title: locales.CommandWorkbenchActionActivateProject4(), Category: "Workbench", DefaultMods: ui.Ctrl | ui.Alt, DefaultKey: ui.Key4,
			Run: func() { a.activateByIndex(3) }},
		{ID: "workbench.action.files.openLocalFolder", Title: locales.CommandWorkbenchActionFilesOpenLocalFolder(), Category: "File",
			Run: func() { a.openLocalFolder() }},
		{ID: "workbench.action.remote.showConnectionDialog", Title: locales.CommandWorkbenchActionRemoteShowConnectionDialog(), Category: "Remote",
			Run: func() { a.sshOpen.Set(!a.sshOpen.Peek()) }},
		{ID: "workbench.action.remote.connectWSL", Title: locales.CommandWorkbenchActionRemoteConnectWSL(), Category: "Remote",
			Run: func() { a.openWSLPanel() }},
		{ID: "workbench.action.remote.disconnect", Title: locales.CommandWorkbenchActionRemoteDisconnect(), Category: "Remote",
			Run: func() { a.remoteDisconnect() }},
		{ID: "workbench.action.remote.reconnect", Title: locales.CommandWorkbenchActionRemoteReconnect(), Category: "Remote",
			Run: func() { a.remoteReconnect() }},
		{ID: "workbench.action.remote.closeRemote", Title: locales.CommandWorkbenchActionRemoteCloseRemote(), Category: "Remote",
			Run: func() { a.clearRemoteProject() }},
		{ID: "workbench.view.explorer", Title: locales.CommandWorkbenchViewExplorer(), Category: "View", DefaultMods: ui.Cmd | ui.Shift, DefaultKey: ui.KeyE,
			Run: func() { a.revealActivity("explorer") }},
		{ID: "workbench.view.search", Title: locales.CommandWorkbenchViewSearch(), Category: "View", DefaultMods: ui.Cmd | ui.Shift, DefaultKey: ui.KeyF,
			Run: func() { a.revealActivity("search") }},
		{ID: "workbench.view.scm", Title: locales.CommandWorkbenchViewScm(), Category: "View", DefaultMods: ui.Cmd | ui.Shift, DefaultKey: ui.KeyG,
			Run: func() { a.revealActivity("git") }},
		{ID: "workbench.action.trustProject", Title: locales.CommandWorkbenchActionTrustProject(), Category: "Workbench",
			Run: func() { a.trustActiveProject() }},
		{ID: "workbench.action.restrictProject", Title: locales.CommandWorkbenchActionRestrictProject(), Category: "Workbench",
			Run: func() { a.restrictActiveProject() }},
		{ID: "git.stageActiveFile", Title: locales.CommandGitStageActiveFile(), Category: "Git",
			Run: func() { a.gitStageActiveFile(true) }},
		{ID: "git.unstageActiveFile", Title: locales.CommandGitUnstageActiveFile(), Category: "Git",
			Run: func() { a.gitStageActiveFile(false) }},
		{ID: "git.stageAll", Title: locales.CommandGitStageAll(), Category: "Git",
			Run: func() { a.gitStageAll() }},
		{ID: "git.unstageAll", Title: locales.CommandGitUnstageAll(), Category: "Git",
			Run: func() { a.gitUnstageAll() }},
		{ID: "git.commit", Title: locales.CommandGitCommit(), Category: "Git",
			Run: func() { a.gitFocusCommit() }},
		{ID: "git.fetch", Title: locales.CommandGitFetch(), Category: "Git",
			Run: func() { a.gitFetch() }},
		{ID: "git.pull", Title: locales.CommandGitPull(), Category: "Git",
			Run: func() { a.gitPull() }},
		{ID: "git.push", Title: locales.CommandGitPush(), Category: "Git",
			Run: func() { a.gitPush() }},
		{ID: "git.stash", Title: locales.CommandGitStash(), Category: "Git",
			Run: func() { a.gitStash() }},
		{ID: "git.stashApply", Title: locales.CommandGitStashApply(), Category: "Git",
			Run: func() { a.gitStashPick(a.gitStashApply) }},
		{ID: "git.stashPop", Title: locales.CommandGitStashPop(), Category: "Git",
			Run: func() { a.gitStashPick(a.gitStashPop) }},
		{ID: "git.stashDrop", Title: locales.CommandGitStashDrop(), Category: "Git",
			Run: func() { a.gitStashPick(a.gitStashDrop) }},
		{ID: "git.checkout", Title: locales.CommandGitCheckout(), Category: "Git",
			Run: func() {
				a.setActivity("git")
				if !a.gitState.branchPanel.Peek() {
					a.toggleBranchPanel()
				}
			}},
		{ID: "git.blame", Title: locales.CommandGitBlame(), Category: "Git",
			Run: func() { a.blameCurrentFile() }},
		{ID: "git.openGraph", Title: locales.CommandGitOpenGraph(), Category: "Git",
			Run: func() { a.openGitGraph() }},
		{ID: "git.undoLastCommit", Title: locales.CommandGitUndoLastCommit(), Category: "Git",
			Run: func() { a.gitUndoLastCommit() }},
		{ID: "git.updateSubmodules", Title: locales.CommandGitUpdateSubmodules(), Category: "Git",
			Run: func() { a.gitUpdateAllSubmodules() }},
		{ID: "git.addWorktree", Title: locales.CommandGitAddWorktree(), Category: "Git",
			Run: func() { a.gitAddWorktree() }},
		{ID: "editor.action.revealDefinition", Title: locales.CommandEditorActionRevealDefinition(), Category: "Editor", DefaultKey: ui.KeyF12, EditorHandled: true,
			Run: revealDef},
		{ID: "editor.action.referenceSearch", Title: locales.CommandEditorActionReferenceSearch(), Category: "Editor", DefaultMods: ui.Shift, DefaultKey: ui.KeyF12,
			Run: findRefs},
		{ID: "editor.action.goToTypeDefinition", Title: locales.CommandEditorActionGoToTypeDefinition(), Category: "Editor",
			Run: func() {
				if d := a.activeDoc(); d != nil {
					a.gotoTypeDefinition(d, a.activeEditorOffset(d))
				}
			}},
		{ID: "editor.action.goToImplementation", Title: locales.CommandEditorActionGoToImplementation(), Category: "Editor", DefaultMods: ui.Cmd, DefaultKey: ui.KeyF12,
			Run: func() {
				if d := a.activeDoc(); d != nil {
					a.gotoImplementation(d, a.activeEditorOffset(d))
				}
			}},
		{ID: "editor.action.goToSourceDefinition", Title: locales.CommandEditorActionGoToSourceDefinition(), Category: "Editor",
			Run: func() {
				if d := a.activeDoc(); d != nil {
					a.gotoSourceDefinition(d, a.activeEditorOffset(d))
				}
			}},
		{ID: "editor.action.nextMarker", Title: locales.CommandEditorActionNextMarker(), Category: "Editor", DefaultKey: ui.KeyF8,
			Run: func() { a.gotoDiagnostic(1) }},
		{ID: "editor.action.prevMarker", Title: locales.CommandEditorActionPrevMarker(), Category: "Editor", DefaultMods: ui.Shift, DefaultKey: ui.KeyF8,
			Run: func() { a.gotoDiagnostic(-1) }},
		{ID: "workbench.action.showDocumentSymbols", Title: locales.CommandWorkbenchActionShowDocumentSymbols(), Category: "Editor", DefaultMods: ui.Cmd | ui.Shift, DefaultKey: ui.KeyO,
			Run: func() { a.OpenOutline() }},
		{ID: "workbench.action.showAllSymbols", Title: locales.CommandWorkbenchActionShowAllSymbols(), Category: "Editor", DefaultMods: ui.Cmd, DefaultKey: ui.KeyT,
			Run: func() { a.openWorkspaceSymbolsPicker() }},
		{ID: "editor.action.rename", Title: locales.CommandEditorActionRename(), Category: "Editor", DefaultKey: ui.KeyF2,
			Run: func() { a.BeginRename() }},
		{ID: "editor.action.formatDocument", Title: locales.CommandEditorActionFormatDocument(), Category: "Editor", DefaultMods: ui.Shift | ui.Alt, DefaultKey: ui.KeyF,
			Run: func() { a.FormatActive() }},
		{ID: "editor.action.formatSelection", Title: locales.CommandEditorActionFormatSelection(), Category: "Editor",
			Run: func() { a.FormatSelectionActive() }},
		{ID: "editor.action.organizeImports", Title: locales.CommandEditorActionOrganizeImports(), Category: "Editor", DefaultMods: ui.Shift | ui.Alt, DefaultKey: ui.KeyO,
			Run: func() { a.OrganizeImportsActive() }},
		{ID: "editor.action.fixAll", Title: locales.CommandEditorActionFixAll(), Category: "Editor",
			Run: func() { a.FixAllActive() }},
		{ID: "editor.action.quickFix", Title: locales.CommandEditorActionQuickFix(), Category: "Editor", DefaultMods: ui.Cmd, DefaultKey: ui.KeyPeriod,
			Run: func() { a.QuickFixActive() }},
		{ID: "editor.action.showHover", Title: locales.CommandEditorActionShowHover(), Category: "Editor",
			Run: func() { a.ShowHoverActive() }},
		{ID: "lsp.restartServers", Title: locales.CommandLspRestartServers(), Category: "Editor",
			Run: func() { a.restartLanguageServers() }},
		{ID: "editor.fold", Title: locales.CommandEditorFold(), Category: "Editor",
			Run: func() { a.runActiveEditorCommand(editor.Fold) }},
		{ID: "editor.unfold", Title: locales.CommandEditorUnfold(), Category: "Editor",
			Run: func() { a.runActiveEditorCommand(editor.Unfold) }},
		{ID: "editor.foldAll", Title: locales.CommandEditorFoldAll(), Category: "Editor",
			Run: func() { a.runActiveEditorCommand(editor.FoldAll) }},
		{ID: "editor.unfoldAll", Title: locales.CommandEditorUnfoldAll(), Category: "Editor",
			Run: func() { a.runActiveEditorCommand(editor.UnfoldAll) }},
		{ID: "editor.action.jumpToBracket", Title: locales.CommandEditorActionJumpToBracket(), Category: "Editor",
			Run: func() { a.runActiveEditorCommand(editor.MoveToBracket) }},
		{ID: "workbench.action.editor.nextChange", Title: locales.CommandWorkbenchActionEditorNextChange(), Category: "Editor",
			Run: func() { a.runActiveEditorCommand(editor.NextHunk) }},
		{ID: "workbench.action.editor.previousChange", Title: locales.CommandWorkbenchActionEditorPreviousChange(), Category: "Editor",
			Run: func() { a.runActiveEditorCommand(editor.PreviousHunk) }},
		{ID: "diff.toggleLayout", Title: locales.CommandDiffToggleLayout(), Category: "View",
			Run: func() { a.toggleActiveDiffLayout() }},
		{ID: "workbench.actions.view.references", Title: locales.CommandWorkbenchActionsViewReferences(), Category: "View",
			Run: func() { a.toggleReferencesPanel() }},
		{ID: "editor.action.sortLinesAscending", Title: locales.CommandEditorActionSortLinesAscending(), Category: "Editor",
			Run: func() { a.runActiveEditorCommand(editor.SortLines) }},
		{ID: "editor.action.sortLinesCaseInsensitive", Title: locales.CommandEditorActionSortLinesCaseInsensitive(), Category: "Editor",
			Run: func() { a.runActiveEditorCommand(editor.SortLinesCaseInsensitive) }},
		{ID: "editor.action.reverseLines", Title: locales.CommandEditorActionReverseLines(), Category: "Editor",
			Run: func() { a.runActiveEditorCommand(editor.ReverseLines) }},
		{ID: "editor.action.uniqueLines", Title: locales.CommandEditorActionUniqueLines(), Category: "Editor",
			Run: func() { a.runActiveEditorCommand(editor.UniqueLines) }},
		{ID: "editor.action.transformToUppercase", Title: locales.CommandEditorActionTransformToUppercase(), Category: "Editor",
			Run: func() { a.runActiveEditorCommand(editor.Uppercase) }},
		{ID: "editor.action.transformToLowercase", Title: locales.CommandEditorActionTransformToLowercase(), Category: "Editor",
			Run: func() { a.runActiveEditorCommand(editor.Lowercase) }},
		{ID: "editor.action.transformToTitlecase", Title: locales.CommandEditorActionTransformToTitlecase(), Category: "Editor",
			Run: func() { a.runActiveEditorCommand(editor.TitleCase) }},
		{ID: "editor.action.transformToSnakecase", Title: locales.CommandEditorActionTransformToSnakecase(), Category: "Editor",
			Run: func() { a.runActiveEditorCommand(editor.SnakeCase) }},
		{ID: "editor.action.transformToKebabcase", Title: locales.CommandEditorActionTransformToKebabcase(), Category: "Editor",
			Run: func() { a.runActiveEditorCommand(editor.KebabCase) }},
		{ID: "editor.action.transformToCamelcase", Title: locales.CommandEditorActionTransformToCamelcase(), Category: "Editor",
			Run: func() { a.runActiveEditorCommand(editor.CamelCase) }},
		{ID: "editor.action.transformToPascalcase", Title: locales.CommandEditorActionTransformToPascalcase(), Category: "Editor",
			Run: func() { a.runActiveEditorCommand(editor.PascalCase) }},
		{ID: "editor.action.trimTrailingWhitespace", Title: locales.CommandEditorActionTrimTrailingWhitespace(), Category: "Editor",
			Run: func() { a.runActiveEditorCommand(editor.TrimTrailingWhitespace) }},
		{ID: "editor.action.transposeLetters", Title: locales.CommandEditorActionTransposeLetters(), Category: "Editor",
			Run: func() { a.runActiveEditorCommand(editor.Transpose) }},
		{ID: "editor.action.duplicateSelection", Title: locales.CommandEditorActionDuplicateSelection(), Category: "Editor",
			Run: func() { a.runActiveEditorCommand(editor.DuplicateSelection) }},
		{ID: "editor.action.addSelectionToPreviousFindMatch", Title: locales.CommandEditorActionAddSelectionToPreviousFindMatch(), Category: "Editor",
			Run: func() { a.runActiveEditorCommand(editor.SelectPrevious) }},
		{ID: "editor.action.insertCursorAbove", Title: locales.CommandEditorActionInsertCursorAbove(), Category: "Editor",
			Run: func() { a.runActiveEditorCommand(editor.AddCursorAbove) }},
		{ID: "editor.action.insertCursorBelow", Title: locales.CommandEditorActionInsertCursorBelow(), Category: "Editor",
			Run: func() { a.runActiveEditorCommand(editor.AddCursorBelow) }},
		{ID: "editor.action.insertCursorAtEndOfEachLineSelected", Title: locales.CommandEditorActionInsertCursorAtEndOfEachLineSelected(), Category: "Editor", DefaultMods: ui.Shift | ui.Alt, DefaultKey: ui.KeyI,
			Run: func() { a.runActiveEditorCommand(editor.SplitSelectionIntoLines) }},
		{ID: "editor.action.markdownPreview", Title: locales.CommandEditorActionMarkdownPreview(), Category: "Editor",
			Run: func() { a.toggleMarkdownPreview() }},
		{ID: "editor.action.markdownPreviewTab", Title: locales.CommandEditorActionMarkdownPreviewTab(), Category: "Editor",
			Run: func() { a.openMarkdownPreviewTab() }},
		{ID: "editor.action.markdownPreviewToSide", Title: locales.CommandEditorActionMarkdownPreviewToSide(), Category: "Editor", DefaultMods: ui.Cmd | ui.Shift, DefaultKey: ui.KeyV,
			Run: func() { a.toggleMarkdownPreviewToSide() }},
		{ID: "workbench.action.splitEditorRight", Title: locales.CommandWorkbenchActionSplitEditorRight(), Category: "Editor", DefaultMods: ui.Cmd, DefaultKey: ui.KeyBackslash,
			Run: func() { a.splitEditorRight() }},
		{ID: "workbench.action.splitEditorDown", Title: locales.CommandWorkbenchActionSplitEditorDown(), Category: "Editor",
			Run: func() { a.splitEditorDown() }},
		{ID: "workbench.action.splitEditorLeft", Title: locales.CommandWorkbenchActionSplitEditorLeft(), Category: "Editor",
			Run: func() { a.splitEditorLeft() }},
		{ID: "workbench.action.splitEditorUp", Title: locales.CommandWorkbenchActionSplitEditorUp(), Category: "Editor",
			Run: func() { a.splitEditorUp() }},
		{ID: "workbench.action.closeSplitEditor", Title: locales.CommandWorkbenchActionCloseSplitEditor(), Category: "Editor",
			Run: func() { a.closeSplitEditor() }},
		{ID: "workbench.action.closeEditorGroup", Title: locales.CommandWorkbenchActionCloseEditorGroup(), Category: "Editor",
			Run: func() { a.closeEditorGroup() }},
		{ID: "workbench.action.focusFirstEditorGroup", Title: locales.CommandWorkbenchActionFocusFirstEditorGroup(), Category: "Editor",
			Run: func() { a.focusPane(0) }},
		{ID: "workbench.action.focusSecondEditorGroup", Title: locales.CommandWorkbenchActionFocusSecondEditorGroup(), Category: "Editor",
			Run: func() { a.focusPane(1) }},
		{ID: "workbench.action.focusGroup1", Title: locales.CommandWorkbenchActionFocusGroup1(), Category: "Editor", DefaultMods: ui.Ctrl, DefaultKey: ui.Key1,
			Run: func() { a.focusGroupIndex(0) }},
		{ID: "workbench.action.focusGroup2", Title: locales.CommandWorkbenchActionFocusGroup2(), Category: "Editor", DefaultMods: ui.Ctrl, DefaultKey: ui.Key2,
			Run: func() { a.focusGroupIndex(1) }},
		{ID: "workbench.action.focusGroup3", Title: locales.CommandWorkbenchActionFocusGroup3(), Category: "Editor", DefaultMods: ui.Ctrl, DefaultKey: ui.Key3,
			Run: func() { a.focusGroupIndex(2) }},
		{ID: "workbench.action.focusGroup4", Title: locales.CommandWorkbenchActionFocusGroup4(), Category: "Editor", DefaultMods: ui.Ctrl, DefaultKey: ui.Key4,
			Run: func() { a.focusGroupIndex(3) }},
		{ID: "workbench.action.activateTab1", Title: locales.CommandWorkbenchActionActivateTab1(), Category: "View", DefaultMods: tabMods, DefaultKey: ui.Key1,
			Run: func() { a.activateTabByIndex(0) }},
		{ID: "workbench.action.activateTab2", Title: locales.CommandWorkbenchActionActivateTab2(), Category: "View", DefaultMods: tabMods, DefaultKey: ui.Key2,
			Run: func() { a.activateTabByIndex(1) }},
		{ID: "workbench.action.activateTab3", Title: locales.CommandWorkbenchActionActivateTab3(), Category: "View", DefaultMods: tabMods, DefaultKey: ui.Key3,
			Run: func() { a.activateTabByIndex(2) }},
		{ID: "workbench.action.activateTab4", Title: locales.CommandWorkbenchActionActivateTab4(), Category: "View", DefaultMods: tabMods, DefaultKey: ui.Key4,
			Run: func() { a.activateTabByIndex(3) }},
		{ID: "workbench.action.activateTab5", Title: locales.CommandWorkbenchActionActivateTab5(), Category: "View", DefaultMods: tabMods, DefaultKey: ui.Key5,
			Run: func() { a.activateTabByIndex(4) }},
		{ID: "workbench.action.activateTab6", Title: locales.CommandWorkbenchActionActivateTab6(), Category: "View", DefaultMods: tabMods, DefaultKey: ui.Key6,
			Run: func() { a.activateTabByIndex(5) }},
		{ID: "workbench.action.activateTab7", Title: locales.CommandWorkbenchActionActivateTab7(), Category: "View", DefaultMods: tabMods, DefaultKey: ui.Key7,
			Run: func() { a.activateTabByIndex(6) }},
		{ID: "workbench.action.activateTab8", Title: locales.CommandWorkbenchActionActivateTab8(), Category: "View", DefaultMods: tabMods, DefaultKey: ui.Key8,
			Run: func() { a.activateTabByIndex(7) }},
		{ID: "workbench.action.activateTab9", Title: locales.CommandWorkbenchActionActivateTab9(), Category: "View", DefaultMods: tabMods, DefaultKey: ui.Key9,
			Run: func() { a.activateTabByIndex(8) }},
		{ID: "workbench.action.activateLastTabInGroup", Title: locales.CommandWorkbenchActionActivateLastTabInGroup(), Category: "View", DefaultMods: ui.Alt, DefaultKey: ui.Key0,
			Run: func() { a.activateLastTabInGroup() }},
		{ID: "workbench.action.focusNextGroup", Title: locales.CommandWorkbenchActionFocusNextGroup(), Category: "Editor",
			Run: func() { a.focusNextGroup() }},
		{ID: "workbench.action.moveEditorToNextGroup", Title: locales.CommandWorkbenchActionMoveEditorToNextGroup(), Category: "Editor", DefaultMods: ui.Cmd | ui.Alt, DefaultKey: ui.KeyRight,
			Run: func() { a.moveActiveTabByGroup(1) }},
		{ID: "workbench.action.moveEditorToPreviousGroup", Title: locales.CommandWorkbenchActionMoveEditorToPreviousGroup(), Category: "Editor", DefaultMods: ui.Cmd | ui.Alt, DefaultKey: ui.KeyLeft,
			Run: func() { a.moveActiveTabByGroup(-1) }},
		{ID: "workbench.action.moveEditorToLeftGroup", Title: locales.CommandWorkbenchActionMoveEditorToLeftGroup(), Category: "Editor",
			Run: func() { a.moveActiveTabDirection(-1) }},
		{ID: "workbench.action.moveEditorToRightGroup", Title: locales.CommandWorkbenchActionMoveEditorToRightGroup(), Category: "Editor",
			Run: func() { a.moveActiveTabDirection(1) }},
		{ID: "workbench.action.moveTabLeftInGroup", Title: locales.CommandWorkbenchActionMoveTabLeftInGroup(), Category: "Editor", DefaultMods: ui.Cmd | ui.Shift, DefaultKey: ui.KeyPageUp,
			Run: func() { a.moveActiveTabInGroup(-1) }},
		{ID: "workbench.action.moveTabRightInGroup", Title: locales.CommandWorkbenchActionMoveTabRightInGroup(), Category: "Editor", DefaultMods: ui.Cmd | ui.Shift, DefaultKey: ui.KeyPageDown,
			Run: func() { a.moveActiveTabInGroup(1) }},
		{ID: "workbench.action.moveTabToWindow", Title: locales.CommandWorkbenchActionMoveTabToWindow(), Category: "Editor",
			Run: func() { a.openMoveTabWindowPicker() }},
		{ID: "workbench.action.moveEditorToNewWindow", Title: locales.CommandWorkbenchActionMoveEditorToNewWindow(), Category: "Editor",
			Run: func() { a.moveActiveTabToEditorWindow() }},
		{ID: "workbench.action.toggleEditorGroupLayout", Title: locales.CommandWorkbenchActionToggleEditorGroupLayout(), Category: "Editor", DefaultMods: ui.Shift | ui.Alt, DefaultKey: ui.Key0,
			Run: func() { a.toggleEditorGroupLayout() }},
		{ID: "workbench.action.openToSide", Title: locales.CommandWorkbenchActionOpenToSide(), Category: "Editor", DefaultMods: ui.Ctrl, DefaultKey: ui.KeyEnter, EditorHandled: true,
			Run: func() { a.openActiveToSide() }},
		{ID: "workbench.action.closeAllInGroup", Title: locales.CommandWorkbenchActionCloseAllInGroup(), Category: "Editor",
			Run: func() { a.closeAllInGroup(a.focusedGroupPeek()) }},
		{ID: "workbench.action.revealInExplorer", Title: locales.CommandWorkbenchActionRevealInExplorer(), Category: "File",
			Run: func() { a.revealInExplorer() }},
		{ID: "workbench.action.files.copyPath", Title: locales.CommandWorkbenchActionFilesCopyPath(), Category: "File", DefaultMods: ui.Shift | ui.Alt, DefaultKey: ui.KeyC,
			Run: func() { a.copyActiveFilePath(false) }},
		{ID: "workbench.action.files.copyRelativePath", Title: locales.CommandWorkbenchActionFilesCopyRelativePath(), Category: "File",
			Run: func() { a.copyActiveFilePath(true) }},
		{ID: "workbench.action.revealInOSFileManager", Title: locales.CommandWorkbenchActionRevealInOSFileManager(), Category: "File", DefaultMods: ui.Cmd | ui.Alt, DefaultKey: ui.KeyR,
			Run: func() { a.revealActiveInOSFileManager() }},
		{ID: "editor.action.toggleWordWrap", Title: locales.CommandEditorActionToggleWordWrap(), Category: "Editor", DefaultMods: ui.Alt, DefaultKey: ui.KeyZ,
			Run: func() { a.toggleWordWrap() }},
		{ID: "workbench.action.files.save", Title: locales.CommandWorkbenchActionFilesSave(), Category: "File", DefaultMods: ui.Cmd, DefaultKey: ui.KeyS,
			Run: func() { a.SaveActive() }},
		{ID: "workbench.action.files.newUntitledFile", Title: locales.CommandWorkbenchActionFilesNewUntitledFile(), Category: "File", DefaultMods: ui.Cmd, DefaultKey: ui.KeyN,
			Run: func() { a.newUntitledFile() }},
		{ID: "workbench.action.files.saveAs", Title: locales.CommandWorkbenchActionFilesSaveAs(), Category: "File", DefaultMods: ui.Cmd | ui.Shift, DefaultKey: ui.KeyS,
			Run: func() { a.saveAs() }},
		{ID: "workbench.action.closeActiveEditor", Title: locales.CommandWorkbenchActionCloseActiveEditor(), Category: "File", DefaultMods: ui.Cmd, DefaultKey: ui.KeyW,
			Run: func() {
				if g := a.focusedGroupPeek(); g != nil {
					if t, ok := g.activeTab(); ok {
						a.closeTabInGroup(g, t.ID)
					}
				}
			}},
		{ID: "workbench.action.closeEditorsToTheRight", Title: locales.CommandWorkbenchActionCloseEditorsToTheRight(), Category: "File",
			Run: func() {
				if d := a.activeDoc(); d != nil {
					a.closeEditorsToTheRight(d.Rel)
				}
			}},
		{ID: "workbench.action.closeUnmodifiedEditors", Title: locales.CommandWorkbenchActionCloseUnmodifiedEditors(), Category: "File",
			Run: func() { a.closeSavedEditors() }},
		{ID: "workbench.action.closeAllEditors", Title: locales.CommandWorkbenchActionCloseAllEditors(), Category: "File",
			Run: func() { a.closeAllDocs() }},
		{ID: "editor.action.changeLanguageMode", Title: locales.CommandEditorActionChangeLanguageMode(), Category: "Editor",
			Run: func() { a.changeLanguageMode() }},
		{ID: "workbench.action.openNextRecentlyUsedEditorInGroup", Title: locales.CommandWorkbenchActionOpenNextRecentlyUsedEditorInGroup(), Category: "File", DefaultMods: ui.Ctrl, DefaultKey: ui.KeyTab,
			Run: func() { a.stepEditorMRU(1) }},
		{ID: "workbench.action.openPreviousRecentlyUsedEditorInGroup", Title: locales.CommandWorkbenchActionOpenPreviousRecentlyUsedEditorInGroup(), Category: "File", DefaultMods: ui.Ctrl | ui.Shift, DefaultKey: ui.KeyTab,
			Run: func() { a.stepEditorMRU(-1) }},
		{ID: "workbench.action.nextEditor", Title: locales.CommandWorkbenchActionNextEditor(), Category: "File", DefaultMods: ui.Ctrl, DefaultKey: ui.KeyPageDown,
			Run: func() { a.stepEditor(1) }},
		{ID: "workbench.action.previousEditor", Title: locales.CommandWorkbenchActionPreviousEditor(), Category: "File", DefaultMods: ui.Ctrl, DefaultKey: ui.KeyPageUp,
			Run: func() { a.stepEditor(-1) }},
		{ID: "workbench.action.reopenClosedEditor", Title: locales.CommandWorkbenchActionReopenClosedEditor(), Category: "File", DefaultMods: ui.Cmd | ui.Shift, DefaultKey: ui.KeyT,
			Run: func() { a.reopenClosedEditor() }},
		{ID: "workbench.action.gotoLine", Title: locales.CommandWorkbenchActionGotoLine(), Category: "Editor", DefaultMods: ui.Ctrl, DefaultKey: ui.KeyG,
			Run: func() { a.openLinePicker() }},
		{ID: "workbench.action.toggleSidebarVisibility", Title: locales.CommandWorkbenchActionToggleSidebarVisibility(), Category: "View", DefaultMods: ui.Cmd, DefaultKey: ui.KeyB,
			Run: func() { a.toggleSidebarManual() }},
		{ID: "workbench.action.files.saveAll", Title: locales.CommandWorkbenchActionFilesSaveAll(), Category: "File", DefaultMods: ui.Cmd | ui.Alt, DefaultKey: ui.KeyS,
			Run: func() { a.saveAllDocs() }},
		{ID: "workbench.action.toggleTheme", Title: locales.CommandWorkbenchActionToggleTheme(), Category: "View",
			Run: func() { a.toggleTheme() }},
		{ID: "workbench.action.openSettings", Title: locales.CommandWorkbenchActionOpenSettings(), Category: "Preferences", DefaultMods: ui.Cmd, DefaultKey: ui.KeyComma,
			Run: func() { a.toggleSettings() }},
		{ID: "workbench.action.openFolderSettings", Title: locales.CommandWorkbenchActionOpenFolderSettings(), Category: "Preferences",
			Run: func() { a.openFolderSettings() }},
		{ID: "workbench.action.openUserSettings", Title: locales.CommandWorkbenchActionOpenUserSettings(), Category: "Preferences",
			Run: func() { a.openUserSettingsFile() }},
		{ID: "workbench.action.openKeybindings", Title: locales.CommandWorkbenchActionOpenKeybindings(), Category: "Preferences",
			Run: func() { a.openKeybindingsPage() }},
		{ID: "workbench.action.openKeybindingsFile", Title: locales.CommandWorkbenchActionOpenKeybindingsFile(), Category: "Preferences",
			Run: func() { a.openKeybindingsFile() }},
		{ID: "workbench.action.zoomIn", Title: locales.CommandWorkbenchActionZoomIn(), Category: "View", DefaultMods: ui.Cmd, DefaultKey: ui.KeyEqual,
			Run: func() { a.zoomBy(1) }},
		{ID: "workbench.action.zoomOut", Title: locales.CommandWorkbenchActionZoomOut(), Category: "View", DefaultMods: ui.Cmd, DefaultKey: ui.KeyMinus,
			Run: func() { a.zoomBy(-1) }},
		{ID: "workbench.action.zoomReset", Title: locales.CommandWorkbenchActionZoomReset(), Category: "View", DefaultMods: ui.Cmd, DefaultKey: ui.Key0,
			Run: func() { a.resetZoom() }},
		{ID: "workbench.action.toggleFullScreen", Title: locales.CommandWorkbenchActionToggleFullScreen(), Category: "View", DefaultKey: ui.KeyF11,
			Run: func() { a.toggleFullScreen() }},
		{ID: "workbench.action.showErrors", Title: locales.CommandWorkbenchActionShowErrors(), Category: "View",
			Run: func() { a.toggleErrors() }},
		{ID: "workbench.action.openCrashLogFolder", Title: locales.CommandWorkbenchActionOpenCrashLogFolder(), Category: "Help",
			Run: func() { a.openCrashLogFolder() }},
		{ID: "help.checkForUpdates", Title: locales.CommandHelpCheckForUpdates(), Category: "Help",
			Run: func() { a.checkForUpdatesNow() }},
		// Navigation chords registered here so they appear in the palette and keybindings.
		{ID: "workbench.action.navigateBack", Title: locales.CommandWorkbenchActionNavigateBack(), Category: "Editor", DefaultMods: ui.Alt, DefaultKey: ui.KeyLeft,
			Run: func() { a.jumpBy(-1) }},
		{ID: "workbench.action.navigateForward", Title: locales.CommandWorkbenchActionNavigateForward(), Category: "Editor", DefaultMods: ui.Alt, DefaultKey: ui.KeyRight,
			Run: func() { a.jumpBy(1) }},
		{ID: "workbench.action.toggleProblemsPanel", Title: locales.CommandWorkbenchActionToggleProblemsPanel(), Category: "View", DefaultMods: ui.Cmd | ui.Shift, DefaultKey: ui.KeyM,
			Run: func() { a.toggleProblems() }},
	}
}

// restartLanguageServers stops all active LSP servers off the UI thread,
// clears circuit-breaker state, and re-tracks open docs so servers come back cleanly.
func (a *App) restartLanguageServers() {
	if a.lspBlocked() || a.lspm == nil {
		return
	}
	lspm := a.lspm
	bundle := a.activeBundle
	a.toastMsg(locales.ToastLspRestarting())
	bg.Go(func() {
		lspm.StopServers()
		a.postRun(func() {
			if !a.bundleIsActive(bundle) || a.bufs == nil || a.lspm != lspm {
				return
			}
			for _, d := range a.bufs.Docs() {
				if d.External() || d.Untitled() || d.IsImage || d.IsBinary || d.Truncated {
					continue
				}
				lspm.Track(d)
			}
		})
	})
}

// runActiveEditorCommand dispatches a framework editor command to the
// focused editor state of the active document and pins preview tabs
// only when the buffer text actually changed.
func (a *App) runActiveEditorCommand(cmd editor.Command) bool {
	d := a.activeDoc()
	if d == nil || d.IsImage || d.Buffer == nil {
		return false
	}
	st := a.focusedEditorStateFor(d)
	if st == nil {
		return false
	}
	beforeVer := d.Buffer.Version()
	ok := st.Run(cmd)
	if ok && d.Buffer.Version() != beforeVer {
		a.pinEditedPreview(d)
	}
	return ok
}

// openFileDialogAction prompts for one or more local files and routes
// them through OpenFileOnlyLaunch (inside-project files open in their
// owner project; outside files reuse or open an editor-only window).
func (a *App) openFileDialogAction() {
	pick := a.openFileDialog
	if pick == nil {
		pick = func() ([]string, error) {
			return mygo.Dialog.Open(mygo.OpenDialogOptions{
				Title:    locales.CommandWorkbenchActionFilesOpenFile(),
				Multiple: true,
			})
		}
	}
	paths, err := pick()
	if err != nil || len(paths) == 0 {
		return
	}
	a.OpenFileOnlyLaunch(paths, false)
}

// commandByID is an O(1) cache lookup by registry ID.
func (a *App) commandByID(id string) (Command, bool) {
	_ = a.commandList()
	c, ok := a.cmdByID[id]
	return c, ok
}

// pickerOpenerCommands open a picker mode; recording them would put the opener itself at the recents top.
var pickerOpenerCommands = map[string]bool{
	"workbench.action.quickOpen":         true,
	"workbench.action.showCommands":      true,
	"workbench.action.openRecentProject": true,
	"workbench.action.gotoLine":          true,
	"workbench.action.showAllSymbols":    true,
}

// noteCommandRecent folds id to the front of the persisted recents (cap 10, deduped).
func (a *App) noteCommandRecent(id string) {
	if id == "" || pickerOpenerCommands[id] {
		return
	}
	next := isettings.PushCommandRecents(a.settings.CommandRecents, id)
	if slices.Equal(next, a.settings.CommandRecents) {
		return
	}
	a.settings.CommandRecents = next
	if a.cmdRecentVer != nil {
		a.cmdRecentVer.Update(func(v int) int { return v + 1 })
	}
	a.saveSettingsSoon()
}

// runCommandByID runs the registry entry id, reporting whether it exists.
func (a *App) runCommandByID(id string) bool {
	c, ok := a.commandByID(id)
	if !ok || c.Run == nil {
		return false
	}
	a.noteCommandRecent(id)
	c.Run()
	return true
}

// activateTabByIndex is the Alt/Cmd+1..9 command body: the i-th tab
// (preview included) of the focused group; out of range is a no-op.
func (a *App) activateTabByIndex(i int) {
	g := a.focusedGroupPeek()
	if g == nil || i < 0 || i >= len(g.Tabs) {
		return
	}
	a.activateTabInGroup(g, g.Tabs[i].ID)
}

// activateLastTabInGroup is the Alt+0 command body: the focused
// group's last tab; fewer than two tabs is a no-op.
func (a *App) activateLastTabInGroup() {
	g := a.focusedGroupPeek()
	if g == nil || len(g.Tabs) < 2 {
		return
	}
	a.activateTabInGroup(g, g.Tabs[len(g.Tabs)-1].ID)
}

// toggleSidebarManual is the manual primary-sidebar toggle behind
func (a *App) toggleSidebarManual() {
	a.setSidebarVisible(!a.sidebarVisible.Peek())
}

// revealActivity shows the sidebar when hidden, then switches to id.
// Command/keybinding entry only: the activity bar keeps its toggle
// semantics in activateActivityFromBar. setSidebarVisible clears the
// narrow auto-hide mark via noteManualSidebar.
func (a *App) revealActivity(id string) {
	if a.sidebarVisible != nil && !a.sidebarVisible.Peek() {
		a.setSidebarVisible(true)
	}
	a.setActivity(id)
}

// saveAllDocs saves every modified open doc through saveDoc.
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

func commandPickItem(c Command) pickItem {
	return pickItem{
		ID:         "cmd:" + c.ID,
		Title:      c.Title,
		Keybinding: c.KeybindingText(),
		CmdID:      c.ID,
		Search:     c.Category + " " + c.Title + " " + c.ID,
	}
}

// pickItemsFromCommands converts registry commands into picker rows.
func pickItemsFromCommands(cmds []Command) []pickItem {
	items := make([]pickItem, 0, len(cmds))
	for _, c := range cmds {
		items = append(items, commandPickItem(c))
	}
	return items
}

// pickItemsFromCommandsRecent is the empty-query order: recents first (labelled, each once), then the rest in registry order.
func pickItemsFromCommandsRecent(cmds []Command, recents []string) []pickItem {
	byID := make(map[string]Command, len(cmds))
	for _, c := range cmds {
		byID[c.ID] = c
	}
	seen := make(map[string]bool, len(cmds))
	items := make([]pickItem, 0, len(cmds))
	for _, id := range recents {
		c, ok := byID[id]
		if !ok || seen[id] {
			continue
		}
		seen[id] = true
		it := commandPickItem(c)
		it.Sub = locales.PickerRecent()
		it.RecentGroup = true
		items = append(items, it)
	}
	for _, c := range cmds {
		if seen[c.ID] {
			continue
		}
		seen[c.ID] = true
		items = append(items, commandPickItem(c))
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
	"workbench.action.openNextRecentlyUsedEditorInGroup":     true,
	"workbench.action.openPreviousRecentlyUsedEditorInGroup": true,
	"help.checkForUpdates":                                   true, // app-level updater window, not editor-window scope
	"workbench.action.toggleFullScreen":                      true,
	"workbench.action.moveTabLeftInGroup":                    true,
	"workbench.action.moveTabRightInGroup":                   true,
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

// escShortcutOccupancy lists global Escape shortcut handlers in priority order.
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
		{Owner: "diffView", Mods: 0, Key: ui.KeyEscape, Run: func() {
			if a.pickerOpen.Peek() || a.settingsOpen.Peek() || a.kbPageOpen.Peek() ||
				a.sshOpen.Peek() || a.wslOpen.Peek() || a.projectsOpen.Peek() || a.gitState.commitStat.Peek() != "" ||
				a.promptOpen.Peek() || a.renameOpen.Peek() {
				return
			}
			g := a.focusedGroupPeek()
			if g == nil {
				return
			}
			t, ok := g.activeTab()
			if !ok {
				return
			}
			switch t.Kind {
			case tabDiff, tabCommitDiff, tabConflictDiff:
				if ft, has := g.fileTab(t.Rel); has {
					a.activateTabInGroup(g, ft.ID)
					return
				}
				a.closeTabInGroup(g, t.ID)
			}
		}},
	}
}

// openFolderSettings ensures .vsgo/settings.json exists through the
// project Transport (creating .vsgo/ and a "{}" file when missing) on a
// background goroutine; slow remote Stat/Mkdir/Write must not block the UI.
func (a *App) openFolderSettings() {
	if a.proj == nil || a.bufs == nil {
		a.toastError(locales.ToastOpenFolderFirstFolderSettings())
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
		} else if _, serr := t.Stat(ctx, folderSettingsRel); serr != nil {
			if merr := t.MkdirAll(".vsgo"); merr != nil {
				err = merr
			} else if werr := t.Write(ctx, folderSettingsRel, []byte("{}")); werr != nil {
				err = werr
			} else {
				created = true
			}
		}
		a.postRun(func() {
			a.folderSettingsInFlight = false
			if !a.bundleTransportActive(bundle, t) {
				return
			}
			if err != nil {
				a.toastError(locales.ToastPrefixError(folderSettingsRel, err.Error()))
				return
			}
			if created {
				a.invalidateTree()
			}
			a.openRelAsync(folderSettingsRel, nil, false, false)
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
		a.toastMsg(locales.ToastCrashLoggingDisabled())
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		a.toastError(locales.ToastOpenCrashLogsError(err.Error()))
		return
	}
	name, args := openDirCommandFor(runtime.GOOS, dir)
	if err := startRevealCmd(name, args...); err != nil {
		a.toastError(locales.ToastOpenCrashLogsError(err.Error()))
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
		a.toastError(locales.ToastNoSettingsFilePath())
		return
	}
	if _, err := os.Stat(path); err != nil {
		if !os.IsNotExist(err) {
			a.toastError(locales.ToastPrefixError(path, err.Error()))
			return
		}
		if merr := os.MkdirAll(filepath.Dir(path), 0o755); merr != nil {
			a.toastError(locales.ToastPrefixError(path, merr.Error()))
			return
		}
		if werr := os.WriteFile(path, []byte(emptyContent), 0o644); werr != nil {
			a.toastError(locales.ToastPrefixError(path, werr.Error()))
			return
		}
	}
	name, args := revealCommandFor(runtime.GOOS, path)
	a.toastMsg(path)
	if err := startRevealCmd(name, args...); err != nil {
		a.toastError(locales.ToastRevealPathError(path, err.Error()))
	}
}
