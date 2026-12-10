package gitsvc

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// Log(allBranches): false sees only HEAD's history; true (--all)
// also sees commits unique to other branches.
func TestLogAllBranches(t *testing.T) {
	svc, dir := newOpsRepo(t)
	commitOn := func(file, msg string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, file), []byte(msg), 0o644); err != nil {
			t.Fatal(err)
		}
		gitRun(t, dir, "add", ".")
		gitRun(t, dir, "commit", "-qm", msg)
	}
	commitOn("main1.txt", "main work")
	gitRun(t, dir, "branch", "feature")
	gitRun(t, dir, "checkout", "-q", "feature")
	commitOn("feat.txt", "feature work")
	gitRun(t, dir, "checkout", "-q", "main")
	commitOn("main2.txt", "main later")

	subjects := func(cs []LogCommit) map[string]bool {
		m := map[string]bool{}
		for _, c := range cs {
			m[c.Subject] = true
		}
		return m
	}
	ctx := context.Background()
	head, err := svc.Log(ctx, 20, false)
	if err != nil {
		t.Fatal(err)
	}
	only := subjects(head)
	if !only["main work"] || !only["main later"] || only["feature work"] {
		t.Fatalf("HEAD log subjects = %v, want main commits only", only)
	}
	all, err := svc.Log(ctx, 20, true)
	if err != nil {
		t.Fatal(err)
	}
	every := subjects(all)
	for _, want := range []string{"init", "main work", "feature work", "main later"} {
		if !every[want] {
			t.Errorf("--all log missing %q (subjects %v)", want, every)
		}
	}
}
