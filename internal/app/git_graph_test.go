package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/gitsvc"
	"vsgo/internal/transport"
)

func TestGitGraphRowsLinear(t *testing.T) {
	rows := gitGraphRows([]gitsvc.LogCommit{
		{Hash: "c", Parents: []string{"b"}},
		{Hash: "b", Parents: []string{"a"}},
		{Hash: "a"},
	})
	if len(rows) != 3 {
		t.Fatalf("rows = %d, want 3", len(rows))
	}
	for i, r := range rows {
		if r.Lane != 0 || r.Lanes != 1 {
			t.Fatalf("row %d = lane %d lanes %d, want 0/1", i, r.Lane, r.Lanes)
		}
	}
	for i := 0; i < 2; i++ {
		if len(rows[i].Parents) != 1 || rows[i].Parents[0] != 0 {
			t.Fatalf("row %d parents = %v, want [0]", i, rows[i].Parents)
		}
	}
	if len(rows[2].Parents) != 0 {
		t.Fatalf("root parents = %v, want none", rows[2].Parents)
	}
	if rows[0].Before[0] {
		t.Error("HEAD should not expect a line from above")
	}
	if !rows[1].Before[0] || !rows[1].After[0] {
		t.Errorf("middle row occupancy = before %v after %v, want both", rows[1].Before, rows[1].After)
	}
}

func TestGitGraphRowsMergeAndJoin(t *testing.T) {
	rows := gitGraphRows([]gitsvc.LogCommit{
		{Hash: "m", Parents: []string{"a", "b"}},
		{Hash: "a", Parents: []string{"base"}},
		{Hash: "b", Parents: []string{"base"}},
		{Hash: "base"},
	})
	if len(rows) != 4 {
		t.Fatalf("rows = %d, want 4", len(rows))
	}
	if rows[0].Lane != 0 || len(rows[0].Parents) != 2 || rows[0].Parents[0] != 0 || rows[0].Parents[1] != 1 {
		t.Fatalf("merge row = lane %d parents %v, want lane 0 parents [0 1]", rows[0].Lane, rows[0].Parents)
	}
	if rows[1].Lane != 0 {
		t.Fatalf("first parent lane = %d, want 0", rows[1].Lane)
	}
	if rows[2].Lane != 1 || len(rows[2].Parents) != 1 || rows[2].Parents[0] != 0 {
		t.Fatalf("side branch row = lane %d parents %v, want lane 1 parent 0", rows[2].Lane, rows[2].Parents)
	}
	if rows[3].Lane != 0 {
		t.Fatalf("base lane = %d, want 0", rows[3].Lane)
	}
}

func TestSameLogCommitsParents(t *testing.T) {
	a := []gitsvc.LogCommit{{Hash: "a", Parents: []string{"b"}}}
	b := []gitsvc.LogCommit{{Hash: "a", Parents: []string{"b"}}}
	if !sameLogCommits(a, b) {
		t.Fatal("identical logs compare unequal")
	}
	b[0].Parents[0] = "c"
	if sameLogCommits(a, b) {
		t.Fatal("parent change was not seen")
	}
}

// A parent outside the fetched window keeps its lane open (history
// continues below the list) and a root with no parent closes its own.
func TestGitGraphRowsTruncatedParent(t *testing.T) {
	rows := gitGraphRows([]gitsvc.LogCommit{
		{Hash: "tip", Parents: []string{"outside"}},
	})
	if len(rows) != 1 || rows[0].Lane != 0 || rows[0].Parents[0] != 0 {
		t.Fatalf("rows = %+v", rows)
	}
	if rows[0].Before[0] {
		t.Error("tip should not expect a line from above")
	}
	if !rows[0].After[0] {
		t.Error("truncated parent should keep the lane open below the tip")
	}
}

