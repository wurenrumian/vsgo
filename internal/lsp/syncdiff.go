package lsp

import (
	"strings"
)

// lineDiff computes a whole-line prefix/suffix replacement without allocating
// full line slices; end column is in the given encoding.
func lineDiff(oldText, newText, encoding string) (startLine, endLine, endChar int, replacement string, ok bool) {
	if oldText == newText {
		return 0, 0, 0, "", false
	}
	if oldText == "" {
		return 0, 0, 0, newText, true
	}

	// Longest common byte prefix, snapped back to a line boundary.
	maxPrefix := min(len(oldText), len(newText))
	p := 0
	for p < maxPrefix && oldText[p] == newText[p] {
		p++
	}
	if p > 0 {
		if nl := strings.LastIndexByte(oldText[:p], '\n'); nl >= 0 {
			p = nl + 1
		} else {
			p = 0
		}
	}

	oldRem := oldText[p:]
	newRem := newText[p:]

	// Longest common byte suffix, snapped forward to a line boundary in both texts.
	maxSuffix := min(len(oldRem), len(newRem))
	s := 0
	for s < maxSuffix && oldRem[len(oldRem)-1-s] == newRem[len(newRem)-1-s] {
		s++
	}
	if s > 0 {
		onBoundary := (s == len(oldRem) || oldRem[len(oldRem)-s-1] == '\n') &&
			(s == len(newRem) || newRem[len(newRem)-s-1] == '\n')
		if !onBoundary {
			if nl := strings.IndexByte(oldRem[len(oldRem)-s:], '\n'); nl >= 0 {
				s -= nl + 1
			} else {
				s = 0
			}
		}
	}

	startLine = strings.Count(oldText[:p], "\n")
	replacement = newRem[:len(newRem)-s]
	oldMid := oldRem[:len(oldRem)-s]

	if s > 0 {
		endLine = startLine + strings.Count(oldMid, "\n")
		return startLine, endLine, 0, replacement, true
	}

	// Replacement reaches EOF.
	if strings.HasSuffix(oldText, "\n") {
		endLine = startLine + strings.Count(oldMid, "\n")
		return startLine, endLine, 0, replacement, true
	}
	endLine = startLine + strings.Count(oldMid, "\n")
	last := oldText
	if nl := strings.LastIndexByte(oldText, '\n'); nl >= 0 {
		last = oldText[nl+1:]
	}
	if encoding == "utf-8" {
		endChar = len(last)
	} else {
		endChar = ByteColToUTF16(last, len(last))
	}
	return startLine, endLine, endChar, replacement, true
}
