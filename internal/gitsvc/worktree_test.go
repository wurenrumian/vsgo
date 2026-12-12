package gitsvc

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseWorktreeList(t *testing.T) {
	out := []byte("worktree /repo/main\n" +
		"HEAD 1111111111111111111111111111111111111111\n" +
		"branch refs/heads/main\n" +
		"\n" +
		"worktree /repo/wt-feature\n" +
		"HEAD 2222222222222222222222222222222222222222\n" +
		"branch refs/heads/feature/thing\n" +
		"locked some reason\n" +
		"\n" +
		"worktree /repo/wt-detached\n" +
		"HEAD 3333333333333333333333333333333333333333\n" +
		"detached\n" +
		"\n" +
		"worktree /repo/bare.git\n" +
		"bare\n")
	got := ParseWorktreeList(out)
	want := []Worktree{
		{Path: "/repo/main", Head: "1111111111111111111111111111111111111111", Branch: "main", Main: true},
		{Path: "/repo/wt-feature", Head: "2222222222222222222222222222222222222222", Branch: "feature/thing", Locked: true},
		{Path: "/repo/wt-detached", Head: "3333333333333333333333333333333333333333", Detached: true},
		{Path: "/repo/bare.git", Bare: true},
	}
	if len(got) != len(want) {
		t.Fatalf("ParseWorktreeList = %+v, want %d rows", got, len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("row %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if got := ParseWorktreeList(nil); got != nil {
		t.Errorf("ParseWorktreeList(nil) = %v, want nil", got)
	}
	if got := ParseWorktreeList([]byte("\n")); got != nil {
		t.Errorf("ParseWorktreeList(blank) = %v, want nil", got)
	}
}

func TestWorktreeAddRemoveRealRepo(t *testing.T) {
	svc, _ := newOpsRepo(t)
	ctx := context.Background()
	wtPath := filepath.Join(t.TempDir(), "wt with space")

	if err := svc.AddWorktree(ctx, "", ""); err == nil {
		t.Fatal("AddWorktree empty path: want error, got nil")
	}
	if err := svc.AddWorktree(ctx, "-bad", ""); err == nil {
		t.Fatal("AddWorktree dash path: want error, got nil")
	}
	if err := svc.AddWorktree(ctx, wtPath, "-bad"); err == nil {
		t.Fatal("AddWorktree dash branch: want error, got nil")
	}
	if err := svc.RemoveWorktree(ctx, "", false); err == nil {
		t.Fatal("RemoveWorktree empty path: want error, got nil")
	}

	if err := svc.AddWorktree(ctx, wtPath, "wtbranch"); err != nil {
		t.Fatalf("AddWorktree: %v", err)
	}
	list, err := svc.Worktrees(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("Worktrees after add = %+v, want 2 rows", list)
	}
	if !list[0].Main || list[1].Main {
		t.Errorf("Main flags = %v/%v, want true/false: %+v", list[0].Main, list[1].Main, list)
	}
	if list[0].Branch != "main" {
		t.Errorf("main branch = %q, want %q", list[0].Branch, "main")
	}
	if list[1].Branch != "wtbranch" {
		t.Errorf("linked branch = %q, want %q", list[1].Branch, "wtbranch")
	}
	if !strings.Contains(list[1].Path, "wt with space") {
		t.Errorf("linked path = %q, want containing %q", list[1].Path, "wt with space")
	}
	if list[1].Head == "" {
		t.Errorf("linked Head empty: %+v", list[1])
	}

	if err := svc.RemoveWorktree(ctx, wtPath, false); err != nil {
		t.Fatalf("RemoveWorktree: %v", err)
	}
	list, err = svc.Worktrees(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || !list[0].Main {
		t.Fatalf("Worktrees after remove = %+v, want 1 main row", list)
	}
	if err := svc.RemoveWorktree(ctx, wtPath, false); err == nil {
		t.Fatal("RemoveWorktree repeat: want error, got nil")
	}
}
