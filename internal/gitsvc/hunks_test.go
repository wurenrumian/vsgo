package gitsvc

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"vsgo/internal/transport"
)

func writeRepoFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func newSvcForDir(t *testing.T, dir string) *Service {
	t.Helper()
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	return New(lt)
}

// twoCommitsRepo: root commit adds a.txt + del.txt + bin.dat; second
// commit modifies a.txt, deletes del.txt, adds new.txt, edits bin.dat.
func twoCommitsRepo(t *testing.T) (*Service, string, string, string) {
	t.Helper()
	dir := t.TempDir()
	gitRun(t, dir, "init", "-q", "-b", "main")
	gitRun(t, dir, "config", "user.email", "t@example.com")
	gitRun(t, dir, "config", "user.name", "Test")
	gitRun(t, dir, "config", "core.autocrlf", "false")
	writeRepoFile(t, dir, "a.txt", "one\ntwo\nthree\n")
	writeRepoFile(t, dir, "del.txt", "gone soon\n")
	if err := os.WriteFile(filepath.Join(dir, "bin.dat"), []byte{0, 1, 2}, 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(t, dir, "add", ".")
	gitRun(t, dir, "commit", "-qm", "init")
	root := gitRun(t, dir, "rev-parse", "HEAD")

	writeRepoFile(t, dir, "a.txt", "one\nTWO\nthree\n")
	writeRepoFile(t, dir, "new.txt", "brand new\n")
	if err := os.Remove(filepath.Join(dir, "del.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bin.dat"), []byte{0, 9, 9}, 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(t, dir, "add", "-A")
	gitRun(t, dir, "commit", "-qm", "second")
	head := gitRun(t, dir, "rev-parse", "HEAD")
	return newSvcForDir(t, dir), dir, root, head
}

func TestCommitFilesAndTextPair(t *testing.T) {
	svc, _, root, head := twoCommitsRepo(t)
	ctx := context.Background()

	files, err := svc.CommitFiles(ctx, head)
	if err != nil {
		t.Fatal(err)
	}
	byPath := map[string]byte{}
	for _, f := range files {
		byPath[f.Path] = f.Status
	}
	if byPath["a.txt"] != 'M' || byPath["new.txt"] != 'A' || byPath["del.txt"] != 'D' {
		t.Fatalf("second commit files = %+v", files)
	}
	rootFiles, err := svc.CommitFiles(ctx, root)
	if err != nil || len(rootFiles) != 3 {
		t.Fatalf("root files = %+v err=%v, want 3", rootFiles, err)
	}

	before, after, err := svc.CommitTextPair(ctx, head, "a.txt")
	if err != nil || before != "one\ntwo\nthree\n" || after != "one\nTWO\nthree\n" {
		t.Fatalf("modified pair = %q/%q err=%v", before, after, err)
	}
	before, after, err = svc.CommitTextPair(ctx, head, "new.txt")
	if err != nil || before != "" || after != "brand new\n" {
		t.Fatalf("added pair = %q/%q err=%v", before, after, err)
	}
	before, after, err = svc.CommitTextPair(ctx, head, "del.txt")
	if err != nil || before != "gone soon\n" || after != "" {
		t.Fatalf("deleted pair = %q/%q err=%v", before, after, err)
	}
	before, after, err = svc.CommitTextPair(ctx, root, "a.txt")
	if err != nil || before != "" || after != "one\ntwo\nthree\n" {
		t.Fatalf("root pair = %q/%q err=%v", before, after, err)
	}
	if _, _, err := svc.CommitTextPair(ctx, head, "bin.dat"); !errors.Is(err, ErrBinaryFile) {
		t.Fatalf("binary pair err = %v, want ErrBinaryFile", err)
	}
}

func TestHunkParseStageRevert(t *testing.T) {
	svc, dir, _, _ := twoCommitsRepo(t)
	ctx := context.Background()

	var content strings.Builder
	for i := 1; i <= 20; i++ {
		content.WriteString("L" + strconv.Itoa(i) + "\n")
	}
	writeRepoFile(t, dir, "a.txt", content.String())
	gitRun(t, dir, "add", "a.txt")
	gitRun(t, dir, "commit", "-qm", "lines")

	changed := strings.Replace(content.String(), "L2\n", "CHANGED2\n", 1)
	changed = strings.Replace(changed, "L18\n", "CHANGED18\n", 1)
	writeRepoFile(t, dir, "a.txt", changed)

	hunks, err := svc.FileHunks(ctx, "a.txt")
	if err != nil {
		t.Fatal(err)
	}
	if len(hunks) != 2 {
		t.Fatalf("hunks = %d (%+v)", len(hunks), hunks)
	}
	if !strings.HasPrefix(hunks[0].Patch, "diff --git") || hunks[0].OldStart != 1 || hunks[0].NewStart != 1 {
		t.Fatalf("hunk0 = %+v patch=%q", hunks[0], hunks[0].Patch)
	}
	if hunks[1].NewStart < 15 {
		t.Fatalf("hunk1 NewStart = %d", hunks[1].NewStart)
	}

	if err := svc.StageHunk(ctx, "a.txt", hunks[0]); err != nil {
		t.Fatalf("StageHunk: %v", err)
	}
	st := svc.Refresh(ctx)
	fs := st.Files["a.txt"]
	if fs.Staged != 'M' || fs.Worktree != 'M' {
		t.Fatalf("after StageHunk status = %+v, want staged+worktree M", fs)
	}
	remain, err := svc.FileHunks(ctx, "a.txt")
	if err != nil || len(remain) != 1 {
		t.Fatalf("remaining hunks = %d err=%v", len(remain), err)
	}
	for _, pat := range []string{".git/vsgo-hunk-*.patch", "vsgo-hunk-*.patch"} {
		matches, _ := filepath.Glob(filepath.Join(dir, filepath.FromSlash(pat)))
		if len(matches) != 0 {
			t.Fatalf("leftover patch files %s: %v", pat, matches)
		}
	}

	if err := svc.RevertHunk(ctx, "a.txt", remain[0]); err != nil {
		t.Fatalf("RevertHunk: %v", err)
	}
	disk, _ := os.ReadFile(filepath.Join(dir, "a.txt"))
	if !strings.Contains(string(disk), "CHANGED2\n") || strings.Contains(string(disk), "CHANGED18") || !strings.Contains(string(disk), "L18\n") {
		t.Fatalf("after revert disk:\n%s", disk)
	}
	after, _ := svc.FileHunks(ctx, "a.txt")
	if len(after) != 0 {
		t.Fatalf("hunks after revert = %d", len(after))
	}
}

func TestStatusConflictCounts(t *testing.T) {
	dir := t.TempDir()
	gitRun(t, dir, "init", "-q", "-b", "main")
	gitRun(t, dir, "config", "user.email", "t@example.com")
	gitRun(t, dir, "config", "user.name", "Test")
	gitRun(t, dir, "config", "core.autocrlf", "false")
	writeRepoFile(t, dir, "f.txt", "base\n")
	gitRun(t, dir, "add", ".")
	gitRun(t, dir, "commit", "-qm", "base")
	gitRun(t, dir, "checkout", "-qb", "side")
	writeRepoFile(t, dir, "f.txt", "side\n")
	gitRun(t, dir, "commit", "-qam", "side")
	gitRun(t, dir, "checkout", "-q", "main")
	writeRepoFile(t, dir, "f.txt", "main\n")
	gitRun(t, dir, "commit", "-qam", "main")
	if err := gitTry(dir, "merge", "side"); err == nil {
		t.Fatal("merge unexpectedly succeeded")
	}

	svc := newSvcForDir(t, dir)
	st := svc.Refresh(context.Background())
	fs, ok := st.Files["f.txt"]
	if !ok {
		t.Fatalf("f.txt missing from status %+v", st.Files)
	}
	if !fs.Conflict {
		t.Fatalf("f.txt not conflict: %+v", fs)
	}
	if string([]byte{fs.Staged, fs.Worktree}) != "UU" {
		t.Fatalf("conflict code = %q%q, want UU", fs.Staged, fs.Worktree)
	}
	conflicts := 0
	for _, f := range st.Files {
		if f.Conflict {
			conflicts++
		}
	}
	if conflicts != 1 {
		t.Fatalf("conflicts = %d, want 1 (%+v)", conflicts, st.Files)
	}
}

// Trailing function context after the closing @@ may contain -/+
// tokens; they must not overwrite the parsed ranges.
func TestParseHunkHeaderTrailingContext(t *testing.T) {
	var h Hunk
	parseHunkHeader("@@ -10,5 +10,6 @@ // -foo +bar", &h)
	if h.OldStart != 10 || h.OldLines != 5 || h.NewStart != 10 || h.NewLines != 6 {
		t.Fatalf("header = %+v, want Old 10,5 New 10,6", h)
	}
	// No trailing context and omitted counts still parse.
	parseHunkHeader("@@ -3 +7 @@ func", &h)
	if h.OldStart != 3 || h.OldLines != 1 || h.NewStart != 7 || h.NewLines != 1 {
		t.Fatalf("header = %+v, want Old 3,1 New 7,1", h)
	}
}
