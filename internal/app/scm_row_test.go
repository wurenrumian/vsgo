package app

import (
	"path/filepath"
	"testing"
	"time"

	"vsgo/internal/gitsvc"
)

// SCM row actions: the + button on a Changes row stages exactly
// that file (and does not open its diff).
func TestSCMRowStageAction(t *testing.T) {
	skipIfShort(t)
	a, tt := openGitFixture(t)
	dir := a.proj.T.RootAbs()
	if err := writeFile(filepath.Join(dir, "main.go"), "package main\n\n// row action\n"); err != nil {
		t.Fatal(err)
	}
	a.refreshGit()
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		f, ok := st.Files["main.go"]
		return ok && f.Worktree == 'M'
	}) {
		t.Fatalf("main.go never became worktree-modified: %+v", a.gitState.status.Peek().Files)
	}
	if err := tt.Click("Source Control"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(150 * time.Millisecond)
	if err := tt.Click("Stage main.go"); err != nil {
		t.Fatalf("row stage button: %v (texts=%q)", err, tt.Texts())
	}
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		f, ok := st.Files["main.go"]
		return ok && f.Staged == 'M'
	}) {
		t.Fatalf("row Stage did not stage main.go: %+v", a.gitState.status.Peek().Files)
	}
	tt.Advance(100 * time.Millisecond)
	if got := a.gitState.diffRel.Peek(); got != "" {
		t.Fatalf("row button also opened the diff (%q), want no activation", got)
	}
}

// SCM Changes rows carry the worktree numstat (+n/-n) from the last
// refreshGit publish; untracked rows carry none, a further edit +
// refresh updates the counts, and staging moves them to the staged
// map (the row then renders from stagedNumstat).
func TestSCMRowNumstatCounts(t *testing.T) {
	skipIfShort(t)
	a, tt := openGitFixture(t)
	dir := a.proj.T.RootAbs()
	// Fixture main.go is 3 lines (package / blank / func): drop the
	// blank, add two comment lines => unstaged {+2,-1}.
	if err := writeFile(filepath.Join(dir, "main.go"), "package main\n// row action\nfunc main() {}\n// tail\n"); err != nil {
		t.Fatal(err)
	}
	a.refreshGit()
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		f, ok := st.Files["main.go"]
		return ok && f.Worktree == 'M'
	}) {
		t.Fatalf("main.go never became worktree-modified: %+v", a.gitState.status.Peek().Files)
	}
	a.setActivity("git")
	tt.Advance(150 * time.Millisecond)
	if !pollUntil(tt, func() bool { return tt.HasText("+2") && tt.HasText("-1") }) {
		t.Fatalf("Changes row never showed +2/-1 (texts=%q)", tt.Texts())
	}
	if got := a.gitState.unstagedNumstat.Peek()["main.go"]; got != (gitsvc.DiffStat{Additions: 2, Deletions: 1}) {
		t.Fatalf("unstagedNumstat main.go = %+v, want +2/-1", got)
	}
	if _, ok := a.gitState.unstagedNumstat.Peek()["untracked.go"]; ok {
		t.Fatalf("untracked.go has numstat: %+v", a.gitState.unstagedNumstat.Peek())
	}
	if _, ok := a.gitState.stagedNumstat.Peek()["untracked.go"]; ok {
		t.Fatalf("untracked.go has staged numstat: %+v", a.gitState.stagedNumstat.Peek())
	}

	// One more worktree line + refresh => counts update in place.
	if err := writeFile(filepath.Join(dir, "main.go"), "package main\n// row action\nfunc main() {}\n// tail\n// more\n"); err != nil {
		t.Fatal(err)
	}
	a.refreshGit()
	if !pollUntil(tt, func() bool { return tt.HasText("+3") }) {
		t.Fatalf("row counts never updated to +3 (texts=%q)", tt.Texts())
	}

	// Staging moves the counts to the staged map/row.
	if err := tt.Click("Stage main.go"); err != nil {
		t.Fatalf("row stage button: %v (texts=%q)", err, tt.Texts())
	}
	if !pollUntil(tt, func() bool {
		return a.gitState.stagedNumstat.Peek()["main.go"] == (gitsvc.DiffStat{Additions: 3, Deletions: 1})
	}) {
		t.Fatalf("stagedNumstat main.go never became +3/-1: %+v", a.gitState.stagedNumstat.Peek())
	}
	if _, ok := a.gitState.unstagedNumstat.Peek()["main.go"]; ok {
		t.Fatalf("main.go still unstaged after stage: %+v", a.gitState.unstagedNumstat.Peek())
	}
}
