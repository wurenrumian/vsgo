package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vsgo/internal/procutil"
	"vsgo/internal/settings"
)

func conflictGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := procutil.NoWindow(exec.Command("git", append([]string{"-C", dir}, args...)...))
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=t@example.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// makeAppConflict merges a side branch into the fixture repo leaving
// a UU conflict on conflict.txt and an AA conflict on added.txt.
func makeAppConflict(t *testing.T, dir string) {
	t.Helper()
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	main := conflictGit(t, dir, "symbolic-ref", "--short", "HEAD")
	write("conflict.txt", "base-line\n")
	conflictGit(t, dir, "add", "conflict.txt")
	conflictGit(t, dir, "commit", "-qm", "base")

	conflictGit(t, dir, "checkout", "-qb", "theirs")
	write("conflict.txt", "theirs-line\n")
	write("added.txt", "theirs-added\n")
	conflictGit(t, dir, "add", "conflict.txt", "added.txt")
	conflictGit(t, dir, "commit", "-qm", "theirs")

	conflictGit(t, dir, "checkout", "-q", main)
	write("conflict.txt", "ours-line\n")
	write("added.txt", "ours-added\n")
	conflictGit(t, dir, "add", "conflict.txt", "added.txt")
	conflictGit(t, dir, "commit", "-qm", "ours")

	cmd := procutil.NoWindow(exec.Command("git", "-C", dir, "merge", "--no-edit", "theirs"))
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=t@example.com")
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("merge unexpectedly clean:\n%s", out)
	}
}

func TestConflictDiffViewThreeWay(t *testing.T) {
	skipIfShort(t)
	a, tt := openGitFixture(t)
	dir := a.proj.T.RootAbs()
	makeAppConflict(t, dir)
	diskBefore, err := os.ReadFile(filepath.Join(dir, "conflict.txt"))
	if err != nil {
		t.Fatal(err)
	}

	a.refreshGit()
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		if st == nil {
			return false
		}
		return st.Files["conflict.txt"].Conflict && st.Files["added.txt"].Conflict
	}) {
		t.Fatalf("conflicts never loaded: %+v", a.gitState.status.Peek().Files)
	}

	// Ordinary diff still works on a plain modified file.
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\n// changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.openDiff("main.go")
	if !pollUntil(tt, func() bool { return a.gitState.diffRel.Peek() == "main.go" }) {
		t.Fatalf("ordinary diff broke (diffRel=%q)", a.gitState.diffRel.Peek())
	}

	// SCM conflict row right-click offers the three-way view.
	if err := tt.Click("Source Control"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(150 * time.Millisecond)
	if err := tt.RightClick("conflict.txt"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(50 * time.Millisecond)
	found := false
	for _, item := range tt.Menu() {
		if item == "Show 3-Way Conflict" {
			found = true
		}
	}
	if !found {
		t.Fatalf("conflict row menu = %q, want Show 3-Way Conflict", tt.Menu())
	}
	if err := tt.ChooseMenuItem("Show 3-Way Conflict"); err != nil {
		t.Fatal(err)
	}

	conflictTab := conflictGroupTab("conflict.txt")
	if !pollUntil(tt, func() bool {
		g := a.focusedGroupPeek()
		if g == nil {
			return false
		}
		at, ok := g.activeTab()
		return ok && at.Kind == tabConflictDiff && at.Rel == "conflict.txt" && g.Conflicts[conflictTab.ID] != nil
	}) {
		t.Fatalf("conflict tab never loaded; texts=%q", tt.Texts())
	}
	g := a.focusedGroupPeek()
	vs := g.Conflicts[conflictTab.ID]
	if vs == nil || !vs.stages.Any() {
		t.Fatalf("conflict state = %+v", vs)
	}
	if !vs.stages.HasBase || !vs.stages.HasOurs || !vs.stages.HasTheirs {
		t.Fatalf("Has = %v/%v/%v, want all true", vs.stages.HasBase, vs.stages.HasOurs, vs.stages.HasTheirs)
	}
	if vs.ours == nil || vs.ours.Buffer.String() != "ours-line\n" {
		t.Fatalf("ours pane = %+v", vs.ours)
	}
	if vs.base == nil || vs.base.Buffer.String() != "base-line\n" {
		t.Fatalf("base pane = %+v", vs.base)
	}
	if vs.theirs == nil || vs.theirs.Buffer.String() != "theirs-line\n" {
		t.Fatalf("theirs pane = %+v", vs.theirs)
	}
	for name, st := range map[string]bool{
		"ours":   vs.ours.ReadOnly,
		"base":   vs.base.ReadOnly,
		"theirs": vs.theirs.ReadOnly,
	} {
		if !st {
			t.Errorf("%s pane is not read-only", name)
		}
	}
	for _, want := range []string{"Ours (:2:)", "Base (:1:)", "Theirs (:3:)"} {
		if !pollUntil(tt, func() bool { return indexOfText(tt.Texts(), want) >= 0 }) {
			t.Fatalf("pane header %q never visible; texts=%q", want, tt.Texts())
		}
	}
	// Snapshot round-trip keeps the tab kind (session/bundle restore).
	snap := settings.TabSnapshot{ID: conflictTab.ID, Kind: conflictTab.Kind.snapshotKind(), Rel: conflictTab.Rel}
	if got := tabFromSnapshot(snap); got.ID != conflictTab.ID || got.Kind != tabConflictDiff {
		t.Fatalf("snapshot round-trip = %+v, want %+v", got, conflictTab)
	}

	// Add/add conflict: missing Base stage gets an explicit hint.
	a.openConflictDiff("added.txt")
	addedTab := conflictGroupTab("added.txt")
	if !pollUntil(tt, func() bool {
		gg := a.focusedGroupPeek()
		return gg != nil && gg.Conflicts[addedTab.ID] != nil
	}) {
		t.Fatalf("added.txt conflict never loaded; texts=%q", tt.Texts())
	}
	avs := g.Conflicts[addedTab.ID]
	if avs == nil && a.focusedGroupPeek() != nil {
		avs = a.focusedGroupPeek().Conflicts[addedTab.ID]
	}
	if avs == nil || avs.stages.HasBase || avs.base != nil || !avs.stages.HasOurs || !avs.stages.HasTheirs {
		t.Fatalf("added.txt state = %+v", avs)
	}
	if !pollUntil(tt, func() bool { return tt.HasText("No Base stage (:1:) - added on both sides") }) {
		t.Fatalf("missing-base hint never visible; texts=%q", tt.Texts())
	}

	// A path with no stages toasts and drops the tab.
	a.openConflictDiff("main.go")
	mainConflict := conflictGroupTab("main.go")
	if !pollUntil(tt, func() bool {
		gg := a.focusedGroupPeek()
		return gg != nil && !gg.hasTab(mainConflict.ID) && tt.HasText("No 3-way conflict stages for main.go")
	}) {
		t.Fatalf("no-stage toast/tab-drop missing; texts=%q", tt.Texts())
	}

	// Closing the view writes nothing and creates no doc.
	a.closeTabInGroup(a.focusedGroupPeek(), conflictTab.ID)
	tt.Advance(100 * time.Millisecond)
	diskAfter, err := os.ReadFile(filepath.Join(dir, "conflict.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(diskAfter) != string(diskBefore) {
		t.Fatalf("worktree file changed by conflict view:\nbefore %q\nafter %q", diskBefore, diskAfter)
	}
	if _, ok := a.bufs.Get("conflict.txt"); ok {
		t.Fatal("conflict view opened a writable doc for conflict.txt")
	}
}
