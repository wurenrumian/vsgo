package app

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/gitsvc"
	"vsgo/internal/locales"
	"vsgo/internal/procutil"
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
	for i := range 2 {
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

func TestGitGraphModelHashIndex(t *testing.T) {
	commits := make([]gitsvc.LogCommit, 500)
	for i := range commits {
		hash := fmt.Sprintf("%040d", i)
		commits[i] = gitsvc.LogCommit{Hash: hash, Short: hash[:7], Subject: fmt.Sprintf("commit %d", i)}
	}
	for i := range commits {
		if i+1 < len(commits) {
			commits[i].Parents = []string{commits[i+1].Hash}
		}
	}
	model := buildCommitListModel(commits)
	if len(model.hashIndex) != len(commits) {
		t.Fatalf("hashIndex len = %d, want %d", len(model.hashIndex), len(commits))
	}
	target := commits[250]
	if idx, ok := model.hashIndex[target.Hash]; !ok || idx != 250 {
		t.Fatalf("hashIndex[250] = %d/%v, want 250/true", idx, ok)
	}
	if got := gitGraphFocusLine(model, target.Hash); got != model.graph[250].Line {
		t.Fatalf("focus line = %d, want %d", got, model.graph[250].Line)
	}
	if c, ok := gitGraphCommitByHash(model, target.Hash); !ok || c.Hash != target.Hash {
		t.Fatalf("commit by hash = %v/%v, want %s", c.Hash, ok, target.Hash)
	}
	if _, ok := gitGraphCommitByHash(model, "missing"); ok {
		t.Fatal("missing hash should not resolve")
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
	base := buildCommitListModel(commits)
	got := filterCommitListModel(base, "ALICE")
	if len(got.commits) != 1 || got.commits[0].Hash != "aaa1111" {
		t.Fatalf("folded model filter = %+v, want aaa1111", got.commits)
	}
	if got := filterCommitListModel(base, "  "); len(got.commits) != len(base.commits) || got.rev != base.rev {
		t.Fatalf("blank filter should reuse base model: len=%d rev=%d/%d", len(got.commits), got.rev, base.rev)
	}
}

func TestGitGraphCacheInvalidatesOnHeadChange(t *testing.T) {
	a := &App{gitState: &gitState{
		graphLoaded: true, graphHead: "h1", graphBranch: "main", graphStatusKnown: true,
	}}
	a.noteGitGraphStatus(&gitsvc.Status{Head: "h1", Branch: "main"})
	if a.gitState.graphStale {
		t.Fatal("unchanged HEAD marked graph stale")
	}
	a.noteGitGraphStatus(&gitsvc.Status{Head: "h2", Branch: "main"})
	if !a.gitState.graphStale {
		t.Fatal("moved HEAD did not mark graph stale")
	}
}

func TestGitGraphTabOpenFilterSelectInspector(t *testing.T) {
	dir := tempDirRetry(t)
	run := func(args ...string) {
		t.Helper()
		cmd := procutil.NoWindow(exec.Command("git", args...))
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

	// Selecting another commit fades the keyed inspector content, then loads its files.
	secondHash := a.gitState.graphCommits.Peek()[1].Hash
	a.selectGitGraphCommit(secondHash)
	if a.gitState.graphDetail.Peek() != "" || len(a.gitState.graphDetailFiles.Peek()) != 0 {
		t.Fatalf("stale detail kept during switch: detail=%q files=%+v", a.gitState.graphDetail.Peek(), a.gitState.graphDetailFiles.Peek())
	}
	if !a.gitState.graphDetailLoading.Peek() {
		t.Fatal("details not marked loading during switch")
	}
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("switching Git Graph commit details did not animate")
	}
	if !pollUntil(tt, func() bool {
		files := a.gitState.graphDetailFiles.Peek()
		return len(files) == 1 && files[0].Path == "a.txt"
	}) {
		t.Fatalf("second commit details did not load: %+v", a.gitState.graphDetailFiles.Peek())
	}
	settleMotion(t, tt)
	if !tt.HasText("a.txt") {
		t.Fatalf("inspector missing a.txt after switching commit; texts=%q", tt.Texts())
	}

	// A failed detail fetch clears the old commit and shows the error inline.
	a.selectGitGraphCommit(strings.Repeat("0", 40))
	if a.gitState.graphDetail.Peek() != "" || len(a.gitState.graphDetailFiles.Peek()) != 0 {
		t.Fatalf("stale detail kept before error fetch: detail=%q files=%+v", a.gitState.graphDetail.Peek(), a.gitState.graphDetailFiles.Peek())
	}
	if !pollUntil(tt, func() bool {
		return !a.gitState.graphDetailLoading.Peek() && a.gitState.graphDetailErr.Peek() != ""
	}) {
		t.Fatal("bad commit detail did not report an error")
	}
	settleMotion(t, tt)
	if !tt.HasText(locales.GitGraphDetailFailed(a.gitState.graphDetailErr.Peek())) {
		t.Fatalf("detail error not shown; texts=%q", tt.Texts())
	}
	if tt.HasText(locales.GitGraphFilesCount("1")) {
		t.Fatalf("stale file list remains after detail load error; texts=%q", tt.Texts())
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

func TestGitGraphOpenReusesCachedLog(t *testing.T) {
	skipIfShort(t)
	a, tt := openGitFixture(t)
	dir := a.proj.T.RootAbs()
	execGit(t, dir, false, "commit", "--allow-empty", "-qm", "graph cache seed")
	head := execGit(t, dir, false, "rev-parse", "HEAD")
	a.refreshGit()
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		return st != nil && st.Head == head
	}) {
		t.Fatalf("status did not pick up seed commit: %+v", a.gitState.status.Peek())
	}
	if !a.runCommandByID("git.openGraph") {
		t.Fatal("git.openGraph command missing")
	}
	if !pollUntil(tt, func() bool { return a.gitState.graphLoaded && len(a.gitState.graphCommits.Peek()) > 0 }) {
		t.Fatalf("git graph did not load: loaded=%v commits=%d", a.gitState.graphLoaded, len(a.gitState.graphCommits.Peek()))
	}
	obj := filepath.Join(dir, ".git", "objects", head[:2], head[2:])
	if err := os.Chmod(obj, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(obj, []byte("corrupt"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.gitState.graphErr.Set("")
	if !a.runCommandByID("git.openGraph") {
		t.Fatal("git.openGraph command missing")
	}
	tt.Advance(150 * time.Millisecond)
	if err := a.gitState.graphErr.Peek(); err != "" {
		t.Fatalf("cached graph unexpectedly reloaded: %q", err)
	}
	a.gitState.graphStale = true
	if !a.runCommandByID("git.openGraph") {
		t.Fatal("git.openGraph command missing")
	}
	if !pollUntil(tt, func() bool { return a.gitState.graphErr.Peek() != "" }) {
		t.Fatal("stale graph did not attempt reload")
	}
}

func TestGitGraphLoadFailureShowsError(t *testing.T) {
	skipIfShort(t)
	a, tt := openGitFixture(t)
	dir := a.proj.T.RootAbs()
	if err := writeFile(filepath.Join(dir, "corrupt-target.txt"), "x\n"); err != nil {
		t.Fatal(err)
	}
	execGit(t, dir, false, "add", "corrupt-target.txt")
	execGit(t, dir, false, "commit", "-qm", "corrupt target")
	head := execGit(t, dir, false, "rev-parse", "HEAD")
	obj := filepath.Join(dir, ".git", "objects", head[:2], head[2:])
	if err := os.Chmod(obj, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(obj, []byte("corrupt"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.gitState.status.Set(&gitsvc.Status{})
	if !a.runCommandByID("git.openGraph") {
		t.Fatal("git.openGraph command missing")
	}
	if !pollUntil(tt, func() bool {
		return !a.gitState.graphLoading.Peek() && a.gitState.graphErr.Peek() != ""
	}) {
		t.Fatalf("git graph failure not recorded: loading=%v err=%q", a.gitState.graphLoading.Peek(), a.gitState.graphErr.Peek())
	}
	settleMotion(t, tt)
	msg := locales.GitGraphLoadFailed(a.gitState.graphErr.Peek())
	if !tt.HasText(msg) {
		t.Fatalf("git graph load error not shown; want %q texts=%q", msg, tt.Texts())
	}
	if tt.HasText(locales.GitGraphNoMatches()) {
		t.Fatal("failed git graph load misreported as no matching commits")
	}
}

func TestGitGraphCacheInvalidatesOnAheadBehindAndGitOp(t *testing.T) {
	a, tt := openGitFixture(t)
	a.gitState.graphLoaded = true
	a.gitState.graphStale = false
	a.gitState.graphHead = "abc1234"
	a.gitState.graphBranch = "master"
	a.gitState.graphAhead = 0
	a.gitState.graphBehind = 0
	a.gitState.graphStatusKnown = true

	a.noteGitGraphStatus(&gitsvc.Status{Head: "abc1234", Branch: "master", Ahead: 0, Behind: 0})
	if a.gitState.graphStale {
		t.Fatal("identical status unexpectedly marked graph stale")
	}

	a.noteGitGraphStatus(&gitsvc.Status{Head: "abc1234", Branch: "master", Ahead: 0, Behind: 2})
	if !a.gitState.graphStale {
		t.Fatal("behind count change did not invalidate git graph cache")
	}

	// Staging does not mutate commits/refs; branch/network gitOp does.
	a.gitState.graphStale = false
	a.gitOp("Staging all", func(context.Context, *gitsvc.Service) error { return nil }, nil)
	if !pollUntil(tt, func() bool { return a.gitState.busy.Peek() == "" }) {
		t.Fatal("staging op did not finish")
	}
	if a.gitState.graphStale {
		t.Fatal("staging-only gitOp unexpectedly invalidated git graph cache")
	}

	a.gitOp("Fetching", func(context.Context, *gitsvc.Service) error { return nil }, nil)
	if !pollUntil(tt, func() bool { return a.gitState.busy.Peek() == "" }) {
		t.Fatal("fetch op did not finish")
	}
	if !a.gitState.graphStale {
		t.Fatal("fetch gitOp did not invalidate git graph cache")
	}
}
