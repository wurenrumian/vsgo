package gitsvc

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vsgo/internal/procutil"
	"vsgo/internal/transport"
)

// gitRunAs runs git in dir committing as author at date (fixed
// author/committer identity and timestamps), failing the test on error.
func gitRunAs(t *testing.T, dir, author, date string, args ...string) {
	t.Helper()
	full := append([]string{"-C", dir, "-c", "user.name=" + author, "-c", "user.email=" + strings.ToLower(author) + "@example.com"}, args...)
	cmd := procutil.NoWindow(exec.Command("git", full...))
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_AUTHOR_NAME="+author, "GIT_AUTHOR_EMAIL="+strings.ToLower(author)+"@example.com",
		"GIT_COMMITTER_NAME="+author, "GIT_COMMITTER_EMAIL="+strings.ToLower(author)+"@example.com",
		"GIT_AUTHOR_DATE="+date, "GIT_COMMITTER_DATE="+date)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// Two commits by different authors: Alice creates the file, Bob
// rewrites lines 2-3 and adds line 4 (three consecutive Bob lines —
// porcelain repeats only a bare entry header for lines 2-3 of the
// group). Blame must attribute every final line correctly.
func TestBlameTwoAuthors(t *testing.T) {
	dir := t.TempDir()
	gitRunAs(t, dir, "Alice", "2024-01-02T03:04:05Z", "init", "-q", "-b", "main")
	gitRunAs(t, dir, "Alice", "2024-01-02T03:04:05Z", "config", "core.autocrlf", "false")
	if err := os.WriteFile(filepath.Join(dir, "f.txt"), []byte("one\ntwo\nthree\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRunAs(t, dir, "Alice", "2024-01-02T03:04:05Z", "add", ".")
	gitRunAs(t, dir, "Alice", "2024-01-02T03:04:05Z", "commit", "-qm", "first subject")
	if err := os.WriteFile(filepath.Join(dir, "f.txt"), []byte("one\nTWO\nTHREE\nfour\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRunAs(t, dir, "Bob", "2024-02-03T04:05:06Z", "commit", "-aqm", "second subject")

	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	svc := New(lt)
	lines, err := svc.Blame(context.Background(), "f.txt")
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 4 {
		t.Fatalf("blame lines = %d, want 4: %+v", len(lines), lines)
	}
	want := []struct {
		author, summary string
		when            time.Time
	}{
		{"Alice", "first subject", time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)},
		{"Bob", "second subject", time.Date(2024, 2, 3, 4, 5, 6, 0, time.UTC)},
		{"Bob", "second subject", time.Date(2024, 2, 3, 4, 5, 6, 0, time.UTC)},
		{"Bob", "second subject", time.Date(2024, 2, 3, 4, 5, 6, 0, time.UTC)},
	}
	for i, w := range want {
		bl := lines[i]
		if bl.Line != i+1 {
			t.Errorf("line %d: Line = %d", i, bl.Line)
		}
		if bl.Author != w.author || bl.Summary != w.summary || !bl.Time.Equal(w.when) {
			t.Errorf("line %d: got %+v, want author=%s summary=%q time=%v", i+1, bl, w.author, w.summary, w.when)
		}
		if len(bl.Commit) != 7 {
			t.Errorf("line %d: Commit = %q, want a 7-char short hash", i+1, bl.Commit)
		}
	}
	if lines[0].Commit == lines[1].Commit {
		t.Error("Alice and Bob lines share a commit hash")
	}
}

// An untracked file has no committed version: git's error surfaces.
func TestBlameUntrackedErrors(t *testing.T) {
	svc, dir := newOpsRepo(t)
	if err := os.WriteFile(filepath.Join(dir, "new.txt"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Blame(context.Background(), "new.txt"); err == nil {
		t.Fatal("blame of an untracked file should fail")
	} else if !strings.Contains(err.Error(), "new.txt") {
		t.Fatalf("error should name the path, got: %v", err)
	}
}

// Pure parser: a count>1 group shares one entry header (the classic
// porcelain group form), boundary/previous lines are ignored, and a
// later bare header reuses the cached commit info.
func TestParseBlameGroupForm(t *testing.T) {
	const shaA = "1111111111111111111111111111111111111111"
	const shaB = "2222222222222222222222222222222222222222"
	out := shaA + " 1 1 2\n" +
		"author Alice\n" +
		"author-time 1704164645\n" +
		"summary first subject\n" +
		"boundary\n" +
		"filename f.txt\n" +
		"\tone\n" +
		"\ttwo\n" +
		shaB + " 5 3 1\n" +
		"author Bob\n" +
		"author-time 1706933106\n" +
		"summary second subject\n" +
		"previous " + shaA + " f.txt\n" +
		"filename f.txt\n" +
		"\tthree\n" +
		shaA + " 2 4 1\n" +
		"\tfour\n"
	lines := parseBlame([]byte(out))
	if len(lines) != 4 {
		t.Fatalf("lines = %+v, want 4", lines)
	}
	wantAuthors := []string{"Alice", "Alice", "Bob", "Alice"}
	for i, bl := range lines {
		if bl.Line != i+1 || bl.Author != wantAuthors[i] {
			t.Errorf("lines[%d] = %+v, want Line=%d Author=%s", i, bl, i+1, wantAuthors[i])
		}
	}
	if lines[0].Summary != "first subject" || lines[2].Summary != "second subject" {
		t.Errorf("summaries = %q / %q", lines[0].Summary, lines[2].Summary)
	}
	if want := time.Unix(1704164645, 0).UTC(); !lines[0].Time.Equal(want) {
		t.Errorf("time = %v, want %v", lines[0].Time, want)
	}
	if lines[0].Commit != "1111111" || lines[2].Commit != "2222222" {
		t.Errorf("short hashes = %q / %q", lines[0].Commit, lines[2].Commit)
	}
}

// Blame reads the committed (HEAD) version: uncommitted on-disk
// edits (changed lines, extra lines) must not change the result.
func TestBlameIgnoresUncommittedWorktreeEdits(t *testing.T) {
	dir := t.TempDir()
	gitRunAs(t, dir, "Alice", "2024-01-02T03:04:05Z", "init", "-q", "-b", "main")
	gitRunAs(t, dir, "Alice", "2024-01-02T03:04:05Z", "config", "core.autocrlf", "false")
	if err := os.WriteFile(filepath.Join(dir, "f.txt"), []byte("one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRunAs(t, dir, "Alice", "2024-01-02T03:04:05Z", "add", ".")
	gitRunAs(t, dir, "Alice", "2024-01-02T03:04:05Z", "commit", "-qm", "committed subject")
	// Uncommitted edits: rewrite line 2 and append a line on disk.
	if err := os.WriteFile(filepath.Join(dir, "f.txt"), []byte("one\nTWO\nthree\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	svc := New(lt)
	lines, err := svc.Blame(context.Background(), "f.txt")
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 2 {
		t.Fatalf("blame lines = %d, want 2 (HEAD version, not 3-line worktree): %+v", len(lines), lines)
	}
	for _, l := range lines {
		if l.Author != "Alice" || l.Summary != "committed subject" {
			t.Errorf("blame line = %+v, want Alice/committed subject (uncommitted edit leaked)", l)
		}
		if strings.HasPrefix(l.Commit, "0000000") {
			t.Errorf("blame line commit = %q (zero sha = worktree blame)", l.Commit)
		}
	}
}
