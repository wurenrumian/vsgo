package app

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/gitsvc"
	"vsgo/internal/transport"
)

// flakyGitTransport fails the first failStatus git-status runs with a
// transient lock error, delegating everything else.
type flakyGitTransport struct {
	transport.Transport
	failStatus int
}

func (f *flakyGitTransport) Run(ctx context.Context, dirRel, name string, args ...string) ([]byte, error) {
	if f.failStatus > 0 && name == "git" && strings.Contains(strings.Join(args, " "), "status") {
		f.failStatus--
		return nil, errors.New("fatal: Unable to create '.git/index.lock': File exists")
	}
	return f.Transport.Run(ctx, dirRel, name, args...)
}

// A transient refresh failure (st.Err) must keep the previous git
// status intact instead of publishing the empty snapshot (which
// flashed "Not a git repository" and wiped tree badges).
func TestS2RefreshTransientErrorKeepsStatus(t *testing.T) {
	skipIfShort(t)
	a, tt := openGitFixture(t)
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		return st != nil && !st.NotRepo && st.Branch != ""
	}) {
		t.Fatalf("git status never loaded: %+v", a.gitState.status.Peek())
	}
	prev := a.gitState.status.Peek()

	a.git = gitsvc.New(&flakyGitTransport{Transport: a.proj.T, failStatus: 1})
	a.refreshGit()
	tt.Advance(600 * time.Millisecond)
	if got := a.gitState.status.Peek(); got != prev {
		t.Fatalf("transient refresh replaced status: got %p (%+v), want previous %p", got, got, prev)
	}
}

// SCM header actions: Stage All stages changes+untracked, Unstage
// All returns them; both buttons are present and labelled.
func TestS2StageAllUnstageAllButtons(t *testing.T) {
	skipIfShort(t)
	a, tt := openGitFixture(t)
	dir := a.proj.T.RootAbs()
	if err := writeFile(filepath.Join(dir, "main.go"), "package main\n\n// changed\n"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Source Control"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(150 * time.Millisecond)
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		return st != nil && st.Files["untracked.go"].Untracked
	}) {
		t.Fatalf("status never loaded: %+v", a.gitState.status.Peek())
	}

	if err := tt.Click("Stage All"); err != nil {
		t.Fatalf("Stage All button: %v; texts=%q", err, tt.Texts())
	}
	if !pollUntil(tt, func() bool { return stagedState(t, a, "untracked.go") == 'A' && stagedState(t, a, "main.go") == 'M' }) {
		t.Fatalf("Stage All did not stage: untracked=%+v main=%+v", a.gitState.status.Peek().Files["untracked.go"], a.gitState.status.Peek().Files["main.go"])
	}
	if !pollUntil(tt, func() bool { return a.gitState.busy.Peek() == "" }) {
		t.Fatalf("busy stuck at %q", a.gitState.busy.Peek())
	}
	// Wait for the published signal (not just direct Refresh) so the
	// Staged header with Unstage All is actually in the tree.
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		return st != nil && st.Files["untracked.go"].Staged == 'A'
	}) {
		t.Fatalf("status signal never published staged state: %+v", a.gitState.status.Peek())
	}

	if err := tt.Click("Unstage All"); err != nil {
		t.Fatalf("Unstage All button: %v; texts=%q", err, tt.Texts())
	}
	if !pollUntil(tt, func() bool {
		uf := a.gitState.status.Peek().Files["untracked.go"]
		mf := a.gitState.status.Peek().Files["main.go"]
		return uf.Untracked && mf.Worktree == 'M' && mf.Staged != 'M'
	}) {
		t.Fatalf("Unstage All did not unstage: untracked=%+v main=%+v", a.gitState.status.Peek().Files["untracked.go"], a.gitState.status.Peek().Files["main.go"])
	}
}

