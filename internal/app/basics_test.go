package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/transport"
)

// Ctrl+Shift+F switches to Search (popping it up), and typing in the
// query auto-runs the search after a pause — no button press needed.
func TestSearchShortcutAndAutoSearch(t *testing.T) {
	skipIfNoRg(t)
	dir := writeTreeFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)

	tt.Key(ui.Cmd|ui.Shift, ui.KeyF)
	tt.Advance(100 * time.Millisecond)
	if got := a.activity.Peek(); got != "search" {
		t.Fatalf("activity = %q after Ctrl+Shift+F, want search", got)
	}
	// Lower-case query: default options are case-insensitive, and the
	// search runs by itself (debounced) without clicking Search.
	a.search.query.Set("deep")
	if !pollUntil(tt, func() bool { return len(a.search.results.Peek()) > 0 }) {
		t.Fatal("auto-search produced no results for 'deep' (case-insensitive)")
	}
	tt.Advance(100 * time.Millisecond)
	if !tt.HasText("deep.go") {
		t.Fatalf("grouped results missing file header; texts=%q", tt.Texts())
	}
}

// Git write operations through the service: stage, unstage/commit,
// discard — all against a real repo, refreshed through the app path.
func TestGitStageCommitDiscard(t *testing.T) {
	skipIfShort(t)
	a, tt := openGitFixture(t)
	dir := a.proj.T.RootAbs()
	ctx := context.Background()

	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		_, ok := st.Files["untracked.go"]
		return ok && st.Files["untracked.go"].Untracked
	}) {
		t.Fatal("untracked.go never appeared in status")
	}
	if err := a.git.Stage(ctx, "untracked.go"); err != nil {
		t.Fatal(err)
	}
	a.refreshGit()
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		f, ok := st.Files["untracked.go"]
		return ok && !f.Untracked && f.Staged == 'A'
	}) {
		t.Fatalf("untracked.go not staged: %+v", a.gitState.status.Peek().Files["untracked.go"])
	}
	if err := a.git.Commit(ctx, "add untracked"); err != nil {
		t.Fatal(err)
	}
	a.refreshGit()
	if !pollUntil(tt, func() bool {
		_, ok := a.gitState.status.Peek().Files["untracked.go"]
		return !ok
	}) {
		t.Fatal("untracked.go still dirty after commit")
	}
	// Discard restores a modified tracked file to HEAD.
	p := filepath.Join(dir, "main.go")
	committed, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, append(committed, "// local change\n"...), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := a.git.Discard(ctx, "main.go"); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(committed) {
		t.Fatalf("discard did not restore file: after=%q committed=%q", after, committed)
	}
}

// The Source Control panel groups staged vs unstaged changes, and
// its per-row Unstage action unstages the file.
func TestSourceControlGroupsAndUnstage(t *testing.T) {
	skipIfShort(t)
	a, tt := openGitFixture(t)
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		_, ok := st.Files["untracked.go"]
		return ok
	}) {
		t.Fatal("status never arrived")
	}
	if err := a.git.Stage(context.Background(), "untracked.go"); err != nil {
		t.Fatal(err)
	}
	a.refreshGit()
	if !pollUntil(tt, func() bool {
		f, ok := a.gitState.status.Peek().Files["untracked.go"]
		return ok && f.Staged == 'A'
	}) {
		t.Fatal("stage never reflected in status")
	}
	if err := tt.Click("Source Control"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("Staged Changes (1)") {
		t.Fatalf("staged group header missing; texts=%q", tt.Texts())
	}
	if err := tt.Click("Unstage untracked.go"); err != nil {
		t.Fatal(err)
	}
	if !pollUntil(tt, func() bool {
		f, ok := a.gitState.status.Peek().Files["untracked.go"]
		return ok && f.Untracked
	}) {
		t.Fatalf("Unstage button did not unstage: %+v", a.gitState.status.Peek().Files["untracked.go"])
	}
}
