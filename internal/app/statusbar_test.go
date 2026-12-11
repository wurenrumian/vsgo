package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"

	"vsgo/internal/buffers"
	"vsgo/internal/gitsvc"
)

func newStatusBarDoc(text string) *buffers.Doc {
	buf := editor.NewBuffer(text)
	return &buffers.Doc{Rel: "statusbar.txt", Buffer: buf, State: &editor.State{Buffer: buf}}
}

func TestStatusBarSelectionRuneCount(t *testing.T) {
	if got := selectionRuneCount(nil); got != 0 {
		t.Fatalf("selectionRuneCount(nil) = %d, want 0", got)
	}
	if got := lnColText(nil); got != "" {
		t.Fatalf("lnColText(nil) = %q, want empty", got)
	}

	d := newStatusBarDoc("hello world")
	if got := selectionRuneCount(d); got != 0 {
		t.Fatalf("caret-only count = %d, want 0", got)
	}
	if got := lnColText(d); got != "Ln 1, Col 1" {
		t.Fatalf("caret-only text = %q, want no selected suffix", got)
	}

	d.State.Select(0, 5)
	if got := selectionRuneCount(d); got != 5 {
		t.Fatalf("single selection count = %d, want 5", got)
	}
	if got := lnColText(d); got != "Ln 1, Col 6 (5 selected)" {
		t.Fatalf("single selection text = %q", got)
	}

	// Reversed selection (head before anchor) counts the same runes.
	d.State.SetSelections(editor.Selection{Anchor: 5, Head: 0})
	if got := selectionRuneCount(d); got != 5 {
		t.Fatalf("reversed selection count = %d, want 5", got)
	}
}

func TestStatusBarSelectionRuneCountNonASCIIAndMultiCursor(t *testing.T) {
	// "aébcd" is 5 runes in 6 bytes; bytes [0,4) hold "aéb" (3 runes).
	d := newStatusBarDoc("aébcd")
	d.State.Select(0, 4)
	if got := selectionRuneCount(d); got != 3 {
		t.Fatalf("non-ASCII count = %d, want 3", got)
	}
	d.State.Select(0, len("aébcd"))
	if got := selectionRuneCount(d); got != 5 {
		t.Fatalf("whole-doc count = %d, want 5 runes", got)
	}

	// Two ranges plus an empty caret: runes sum over non-empty only.
	m := newStatusBarDoc("abcd efgh")
	m.State.SetSelections(
		editor.Selection{Anchor: 0, Head: 2},
		editor.Selection{Anchor: 3, Head: 3},
		editor.Selection{Anchor: 5, Head: 9},
	)
	if got := selectionRuneCount(m); got != 6 {
		t.Fatalf("multi-cursor count = %d, want 6", got)
	}
	if got := lnColText(m); !strings.HasSuffix(got, "(6 selected)") {
		t.Fatalf("multi-cursor text = %q, want (6 selected) suffix", got)
	}
}

func TestStatusBarIndentLabel(t *testing.T) {
	if got := indentLabel(nil); got != "Spaces: 4" {
		t.Fatalf("indentLabel(nil) = %q, want Spaces: 4", got)
	}
	d := newStatusBarDoc("x")
	if got := indentLabel(d); got != "Spaces: 4" {
		t.Fatalf("default label = %q, want Spaces: 4 (TabSize 0 falls back)", got)
	}
	d.State.TabSize = 2
	if got := indentLabel(d); got != "Spaces: 2" {
		t.Fatalf("spaces label = %q, want Spaces: 2", got)
	}
	d.State.Indent = editor.IndentTabs
	if got := indentLabel(d); got != "Tabs: 2" {
		t.Fatalf("tabs label = %q, want Tabs: 2", got)
	}
	d.State.TabSize = 0
	if got := indentLabel(d); got != "Tabs: 4" {
		t.Fatalf("tabs default-size label = %q, want Tabs: 4", got)
	}
}

func TestStatusBarApplyDocIndent(t *testing.T) {
	d := newStatusBarDoc("x")
	other := newStatusBarDoc("y")
	d.State.Indent = editor.IndentTabs
	d.State.TabSize = 8

	applyDocIndent(d, editor.IndentSpaces, 0)
	if d.State.Indent != editor.IndentSpaces || d.State.TabSize != 8 {
		t.Fatalf("spaces apply = indent %v tabSize %d, want Spaces/8 (size kept)", d.State.Indent, d.State.TabSize)
	}
	applyDocIndent(d, editor.IndentAuto, 2)
	if d.State.Indent != editor.IndentSpaces || d.State.TabSize != 2 {
		t.Fatalf("tab-size apply = indent %v tabSize %d, want Spaces/2 (style kept)", d.State.Indent, d.State.TabSize)
	}
	applyDocIndent(d, editor.IndentTabs, 4)
	if d.State.Indent != editor.IndentTabs || d.State.TabSize != 4 {
		t.Fatalf("tabs apply = indent %v tabSize %d, want Tabs/4", d.State.Indent, d.State.TabSize)
	}
	if other.State.Indent != editor.IndentAuto || other.State.TabSize != 0 {
		t.Fatalf("other doc mutated: indent %v tabSize %d, want untouched", other.State.Indent, other.State.TabSize)
	}

	applyDocIndent(nil, editor.IndentTabs, 2)            // no panic
	applyDocIndent(&buffers.Doc{}, editor.IndentTabs, 2) // no State: no panic
}

