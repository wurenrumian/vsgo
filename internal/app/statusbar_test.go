package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"

	"vsgo/internal/gitsvc"
)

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
