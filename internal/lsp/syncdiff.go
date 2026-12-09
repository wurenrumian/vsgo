package lsp

import (
	"strings"
)

// lineDiff computes a single LSP range replacement turning oldText into
// newText, at whole-line granularity: the longest common line prefix and
// suffix are kept, the middle lines are replaced. Coarser than a
// char-level diff but correct for any edit and O(lines) to compute —
// a one-line typo sends one line instead of the whole file. The range
// end column is expressed in the given encoding ("utf-8" byte columns
// or "utf-16" code units).
func lineDiff(oldText, newText, encoding string) (startLine, endLine, endChar int, replacement string, ok bool) {
	if oldText == newText {
		return 0, 0, 0, "", false
	}
	oldLines := splitLines(oldText)
	newLines := splitLines(newText)

	prefix := 0
	for prefix < len(oldLines) && prefix < len(newLines) && oldLines[prefix] == newLines[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(oldLines)-prefix && suffix < len(newLines)-prefix &&
		oldLines[len(oldLines)-1-suffix] == newLines[len(newLines)-1-suffix] {
		suffix++
	}
	startLine = prefix
	endLine = len(oldLines) - suffix
	replacement = strings.Join(newLines[prefix:len(newLines)-suffix], "")
	if endLine >= len(oldLines) {
		// The range ends at EOF. In LSP's line model a trailing newline
		// creates a final empty line, so EOF is (len(oldLines), 0) then;
		// without one it is the end of the last line.
		if len(oldLines) == 0 {
			endLine, endChar = 0, 0
		} else if strings.HasSuffix(oldText, "\n") {
			endLine, endChar = len(oldLines), 0
		} else {
			endLine = len(oldLines) - 1
			last := oldLines[len(oldLines)-1]
			if encoding == "utf-8" {
				endChar = len(last)
			} else {
				endChar = ByteColToUTF16(last, len(last))
			}
		}
	}
	return startLine, endLine, endChar, replacement, true
}

// splitLines splits keeping line endings attached to each line.
func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	var lines []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			lines = append(lines, s[start:i+1])
			start = i + 1
		}
	}
	if start < len(s) {
		lines = append(lines, s[start:])
	}
	return lines
}
