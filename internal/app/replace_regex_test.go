package app

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/editor"
)

// Regex replace-all on an open document: $ groups expand, the whole
// replacement is one undo step, and the buffer stays dirty to save.
func TestReplaceRegexInOpenBufferOneUndo(t *testing.T) {
	a, _ := openTreeApp(t)
	d := a.openRel("src/top.go", nil, false)
	if d == nil {
		t.Fatal("openRel returned nil")
	}
	orig := "package src\n"
	edited := "abc123 in Deep\nXYZ789 deep\n"
	d.Buffer.Edit(editor.Edit{Start: 0, End: len(orig), Text: edited})

	re, err := compileReplaceRegex(searchOptions{Query: `([a-z]+)([0-9]+)`, Regex: true})
	if err != nil {
		t.Fatal(err)
	}
	if n := replaceRegexInBuffer(d, re, "$2-$1"); n != 2 {
		t.Fatalf("replacements = %d, want 2", n)
	}
	want := "123-abc in Deep\n789-XYZ deep\n"
	if got := d.Buffer.String(); got != want {
		t.Fatalf("buffer = %q, want %q", got, want)
	}
	if !d.Buffer.Modified() {
		t.Fatal("buffer should be modified after replace")
	}
	if !d.Buffer.Undo() {
		t.Fatal("nothing to undo")
	}
	if got := d.Buffer.String(); got != edited {
		t.Fatalf("after one undo buffer = %q, want pre-replace %q", got, edited)
	}
}

// Case-insensitive and whole-word mapping for regex replace, on the
// closed-file text path.
func TestReplaceRegexClosedTextCaseWordCRLF(t *testing.T) {
	re, err := compileReplaceRegex(searchOptions{Query: `deep`, Regex: true, Word: true})
	if err != nil {
		t.Fatal(err)
	}
	got, n := replaceClosedText("Deep Deeply deep\r\nDEEPER Deep\r\n", "deep", "X", re)
	if n != 3 {
		t.Fatalf("replacements = %d, want 3 (Deep/deep/Deep)", n)
	}
	if want := "X Deeply X\r\nDEEPER X\r\n"; got != want {
		t.Fatalf("text = %q, want %q", got, want)
	}

	// $1/${name} expansion through the same closed-file path.
	named, err := compileReplaceRegex(searchOptions{Query: `(?P<word>[a-z]+)(?P<num>[0-9]+)`, Regex: true, MatchCase: true})
	if err != nil {
		t.Fatal(err)
	}
	got, n = replaceClosedText("abc123\n", "", "${num}-${word}", named)
	if n != 1 || got != "123-abc\n" {
		t.Fatalf("named groups = %q (%d), want 123-abc (1)", got, n)
	}
}

// An invalid regex is refused before the confirm dialog: it toasts
// (and records an error) and writes nothing.
func TestReplaceRegexInvalidWritesNothing(t *testing.T) {
	a, tt := openTreeApp(t)
	d := a.openRel("src/top.go", nil, false)
	if d == nil {
		t.Fatal("openRel returned nil")
	}
	before := d.Buffer.String()
	a.search.query.Set("([")
	a.search.regex.Set(true)
	a.search.replace.Set("y")
	a.search.results.Set([]searchHit{{Rel: "src/top.go", Line: 1, Text: before}})
	a.ReplaceAllInSearch()
	if a.errorCount() != 1 {
		t.Fatalf("errorCount = %d, want 1; entries=%+v", a.errorCount(), a.errorEntries.Peek())
	}
	if msg := a.errorEntries.Peek()[0].Msg; !strings.Contains(msg, "invalid regex") {
		t.Fatalf("recorded error = %q, want invalid regex", msg)
	}
	if got := d.Buffer.String(); got != before {
		t.Fatalf("buffer changed on invalid regex: %q", got)
	}
	tt.Advance(100 * time.Millisecond)
}
