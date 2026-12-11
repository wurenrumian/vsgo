package lsp

import (
	"strings"
	"unicode/utf8"
)

// Conversions are line-local (editor UTF-8 bytes <-> LSP UTF-16 units);
// strip the newline first (TrimLineEnding).

func TrimLineEnding(s string) string {
	s = strings.TrimSuffix(s, "\n")
	s = strings.TrimSuffix(s, "\r")
	return s
}

// ByteColToUTF16 converts a byte column; mid-rune columns snap to rune start.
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

// UTF16ColToByteCol converts a UTF-16 column; mid-pair snaps to rune start.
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
