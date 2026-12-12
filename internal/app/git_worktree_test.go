package app

import (
	"testing"
	"time"

	"vsgo/internal/gitsvc"
)

func TestWorktreeSectionRenders(t *testing.T) {
	skipIfShort(t)
	a, tt := openGitFixture(t)
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		return st != nil && !st.NotRepo && st.Branch != ""
	}) {
		t.Fatalf("git status never loaded: %+v", a.gitState.status.Peek())
	}
	a.gitState.worktrees.Set([]gitsvc.Worktree{
		{Path: "/repo/main", Branch: "main", Main: true},
		{Path: "/tmp/wt", Branch: "feature"},
		{Path: "/tmp/detached", Detached: true},
	})
	tt.Advance(50 * time.Millisecond)
	if err := tt.Click("Source Control"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(150 * time.Millisecond)
	for _, want := range []string{"WORKTREES (3)", "feature", "/tmp/wt", "(detached)", "/tmp/detached"} {
		if !tt.HasText(want) {
			t.Fatalf("worktree section missing %q; texts=%q", want, tt.Texts())
		}
	}
	if err := tt.Click("/tmp/wt"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(50 * time.Millisecond)
	if !tt.HasText("Copied") {
		t.Fatalf("worktree row click did not copy path; texts=%q", tt.Texts())
	}
	if err := tt.RightClick("/tmp/wt"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(50 * time.Millisecond)
	menu := tt.Menu()
	hasCopy, hasRemove := false, false
	for _, item := range menu {
		hasCopy = hasCopy || item == "Copy Path"
		hasRemove = hasRemove || item == "Remove Worktree…"
	}
	if !hasCopy || !hasRemove {
		t.Fatalf("linked worktree menu = %q, want Copy Path + Remove Worktree…", menu)
	}
	if err := tt.RightClick("/repo/main"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(50 * time.Millisecond)
	for _, item := range tt.Menu() {
		if item == "Remove Worktree…" {
			t.Fatalf("main worktree menu = %q, must not offer Remove", tt.Menu())
		}
	}
}

func TestAddWorktreeCommandRegistered(t *testing.T) {
	skipIfShort(t)
	a, tt := openGitFixture(t)
	defer a.cancelPrompt()
	if !a.runCommandByID("git.addWorktree") {
		t.Fatal("runCommandByID(git.addWorktree) = false, want true")
	}
	tt.Advance(50 * time.Millisecond)
	if !a.promptOpen.Peek() {
		t.Fatalf("add worktree prompt not open; title=%q", a.promptTitle.Peek())
	}
	if got := a.promptTitle.Peek(); got != "Add Worktree Path" {
		t.Fatalf("prompt title = %q, want %q", got, "Add Worktree Path")
	}
}
