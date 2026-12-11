package lsp

import (
	"strings"
	"unicode/utf8"
)

// Position encoding conversion between the editor (UTF-8 byte columns)
// and LSP (UTF-16 code units by default). All conversions are line-local:
// line must not include its newline (TrimLineEnding first).

// TrimLineEnding strips a trailing \r\n, \n or \r from a line of text.
func TrimLineEnding(s string) string {
	s = strings.TrimSuffix(s, "\n")
	s = strings.TrimSuffix(s, "\r")
	return s
}

// ByteColToUTF16 returns the UTF-16 code-unit column for a UTF-8 byte
// column within one line. The byte column is clamped to the line, and a
// column inside a multi-byte rune snaps to that rune's start.
func ByteColToUTF16(line string, byteCol int) int {
	if byteCol <= 0 {
		return 0
	}
	if byteCol > len(line) {
		byteCol = len(line)
	}
	units := 0
	for i := 0; i < byteCol && i < len(line); {
		r, size := utf8.DecodeRuneInString(line[i:])
		if size == 0 {
			break
		}
		if i+size > byteCol {
			break
		}
		if r > 0xFFFF {
			units += 2
		} else {
			units++
		}
		i += size
	}
	return units
}

// UTF16ColToByteCol returns the UTF-8 byte column for a UTF-16 code-unit
// column within one line. A unit inside a surrogate pair snaps to the
// start of that rune.
func UTF16ColToByteCol(line string, u16 int) int {
	if u16 <= 0 {
		return 0
	}
	units := 0
	for i := 0; i < len(line); {
		r, size := utf8.DecodeRuneInString(line[i:])
		if size == 0 {
			break
		}
		n := 1
		if r > 0xFFFF {
			n = 2
		}
		if units+n > u16 {
			return i
		}
		units += n
		if units == u16 {
			end := i + size
			if end > len(line) {
				end = len(line)
			}
			return end
		}
		i += size
	}
	return len(line)
}