func TestGitGraphSegmentsHeadAndMerge(t *testing.T) {
	rows := gitGraphRows([]gitsvc.LogCommit{
		{
			Hash: "m", Parents: []string{"a", "b"},
			Refs: []gitsvc.GitRef{{Kind: gitsvc.RefHead, Name: "main"}},
		},
		{Hash: "a", Parents: []string{"base"}},
		{Hash: "b", Parents: []string{"base"}, Refs: []gitsvc.GitRef{{Kind: gitsvc.RefBranch, Name: "feat"}}},
		{Hash: "base"},
	})
	if !rows[0].IsHead || !rows[0].IsMerge {
		t.Fatalf("merge head flags = head:%v merge:%v, want both true", rows[0].IsHead, rows[0].IsMerge)
	}
	if len(rows[0].Down) != 2 {
		t.Fatalf("merge down segments = %+v, want 2", rows[0].Down)
	}
	if rows[1].Line != rows[0].Line || rows[1].Color != rows[0].Color {
		t.Fatalf("first parent must inherit lineage/color: row0=(%d,%d) row1=(%d,%d)",
			rows[0].Line, rows[0].Color, rows[1].Line, rows[1].Color)
	}
	if rows[2].Line == rows[0].Line {
		t.Fatalf("side branch must get its own lineage ID, both = %d", rows[2].Line)
	}
	// Side branch merges back into lane 0 on its lower half-row; base receives lane 0 from above.
	mergedToMain := false
	for _, seg := range rows[2].Down {
		if seg.From == 1 && seg.To == 0 {
			mergedToMain = true
		}
	}
	if !mergedToMain {
		t.Fatalf("side branch should curve back into lane 0 in Down, got %+v", rows[2].Down)
	}
	if len(rows[3].Up) != 1 || rows[3].Up[0].From != 0 || rows[3].Up[0].To != 0 {
		t.Fatalf("base commit up segments = %+v, want [{From:0 To:0}]", rows[3].Up)
	}
}

func TestFilterGraphCommits(t *testing.T) {
	commits := []gitsvc.LogCommit{
		{Hash: "aaa1111", Short: "aaa1111", Author: "Alice", Subject: "add feature", Refs: []gitsvc.GitRef{{Kind: gitsvc.RefHead, Name: "main"}}},
		{Hash: "bbb2222", Short: "bbb2222", Author: "Bob", Subject: "fix bug", Refs: []gitsvc.GitRef{{Kind: gitsvc.RefTag, Name: "v2.0"}}},
	}
	if got := filterGraphCommits(commits, ""); len(got) != 2 {
		t.Fatalf("empty filter = %d, want 2", len(got))
	}
	if got := filterGraphCommits(commits, "v2.0"); len(got) != 1 || got[0].Hash != "bbb2222" {
		t.Fatalf("tag filter = %+v, want bbb2222", got)
	}
	if got := filterGraphCommits(commits, "alice"); len(got) != 1 || got[0].Hash != "aaa1111" {
		t.Fatalf("author filter = %+v, want aaa1111", got)
	}
}

func TestGitGraphTabOpenFilterSelectInspector(t *testing.T) {
	dir := tempDirRetry(t)
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Tester",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Tester",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", ".")
	run("commit", "-qm", "initial commit")
	if err := os.WriteFile(filepath.Join(dir, "b.txt"), []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", ".")
	run("commit", "-qm", "add second file")

	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1280, 800)
	t.Cleanup(func() { tt.Close() })
	tt.Advance(200 * time.Millisecond)

	if !a.runCommandByID("git.openGraph") {
		t.Fatal("git.openGraph command missing")
	}
	if !pollUntil(tt, func() bool { return len(a.gitState.graphCommits.Peek()) >= 2 }) {
		t.Fatalf("git graph did not load commits; count=%d", len(a.gitState.graphCommits.Peek()))
	}
	settleMotion(t, tt)
	if !tt.HasText("add second file") || !tt.HasText("initial commit") {
		t.Fatalf("git graph missing commit subjects; texts=%q", tt.Texts())
	}

	// Select top commit -> Commit Details inspector slides in and loads changed files.
	topHash := a.gitState.graphCommits.Peek()[0].Hash
	a.postRun(func() { a.selectGitGraphCommit(topHash) })
	if !pollUntil(tt, func() bool { return len(a.gitState.graphDetailFiles.Peek()) > 0 }) {
		t.Fatal("commit details files did not load")
	}
	settleMotion(t, tt)
	if !tt.HasText("Commit Details") || !tt.HasText("b.txt") {
		t.Fatalf("inspector missing expected details; texts=%q", tt.Texts())
	}

	// Filter query narrows commits cleanly.
	a.postRun(func() { a.gitState.graphQuery.Set("initial") })
	tt.Advance(100 * time.Millisecond)
	if got := len(a.gitGraphModelPeek().commits); got != 1 {
		t.Fatalf("filtered graph commits = %d, want 1", got)
	}

	// Close inspector cleanly.
	a.postRun(func() { a.clearGitGraphSelection() })
	settleMotion(t, tt)
	if tt.HasText("Commit Details") {
		t.Fatal("Commit Details inspector residual after close")
	}
	fbAssertUntracked(t, tt)
}
