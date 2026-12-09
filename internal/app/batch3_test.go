package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/transport"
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
	a.searchQuery.Set("([")
	a.searchRegex.Set(true)
	a.replaceQuery.Set("y")
	a.searchResults.Set([]searchHit{{Rel: "src/top.go", Line: 1, Text: before}})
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

// failWriteTransport fails every Write; reads etc. delegate locally.
type failWriteTransport struct{ transport.Transport }

func (f *failWriteTransport) Write(rel string, data []byte) error {
	return errors.New("boom write")
}

// A save failure is recorded in the Errors history (status-bar count
// and panel), Clear empties it, and an info toast is not recorded.
func TestErrorCenterSaveFailureAndClear(t *testing.T) {
	dir := writeTreeFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(&failWriteTransport{lt})
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)

	a.toastMsg("Committed")
	if a.errorCount() != 0 {
		t.Fatalf("info toast recorded %d errors, want 0", a.errorCount())
	}

	doc := a.openRel("src/top.go", nil, false)
	if doc == nil {
		t.Fatal("openRel returned nil")
	}
	doc.Buffer.Edit(editor.Edit{Start: len(doc.Buffer.String()), End: len(doc.Buffer.String()), Text: "//x\n"})
	a.saveDoc(doc)
	if a.errorCount() != 1 {
		t.Fatalf("errorCount = %d, want 1 after save failure", a.errorCount())
	}
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("Errors (1)") {
		t.Fatalf("status-bar error count missing; texts=%q", tt.Texts())
	}

	if !a.runCommandByID("workbench.action.showErrors") {
		t.Fatal("showErrors command missing")
	}
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("ERRORS") || !tt.HasText("save: boom write") {
		t.Fatalf("errors panel missing entry; texts=%q", tt.Texts())
	}

	a.clearErrors()
	if a.errorCount() != 0 {
		t.Fatalf("errorCount = %d after Clear, want 0", a.errorCount())
	}
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("No errors recorded") {
		t.Fatalf("empty errors state missing after Clear; texts=%q", tt.Texts())
	}
}

// Error history is capped at 50, oldest dropped.
func TestErrorHistoryCapDropsOldest(t *testing.T) {
	a := New()
	for range maxErrorEntries + 5 {
		a.recordError("e")
	}
	if n := a.errorCount(); n != maxErrorEntries {
		t.Fatalf("errorCount = %d, want cap %d", n, maxErrorEntries)
	}
	if got := a.errorEntries.Peek()[0].seq; got != 6 {
		t.Fatalf("oldest seq = %d, want 6 (5 dropped)", got)
	}
}

// Editor font size: load clamps out-of-range to 0, a persisted value
// reaches a reopened doc's State, and the panel stepper persists.
func TestEditorFontSizeSetting(t *testing.T) {
	for _, tc := range []struct {
		json string
		want int
	}{
		{`{"editorFontSize":30}`, 0},
		{`{"editorFontSize":5}`, 0},
		{`{"editorFontSize":15}`, 15},
		{`{}`, 0},
	} {
		p := filepath.Join(t.TempDir(), "settings.json")
		if err := os.WriteFile(p, []byte(tc.json), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := loadSettings(p).EditorFontSize; got != tc.want {
			t.Errorf("load %s: EditorFontSize = %d, want %d", tc.json, got, tc.want)
		}
	}

	// Reopen: a fresh App over the same settings file applies the
	// size in wireEditor.
	p := tempSettingsFile(t)
	if err := saveSettingsFile(p, Settings{EditorFontSize: 17, SidebarWidth: 264}); err != nil {
		t.Fatal(err)
	}
	dir := writeTreeFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)
	doc := a.openRel("src/top.go", nil, false)
	if doc == nil {
		t.Fatal("openRel returned nil")
	}
	if got := doc.State.Font.Size; got != 17 {
		t.Fatalf("doc font size = %v, want 17", got)
	}

	// Panel stepper: "+" from 17 persists 18 and applies live.
	tt.Key(ui.Cmd, ui.KeyComma)
	tt.Advance(200 * time.Millisecond)
	if !tt.HasText("Editor: Font Size") {
		t.Fatalf("font size row missing; texts=%q", tt.Texts())
	}
	// Click the font row's "+" (right of its unique "17" value; the
	// tab-size row's "+" is not uniquely clickable by label).
	vr, ok := tt.Find("17")
	if !ok {
		t.Fatalf("font value 17 not found; texts=%q", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: vr.X + vr.W + 4 + 14, Y: vr.Y + vr.H/2})
	if !pollUntil(tt, func() bool { return loadSettings(p).EditorFontSize == 18 }) {
		t.Fatalf("persisted font size = %d, want 18", loadSettings(p).EditorFontSize)
	}
	if got := doc.State.Font.Size; got != 18 {
		t.Fatalf("open doc font size after step = %v, want 18", got)
	}
}

// Picker loading state: while candidates are in flight the empty
// area reads Loading…; once loaded-empty it reads No matching….
func TestPickerLoadingState(t *testing.T) {
	a, tt := openTreeApp(t)
	a.pickerMode.Set("files")
	a.pickerQuery.Set("")
	a.fileCands = nil
	a.pickerOpen.Set(true)
	gen := a.beginPickerLoad()
	tt.Advance(150 * time.Millisecond)
	if !a.pickerShowLoading() {
		t.Fatal("pickerShowLoading = false while load in flight")
	}
	if !tt.HasText("Loading…") {
		t.Fatalf("Loading… missing; texts=%q", tt.Texts())
	}
	if tt.HasText("No matching files") {
		t.Fatalf("empty text shown while loading; texts=%q", tt.Texts())
	}

	a.endPickerLoad(gen)
	tt.Advance(150 * time.Millisecond)
	if a.pickerShowLoading() {
		t.Fatal("still loading after endPickerLoad")
	}
	if !tt.HasText("No matching files") {
		t.Fatalf("loaded-empty text missing; texts=%q", tt.Texts())
	}
}
