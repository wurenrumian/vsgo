package app

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/transport"
)

// gitFixtureTemplate is built once per test binary: the git
// init/config/add/commit exec chain dominated SCM fixture setup
// when repeated for every test. Each test gets a CopyFS copy, so
// mutations never leak between tests.
var gitFixtureTemplate = sync.OnceValues(buildGitFixtureTemplate)

func buildGitFixtureTemplate() (string, error) {
	dir, err := os.MkdirTemp("", "vsgo-git-template-*")
	if err != nil {
		return "", err
	}
	run := func(args ...string) error {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=t@example.com",
			"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=t@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("git %v: %w\n%s", args, err, out)
		}
		return nil
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module fixture\n\ngo 1.27\n"), 0o644); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		return "", err
	}
	for _, args := range [][]string{
		{"init", "-q"},
		{"config", "user.email", "t@example.com"},
		{"config", "user.name", "Test"},
		{"config", "core.autocrlf", "false"},
		{"add", "."},
		{"commit", "-qm", "init"},
	} {
		if err := run(args...); err != nil {
			return "", err
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "untracked.go"), []byte("package main\n\nfunc Helper() {}\n"), 0o644); err != nil {
		return "", err
	}
	return dir, nil
}

// writeGitFixture makes a small repo: main.go committed, untracked.go
// present but never added (the state of most of a new project).
func writeGitFixture(t *testing.T) string {
	t.Helper()
	tpl, err := gitFixtureTemplate()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(tpl)); err != nil {
		t.Fatal(err)
	}
	return dir
}

func openGitFixture(t *testing.T) (*App, *ui.Tester) {
	t.Helper()
	dir := writeGitFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	t.Cleanup(func() {
		if a.lspCancel != nil {
			a.lspCancel()
		}
		if a.lspm != nil {
			a.lspm.Close()
		}
		if a.settingsWatchStop != nil {
			a.settingsWatchStop()
		}
	})
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)
	return a, tt
}

// skipIfShort gates the slowest fixture-heavy tests for the
// -short fast loop; CI runs the full suite unchanged.
func skipIfShort(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping slow test in -short mode")
	}
}

// skipIfNoRg skips tests that execute a real rg search on
// the host: ripgrep is a search prerequisite (like git for
// the git tests), and not every environment has it.
func skipIfNoRg(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("rg"); err != nil {
		t.Skip("skipping: ripgrep (rg) not found in PATH")
	}
}

// pollUntil advances the tester clock until cond holds (real goroutines
// for git/LSP complete in wall-clock time between advances).
func pollUntil(tt *ui.Tester, cond func() bool) bool {
	for i := 0; i < 100; i++ {
		if cond() {
			return true
		}
		time.Sleep(20 * time.Millisecond)
		tt.Advance(50 * time.Millisecond)
	}
	return cond()
}

// Saving is Ctrl+S (classic VS Code has no title-bar Save button);
// it must actually write the buffer.
func TestSaveShortcutSaves(t *testing.T) {
	a, tt := openGitFixture(t)
	doc := a.openRel("main.go", nil, false)
	if doc == nil {
		t.Fatal("openRel nil")
	}
	tt.Advance(200 * time.Millisecond)
	tt.Type("// hi\n")
	if !doc.Buffer.Modified() {
		t.Fatal("buffer not modified after typing")
	}
	tt.Key(ui.Cmd, ui.KeyS)
	tt.Advance(100 * time.Millisecond)
	if doc.Buffer.Modified() {
		t.Error("still modified after Ctrl+S")
	}
	onDisk, err := os.ReadFile(filepath.Join(filepath.Dir(doc.Rel), doc.Rel))
	if err != nil {
		// doc.Rel is project-relative; read via the transport root instead.
		onDisk, err = os.ReadFile(a.proj.T.RootAbs() + string(filepath.Separator) + "main.go")
		if err != nil {
			t.Fatal(err)
		}
	}
	if !strings.HasPrefix(string(onDisk), "// hi\npackage main") {
		t.Errorf("disk content starts %q…", string(onDisk)[:min(40, len(onDisk))])
	}
}

// The diff command must show a diff for tracked-modified files AND
// for untracked files (against empty — every line added), not toast.
func TestDiffCommandTrackedAndUntracked(t *testing.T) {
	a, tt := openGitFixture(t)
	doc := a.openRel("main.go", nil, false)
	if doc == nil {
		t.Fatal("openRel nil")
	}
	tt.Advance(200 * time.Millisecond)
	tt.Type("// change\n")
	a.OpenDiff()
	if !pollUntil(tt, func() bool { return a.diffRel.Peek() == "main.go" }) {
		t.Fatalf("Diff on tracked file did not open (diffRel=%q)", a.diffRel.Peek())
	}
	if !tt.HasText("← Editor") {
		t.Fatalf("diff header missing; texts=%q", tt.Texts())
	}
	a.diffRel.Set("")

	if d := a.openRel("untracked.go", nil, false); d == nil {
		t.Fatal("openRel untracked nil")
	}
	tt.Advance(200 * time.Millisecond)
	a.OpenDiff()
	if !pollUntil(tt, func() bool { return a.diffRel.Peek() == "untracked.go" }) {
		t.Fatalf("Diff on untracked file did not open (diffRel=%q)", a.diffRel.Peek())
	}
}

// One click in Source Control must open that file's diff (VS Code
// behavior), not merely select the row for a second click/Enter.
func TestSourceControlSingleClickOpensDiff(t *testing.T) {
	a, tt := openGitFixture(t)
	if !pollUntil(tt, func() bool {
		st := a.gitStatus.Peek()
		return st != nil && !st.NotRepo && len(st.Files) > 0
	}) {
		t.Fatalf("git status never arrived: %+v", a.gitStatus.Peek())
	}
	a.activity.Set("git")
	tt.Advance(150 * time.Millisecond)
	if err := tt.Click("untracked.go"); err != nil {
		t.Fatal(err)
	}
	if !pollUntil(tt, func() bool { return a.diffRel.Peek() == "untracked.go" }) {
		t.Fatalf("single click in Source Control did not open diff (diffRel=%q)", a.diffRel.Peek())
	}
}
