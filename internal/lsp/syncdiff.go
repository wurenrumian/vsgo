package lsp

import (
	"strings"
)

// lineDiff: whole-line prefix/suffix replacement (correct for any
// edit, O(lines)); end column in the given encoding.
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
		// EOF: trailing newline => final empty line (len(oldLines), 0).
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
