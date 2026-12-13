package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// The commit card shows the message box, Amend, and Commit; Commit
// stays disabled with nothing staged, then enables and counts the
// staged files once the index is non-empty.
func TestSCMCommitCardDisabledState(t *testing.T) {
	skipIfShort(t)
	a, tt := openGitFixture(t)
	if err := tt.Click("Source Control"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(150 * time.Millisecond)
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		return st != nil && !st.NotRepo && st.Branch != ""
	}) {
		t.Fatalf("git status never loaded: %+v", a.gitState.status.Peek())
	}

	accessByRole(t, tt, ui.RoleTextField, "Commit message")
	amend := accessByRole(t, tt, ui.RoleButton, "Amend")
	if amend.Disabled {
		t.Errorf("Amend disabled with nothing staged: %+v", amend)
	}
	commit := accessByRole(t, tt, ui.RoleButton, "Commit")
	if !commit.Disabled {
		t.Errorf("Commit enabled with nothing staged: %+v", commit)
	}
	refresh := accessByRole(t, tt, ui.RoleButton, "Refresh git status")
	if refresh.Disabled {
		t.Errorf("Refresh disabled while idle: %+v", refresh)
	}

	if err := a.git.Stage(t.Context(), "untracked.go"); err != nil {
		t.Fatalf("Stage: %v", err)
	}
	a.refreshGit()
	if !pollUntil(tt, func() bool {
		c, ok := tt.AccessByRole(ui.RoleButton, "Commit (1)")
		return ok && !c.Disabled
	}) {
		t.Fatalf("Commit (1) never enabled; texts=%q", tt.Texts())
	}

	if err := tt.Click("Amend"); err != nil {
		t.Fatal(err)
	}
	if !a.gitState.amend.Peek() {
		t.Fatal("Amend click did not toggle amend on")
	}
	if !pollUntil(tt, func() bool {
		c, ok := tt.AccessByRole(ui.RoleButton, "Commit (Amend)")
		return ok && !c.Disabled
	}) {
		t.Fatalf("amend commit label missing or disabled; texts=%q", tt.Texts())
	}
}
