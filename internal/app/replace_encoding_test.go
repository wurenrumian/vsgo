package app

import (
	"bytes"
	"encoding/binary"
	"testing"
	"unicode/utf16"

	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
)

// Batch33: literal replace-all must honor MatchCase=false and
// Word=true in open buffers, exactly like regex mode, and insert
// the replacement verbatim ($ never expands in literal mode).
func TestLiteralReplaceInBufferMatchCaseWordAndDollar(t *testing.T) {
	a, _ := openTreeApp(t)
	d := a.openRel("src/top.go", nil, false)
	if d == nil {
		t.Fatal("openRel returned nil")
	}
	d.Buffer.Edit(editor.Edit{Start: 0, End: len(d.Buffer.String()), Text: "Deep Deeply deep DEEP\n"})
	re, err := compileLiteralReplaceRegex(searchOptions{Query: "deep", Word: true})
	if err != nil {
		t.Fatal(err)
	}
	if n := replaceInBuffer(d, re, "$1x"); n != 3 {
		t.Fatalf("replacements = %d, want 3 (Deep/deep/DEEP, not Deeply)", n)
	}
	if got, want := d.Buffer.String(), "$1x Deeply $1x $1x\n"; got != want {
		t.Fatalf("buffer = %q, want %q ($ verbatim)", got, want)
	}
	// MatchCase=true: only exact-case whole words.
	d.Buffer.Edit(editor.Edit{Start: 0, End: len(d.Buffer.String()), Text: "Deep deep DEEP\n"})
	re, err = compileLiteralReplaceRegex(searchOptions{Query: "deep", Word: true, MatchCase: true})
	if err != nil {
		t.Fatal(err)
	}
	if n := replaceInBuffer(d, re, "X"); n != 1 {
		t.Fatalf("case-sensitive replacements = %d, want 1", n)
	}
}

// Batch33: closed-file replace must preserve GBK/CRLF exactly —
// decode, replace on LF text, re-encode with the remembered meta.
func TestReplaceClosedGBKPreservesEncoding(t *testing.T) {
	// GBK bytes for "你好 deep\r\n" (你=C4E3 好=BA C3).
	in := append([]byte{0xC4, 0xE3, 0xBA, 0xC3, ' '}, []byte("deep\r\n")...)
	text, meta, okDec := buffers.DecodeText(in)
	if !okDec || text != "你好 deep\n" {
		t.Fatalf("DecodeText = %q ok=%v", text, okDec)
	}
	re, err := compileLiteralReplaceRegex(searchOptions{Query: "deep"})
	if err != nil {
		t.Fatal(err)
	}
	newText, n := replaceClosedTextMode(text, "deep", "X", re, false)
	if n != 1 {
		t.Fatalf("replacements = %d, want 1", n)
	}
	want := append([]byte{0xC4, 0xE3, 0xBA, 0xC3, ' '}, []byte("X\r\n")...)
	if got := buffers.EncodeText(newText, meta); !bytes.Equal(got, want) {
		t.Fatalf("closed GBK out = % x, want % x", got, want)
	}
}

// Batch33: closed-file replace must preserve a UTF-16LE BOM file.
func TestReplaceClosedUTF16PreservesEncoding(t *testing.T) {
	encode16 := func(s string) []byte {
		out := []byte{0xFF, 0xFE}
		for _, u := range utf16.Encode([]rune(s)) {
			var b [2]byte
			binary.LittleEndian.PutUint16(b[:], u)
			out = append(out, b[:]...)
		}
		return out
	}
	in := encode16("deep hi\r\n")
	text, meta, okDec := buffers.DecodeText(in)
	if !okDec || text != "deep hi\n" {
		t.Fatalf("DecodeText(UTF16) = %q ok=%v", text, okDec)
	}
	re, err := compileLiteralReplaceRegex(searchOptions{Query: "deep", Word: true, MatchCase: true})
	if err != nil {
		t.Fatal(err)
	}
	newText, n := replaceClosedTextMode(text, "deep", "X", re, false)
	if n != 1 {
		t.Fatalf("replacements = %d, want 1", n)
	}
	if got, want := buffers.EncodeText(newText, meta), encode16("X hi\r\n"); !bytes.Equal(got, want) {
		t.Fatalf("closed UTF16 out = % x, want % x", got, want)
	}
}