// Both handlers are trust-gated through gitOp/gitWriteBlocked:
// restricted projects stage nothing, trusted projects stage.
func TestS2StageAllTrustGated(t *testing.T) {
	skipIfShort(t)
	a, tt := trustFixtureApp(t, trustIntentRestore)
	a.gitStageAll()
	if got := stagedState(t, a, "untracked.go"); got == 'A' {
		t.Fatalf("Stage All ran on restricted project (Staged=%c)", got)
	}
	a.trustActiveProject()
	a.gitStageAll()
	tt.Advance(100 * time.Millisecond)
	if !pollUntil(tt, func() bool { return stagedState(t, a, "untracked.go") == 'A' }) {
		t.Fatalf("Stage All still blocked after trust: %+v", a.gitState.status.Peek().Files["untracked.go"])
	}
	if !pollUntil(tt, func() bool { return a.gitState.busy.Peek() == "" }) {
		t.Fatalf("busy stuck at %q; Unstage All would be dropped by gitOp guard", a.gitState.busy.Peek())
	}
	a.gitUnstageAll()
	if !pollUntil(tt, func() bool { return stagedState(t, a, "untracked.go") != 'A' }) {
		t.Fatalf("Unstage All did not unstage after trust: %+v", a.gitState.status.Peek().Files["untracked.go"])
	}
}

// blameGen: a fetch superseded by a newer generation is dropped, so
// its (slower) rows never land. Simulated deterministically by
// bumping the generation after blameFile starts its fetch.
func TestS2BlameGenDropsStaleFetch(t *testing.T) {
	skipIfShort(t)
	a, tt := openGitFixture(t)
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		return st != nil && !st.NotRepo
	}) {
		t.Fatalf("git status never loaded: %+v", a.gitState.status.Peek())
	}
	if d := a.openRel("main.go", nil, false); d == nil {
		t.Fatal("openRel main.go nil")
	}
	a.blameFile("main.go")
	a.gitState.blameGen++ // a newer blame supersedes this fetch
	tt.Advance(600 * time.Millisecond)
	time.Sleep(200 * time.Millisecond)
	tt.Advance(100 * time.Millisecond)
	if lines := a.gitState.blameLines.Peek(); len(lines) != 0 {
		t.Fatalf("stale blame landed (%d rows), want dropped", len(lines))
	}
}

// Switching tabs away from and back to the blamed file reapplies
// (and clears) the trailing inlays via activateTab.
func TestS2BlameInlaysOnTabActivation(t *testing.T) {
	skipIfShort(t)
	a, tt := openGitFixture(t)
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		return st != nil && !st.NotRepo
	}) {
		t.Fatalf("git status never loaded: %+v", a.gitState.status.Peek())
	}
	if d := a.openRel("main.go", nil, false); d == nil {
		t.Fatal("openRel main.go nil")
	}
	if d := a.openRel("go.mod", nil, false); d == nil {
		t.Fatal("openRel go.mod nil")
	}
	a.blameFile("main.go")
	if !pollUntil(tt, func() bool { return len(a.gitState.blameLines.Peek()) > 0 }) {
		t.Fatalf("blame never loaded: err=%q", a.gitState.blameErr.Peek())
	}
	tt.Advance(150 * time.Millisecond)
	// Blamed file is not active: no inlay mirror yet.
	if len(a.gitState.blameInlays) != 0 {
		t.Fatalf("inlays set while go.mod active: %d", len(a.gitState.blameInlays))
	}
	a.activateTab("main.go")
	if len(a.gitState.blameInlays) == 0 {
		t.Fatal("activateTab to blamed file set no inlays")
	}
	a.activateTab("go.mod")
	if len(a.gitState.blameInlays) != 0 {
		t.Fatalf("activateTab away kept inlays: %d, want cleared", len(a.gitState.blameInlays))
	}
	a.activateTab("main.go")
	if len(a.gitState.blameInlays) == 0 {
		t.Fatal("returning to blamed tab restored no inlays")
	}
}

// buildBlameInlays caps at maxBlameInlays even on a huge file.
func TestS2BlameInlaysCap(t *testing.T) {
	buf := editor.NewBuffer(strings.Repeat("x\n", maxBlameInlays+1000))
	lines := make([]gitsvc.BlameLine, 0, maxBlameInlays+1000)
	for i := 1; i <= maxBlameInlays+1000; i++ {
		lines = append(lines, gitsvc.BlameLine{Line: i, Author: "A", Summary: "s"})
	}
	got := blameInlaysFor(lines, buf.Snapshot(), time.Now())
	if len(got) != maxBlameInlays {
		t.Fatalf("inlays = %d, want cap %d", len(got), maxBlameInlays)
	}
}

