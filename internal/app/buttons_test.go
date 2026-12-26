package app

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/bg"
	"vsgo/internal/procutil"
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
	registerTemplateDir(dir)
	run := func(args ...string) error {
		cmd := procutil.NoWindow(exec.Command("git", args...))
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
		// No detached auto-maintenance: `git commit` otherwise
		// spawns `git maintenance run --auto`, whose transient
		// .git/objects/maintenance.lock vanishes mid-CopyFS and
		// fails the copy with ENOENT (macOS CI flake). The config
		// persists into every copy via .git/config.
		{"config", "gc.auto", "0"},
		{"config", "maintenance.auto", "false"},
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
func gitFixtureDir(t *testing.T) string {
	t.Helper()
	tpl, err := gitFixtureTemplate()
	if err == nil {
		if _, statErr := os.Stat(tpl); statErr == nil {
			return tpl
		}
	}
	// The OS temp cleaner can reap the shared template during a long
	// suite; rebuild it rather than failing every later fixture.
	tpl, err = buildGitFixtureTemplate()
	if err != nil {
		t.Fatal(err)
	}
	return tpl
}

func writeGitFixture(t *testing.T) string {
	t.Helper()
	tpl := gitFixtureDir(t)
	dir := tempDirRetry(t)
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
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1200, 800)
	t.Cleanup(tt.Close)
	tt.Advance(200 * time.Millisecond)
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		return st != nil && !st.NotRepo
	}) {
		t.Fatalf("git fixture status never loaded: %+v", a.gitState.status.Peek())
	}
	return a, tt
}

// skipIfShort gates the slowest fixture-heavy tests for the
// short fast loop; CI runs the full suite unchanged.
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

// settleStep is one pump of the tester clock while real background
// goroutines run in wall-clock time: sleep a little so they can land,
// then Advance, which runs a frame and drains what they posted to the
// UI thread through postRun.
func settleStep(tt *ui.Tester) {
	time.Sleep(20 * time.Millisecond)
	tt.Advance(50 * time.Millisecond)
}

// bgBaseline records, per key (a test's Tester for settle, its *testing.T
// for waitFor), the bg.Running seen the first time settle machinery
// runs for that test, and returns it on every later call. mayoi's
// harness holds the same notion ("held"): the counter is process-wide,
// and earlier tests in this binary leak counted jobs that never return
// (attachBase git subprocesses blocked in exec Wait past their test's
// teardown — see bgStacks), so an absolute zero is unreachable in a
// full-suite run even when this test's own work is done. Relative to
// the baseline is the reachable, honest condition: work this test
// started after its first settle sight must drain back to baseline.
// Capturing lazily at first sight means a job launched just before
// that first call is counted into the baseline; cond-driven callers
// (pollUntil) are unaffected since their cond still gates the return.
var bgBaselines = struct {
	sync.Mutex
	m map[any]int64
}{m: map[any]int64{}}

func bgBaseline(key any) int64 {
	bgBaselines.Lock()
	defer bgBaselines.Unlock()
	base, ok := bgBaselines.m[key]
	if !ok {
		base = bg.Running()
		bgBaselines.m[key] = base
	}
	return base
}

// settle waits until the counted background work this test started
// (internal/bg Running above its baseline) is done and nothing it
// posted is left undrained, then returns. The tester's posted queue
// is not exported, so queue emptiness is proven the way a frame
// proves it: each Advance drains the queue, and a counted job posts
// before it stops counting, so Running back at baseline right
// after an Advance means its post was drained by that Advance. Two
// such confirming Advances are required, as a drained post's callback
// can itself start counted work (a refresh timer, a follow-up read).
// Uncounted long-lived loops (pollExternal, the fsnotify watchers,
// the LSP sync loop) deliberately do not hold settle open.
// Hard deadline: on timeout it fails with the count still running.
func settle(t *testing.T, tt *ui.Tester) {
	t.Helper()
	base := bgBaseline(tt)
	deadline := time.Now().Add(10 * time.Second)
	for idle := 0; idle < 2; {
		if time.Now().After(deadline) {
			t.Fatalf("settle: timed out after 10s with bg.Running()=%d (baseline %d)\n%s", bg.Running(), base, bgStacks())
		}
		if bg.Running() > base {
			idle = 0
			settleStep(tt)
		}
		tt.Advance(50 * time.Millisecond)
		if bg.Running() <= base {
			idle++
		} else {
			idle = 0
		}
	}
}

// bgStacks returns the stacks of goroutines bg started, so a settle
// timeout names the job it waited on in vain (a leaked blocked job
// from an earlier test shows up here under its own call site).
func bgStacks() string {
	buf := make([]byte, 1<<22)
	n := runtime.Stack(buf, true)
	stacks := string(buf[:n])
	var keep []string
	for g := range strings.SplitSeq(stacks, "\n\n") {
		if strings.Contains(g, "vsgo/internal/bg.") {
			keep = append(keep, g)
		}
	}
	return strings.Join(keep, "\n\n")
}

// pollUntil advances the tester clock until cond holds (real goroutines
// for git/LSP complete in wall-clock time between advances). Each step
// is settleStep, the same pump settle uses; cond is checked before any
// step, so an already-true cond returns without moving the clock.
// Five seconds tolerates concurrent/sharded test load.
func pollUntil(tt *ui.Tester, cond func() bool) bool {
	return pollUntilFor(tt, 5*time.Second, cond)
}

// pollUntilFor is pollUntil with an explicit deadline for the few
// tests that wait on git/search subprocesses under load.
func pollUntilFor(tt *ui.Tester, d time.Duration, cond func() bool) bool {
	bgBaseline(tt) // pin this test's baseline while its early work is still the known set
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		settleStep(tt)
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
	if !pollUntil(tt, func() bool { return a.gitState.diffRel.Peek() == "main.go" }) {
		t.Fatalf("Diff on tracked file did not open (diffRel=%q)", a.gitState.diffRel.Peek())
	}
	if !tt.HasText("← Editor") {
		t.Fatalf("diff header missing; texts=%q", tt.Texts())
	}
	a.gitState.diffRel.Set("")

	if d := a.openRel("untracked.go", nil, false); d == nil {
		t.Fatal("openRel untracked nil")
	}
	tt.Advance(200 * time.Millisecond)
	a.OpenDiff()
	if !pollUntil(tt, func() bool { return a.gitState.diffRel.Peek() == "untracked.go" }) {
		t.Fatalf("Diff on untracked file did not open (diffRel=%q)", a.gitState.diffRel.Peek())
	}
}

// One click in Source Control must open that file's diff (VS Code
// behavior), not merely select the row for a second click/Enter.
func TestSourceControlSingleClickOpensDiff(t *testing.T) {
	a, tt := openGitFixture(t)
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		return st != nil && !st.NotRepo && len(st.Files) > 0
	}) {
		t.Fatalf("git status never arrived: %+v", a.gitState.status.Peek())
	}
	a.activity.Set("git")
	tt.Advance(150 * time.Millisecond)
	if err := tt.Click("untracked.go"); err != nil {
		t.Fatal(err)
	}
	if !pollUntil(tt, func() bool { return a.gitState.diffRel.Peek() == "untracked.go" }) {
		t.Fatalf("single click in Source Control did not open diff (diffRel=%q)", a.gitState.diffRel.Peek())
	}
}
