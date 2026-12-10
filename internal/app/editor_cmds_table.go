package app

import (
	"fmt"

	"github.com/egoist/mygo/ui/editor"
)

// editorCommandTitles is the B4 title table: every framework editor
// command (ui/editor Command.String() names, excluding "none") to a
// human-readable English title, VS Code command-surface wording
// where one exists ("Toggle Word Wrap", "Go to Bracket", ...).
// FoldLevel1..9 are expanded from the level family in init (the one
// templated family); every other entry is a literal.
//
// Coverage is ALL named framework commands, not only those with a
// platform default in DefaultBindings(): commands without a default
// on this platform (e.g. uppercase, sortLines — 27 of 125 on
// Windows) are still valid editor.* keybindings.json targets (B2
// classification accepts any CommandNamed), so the shortcuts page
// must list them to show/edit/reset their user rows. The drift test
// (editor_cmds_table_test.go) pins this table bidirectionally
// against the framework enumeration and requires every
// DefaultBindings() command to be present.
var editorCommandTitles = map[string]string{
	"moveLeft":                 "Cursor Left",
	"moveRight":                "Cursor Right",
	"moveUp":                   "Cursor Up",
	"moveDown":                 "Cursor Down",
	"moveWordLeft":             "Cursor Word Left",
	"moveWordRight":            "Cursor Word Right",
	"moveSubwordLeft":          "Cursor Subword Left",
	"moveSubwordRight":         "Cursor Subword Right",
	"moveLineStart":            "Cursor Line Start",
	"moveLineEnd":              "Cursor Line End",
	"moveDocStart":             "Cursor Top",
	"moveDocEnd":               "Cursor Bottom",
	"moveParagraphUp":          "Cursor Paragraph Up",
	"moveParagraphDown":        "Cursor Paragraph Down",
	"movePageUp":               "Cursor Page Up",
	"movePageDown":             "Cursor Page Down",
	"moveToBracket":            "Go to Bracket",
	"selectLeft":               "Select Left",
	"selectRight":              "Select Right",
	"selectUp":                 "Select Up",
	"selectDown":               "Select Down",
	"selectWordLeft":           "Select Word Left",
	"selectWordRight":          "Select Word Right",
	"selectSubwordLeft":        "Select Subword Left",
	"selectSubwordRight":       "Select Subword Right",
	"selectLineStart":          "Select Line Start",
	"selectLineEnd":            "Select Line End",
	"selectDocStart":           "Select Top",
	"selectDocEnd":             "Select Bottom",
	"selectParagraphUp":        "Select Paragraph Up",
	"selectParagraphDown":      "Select Paragraph Down",
	"selectPageUp":             "Select Page Up",
	"selectPageDown":           "Select Page Down",
	"selectToBracket":          "Select to Bracket",
	"selectAll":                "Select All",
	"selectLine":               "Select Line",
	"selectNext":               "Add Selection To Next Find Match",
	"selectPrevious":           "Add Selection To Previous Find Match",
	"selectAllMatches":         "Select All Find Matches",
	"addCursorAbove":           "Add Cursor Above",
	"addCursorBelow":           "Add Cursor Below",
	"selectLarger":             "Expand Selection",
	"selectSmaller":            "Shrink Selection",
	"undoSelection":            "Undo Selection",
	"redoSelection":            "Redo Selection",
	"splitSelectionIntoLines":  "Split Selection into Lines",
	"cancel":                   "Cancel",
	"undo":                     "Undo",
	"redo":                     "Redo",
	"cut":                      "Cut",
	"copy":                     "Copy",
	"paste":                    "Paste",
	"backspace":                "Backspace",
	"delete":                   "Delete",
	"deleteWordLeft":           "Delete Word Left",
	"deleteWordRight":          "Delete Word Right",
	"deleteSubwordLeft":        "Delete Subword Left",
	"deleteSubwordRight":       "Delete Subword Right",
	"deleteToLineStart":        "Delete to Line Start",
	"deleteToLineEnd":          "Delete to Line End",
	"cutToLineEnd":             "Cut to Line End",
	"deleteLine":               "Delete Line",
	"newline":                  "Insert Newline",
	"newlineAbove":             "Insert Line Above",
	"newlineBelow":             "Insert Line Below",
	"moveLinesUp":              "Move Line Up",
	"moveLinesDown":            "Move Line Down",
	"duplicateLinesUp":         "Copy Line Up",
	"duplicateLinesDown":       "Copy Line Down",
	"duplicateSelection":       "Duplicate Selection",
	"joinLines":                "Join Lines",
	"transpose":                "Transpose",
	"indent":                   "Indent Line",
	"outdent":                  "Outdent Line",
	"tab":                      "Tab",
	"backtab":                  "Backtab",
	"toggleComment":            "Toggle Line Comment",
	"toggleBlockComment":       "Toggle Block Comment",
	"sortLines":                "Sort Lines",
	"sortLinesCaseInsensitive": "Sort Lines Case Insensitive",
	"reverseLines":             "Reverse Lines",
	"uniqueLines":              "Unique Lines",
	"uppercase":                "Transform to Uppercase",
	"lowercase":                "Transform to Lowercase",
	"titleCase":                "Transform to Title Case",
	"snakeCase":                "Transform to Snake Case",
	"kebabCase":                "Transform to Kebab Case",
	"camelCase":                "Transform to Camel Case",
	"pascalCase":               "Transform to Pascal Case",
	"trimTrailingWhitespace":   "Trim Trailing Whitespace",
	"fold":                     "Fold",
	"unfold":                   "Unfold",
	"toggleFold":               "Toggle Folding",
	"foldAll":                  "Fold All",
	"unfoldAll":                "Unfold All",
	"foldRecursive":            "Fold Recursively",
	"unfoldRecursive":          "Unfold Recursively",
	"foldSelection":            "Fold Selection",
	// foldLevel1..foldLevel9: expanded in init below.
	"find":                "Find",
	"findReplace":         "Replace",
	"findNext":            "Find Next",
	"findPrevious":        "Find Previous",
	"useSelectionForFind": "Use Selection for Find",
	"findInSelection":     "Find in Selection",
	"goToLine":            "Go to Line/Column…",
	"scrollCursorCenter":  "Scroll Cursor to Center",
	"scrollLineUp":        "Scroll Line Up",
	"scrollLineDown":      "Scroll Line Down",
	"goToDefinition":      "Go to Definition",
	"showCompletions":     "Show Completions",
	"showHover":           "Show Hover",
	"nextHunk":            "Go to Next Hunk",
	"previousHunk":        "Go to Previous Hunk",
	"revertHunk":          "Revert Hunk",
	"toggleSoftWrap":      "Toggle Word Wrap",
	"toggleLineNumbers":   "Toggle Line Numbers",
}

func init() {
	for i := 1; i <= 9; i++ {
		editorCommandTitles[fmt.Sprintf("foldLevel%d", i)] = fmt.Sprintf("Fold at Level %d", i)
	}
}

// allEditorFrameworkCommands enumerates every named framework editor
// command except NoCommand ("none"), in Command order. The framework
// has no exported count: String() returns "unknown" from the first
// out-of-range value on, which terminates the sweep.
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

// editorCommandTitle returns the table title for a framework name;
// the (unreachable after the drift test) fallback humanizes the
// camelCase name so a future framework command still renders.
func editorCommandTitle(name string) string {
	if t, ok := editorCommandTitles[name]; ok {
		return t
	}
	return name
}