// The dirty-dirs index tiers directories (conflict > modified >
// added/untracked) and dirDirty/gitColor match the pre-index
// observable behavior for every case.
func TestS2DirtyDirsIndex(t *testing.T) {
	skipIfShort(t)
	a, tt := openGitFixture(t)
	st := &gitsvc.Status{
		Files: map[string]gitsvc.FileStatus{
			"a/b/mod.go":  {Worktree: 'M'},
			"a/new.go":    {Untracked: true},
			"c/conf.go":   {Conflict: true, Staged: 'U', Worktree: 'U'},
			"clean.go":    {Staged: '.', Worktree: '.'},
			"d/staged.go": {Staged: 'A'},
		},
		Ignored: map[string]bool{},
	}
	dirs := buildDirtyDirs(st)
	if dirs["a"] != dirtyModified {
		t.Errorf("dirs[a] = %d, want dirtyModified (modified beats untracked)", dirs["a"])
	}
	if dirs["a/b"] != dirtyModified {
		t.Errorf("dirs[a/b] = %d, want dirtyModified", dirs["a/b"])
	}
	if dirs["c"] != dirtyConflict {
		t.Errorf("dirs[c] = %d, want dirtyConflict", dirs["c"])
	}
	if dirs["d"] != dirtyAdded {
		t.Errorf("dirs[d] = %d, want dirtyAdded", dirs["d"])
	}
	if _, ok := dirs["."]; ok {
		t.Error("root \".\" indexed, want only real directories")
	}

	a.gitState.status.Set(st)
	tt.Advance(50 * time.Millisecond)
	for _, tc := range []struct {
		rel  string
		want bool
	}{
		{"a", true}, {"a/b", true}, {"c", true}, {"d", true},
		{"clean.go", false}, {"missing", false}, {"a/b/mod.go", false},
	} {
		if got := a.dirDirty(tc.rel); got != tc.want {
			t.Errorf("dirDirty(%q) = %v, want %v", tc.rel, got, tc.want)
		}
	}
	if got := a.gitColor("a"); got != colorModified {
		t.Errorf("gitColor(dirty dir a) = %v, want colorModified (pre-index behavior)", got)
	}
	if got := a.gitColor("c"); got != colorModified {
		t.Errorf("gitColor(conflict dir c) = %v, want colorModified (pre-index behavior)", got)
	}
	if got := a.gitColor("a/new.go"); got != colorUntrack {
		t.Errorf("gitColor(untracked file) = %v, want colorUntrack", got)
	}
	if got := a.gitColor("clean.go"); got != s.Palette.Text {
		t.Errorf("gitColor(clean file) = %v, want default text color", got)
	}
	if got := a.gitColor("missing"); got != s.Palette.Text {
		t.Errorf("gitColor(missing) = %v, want default text color", got)
	}
}

// Multiline commit box: plain Enter inserts a newline, Cmd+Enter
// commits the two-line message, and the Commit button path clears
// the box on success.
func TestS2MultilineCommitBox(t *testing.T) {
	skipIfShort(t)
	a, tt := openGitFixture(t)
	dir := a.proj.T.RootAbs()
	if err := writeFile(filepath.Join(dir, "main.go"), "package main\n\n// multiline\n"); err != nil {
		t.Fatal(err)
	}
	if err := a.git.Stage(t.Context(), "main.go"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Source Control"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(150 * time.Millisecond)
	if err := tt.Click("Message for staged changes"); err != nil {
		t.Fatalf("click commit box: %v; texts=%q", err, tt.Texts())
	}
	tt.Type("subject line")
	tt.Key(0, ui.KeyEnter)
	tt.Type("body line")
	tt.Advance(100 * time.Millisecond)
	if msg := a.gitState.msg.Peek(); !strings.Contains(msg, "\n") {
		t.Fatalf("plain Enter did not insert a newline: msg=%q", msg)
	}
	tt.Key(ui.Cmd, ui.KeyEnter)
	if !pollUntil(tt, func() bool {
		// git log %s squashes the first paragraph into one subject.
		return len(a.gitState.commits.Peek()) > 0 && a.gitState.commits.Peek()[0].Subject == "subject line body line"
	}) {
		t.Fatalf("Cmd+Enter did not commit multiline message: commits=%+v msg=%q", a.gitState.commits.Peek(), a.gitState.msg.Peek())
	}
	if !pollUntil(tt, func() bool { return a.gitState.msg.Peek() == "" }) {
		t.Fatalf("msg not cleared after commit: %q", a.gitState.msg.Peek())
	}
}
