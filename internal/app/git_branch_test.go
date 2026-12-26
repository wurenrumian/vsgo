package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"vsgo/internal/gitsvc"
	"vsgo/internal/procutil"
)

func gitBranchNames(t *testing.T, a *App) []string {
	t.Helper()
	bs, err := a.git.Branches(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(bs))
	for _, b := range bs {
		if !b.Remote {
			names = append(names, b.Name)
		}
	}
	return names
}

func hasBranchName(names []string, want string) bool {
	return slices.Contains(names, want)
}

// New-branch prompt creates and switches; deleting the merged branch
// back on the base branch refreshes the listed branches.
func TestGitBranchCreateFromPromptAndDeleteMerged(t *testing.T) {
	skipIfShort(t)
	a, tt := openGitFixture(t)
	var toasts []string
	a.toast = func(m string) { toasts = append(toasts, m) }

	if err := tt.Click("Source Control"); err != nil {
		t.Fatal(err)
	}
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		return st != nil && !st.NotRepo && st.Branch != ""
	}) {
		t.Fatalf("git status never loaded: %+v", a.gitState.status.Peek())
	}
	base := a.gitState.status.Peek().Branch

	a.newBranch("")
	if !a.promptOpen.Peek() {
		t.Fatal("New Branch did not open the prompt")
	}
	if title := a.promptTitle.Peek(); !strings.Contains(title, "New Branch") {
		t.Fatalf("prompt title = %q, want New Branch", title)
	}
	a.promptInput.Set("feature/new")
	a.submitPrompt()
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		return st != nil && st.Branch == "feature/new" && a.gitState.busy.Peek() == ""
	}) {
		t.Fatalf("create+switch never landed; status=%+v busy=%q toasts=%q",
			a.gitState.status.Peek(), a.gitState.busy.Peek(), toasts)
	}
	a.toggleBranchPanel()
	if !pollUntil(tt, func() bool { return branchShown(a, "feature/new") }) {
		t.Fatalf("branch list never showed feature/new: %+v", a.gitState.branches.Peek())
	}

	var confirms []string
	a.confirmDialog = func(msg, label string) bool {
		confirms = append(confirms, msg+"|"+label)
		return true
	}
	a.gitCheckout(base)
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		return st != nil && st.Branch == base && a.gitState.busy.Peek() == ""
	}) {
		t.Fatalf("checkout back to %q never landed; status=%+v", base, a.gitState.status.Peek())
	}
	a.toggleBranchPanel()
	if !pollUntil(tt, func() bool { return branchShown(a, "feature/new") }) {
		t.Fatalf("branch list never re-showed feature/new: %+v", a.gitState.branches.Peek())
	}
	a.deleteBranch(gitsvc.Branch{Name: "feature/new"})
	if !pollUntil(tt, func() bool {
		return a.gitState.busy.Peek() == "" && !branchShown(a, "feature/new")
	}) {
		t.Fatalf("delete never landed; busy=%q branches=%+v confirms=%q",
			a.gitState.busy.Peek(), a.gitState.branches.Peek(), confirms)
	}
	if len(confirms) != 1 || !strings.Contains(confirms[0], "feature/new") {
		t.Fatalf("confirms = %q, want one naming feature/new (merged: no force)", confirms)
	}
	if hasBranchName(gitBranchNames(t, a), "feature/new") {
		t.Fatal("feature/new still exists in git after delete")
	}
}

