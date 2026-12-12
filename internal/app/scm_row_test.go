package app

import (
	"path/filepath"
	"testing"
	"time"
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
