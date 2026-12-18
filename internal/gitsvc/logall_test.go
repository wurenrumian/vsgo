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
	// HEAD commit should carry a structured RefHead decoration for main.
	foundHead := false
	for _, c := range all {
		for _, r := range c.Refs {
			if r.Kind == RefHead && r.Name == "main" {
				foundHead = true
			}
		}
	}
	if !foundHead {
		t.Fatalf("expected RefHead(main) in log commits: %+v", all)
	}
}

func TestParseLogRefs(t *testing.T) {
	raw := "HEAD -> refs/heads/feat/sub, tag: refs/tags/v1.7.0, refs/remotes/origin/main, refs/remotes/origin/HEAD, refs/heads/dev"
	got := parseLogRefs(raw)
	want := []GitRef{
		{Kind: RefHead, Name: "feat/sub"},
		{Kind: RefTag, Name: "v1.7.0"},
		{Kind: RefRemote, Name: "origin/main"},
		{Kind: RefBranch, Name: "dev"},
	}
	if len(got) != len(want) {
		t.Fatalf("parseLogRefs = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("ref[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
	det := parseLogRefs("HEAD")
	if len(det) != 1 || det[0] != (GitRef{Kind: RefDetached, Name: "HEAD"}) {
		t.Fatalf("detached HEAD = %+v", det)
	}
}