// An unmerged branch needs the explicit force confirmation: declining
// it keeps the branch; accepting it deletes.
func TestGitBranchDeleteUnmergedRequiresForce(t *testing.T) {
	skipIfShort(t)
	a, tt := openGitFixture(t)
	var toasts []string
	a.toast = func(m string) { toasts = append(toasts, m) }
	dir := a.proj.T.RootAbs()

	if err := tt.Click("Source Control"); err != nil {
		t.Fatal(err)
	}
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		return st != nil && !st.NotRepo && st.Branch != ""
	}) {
		t.Fatalf("git status never loaded: %+v", a.gitState.status.Peek())
	}
	base := a.gitState.status.Peek().Branch

	run := func(args ...string) {
		t.Helper()
		cmd := procutil.NoWindow(exec.Command("git", append([]string{"-C", dir}, args...)...))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("checkout", "-q", "-b", "topic")
	if err := writeFile(filepath.Join(dir, "topic.txt"), "topic\n"); err != nil {
		t.Fatal(err)
	}
	run("add", "topic.txt")
	run("commit", "-qm", "topic")
	run("checkout", "-q", base)
	a.refreshGit()
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		return st != nil && st.Branch == base && a.gitState.busy.Peek() == ""
	}) {
		t.Fatalf("status never settled on %q: %+v", base, a.gitState.status.Peek())
	}
	a.toggleBranchPanel()
	// Decline the force step: branch must survive.
	answers := []bool{true, false}
	asked := 0
	a.confirmDialog = func(msg, label string) bool {
		_ = label
		asked++
		if len(answers) == 0 {
			return true
		}
		ans := answers[0]
		answers = answers[1:]
		return ans
	}
	a.deleteBranch(gitsvc.Branch{Name: "topic"})
	if !pollUntil(tt, func() bool { return asked >= 2 }) {
		t.Fatalf("force confirmation never asked; asked=%d", asked)
	}
	if !pollUntil(tt, func() bool { return a.gitState.busy.Peek() == "" }) {
		t.Fatal("busy stuck after declined force delete")
	}
	if !branchShown(a, "topic") {
		t.Fatal("topic vanished from list after declined force")
	}
	if !hasBranchName(gitBranchNames(t, a), "topic") {
		t.Fatalf("topic deleted despite declined force; toasts=%q", toasts)
	}

	// Accept both confirmations: branch goes, second label is Force.
	var labels []string
	a.confirmDialog = func(msg, label string) bool {
		labels = append(labels, label)
		return true
	}
	a.deleteBranch(gitsvc.Branch{Name: "topic"})
	if !pollUntil(tt, func() bool {
		return a.gitState.busy.Peek() == "" && !branchShown(a, "topic")
	}) {
		t.Fatalf("force delete never landed; busy=%q branches=%+v labels=%q",
			a.gitState.busy.Peek(), a.gitState.branches.Peek(), labels)
	}
	if len(labels) != 2 || labels[1] != "Force Delete" {
		t.Fatalf("confirm labels = %q, want second = Force Delete", labels)
	}
	if hasBranchName(gitBranchNames(t, a), "topic") {
		t.Fatal("topic still exists in git after force delete")
	}
}

// Invalid names and current-branch deletes toast/return without panic
// or state change.
func TestGitBranchInvalidCreateAndCurrentDelete(t *testing.T) {
	skipIfShort(t)
	a, tt := openGitFixture(t)
	var toasts []string
	a.toast = func(m string) { toasts = append(toasts, m) }

	if err := tt.Click("Source Control"); err != nil {
		t.Fatal(err)
	}
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		return st != nil && !st.NotRepo && st.Branch != ""
	}) {
		t.Fatalf("git status never loaded: %+v", a.gitState.status.Peek())
	}
	base := a.gitState.status.Peek().Branch

	a.createBranch("bad name", "")
	if !pollUntil(tt, func() bool {
		for _, m := range toasts {
			if strings.Contains(m, "invalid branch name") {
				return true
			}
		}
		return false
	}) {
		t.Fatalf("invalid create never toasted; toasts=%q", toasts)
	}
	if st := a.gitState.status.Peek(); st.Branch != base {
		t.Fatalf("branch changed after invalid create: %+v", st)
	}

	confirms := 0
	a.confirmDialog = func(string, string) bool { confirms++; return true }
	a.deleteBranch(gitsvc.Branch{Name: base, Current: true})
	if confirms != 0 {
		t.Fatalf("current branch delete asked %d confirms, want 0", confirms)
	}
	if _, err := os.Stat(filepath.Join(a.proj.T.RootAbs(), ".git")); err != nil {
		t.Fatal(err)
	}
}
