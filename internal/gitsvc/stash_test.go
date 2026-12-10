package gitsvc

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// Batch20 W1 (T-0019 余项): stash push/apply/pop/drop against a real
// repository, plus the pure list parser and ref validator.

func TestStashPushApplyPopDrop(t *testing.T) {
	svc, dir := newOpsRepo(t)
	gitRun(t, dir, "config", "gc.auto", "0") // no gc noise mid-test
	ctx := context.Background()
	mainGo := filepath.Join(dir, "main.go")
	const orig = "package main\n"
	const dirty = "package main\n\nvar changed = 1\n"
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(mainGo, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	read := func() string {
		t.Helper()
		b, err := os.ReadFile(mainGo)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	list := func() []StashEntry {
		t.Helper()
		es, err := svc.StashList(ctx)
		if err != nil {
			t.Fatalf("StashList: %v", err)
		}
		if es == nil {
			t.Fatal("StashList returned nil slice")
		}
		return es
	}

	// Push: dirty worktree becomes clean, one entry appears.
	write(dirty)
	if err := svc.StashPush(ctx); err != nil {
		t.Fatalf("StashPush: %v", err)
	}
	if got := read(); got != orig {
		t.Fatalf("main.go after push = %q, want committed %q", got, orig)
	}
	es := list()
	if len(es) != 1 || es[0].Ref != "stash@{0}" || es[0].Index != 0 || es[0].Message == "" {
		t.Fatalf("StashList after push = %+v, want one stash@{0} entry", es)
	}

	// Apply: changes return, entry stays.
	if err := svc.StashApply(ctx, es[0].Ref); err != nil {
		t.Fatalf("StashApply: %v", err)
	}
	if got := read(); got != dirty {
		t.Fatalf("main.go after apply = %q, want dirty %q", got, dirty)
	}
	if es := list(); len(es) != 1 {
		t.Fatalf("StashList after apply = %+v, want still 1 entry", es)
	}

	// Discard the applied changes, then pop the original entry:
	// changes return and the entry is gone. (Pushing again here
	// would create a second entry and pop would only drop the
	// newest, leaving the first behind — real git semantics,
	// CLI-verified; the apply→push→pop expectation was wrong and
	// flaky under apply's stat-cache refresh making the second
	// push sometimes a no-op.)
	if err := svc.Discard(ctx, "main.go"); err != nil {
		t.Fatalf("Discard: %v", err)
	}
	if got := read(); got != orig {
		t.Fatalf("main.go after discard = %q, want committed %q", got, orig)
	}
	if err := svc.StashPop(ctx, es[0].Ref); err != nil {
		t.Fatalf("StashPop: %v", err)
	}
	if got := read(); got != dirty {
		t.Fatalf("main.go after pop = %q, want dirty %q", got, dirty)
	}
	if es := list(); len(es) != 0 {
		t.Fatalf("StashList after pop = %+v, want empty", es)
	}

	// Push once more, then drop: clean tree, empty list.
	if err := svc.StashPush(ctx); err != nil {
		t.Fatalf("StashPush #3: %v", err)
	}
	if err := svc.StashDrop(ctx, "stash@{0}"); err != nil {
		t.Fatalf("StashDrop: %v", err)
	}
	if got := read(); got != orig {
		t.Fatalf("main.go after drop = %q, want committed %q", got, orig)
	}
	if es := list(); len(es) != 0 {
		t.Fatalf("StashList after drop = %+v, want empty", es)
	}
}

// Invalid refs are refused before any command runs: the worktree and
// the stash list must be exactly as they were.
func TestStashInvalidRefRefused(t *testing.T) {
	svc, dir := newOpsRepo(t)
	ctx := context.Background()
	mainGo := filepath.Join(dir, "main.go")
	if err := os.WriteFile(mainGo, []byte("package main\n\nvar changed = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := svc.StashPush(ctx); err != nil {
		t.Fatalf("StashPush: %v", err)
	}
	for _, bad := range []string{"", "stash@{0} --index", "HEAD", "stash@{x}", "stash@{0}; rm -rf .", "--keep-index"} {
		if err := svc.StashApply(ctx, bad); err == nil {
			t.Errorf("StashApply(%q) = nil, want error", bad)
		}
		if err := svc.StashPop(ctx, bad); err == nil {
			t.Errorf("StashPop(%q) = nil, want error", bad)
		}
		if err := svc.StashDrop(ctx, bad); err == nil {
			t.Errorf("StashDrop(%q) = nil, want error", bad)
		}
	}
	es, err := svc.StashList(ctx)
	if err != nil || len(es) != 1 {
		t.Fatalf("StashList after refused ops = %+v, %v; want the one entry intact", es, err)
	}
}

func TestParseStashList(t *testing.T) {
	out := []byte("stash@{0}: WIP on main: abc1234 init\n" +
		"stash@{1}: On feature: custom message here\n" +
		"garbage line without any prefix\n" +
		"stash@{x}: bad number\n" +
		"stash@{2} missing the colon separator\n")
	got := parseStashList(out)
	if len(got) != 2 {
		t.Fatalf("parseStashList = %+v, want 2 entries (bad lines skipped)", got)
	}
	if got[0] != (StashEntry{Ref: "stash@{0}", Index: 0, Message: "WIP on main: abc1234 init"}) {
		t.Fatalf("entry 0 = %+v", got[0])
	}
	if got[1] != (StashEntry{Ref: "stash@{1}", Index: 1, Message: "On feature: custom message here"}) {
		t.Fatalf("entry 1 = %+v", got[1])
	}
	if empty := parseStashList(nil); empty == nil || len(empty) != 0 {
		t.Fatalf("parseStashList(nil) = %#v, want empty non-nil slice", empty)
	}
}

func TestValidStashRef(t *testing.T) {
	ok := map[string]int{
		"stash@{0}":  0,
		"stash@{1}":  1,
		"stash@{42}": 42,
	}
	for ref, want := range ok {
		if n, good := validStashRef(ref); !good || n != want {
			t.Errorf("validStashRef(%q) = (%d,%v), want (%d,true)", ref, n, good, want)
		}
	}
	for _, ref := range []string{
		"", "stash@{0} ", " stash@{0}", "stash@{0}--index", "stash@{0}x",
		"stash@{}", "stash@{-1}", "stash@{x}", "stash@{0", "stash@0}",
		"STASH@{0}", "refs/stash@{0}", "stash@{0};drop", "stash@{99999999999999999999}",
	} {
		if _, good := validStashRef(ref); good {
			t.Errorf("validStashRef(%q) = true, want false", ref)
		}
	}
}
