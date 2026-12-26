package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"vsgo/internal/procutil"
)

// execGit runs git in dir with the fixture identity, failing the
// test on error (or, when wantErr, requiring one).
func execGit(t *testing.T, dir string, wantErr bool, args ...string) string {
	t.Helper()
	var out []byte
	var err error
	for range 40 {
		cmd := procutil.NoWindow(exec.Command("git", append([]string{"-C", dir}, args...)...))
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=t@example.com",
			"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=t@example.com")
		out, err = cmd.CombinedOutput()
		if err != nil && strings.Contains(string(out), "index.lock") {
			time.Sleep(50 * time.Millisecond)
			continue
		}
		break
	}
	if wantErr && err == nil {
		t.Fatalf("git %v unexpectedly succeeded:\n%s", args, out)
	}
	if !wantErr && err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func lines20() string {
	var b strings.Builder
	for i := 1; i <= 20; i++ {
		b.WriteString("L" + strconv.Itoa(i) + "\n")
	}
	return b.String()
}

// Selecting a two-hunk modified file shows the Hunks section; Stage
// Hunk on the first leaves the file staged+modified with one hunk.
func TestSCMHunkStage(t *testing.T) {
	skipIfShort(t)
	a, tt := openGitFixture(t)
	dir := a.proj.T.RootAbs()

	if err := writeFile(filepath.Join(dir, "multi.txt"), lines20()); err != nil {
		t.Fatal(err)
	}
	execGit(t, dir, false, "add", "multi.txt")
	execGit(t, dir, false, "commit", "-qm", "lines")

	changed := strings.Replace(lines20(), "L2\n", "CHANGED2\n", 1)
	changed = strings.Replace(changed, "L18\n", "CHANGED18\n", 1)
	if err := writeFile(filepath.Join(dir, "multi.txt"), changed); err != nil {
		t.Fatal(err)
	}
	a.refreshGit()
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		fs, ok := st.Files["multi.txt"]
		return ok && fs.Worktree == 'M' && !fs.Untracked
	}) {
		t.Fatalf("multi.txt never showed modified: %+v", a.gitState.status.Peek().Files)
	}
	if err := tt.Click("Source Control"); err != nil {
		t.Fatal(err)
	}
	a.gitState.sel.Set("multi.txt")
	if !pollUntil(tt, func() bool { return len(a.gitState.hunks.Peek()) == 2 }) {
		t.Fatalf("hunks never loaded: %v", a.gitState.hunks.Peek())
	}
	tt.Advance(100 * time.Millisecond)
	if !tt.HasText("Hunks (2)") {
		t.Fatalf("Hunks (2) not visible; texts=%q", tt.Texts())
	}
	if err := tt.Click("Stage Hunk"); err != nil {
		t.Fatal(err)
	}
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		fs, ok := st.Files["multi.txt"]
		return ok && fs.Staged == 'M' && len(a.gitState.hunks.Peek()) == 1
	}) {
		t.Fatalf("after Stage Hunk: status=%+v hunks=%d", a.gitState.status.Peek().Files["multi.txt"], len(a.gitState.hunks.Peek()))
	}
}

// Switching between tracked files clears the previous file's hunks before
// the next background load can finish.
func TestSCMHunksClearedBeforeReload(t *testing.T) {
	skipIfShort(t)
	a, tt := openGitFixture(t)
	dir := a.proj.T.RootAbs()

	for _, name := range []string{"alpha.txt", "beta.txt"} {
		if err := writeFile(filepath.Join(dir, name), "old\n"); err != nil {
			t.Fatal(err)
		}
	}
	execGit(t, dir, false, "add", "alpha.txt", "beta.txt")
	execGit(t, dir, false, "commit", "-qm", "add files")
	for _, name := range []string{"alpha.txt", "beta.txt"} {
		if err := writeFile(filepath.Join(dir, name), "new\n"); err != nil {
			t.Fatal(err)
		}
	}
	a.refreshGit()
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		return st.Files["alpha.txt"].Worktree == 'M' && st.Files["beta.txt"].Worktree == 'M'
	}) {
		t.Fatalf("modified files never appeared: %+v", a.gitState.status.Peek().Files)
	}
	a.gitState.sel.Set("alpha.txt")
	if !pollUntil(tt, func() bool { return len(a.gitState.hunks.Peek()) == 1 }) {
		t.Fatalf("alpha hunks never loaded: %+v", a.gitState.hunks.Peek())
	}

	a.gitState.sel.Set("beta.txt")
	a.loadFileHunks("beta.txt")
	if got := len(a.gitState.hunks.Peek()); got != 0 {
		t.Fatalf("stale alpha hunks kept during beta load: %d", got)
	}
	if !pollUntil(tt, func() bool {
		return a.gitState.sel.Peek() == "beta.txt" && len(a.gitState.hunks.Peek()) == 1
	}) {
		t.Fatalf("beta hunks never loaded: %+v", a.gitState.hunks.Peek())
	}
}