func TestStatusBarIndentMenuAppliesToActiveDoc(t *testing.T) {
	a, tt := openViewsApp(t, writeViewsFixture(t))
	d := a.openRel("main.go", nil, false)
	if d == nil {
		t.Fatal("openRel main.go nil")
	}
	tt.Advance(200 * time.Millisecond)

	label := indentLabel(d)
	if !tt.HasText(label) {
		t.Fatalf("indent label %q missing; texts=%q", label, tt.Texts())
	}
	if err := tt.Click(label); err != nil {
		t.Fatalf("click indent label: %v (texts=%q)", err, tt.Texts())
	}
	tt.Advance(100 * time.Millisecond)
	menu := tt.Menu()
	for _, want := range []string{"Indent Using Spaces", "Indent Using Tabs", "Tab Size: 2", "Tab Size: 4", "Tab Size: 8"} {
		if !menuHas(menu, want) {
			t.Fatalf("indent menu = %v, want %q", menu, want)
		}
	}
	if err := tt.ChooseMenuItem("Indent Using Tabs"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if d.State.Indent != editor.IndentTabs {
		t.Fatalf("indent after menu = %v, want Tabs", d.State.Indent)
	}
	if !tt.HasText(indentLabel(d)) {
		t.Fatalf("updated indent label %q missing; texts=%q", indentLabel(d), tt.Texts())
	}
}

// T-0049: the branch item is a real button — clicking it switches to
// the Source Control view (setActivity("git")), it is not a label.
func TestStatusBarBranchClickOpensSCM(t *testing.T) {
	a, tt := openViewsApp(t, writeViewsFixture(t))
	// The opening refreshGit lands asynchronously; if it completes
	// after the injection below it overwrites gitStatus with the
	// fixture's not-a-repo result (macOS CI race). Wait for that
	// first landing, then inject.
	if !pollUntil(tt, func() bool { return a.gitState.status.Peek() != nil }) {
		t.Fatalf("initial git refresh never landed; texts=%q", tt.Texts())
	}
	a.gitState.status.Set(&gitsvc.Status{Branch: "feature-x", Files: map[string]gitsvc.FileStatus{}})
	if !pollUntil(tt, func() bool { return tt.HasText("feature-x") }) {
		t.Fatalf("branch text missing; texts=%q", tt.Texts())
	}
	if err := tt.Click("feature-x"); err != nil {
		t.Fatalf("click branch: %v (texts=%q)", err, tt.Texts())
	}
	tt.Advance(150 * time.Millisecond)
	if got := a.activity.Peek(); got != "git" {
		t.Fatalf("activity = %q after branch click, want git", got)
	}
}

// T-0049: Ln/Col opens the picker's ":" line mode for real — typing
// a line number and Enter lands the caret on that line.
func TestStatusBarLnColClickOpensLinePicker(t *testing.T) {
	a, tt := openViewsApp(t, writeViewsFixture(t))
	d := a.openRel("main.go", nil, false)
	if d == nil {
		t.Fatal("openRel main.go nil")
	}
	tt.Advance(200 * time.Millisecond)
	if !tt.HasText("Ln 1, Col 1") {
		t.Fatalf("Ln/Col text missing; texts=%q", tt.Texts())
	}
	if err := tt.Click("Ln 1, Col 1"); err != nil {
		t.Fatalf("click Ln/Col: %v (texts=%q)", err, tt.Texts())
	}
	tt.Advance(150 * time.Millisecond)
	if !a.pickerOpen.Peek() {
		t.Fatal("picker did not open after Ln/Col click")
	}
	if got := a.pickerEffectiveMode(); got != "line" {
		t.Fatalf("picker mode = %q, want line", got)
	}
	tt.Type("2")
	tt.Advance(150 * time.Millisecond)
	if items := a.pickerItems.Peek(); len(items) != 1 || items[0].Line != 2 {
		t.Fatalf("line items = %+v, want one row for line 2 (query=%q)", items, a.pickerQuery.Peek())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Advance(200 * time.Millisecond)
	if a.pickerOpen.Peek() {
		t.Fatal("picker still open after Enter in line mode")
	}
	if pos := d.State.CursorPos(); pos.Line != 1 {
		t.Fatalf("cursor line = %d after goto 2, want 1 (second line)", pos.Line)
	}
}

// T-0049: the language-server item shows the active document's spec
// state from the manager-fed lspStates (never while unknown, never
// for a document whose language has no server), and its click opens
// the panel that explains the state.
func TestStatusBarLSPClickFailedErrorsRunningProblems(t *testing.T) {
	a, tt := openViewsApp(t, writeViewsFixture(t))
	a.openRel("main.go", nil, false) // go -> gopls spec
	// Make "unknown" deterministic instead of depending on launch
	// latency — or on gopls existing at all (CI runners have none,
	// so Track never calls back there, while locally gopls may
	// settle during openRel's synchronous git show). Close waits
	// out any in-flight start; drain its queued state callback,
	// then reset to unknown. The assertions below drive lspStates
	// directly and test rendering + click routing, not launches.
	if a.lspm != nil {
		a.lspm.Close()
	}
	tt.Advance(300 * time.Millisecond)
	a.lspStates.Set(nil)
	tt.Advance(200 * time.Millisecond)
	if tt.HasText("gopls running") || tt.HasText("gopls failed") {
		t.Fatalf("LSP status shown while unknown; texts=%q", tt.Texts())
	}

	a.lspStates.Set(map[string]string{"gopls": "failed"})
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("gopls failed") {
		t.Fatalf("gopls failed text missing; texts=%q", tt.Texts())
	}
	if err := tt.Click("gopls failed"); err != nil {
		t.Fatalf("click failed LSP status: %v (texts=%q)", err, tt.Texts())
	}
	tt.Advance(150 * time.Millisecond)
	if !a.showErrors.Peek() {
		t.Fatal("failed LSP click did not open the Errors panel")
	}

	a.showErrors.Set(false)
	a.lspStates.Set(map[string]string{"gopls": "running"})
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("gopls running") {
		t.Fatalf("gopls running text missing; texts=%q", tt.Texts())
	}
	if err := tt.Click("gopls running"); err != nil {
		t.Fatalf("click running LSP status: %v (texts=%q)", err, tt.Texts())
	}
	tt.Advance(150 * time.Millisecond)
	if !a.showProblems.Peek() {
		t.Fatal("running LSP click did not open the Problems panel")
	}

	// Per-document scoping: a Markdown document has no server spec,
	// so the gopls state must not follow the user there.
	a.openRel("note.md", nil, false)
	tt.Advance(150 * time.Millisecond)
	if tt.HasText("gopls running") {
		t.Fatalf("gopls state leaked onto a Markdown document; texts=%q", tt.Texts())
	}
}

// T-0049 regression: the pre-existing diagnostic buttons keep their
// behavior — count toggles Problems, Errors(n) toggles Errors.
func TestStatusBarDiagAndErrorsClicks(t *testing.T) {
	a, tt := openViewsApp(t, writeViewsFixture(t))
	tt.Advance(200 * time.Millisecond)
	if err := tt.Click("✓ 0"); err != nil {
		t.Fatalf("click diag count: %v (texts=%q)", err, tt.Texts())
	}
	tt.Advance(150 * time.Millisecond)
	if !a.showProblems.Peek() {
		t.Fatal("diag count click did not open the Problems panel")
	}
	a.showProblems.Set(false)

	a.recordError("boom one")
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("Errors (1)") {
		t.Fatalf("Errors (1) text missing; texts=%q", tt.Texts())
	}
	if err := tt.Click("Errors (1)"); err != nil {
		t.Fatalf("click Errors: %v (texts=%q)", err, tt.Texts())
	}
	tt.Advance(150 * time.Millisecond)
	if !a.showErrors.Peek() {
		t.Fatal("Errors click did not open the Errors panel")
	}
}

// T-0038: the status-bar encoding item shows the active doc's real
// on-disk coding and EOL (separate "GBK" + "LF" items), not the old
// hardcoded "UTF-8". Bytes are built in-test with x/text encoders.
func TestStatusBarShowsRealEncoding(t *testing.T) {
	dir := t.TempDir()
	gbk, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte("你好，世界\n"))
	if err != nil {
		t.Fatal(err)
	}
	utf16, err := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder().Bytes([]byte("你好，世界\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	for rel, data := range map[string][]byte{"gbk.txt": gbk, "utf16.txt": utf16} {
		if err := os.WriteFile(filepath.Join(dir, rel), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a, tt := openViewsApp(t, dir)

	if a.openRel("gbk.txt", nil, false) == nil {
		t.Fatal("openRel gbk.txt nil")
	}
	tt.Advance(200 * time.Millisecond)
	if !tt.HasText("GBK") || !tt.HasText("LF") {
		t.Fatalf("GBK/LF status text missing; texts=%q", tt.Texts())
	}
	for _, txt := range tt.Texts() {
		if txt == "UTF-8" {
			t.Fatalf("hardcoded UTF-8 still shown for a GBK doc; texts=%q", tt.Texts())
		}
	}

	if a.openRel("utf16.txt", nil, false) == nil {
		t.Fatal("openRel utf16.txt nil")
	}
	tt.Advance(200 * time.Millisecond)
	if !tt.HasText("UTF-16 LE BOM") || !tt.HasText("CRLF") {
		t.Fatalf("UTF-16/CRLF status text missing; texts=%q", tt.Texts())
	}
}
