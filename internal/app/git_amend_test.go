package app

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGitAmendCommitAction(t *testing.T) {
	skipIfShort(t)
	a, tt := openGitFixture(t)
	if err := tt.Click("Source Control"); err != nil {
		t.Fatal(err)
	}
	if !pollUntil(tt, func() bool {
		cs := a.gitState.commits.Peek()
		return a.git != nil && len(cs) == 1 && cs[0].Subject == "init"
	}) {
		t.Fatalf("commits never loaded: %+v", a.gitState.commits.Peek())
	}
	if err := a.git.Stage(t.Context(), "untracked.go"); err != nil {
		t.Fatalf("Stage: %v", err)
	}
	a.gitState.msg.Set("amended init")
	a.gitState.amend.Set(true)
	a.gitCommitMessage()
	if !pollUntil(tt, func() bool {
		cs := a.gitState.commits.Peek()
		return len(cs) == 1 && cs[0].Subject == "amended init"
	}) {
		t.Fatalf("amend never landed; commits=%+v msg=%q amend=%v", a.gitState.commits.Peek(), a.gitState.msg.Peek(), a.gitState.amend.Peek())
	}
	if a.gitState.amend.Peek() {
		t.Error("amend still set after successful amend")
	}
	if a.gitState.msg.Peek() != "" {
		t.Errorf("msg = %q, want cleared", a.gitState.msg.Peek())
	}
}

func TestGitUndoLastCommitCommand(t *testing.T) {
	skipIfShort(t)
	a, tt := openGitFixture(t)
	if err := tt.Click("Source Control"); err != nil {
		t.Fatal(err)
	}
	if !pollUntil(tt, func() bool {
		cs := a.gitState.commits.Peek()
		return a.git != nil && len(cs) == 1 && cs[0].Subject == "init"
	}) {
		t.Fatalf("commits never loaded: %+v", a.gitState.commits.Peek())
	}
	dir := a.proj.T.RootAbs()
	if err := writeFile(filepath.Join(dir, "undo.txt"), "undo me\n"); err != nil {
		t.Fatal(err)
	}
	if err := a.git.Stage(t.Context(), "undo.txt"); err != nil {
		t.Fatalf("Stage: %v", err)
	}
	if err := a.git.Commit(t.Context(), "second"); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	a.refreshGit()
	a.refreshCommits()
	if !pollUntil(tt, func() bool {
		cs := a.gitState.commits.Peek()
		return len(cs) == 2 && cs[0].Subject == "second"
	}) {
		t.Fatalf("second commit never loaded: %+v", a.gitState.commits.Peek())
	}

	var confirmMsg string
	a.confirmDialog = func(msg, _ string) bool {
		confirmMsg = msg
		return false
	}
	if !a.runCommandByID("git.undoLastCommit") {
		t.Fatal("git.undoLastCommit command not registered")
	}
	if !strings.Contains(confirmMsg, "Undo") {
		t.Fatalf("confirm message = %q, want Undo", confirmMsg)
	}
	if got := len(a.gitState.commits.Peek()); got != 2 {
		t.Fatalf("commits after cancel = %d, want 2", got)
	}
	if a.gitState.busy.Peek() != "" {
		t.Fatalf("busy after cancel = %q, want empty", a.gitState.busy.Peek())
	}

	a.confirmDialog = func(msg, _ string) bool {
		confirmMsg = msg
		return true
	}
	if !a.runCommandByID("git.undoLastCommit") {
		t.Fatal("git.undoLastCommit command not registered")
	}
	if !pollUntil(tt, func() bool {
		cs := a.gitState.commits.Peek()
		st := a.gitState.status.Peek()
		if len(cs) != 1 || cs[0].Subject != "init" || a.gitState.busy.Peek() != "" || st == nil {
			return false
		}
		f := st.Files["undo.txt"]
		return f.Staged != ' ' && f.Staged != '.' && f.Staged != 0
	}) {
		t.Fatalf("undo never landed; commits=%+v status=%+v busy=%q confirm=%q",
			a.gitState.commits.Peek(), a.gitState.status.Peek(), a.gitState.busy.Peek(), confirmMsg)
	}
	if !strings.Contains(confirmMsg, "Undo") {
		t.Errorf("confirm message = %q, want Undo", confirmMsg)
	}
}

func TestGitCommitContextMenuOffersUndo(t *testing.T) {
	skipIfShort(t)
	a, tt := openGitFixture(t)
	if err := tt.Click("Source Control"); err != nil {
		t.Fatal(err)
	}
	if !pollUntil(tt, func() bool {
		return len(a.gitState.commits.Peek()) == 1
	}) {
		t.Fatalf("commits never loaded: %+v", a.gitState.commits.Peek())
	}
	if err := tt.RightClick("init"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(50 * time.Millisecond)
	found := false
	for _, item := range tt.Menu() {
		if item == "Undo Last Commit (Soft)…" {
			found = true
		}
	}
	if !found {
		t.Fatalf("commit context menu = %q, want Undo item", tt.Menu())
	}
}
