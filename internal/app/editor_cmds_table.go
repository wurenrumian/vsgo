package app

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/locales"
)

// editorCommandTitleFns maps every framework editor command name to its
// locale-aware title getter.
var editorCommandTitleFns = map[string]func() string{
	"moveLeft":                 locales.EditorCmdMoveLeft,
	"moveRight":                locales.EditorCmdMoveRight,
	"moveUp":                   locales.EditorCmdMoveUp,
	"moveDown":                 locales.EditorCmdMoveDown,
	"moveWordLeft":             locales.EditorCmdMoveWordLeft,
	"moveWordRight":            locales.EditorCmdMoveWordRight,
	"moveSubwordLeft":          locales.EditorCmdMoveSubwordLeft,
	"moveSubwordRight":         locales.EditorCmdMoveSubwordRight,
	"moveLineStart":            locales.EditorCmdMoveLineStart,
	"moveLineEnd":              locales.EditorCmdMoveLineEnd,
	"moveDocStart":             locales.EditorCmdMoveDocStart,
	"moveDocEnd":               locales.EditorCmdMoveDocEnd,
	"moveParagraphUp":          locales.EditorCmdMoveParagraphUp,
	"moveParagraphDown":        locales.EditorCmdMoveParagraphDown,
	"movePageUp":               locales.EditorCmdMovePageUp,
	"movePageDown":             locales.EditorCmdMovePageDown,
	"moveToBracket":            locales.EditorCmdMoveToBracket,
	"selectLeft":               locales.EditorCmdSelectLeft,
	"selectRight":              locales.EditorCmdSelectRight,
	"selectUp":                 locales.EditorCmdSelectUp,
	"selectDown":               locales.EditorCmdSelectDown,
	"selectWordLeft":           locales.EditorCmdSelectWordLeft,
	"selectWordRight":          locales.EditorCmdSelectWordRight,
	"selectSubwordLeft":        locales.EditorCmdSelectSubwordLeft,
	"selectSubwordRight":       locales.EditorCmdSelectSubwordRight,
	"selectLineStart":          locales.EditorCmdSelectLineStart,
	"selectLineEnd":            locales.EditorCmdSelectLineEnd,
	"selectDocStart":           locales.EditorCmdSelectDocStart,
	"selectDocEnd":             locales.EditorCmdSelectDocEnd,
	"selectParagraphUp":        locales.EditorCmdSelectParagraphUp,
	"selectParagraphDown":      locales.EditorCmdSelectParagraphDown,
	"selectPageUp":             locales.EditorCmdSelectPageUp,
	"selectPageDown":           locales.EditorCmdSelectPageDown,
	"selectToBracket":          locales.EditorCmdSelectToBracket,
	"selectAll":                locales.EditorCmdSelectAll,
	"selectLine":               locales.EditorCmdSelectLine,
	"selectNext":               locales.EditorCmdSelectNext,
	"selectPrevious":           locales.EditorCmdSelectPrevious,
	"selectAllMatches":         locales.EditorCmdSelectAllMatches,
	"addCursorAbove":           locales.EditorCmdAddCursorAbove,
	"addCursorBelow":           locales.EditorCmdAddCursorBelow,
	"selectLarger":             locales.EditorCmdSelectLarger,
	"selectSmaller":            locales.EditorCmdSelectSmaller,
	"undoSelection":            locales.EditorCmdUndoSelection,
	"redoSelection":            locales.EditorCmdRedoSelection,
	"splitSelectionIntoLines":  locales.EditorCmdSplitSelectionIntoLines,
	"cancel":                   locales.EditorCmdCancel,
	"undo":                     locales.EditorCmdUndo,
	"redo":                     locales.EditorCmdRedo,
	"cut":                      locales.EditorCmdCut,
	"copy":                     locales.EditorCmdCopy,
	"paste":                    locales.EditorCmdPaste,
	"backspace":                locales.EditorCmdBackspace,
	"delete":                   locales.EditorCmdDelete,
	"deleteWordLeft":           locales.EditorCmdDeleteWordLeft,
	"deleteWordRight":          locales.EditorCmdDeleteWordRight,
	"deleteSubwordLeft":        locales.EditorCmdDeleteSubwordLeft,
	"deleteSubwordRight":       locales.EditorCmdDeleteSubwordRight,
	"deleteToLineStart":        locales.EditorCmdDeleteToLineStart,
	"deleteToLineEnd":          locales.EditorCmdDeleteToLineEnd,
	"cutToLineEnd":             locales.EditorCmdCutToLineEnd,
	"deleteLine":               locales.EditorCmdDeleteLine,
	"newline":                  locales.EditorCmdNewline,
	"newlineAbove":             locales.EditorCmdNewlineAbove,
	"newlineBelow":             locales.EditorCmdNewlineBelow,
	"moveLinesUp":              locales.EditorCmdMoveLinesUp,
	"moveLinesDown":            locales.EditorCmdMoveLinesDown,
	"duplicateLinesUp":         locales.EditorCmdDuplicateLinesUp,
	"duplicateLinesDown":       locales.EditorCmdDuplicateLinesDown,
	"duplicateSelection":       locales.EditorCmdDuplicateSelection,
	"joinLines":                locales.EditorCmdJoinLines,
	"transpose":                locales.EditorCmdTranspose,
	"indent":                   locales.EditorCmdIndent,
	"outdent":                  locales.EditorCmdOutdent,
	"tab":                      locales.EditorCmdTab,
	"backtab":                  locales.EditorCmdBacktab,
	"toggleComment":            locales.EditorCmdToggleComment,
	"toggleBlockComment":       locales.EditorCmdToggleBlockComment,
	"sortLines":                locales.EditorCmdSortLines,
	"sortLinesCaseInsensitive": locales.EditorCmdSortLinesCaseInsensitive,
	"reverseLines":             locales.EditorCmdReverseLines,
	"uniqueLines":              locales.EditorCmdUniqueLines,
	"uppercase":                locales.EditorCmdUppercase,
	"lowercase":                locales.EditorCmdLowercase,
	"titleCase":                locales.EditorCmdTitleCase,
	"snakeCase":                locales.EditorCmdSnakeCase,
	"kebabCase":                locales.EditorCmdKebabCase,
	"camelCase":                locales.EditorCmdCamelCase,
	"pascalCase":               locales.EditorCmdPascalCase,
	"trimTrailingWhitespace":   locales.EditorCmdTrimTrailingWhitespace,
	"fold":                     locales.EditorCmdFold,
	"unfold":                   locales.EditorCmdUnfold,
	"toggleFold":               locales.EditorCmdToggleFold,
	"foldAll":                  locales.EditorCmdFoldAll,
	"unfoldAll":                locales.EditorCmdUnfoldAll,
	"foldRecursive":            locales.EditorCmdFoldRecursive,
	"unfoldRecursive":          locales.EditorCmdUnfoldRecursive,
	"foldSelection":            locales.EditorCmdFoldSelection,
	"find":                     locales.EditorCmdFind,
	"findReplace":              locales.EditorCmdFindReplace,
	"findNext":                 locales.EditorCmdFindNext,
	"findPrevious":             locales.EditorCmdFindPrevious,
	"useSelectionForFind":      locales.EditorCmdUseSelectionForFind,
	"findInSelection":          locales.EditorCmdFindInSelection,
	"goToLine":                 locales.EditorCmdGoToLine,
	"scrollCursorCenter":       locales.EditorCmdScrollCursorCenter,
	"scrollLineUp":             locales.EditorCmdScrollLineUp,
	"scrollLineDown":           locales.EditorCmdScrollLineDown,
	"goToDefinition":           locales.EditorCmdGoToDefinition,
	"showCompletions":          locales.EditorCmdShowCompletions,
	"showHover":                locales.EditorCmdShowHover,
	"nextHunk":                 locales.EditorCmdNextHunk,
	"previousHunk":             locales.EditorCmdPreviousHunk,
	"revertHunk":               locales.EditorCmdRevertHunk,
	"toggleSoftWrap":           locales.EditorCmdToggleSoftWrap,
	"toggleLineNumbers":        locales.EditorCmdToggleLineNumbers,
}

func init() {
	for i := 1; i <= 9; i++ {
		s := strconv.Itoa(i)
		editorCommandTitleFns["foldLevel"+s] = func() string { return locales.EditorCmdFoldLevel(s) }
	}
}

// allEditorFrameworkCommands enumerates every named framework editor command.
func allEditorFrameworkCommands() []editor.Command {
	var out []editor.Command
	for i := editor.NoCommand + 1; ; i++ {
		name := i.String()
		if name == "unknown" {
			break
		}
		if _, ok := editor.CommandNamed(name); !ok {
			break
		}
		out = append(out, i)
	}
	return out
}

// editorCommandTitle returns the localized title for a framework editor command name.
func editorCommandTitle(name string) string {
	if fn, ok := editorCommandTitleFns[name]; ok {
		return fn()
	}
	if lvl, ok := strings.CutPrefix(name, "foldLevel"); ok && len(lvl) == 1 && lvl[0] >= '1' && lvl[0] <= '9' {
		return locales.EditorCmdFoldLevel(lvl)
	}
	return name
}
