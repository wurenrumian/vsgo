package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/procutil"
	"vsgo/internal/transport"
)

// blameGit runs git in dir as author at date (fixed identity and
// timestamps), failing the test on error.
func blameGit(t *testing.T, dir, author, date string, args ...string) {
	t.Helper()
	full := append([]string{"-C", dir, "-c", "user.name=" + author, "-c", "user.email=" + strings.ToLower(author) + "@example.com"}, args...)
	cmd := procutil.NoWindow(exec.Command("git", full...))
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_AUTHOR_NAME="+author, "GIT_AUTHOR_EMAIL="+strings.ToLower(author)+"@example.com",
		"GIT_COMMITTER_NAME="+author, "GIT_COMMITTER_EMAIL="+strings.ToLower(author)+"@example.com",
		"GIT_AUTHOR_DATE="+date, "GIT_COMMITTER_DATE="+date)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// openBlameApp makes a repo with blame.go committed by two authors:
// Alice's three lines, then Bob rewriting line 3 (subjects distinct so
// a test click can target Bob's row).
func openBlameApp(t *testing.T) (*App, *ui.Tester, string) {
	t.Helper()
	dir := tempDirRetry(t)
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module fixture\n\ngo 1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "blame.go"), []byte("package main\n\nfunc A() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	blameGit(t, dir, "Alice", "2024-01-02T03:04:05Z", "init", "-q", "-b", "main")
	blameGit(t, dir, "Alice", "2024-01-02T03:04:05Z", "config", "user.email", "alice@example.com")
	blameGit(t, dir, "Alice", "2024-01-02T03:04:05Z", "config", "user.name", "Alice")
	blameGit(t, dir, "Alice", "2024-01-02T03:04:05Z", "config", "core.autocrlf", "false")
	blameGit(t, dir, "Alice", "2024-01-02T03:04:05Z", "add", ".")
	blameGit(t, dir, "Alice", "2024-01-02T03:04:05Z", "commit", "-qm", "first subject")
	if err := os.WriteFile(filepath.Join(dir, "blame.go"), []byte("package main\n\nfunc B() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	blameGit(t, dir, "Bob", "2024-02-03T04:05:06Z", "commit", "-aqm", "second subject")

	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)
	return a, tt, dir
}

// git.blame opens the panel with every committed line's author and
// subject; clicking Bob's row reopens blame.go (permanently) with the
// caret on line 3 even though go.mod is active by then.
func TestBlamePanelShowsAndJumps(t *testing.T) {
	a, tt, _ := openBlameApp(t)
	a.openRel("blame.go", nil, false)
	tt.Advance(200 * time.Millisecond)

	if !a.runCommandByID("git.blame") {
		t.Fatal("git.blame command missing")
	}
	if !pollUntil(tt, func() bool { return len(a.gitState.blameLines.Peek()) == 3 }) {
		t.Fatalf("blame never loaded: err=%q lines=%v", a.gitState.blameErr.Peek(), a.gitState.blameLines.Peek())
	}
	tt.Advance(150 * time.Millisecond)
	if !a.gitState.blameOpen.Peek() {
		t.Fatal("blame panel not shown")
	}
	for _, want := range []string{"Alice", "Bob", "first subject", "second subject", "2024-01-02", "2024-02-03"} {
		if !tt.HasText(want) {
			t.Fatalf("blame panel missing %q; texts=%q", want, tt.Texts())
		}
	}
	if tt.HasText("Blame based on committed version") {
		t.Fatal("clean file shows the dirty note")
	}

	// Switch the active file away, then click Bob's row: the jump
	// reopens blame.go permanently (like Problems) on line 3.
	a.openRel("go.mod", nil, false)
	tt.Advance(150 * time.Millisecond)
	if err := tt.Click("second subject"); err != nil {
		t.Fatalf("click blame row: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(200 * time.Millisecond)
	if got := a.activeRel.Peek(); got != "blame.go" {
		t.Fatalf("activeRel = %q, want blame.go", got)
	}
	d := a.activeDoc()
	if d == nil || d.Transient {
		t.Fatalf("blame click should open permanently: %+v", d)
	}
	if pos := d.State.CursorPos(); pos.Line != 2 {
		t.Errorf("cursor line = %d, want 2 (Ln 3)", pos.Line)
	}
}

// A dirty active file gets the muted committed-version note, and
// blame with no active file toasts instead of opening the panel.
func TestBlameDirtyNoteAndNoActiveFile(t *testing.T) {
	a, tt, _ := openBlameApp(t)
	if a.activeDoc() != nil {
		t.Fatal("fixture should start with no active file")
	}
	if !a.runCommandByID("git.blame") {
		t.Fatal("git.blame command missing")
	}
	tt.Advance(100 * time.Millisecond)
	if a.gitState.blameOpen.Peek() {
		t.Fatal("no active file must not open the blame panel")
	}

	d := a.openRel("blame.go", nil, false)
	tt.Advance(200 * time.Millisecond)
	tt.Type("// unsaved\n")
	if !d.Buffer.Modified() {
		t.Fatal("typing should dirty the buffer")
	}
	if !a.runCommandByID("git.blame") {
		t.Fatal("git.blame command missing")
	}
	if !pollUntil(tt, func() bool { return len(a.gitState.blameLines.Peek()) == 3 }) {
		t.Fatalf("blame never loaded: err=%q", a.gitState.blameErr.Peek())
	}
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("Blame based on committed version") {
		t.Fatalf("dirty note missing; texts=%q", tt.Texts())
	}
}

// Gutter regression: a tracked file's DiffBase is installed from HEAD
// (attachBase), so the framework marks edited lines; equal texts mark
// nothing. The gutter status itself (editor.gitDiff.status) is
// framework-internal with no tester node, so the VSGO-owned surface
// asserted here is DiffBase vs Buffer lines — the exact input the
// status is computed from (equal => no hunks; one differing line =>
// that line's hunk). Three states: clean, one line edited, restored.
//
// attachBase installs synchronously on local projects (
// the async install landed a frame late and the framework's +6px
// gutter slot visibly shifted the text on open), so the tracked
// assertions below run with no poll: DiffBase must already be in
// place when openRel returns, and an untracked file must come up
// with none.
func TestGutterMarksAgainstHead(t *testing.T) {
	a, tt, dir := openBlameApp(t)
	d := a.openRel("blame.go", nil, false)
	if d == nil {
		t.Fatal("openRel nil")
	}
	if d.State.DiffBase == nil {
		t.Fatal("DiffBase not installed synchronously for a tracked file")
	}
	headNow, err := os.ReadFile(filepath.Join(dir, "blame.go"))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := d.State.DiffBase.String(), string(headNow); got != want || len(strings.Split(got, "\n")) != len(strings.Split(want, "\n")) {
		t.Fatalf("DiffBase = %q, want HEAD %q (line count included)", got, want)
	}
	tt.Advance(100 * time.Millisecond)

	marked := func() []int {
		base := strings.Split(d.State.DiffBase.String(), "\n")
		cur := strings.Split(d.Buffer.String(), "\n")
		var out []int
		for i := 0; i < len(base) || i < len(cur); i++ {
			var b, c string
			if i < len(base) {
				b = base[i]
			}
			if i < len(cur) {
				c = cur[i]
			}
			if b != c {
				out = append(out, i)
			}
		}
		return out
	}

	// Clean: buffer == HEAD, nothing marked.
	if got := marked(); len(got) != 0 {
		t.Fatalf("clean file marked lines %v, want none", got)
	}

	// Edit line 1 in place (caret starts at offset 0): only it differs.
	tt.Type("X")
	tt.Advance(100 * time.Millisecond)
	if got := marked(); len(got) != 1 || got[0] != 0 {
		t.Fatalf("after edit marked lines = %v, want [0]", got)
	}

	// Restore the buffer to the HEAD content: marks gone again.
	head, err := os.ReadFile(filepath.Join(dir, "blame.go"))
	if err != nil {
		t.Fatal(err)
	}
	d.Buffer.Reset(string(head))
	d.State.Refresh()
	tt.Advance(100 * time.Millisecond)
	if got := marked(); len(got) != 0 {
		t.Fatalf("restored file marked lines %v, want none", got)
	}

	// Untracked file: no HEAD version, so the synchronous install
	// leaves DiffBase nil — asserted directly, still no poll.
	if err := os.WriteFile(filepath.Join(dir, "untracked.go"), []byte("package main\n\nfunc C() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ud := a.openRel("untracked.go", nil, false)
	if ud == nil {
		t.Fatal("openRel untracked nil")
	}
	if ud.State.DiffBase != nil {
		t.Fatalf("untracked file DiffBase = %q, want nil", ud.State.DiffBase.String())
	}
}
