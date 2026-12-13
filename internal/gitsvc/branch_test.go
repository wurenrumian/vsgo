package gitsvc

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func branchTip(t *testing.T, dir, ref string) string {
	t.Helper()
	return gitRun(t, dir, "rev-parse", ref)
}

func branchExists(t *testing.T, svc *Service, name string) bool {
	t.Helper()
	bs, err := svc.Branches(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range bs {
		if !b.Remote && b.Name == name {
			return true
		}
	}
	return false
}

func TestCreateBranchFromHeadWithCheckout(t *testing.T) {
	svc, dir := newOpsRepo(t)
	ctx := context.Background()
	if err := svc.CreateBranch(ctx, "feature/checkout", "", true); err != nil {
		t.Fatal(err)
	}
	if st := svc.Refresh(ctx); st.Branch != "feature/checkout" {
		t.Fatalf("branch = %q, want feature/checkout", st.Branch)
	}
	if branchTip(t, dir, "feature/checkout") != branchTip(t, dir, "main") {
		t.Fatal("new branch should start at HEAD (main)")
	}
}

func TestCreateBranchFromNamedRefWithoutCheckout(t *testing.T) {
	svc, dir := newOpsRepo(t)
	ctx := context.Background()
	gitRun(t, dir, "branch", "old")
	if err := os.WriteFile(filepath.Join(dir, "next.txt"), []byte("next"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(t, dir, "add", ".")
	gitRun(t, dir, "commit", "-qm", "next")

	if err := svc.CreateBranch(ctx, "from-old", "old", false); err != nil {
		t.Fatal(err)
	}
	if st := svc.Refresh(ctx); st.Branch != "main" {
		t.Fatalf("branch = %q, want still main", st.Branch)
	}
	if branchTip(t, dir, "from-old") != branchTip(t, dir, "old") {
		t.Fatal("from-old should point at old, not HEAD")
	}
}

func TestCreateBranchInvalidNames(t *testing.T) {
	svc, _ := newOpsRepo(t)
	ctx := context.Background()
	for _, name := range []string{"", "-bad", "a b", "a..b", "a/", ".hidden", "a//b"} {
		if err := svc.CreateBranch(ctx, name, "", true); err == nil {
			t.Errorf("CreateBranch(%q) succeeded, want error", name)
		}
	}
	if branchExists(t, svc, "a b") {
		t.Fatal("invalid branch was created")
	}
}

func TestDeleteBranchMergedAndUnmerged(t *testing.T) {
	svc, dir := newOpsRepo(t)
	ctx := context.Background()
	gitRun(t, dir, "branch", "merged1")
	merged, err := svc.BranchMerged(ctx, "merged1")
	if err != nil || !merged {
		t.Fatalf("BranchMerged(merged1) = %v, %v; want true, nil", merged, err)
	}
	if err := svc.DeleteBranch(ctx, "merged1", false); err != nil {
		t.Fatal(err)
	}
	if branchExists(t, svc, "merged1") {
		t.Fatal("merged1 still exists after delete")
	}

	gitRun(t, dir, "checkout", "-q", "-b", "topic")
	if err := os.WriteFile(filepath.Join(dir, "topic.txt"), []byte("topic"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(t, dir, "add", ".")
	gitRun(t, dir, "commit", "-qm", "topic")
	gitRun(t, dir, "checkout", "-q", "main")

	merged, err = svc.BranchMerged(ctx, "topic")
	if err != nil || merged {
		t.Fatalf("BranchMerged(topic) = %v, %v; want false, nil", merged, err)
	}
	if err := svc.DeleteBranch(ctx, "topic", false); err == nil {
		t.Fatal("deleting unmerged branch without force should fail")
	}
	if !branchExists(t, svc, "topic") {
		t.Fatal("topic vanished after refused delete")
	}
	if err := svc.DeleteBranch(ctx, "topic", true); err != nil {
		t.Fatal(err)
	}
	if branchExists(t, svc, "topic") {
		t.Fatal("topic still exists after force delete")
	}
}

func TestDeleteBranchRefusesCurrentAndMergedErrors(t *testing.T) {
	svc, dir := newOpsRepo(t)
	ctx := context.Background()
	if err := svc.DeleteBranch(ctx, "main", true); err == nil {
		t.Fatal("deleting the current branch should fail")
	}
	if _, err := svc.BranchMerged(ctx, "no-such-branch"); err == nil {
		t.Fatal("BranchMerged of a missing branch should error")
	}
	cur := svc.Refresh(ctx).Branch
	if cur != "main" {
		t.Fatalf("current branch = %q, want main (dir %s)", cur, dir)
	}
}

func TestDeleteRemoteBranchAgainstBareRemote(t *testing.T) {
	svc, dir, remote := syncFixture(t)
	ctx := context.Background()
	gitRun(t, dir, "checkout", "-q", "-b", "feature/x")
	gitRun(t, dir, "push", "-q", "origin", "feature/x")
	gitRun(t, dir, "checkout", "-q", "main")

	if err := svc.DeleteRemoteBranch(ctx, "origin", "feature/x"); err != nil {
		t.Fatal(err)
	}
	if out := gitRun(t, remote, "branch", "--list", "feature/x"); out != "" {
		t.Fatalf("bare remote still has feature/x: %q", out)
	}
	if err := svc.DeleteRemoteBranch(ctx, "", "feature/x"); err == nil {
		t.Fatal("empty remote should fail")
	}
	if err := svc.DeleteRemoteBranch(ctx, "origin", "-bad"); err == nil {
		t.Fatal("leading-dash branch should fail")
	}
}

func TestSplitRemoteBranch(t *testing.T) {
	for _, tc := range []struct {
		name   string
		remote string
		branch string
		ok     bool
	}{
		{"origin/feature/x", "origin", "feature/x", true},
		{"origin/main", "origin", "main", true},
		{"main", "", "", false},
		{"/main", "", "", false},
		{"origin/", "", "", false},
		{"", "", "", false},
	} {
		remote, branch, ok := SplitRemoteBranch(tc.name)
		if remote != tc.remote || branch != tc.branch || ok != tc.ok {
			t.Errorf("SplitRemoteBranch(%q) = %q, %q, %v; want %q, %q, %v",
				tc.name, remote, branch, ok, tc.remote, tc.branch, tc.ok)
		}
	}
}
