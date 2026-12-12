package gitsvc

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// mergeConflict builds a repo where main (ours) and branch "theirs"
// diverge from a common base, then merges theirs into main expecting
// a conflict. base/ours/theirs run in the repo dir; commits happen
// between them.
func mergeConflict(t *testing.T, base, ours, theirs func(dir string)) (*Service, string) {
	svc, dir := newOpsRepo(t)
	commitAll := func(msg string) {
		t.Helper()
		gitRun(t, dir, "add", "-A")
		gitRun(t, dir, "commit", "--allow-empty", "-qm", msg)
	}
	base(dir)
	commitAll("base")
	gitRun(t, dir, "checkout", "-qb", "theirs")
	theirs(dir)
	commitAll("theirs")
	gitRun(t, dir, "checkout", "-q", "main")
	ours(dir)
	commitAll("ours")
	if err := gitTry(dir, "merge", "--no-edit", "theirs"); err == nil {
		t.Fatal("merge unexpectedly clean, want conflict")
	}
	return svc, dir
}

func TestConflictStagesThreeWay(t *testing.T) {
	svc, _ := mergeConflict(t,
		func(dir string) {
			if err := os.WriteFile(filepath.Join(dir, "conflict.txt"), []byte("base-line\n"), 0o644); err != nil {
				t.Error(err)
			}
		},
		func(dir string) {
			if err := os.WriteFile(filepath.Join(dir, "conflict.txt"), []byte("ours-line\n"), 0o644); err != nil {
				t.Error(err)
			}
		},
		func(dir string) {
			if err := os.WriteFile(filepath.Join(dir, "conflict.txt"), []byte("theirs-line\n"), 0o644); err != nil {
				t.Error(err)
			}
		})
	st, err := svc.ConflictStages(context.Background(), "conflict.txt")
	if err != nil {
		t.Fatal(err)
	}
	if !st.HasBase || !st.HasOurs || !st.HasTheirs {
		t.Fatalf("Has = %v/%v/%v, want all true", st.HasBase, st.HasOurs, st.HasTheirs)
	}
	if got := string(st.Base); got != "base-line\n" {
		t.Fatalf("Base = %q", got)
	}
	if got := string(st.Ours); got != "ours-line\n" {
		t.Fatalf("Ours = %q", got)
	}
	if got := string(st.Theirs); got != "theirs-line\n" {
		t.Fatalf("Theirs = %q", got)
	}
}

func TestConflictStagesAddAddMissingBase(t *testing.T) {
	svc, _ := mergeConflict(t,
		func(dir string) {},
		func(dir string) {
			if err := os.WriteFile(filepath.Join(dir, "added.txt"), []byte("ours-added\n"), 0o644); err != nil {
				t.Error(err)
			}
		},
		func(dir string) {
			if err := os.WriteFile(filepath.Join(dir, "added.txt"), []byte("theirs-added\n"), 0o644); err != nil {
				t.Error(err)
			}
		})
	st, err := svc.ConflictStages(context.Background(), "added.txt")
	if err != nil {
		t.Fatal(err)
	}
	if st.HasBase || st.Base != nil {
		t.Fatalf("Base = %q has=%v, want missing", st.Base, st.HasBase)
	}
	if !st.HasOurs || string(st.Ours) != "ours-added\n" {
		t.Fatalf("Ours = %q has=%v", st.Ours, st.HasOurs)
	}
	if !st.HasTheirs || string(st.Theirs) != "theirs-added\n" {
		t.Fatalf("Theirs = %q has=%v", st.Theirs, st.HasTheirs)
	}
}

func TestConflictStagesDeleteModifyMissingStage(t *testing.T) {
	svc, _ := mergeConflict(t,
		func(dir string) {
			if err := os.WriteFile(filepath.Join(dir, "gone.txt"), []byte("base-line\n"), 0o644); err != nil {
				t.Error(err)
			}
		},
		func(dir string) { // ours deletes
			if err := os.Remove(filepath.Join(dir, "gone.txt")); err != nil {
				t.Error(err)
			}
		},
		func(dir string) { // theirs modifies
			if err := os.WriteFile(filepath.Join(dir, "gone.txt"), []byte("theirs-line\n"), 0o644); err != nil {
				t.Error(err)
			}
		})
	st, err := svc.ConflictStages(context.Background(), "gone.txt")
	if err != nil {
		t.Fatal(err)
	}
	if !st.HasBase || string(st.Base) != "base-line\n" {
		t.Fatalf("Base = %q has=%v", st.Base, st.HasBase)
	}
	if st.HasOurs {
		t.Fatalf("Ours has=true (%q), want missing (deleted side)", st.Ours)
	}
	if !st.HasTheirs || string(st.Theirs) != "theirs-line\n" {
		t.Fatalf("Theirs = %q has=%v", st.Theirs, st.HasTheirs)
	}
}

func TestConflictStagesNoConflictAnyFalse(t *testing.T) {
	svc, _ := newOpsRepo(t)
	st, err := svc.ConflictStages(context.Background(), "main.go")
	if err != nil {
		t.Fatal(err)
	}
	if st.Any() {
		t.Fatalf("clean path stages = %+v, want none", st)
	}
}

func TestConflictStagesRejectsBadRel(t *testing.T) {
	svc, _ := newOpsRepo(t)
	for _, rel := range []string{"", "-x", "--upload-pack=touch", "../evil", "a/../b", "/abs/path", "a\x00b", "./main.go"} {
		if _, err := svc.ConflictStages(context.Background(), rel); err == nil {
			t.Errorf("rel %q: want error, got nil", rel)
		}
	}
}

func TestConflictStagesBinaryStage(t *testing.T) {
	svc, _ := mergeConflict(t,
		func(dir string) {
			if err := os.WriteFile(filepath.Join(dir, "bin.dat"), []byte{'b', 0, '\n'}, 0o644); err != nil {
				t.Error(err)
			}
		},
		func(dir string) {
			if err := os.WriteFile(filepath.Join(dir, "bin.dat"), []byte{'o', 0, '\n'}, 0o644); err != nil {
				t.Error(err)
			}
		},
		func(dir string) {
			if err := os.WriteFile(filepath.Join(dir, "bin.dat"), []byte{'t', 0, '\n'}, 0o644); err != nil {
				t.Error(err)
			}
		})
	_, err := svc.ConflictStages(context.Background(), "bin.dat")
	if !errors.Is(err, ErrBinaryFile) {
		t.Fatalf("err = %v, want ErrBinaryFile", err)
	}
}

func TestConflictStagesTooLarge(t *testing.T) {
	old := maxConflictStageSize
	maxConflictStageSize = 4
	t.Cleanup(func() { maxConflictStageSize = old })
	svc, _ := mergeConflict(t,
		func(dir string) {
			if err := os.WriteFile(filepath.Join(dir, "big.txt"), []byte("base-line-long\n"), 0o644); err != nil {
				t.Error(err)
			}
		},
		func(dir string) {
			if err := os.WriteFile(filepath.Join(dir, "big.txt"), []byte("ours-line-long\n"), 0o644); err != nil {
				t.Error(err)
			}
		},
		func(dir string) {
			if err := os.WriteFile(filepath.Join(dir, "big.txt"), []byte("theirs-line-long\n"), 0o644); err != nil {
				t.Error(err)
			}
		})
	_, err := svc.ConflictStages(context.Background(), "big.txt")
	if !errors.Is(err, ErrConflictTooLarge) {
		t.Fatalf("err = %v, want ErrConflictTooLarge", err)
	}
	if !strings.Contains(err.Error(), "big.txt") {
		t.Fatalf("err %q should name the path", err)
	}
}
