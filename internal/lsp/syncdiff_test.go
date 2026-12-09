package lsp

import (
	"strings"
	"testing"
)

// applyDiff applies a lineDiff result to oldText the way a server would:
// positions in LSP's line model (Split on "\n", columns are UTF-8 bytes
// here since the tests compute diffs with encoding "utf-8").
func applyDiff(oldText string, startLine, endLine, endChar int, replacement string) string {
	offset := func(line, char int) int {
		parts := strings.Split(oldText, "\n")
		off := 0
		for i := 0; i < line && i < len(parts); i++ {
			off += len(parts[i]) + 1
		}
		return off + char
	}
	s := offset(startLine, 0)
	e := offset(endLine, endChar)
	if s > len(oldText) {
		s = len(oldText)
	}
	if e > len(oldText) {
		e = len(oldText)
	}
	if s > e {
		s = e
	}
	return oldText[:s] + replacement + oldText[e:]
}

func TestLineDiff(t *testing.T) {
	cases := []struct{ name, old, new string }{
		{"one line changed", "a\nb\nc\n", "a\nB\nc\n"},
		{"insert line", "a\nc\n", "a\nb\nc\n"},
		{"delete line", "a\nb\nc\n", "a\nc\n"},
		{"first line", "a\nb\n", "A\nb\n"},
		{"last line no newline", "a\nb", "a\nB"},
		{"append at end", "a\n", "a\nb\n"},
		{"grow empty", "", "x\n"},
		{"shrink to empty", "x\n", ""},
		{"chinese line", "// 中文注释\ncode\n", "// 中文注释 😀\ncode\n"},
		{"crlf kept", "a\r\nb\r\n", "a\r\nB\r\n"},
	}
	for _, tc := range cases {
		start, end, endChar, repl, ok := lineDiff(tc.old, tc.new, "utf-8")
		if tc.old == tc.new {
			if ok {
				t.Errorf("%s: expected no diff", tc.name)
			}
			continue
		}
		if !ok {
			t.Errorf("%s: no diff computed", tc.name)
			continue
		}
		if got := applyDiff(tc.old, start, end, endChar, repl); got != tc.new {
			t.Errorf("%s: applyDiff = %q, want %q (start=%d end=%d repl=%q)", tc.name, got, tc.new, start, end, repl)
		}
	}
	if _, _, _, _, ok := lineDiff("same\n", "same\n", "utf-8"); ok {
		t.Error("identical texts produced a diff")
	}
	// A one-line edit must stay a one-line replacement (the perf point).
	start, end, _, _, _ := lineDiff("1\n2\n3\n4\n5\n", "1\n2\nCHANGED\n4\n5\n", "utf-8")
	if start != 2 || end != 3 {
		t.Errorf("one-line edit range = %d-%d, want 2-3", start, end)
	}
}