// A real merge conflict lands in its own group with the UU code and
// is not double-counted under Changes.
func TestSCMConflictGroup(t *testing.T) {
	skipIfShort(t)
	a, tt := openGitFixture(t)
	dir := a.proj.T.RootAbs()

	if err := writeFile(filepath.Join(dir, "f.txt"), "base\n"); err != nil {
		t.Fatal(err)
	}
	execGit(t, dir, false, "add", "f.txt")
	execGit(t, dir, false, "commit", "-qm", "basef")
	baseBranch := execGit(t, dir, false, "rev-parse", "--abbrev-ref", "HEAD")
	execGit(t, dir, false, "checkout", "-qb", "side")
	if err := writeFile(filepath.Join(dir, "f.txt"), "side\n"); err != nil {
		t.Fatal(err)
	}
	execGit(t, dir, false, "commit", "-qam", "side")
	execGit(t, dir, false, "checkout", "-q", baseBranch)
	if err := writeFile(filepath.Join(dir, "f.txt"), "main\n"); err != nil {
		t.Fatal(err)
	}
	execGit(t, dir, false, "commit", "-qam", "mainchange")
	execGit(t, dir, true, "merge", "side")

	a.refreshGit()
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		fs, ok := st.Files["f.txt"]
		return ok && fs.Conflict
	}) {
		t.Fatalf("f.txt never showed conflict: %+v", a.gitState.status.Peek().Files)
	}
	if err := tt.Click("Source Control"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("Merge Conflicts (1)") {
		t.Fatalf("Merge Conflicts (1) not visible; texts=%q", tt.Texts())
	}
	if !tt.HasText("UU") {
		t.Fatalf("UU badge not visible; texts=%q", tt.Texts())
	}
	if tt.HasText("Changes (1)") {
		t.Fatalf("conflict double-counted in Changes; texts=%q", tt.Texts())
	}
}

// Clicking a COMMITS row lists its files; clicking a file opens the
// standalone parent-vs-commit diff.
func TestCommitDiffOpensFromStatCard(t *testing.T) {
	skipIfShort(t)
	a, tt := openGitFixture(t)
	dir := a.proj.T.RootAbs()

	if err := writeFile(filepath.Join(dir, "onlycommit.txt"), "hello commit\n"); err != nil {
		t.Fatal(err)
	}
	execGit(t, dir, false, "add", "onlycommit.txt")
	execGit(t, dir, false, "commit", "-qm", "addonly")
	a.refreshGit()
	if !pollUntil(tt, func() bool {
		_, ok := a.gitState.status.Peek().Files["onlycommit.txt"]
		return !ok
	}) {
		t.Fatalf("onlycommit.txt never became clean: %+v", a.gitState.status.Peek().Files)
	}
	a.refreshCommits()
	if !pollUntil(tt, func() bool {
		for _, c := range a.gitState.commits.Peek() {
			if c.Subject == "addonly" {
				return true
			}
		}
		return false
	}) {
		t.Fatalf("addonly commit never loaded: %+v", a.gitState.commits.Peek())
	}
	if err := tt.Click("Source Control"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("addonly"); err != nil {
		t.Fatal(err)
	}
	if !pollUntil(tt, func() bool {
		for _, f := range a.gitState.commitFiles.Peek() {
			if f.Path == "onlycommit.txt" {
				return true
			}
		}
		return false
	}) {
		t.Fatalf("commit files never loaded: %+v", a.gitState.commitFiles.Peek())
	}
	if err := tt.Click("onlycommit.txt"); err != nil {
		t.Fatal(err)
	}
	if !pollUntilFor(tt, 15*time.Second, func() bool { return a.gitState.commitDiff.Peek() == "onlycommit.txt" && a.diffState != nil }) {
		t.Fatalf("commit diff never opened: commitDiff=%q", a.gitState.commitDiff.Peek())
	}
	if !tt.HasText("onlycommit.txt") {
		t.Fatalf("commit diff label not visible; texts=%q", tt.Texts())
	}
}
