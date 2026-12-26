package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/procutil"
)

// statusOf returns the current status for a fixture path.
func statusOf(a *App, rel string) (bool, bool) {
	st := a.gitState.status.Peek()
	f, ok := st.Files[rel]
	return ok, f.Untracked
}

// The SCM panel splits Staged / Changes / Untracked with counts and
// letters, and a deep path still shows its filename (basename first).
func TestSCMGroupsCountsAndBasename(t *testing.T) {
	skipIfShort(t)
	a, tt := openGitFixture(t)
	dir := a.proj.T.RootAbs()

	// One staged file, one worktree-modified tracked file, and one
	// untracked file in a deep directory (the path whose tail used to
	// be cut off before the filename).
	if err := writeFile(filepath.Join(dir, "main.go"), "package main\n\n// changed\n"); err != nil {
		t.Fatal(err)
	}
	deep := filepath.Join(dir, "internal", "app", "catppuccin", "latte", "_file.scss")
	if err := os.MkdirAll(filepath.Dir(deep), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeFile(deep, "// deep\n"); err != nil {
		t.Fatal(err)
	}
	if err := a.git.Stage(t.Context(), "untracked.go"); err != nil {
		t.Fatal(err)
	}
	a.refreshGit()
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		_, deepOK := st.Files["internal/app/catppuccin/latte/_file.scss"]
		f, tracked := st.Files["main.go"]
		return deepOK && tracked && f.Worktree == 'M' && st.Files["untracked.go"].Staged == 'A'
	}) {
		t.Fatalf("status never matched; files=%+v", a.gitState.status.Peek().Files)
	}

	if err := tt.Click("Source Control"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(150 * time.Millisecond)
	for _, want := range []string{"Staged Changes (1)", "Changes (1)", "Untracked (1)"} {
		if !tt.HasText(want) {
			t.Fatalf("group header %q missing; texts=%q", want, tt.Texts())
		}
	}
	if !tt.HasText("_file.scss") {
		t.Fatalf("basename _file.scss not visible; texts=%q", tt.Texts())
	}
	// The status letters ride in their own texts, so at least one M/A/U
	// must be shown by the groups (untracked is U by design).
	texts := strings.Join(tt.Texts(), "\x00")
	for _, letter := range []string{"A", "M", "U"} {
		if !strings.Contains(texts, "\x00"+letter+"\x00") && !strings.Contains(texts, "\x00"+letter) {
			t.Errorf("status letter %q missing; texts=%q", letter, tt.Texts())
		}
	}

	// Clicking a COMMITS row shows its `git show --stat` summary.
	if !pollUntil(tt, func() bool { return len(a.gitState.commits.Peek()) > 0 }) {
		t.Fatalf("commits never loaded")
	}
	if err := tt.Click("init"); err != nil {
		t.Fatal(err)
	}
	if !pollUntil(tt, func() bool { return strings.Contains(a.gitState.commitStat.Peek(), "init") }) {
		t.Fatalf("commit click did not show stats: %q", a.gitState.commitStat.Peek())
	}
	// The card renders the parsed header (subject + hash·author·
	// date meta + totals + labelled file list), not the raw
	// `git show --stat` dump.
	if !tt.HasText("Files (2)") {
		t.Errorf("commit card missing files list; texts=%q", tt.Texts())
	}
	if tt.HasText("Author:") {
		t.Errorf("commit card still renders the raw stat dump; texts=%q", tt.Texts())
	}
}

// Explorer toolbar (hover icon bar): New File reaches the
// shared prompt and creates at the selected folder; Collapse hides
// deep rows; Refresh is present. Buttons are icon-only now, found
// by their full-sentence labels.
func TestExplorerToolbar(t *testing.T) {
	a, tt := openTreeApp(t)
	dir := a.proj.T.RootAbs()

	for _, label := range []string{"New File in the selected folder", "New Folder in the selected folder", "Refresh Explorer (re-read the tree and git status)", "Collapse All Folders"} {
		if !tt.HasText(label) {
			t.Fatalf("toolbar button %q missing; texts=%q", label, tt.Texts())
		}
	}
	// Select a folder so New File lands inside it.
	if err := tt.Click("src"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(50 * time.Millisecond)
	if err := tt.Click("New File in the selected folder"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(50 * time.Millisecond)
	if !a.promptOpen.Peek() {
		t.Fatal("New File did not open the prompt panel")
	}
	tt.Type("toolbar.go")
	tt.Key(0, ui.KeyEnter)
	tt.Advance(150 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(dir, "src", "toolbar.go")); err != nil {
		t.Fatalf("src/toolbar.go not created: %v", err)
	}

	// Expand a nested folder through the tree (clicks toggle), then
	// Collapse clears every expansion.
	if err := tt.Click("sub"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if !tt.HasText("deep.go") {
		t.Fatalf("deep.go not shown after expanding; texts=%q", tt.Texts())
	}
	if err := tt.Click("Collapse All Folders"); err != nil {
		t.Fatal(err)
	}
	settleMotion(t, tt)
	if tt.HasText("deep.go") {
		t.Fatalf("deep.go still shown after Collapse; texts=%q", tt.Texts())
	}

	// The project chevron folds the whole tree and restores it.
	if err := tt.Click("Toggle Project Folders"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if tt.HasText("README.md") {
		t.Fatal("project subtree still shown after collapsing the chevron")
	}
	if err := tt.Click("Toggle Project Folders"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if !tt.HasText("README.md") {
		t.Fatal("project subtree did not come back")
	}
}

// Fetch/Pull/Push sit in a footer below the commit card, not in the
// branch row; with no remote, Pull reports the configuration problem
// as a toast and leaves the repository as it was (no panic, status kept).
func TestSCMBranchButtonsNoRemote(t *testing.T) {
	skipIfShort(t)
	a, tt := openGitFixture(t)
	var toasts []string
	a.toast = func(m string) { toasts = append(toasts, m) }

	if err := tt.Click("Source Control"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		return st != nil && !st.NotRepo && st.Branch != ""
	}) {
		t.Fatalf("git status never loaded: %+v", a.gitState.status.Peek())
	}
	for _, label := range []string{"Fetch", "Pull", "Push"} {
		if !tt.HasText(label) {
			t.Fatalf("branch button %q missing; texts=%q", label, tt.Texts())
		}
	}
	// Order in the panel: branch name, then the commit card's Commit
	// button, then the Fetch/Pull/Push footer under the card.
	texts := tt.Texts()
	branchIdx := indexOfText(texts, a.gitState.status.Peek().Branch)
	commitIdx := indexOfText(texts, "Commit")
	fetchIdx := indexOfText(texts, "Fetch")
	pullIdx := indexOfText(texts, "Pull")
	pushIdx := indexOfText(texts, "Push")
	if !(branchIdx >= 0 && commitIdx > branchIdx && fetchIdx > commitIdx && pullIdx > fetchIdx && pushIdx > pullIdx) {
		t.Fatalf("Fetch/Pull/Push not below commit card: branch=%d commit=%d fetch=%d pull=%d push=%d texts=%q", branchIdx, commitIdx, fetchIdx, pullIdx, pushIdx, texts)
	}
	before := a.gitState.status.Peek()
	if err := tt.Click("Pull"); err != nil {
		t.Fatal(err)
	}
	if !pollUntil(tt, func() bool {
		for _, m := range toasts {
			if strings.Contains(m, "no remote") {
				return true
			}
		}
		return false
	}) {
		t.Fatalf("Pull without a remote did not report it; toasts=%q", toasts)
	}
	if !pollUntil(tt, func() bool { return a.gitState.busy.Peek() == "" }) {
		t.Fatalf("gitBusy stuck at %q", a.gitState.busy.Peek())
	}
	after := a.gitState.status.Peek()
	if after == nil || after.NotRepo || after.Branch != before.Branch {
		t.Fatalf("status changed after failed Pull: before=%+v after=%+v", before, after)
	}
	if ok, _ := statusOf(a, "untracked.go"); !ok {
		t.Fatal("untracked.go vanished from status after failed Pull")
	}
}

// Clicking the branch name opens the branch list; choosing a local
// branch checks it out and refreshes the panel.
func TestSCMBranchSwitch(t *testing.T) {
	skipIfShort(t)
	a, tt := openGitFixture(t)
	dir := a.proj.T.RootAbs()
	cmd := procutil.NoWindow(exec.Command("git", "-C", dir, "branch", "feature"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git branch: %v\n%s", err, out)
	}

	if err := tt.Click("Source Control"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		return st != nil && !st.NotRepo && st.Branch != ""
	}) {
		t.Fatalf("git status never loaded: %+v", a.gitState.status.Peek())
	}
	baseBranch := a.gitState.status.Peek().Branch
	if err := tt.Click(baseBranch); err != nil {
		t.Fatal(err)
	}
	if !pollUntil(tt, func() bool { return a.gitState.branchPanel.Peek() && branchShown(a, "feature") }) {
		t.Fatalf("branch panel did not list feature; open=%v branches=%+v", a.gitState.branchPanel.Peek(), a.gitState.branches.Peek())
	}
	if err := tt.Click("feature"); err != nil {
		t.Fatal(err)
	}
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		return st != nil && st.Branch == "feature"
	}) {
		t.Fatalf("checkout did not switch the branch; status=%+v", a.gitState.status.Peek())
	}
}

// Hovering a COMMITS row or self-labeled SCM button must not pop a
// redundant tooltip bubble.
func TestSCMCommitRowAndButtonsNoNoisyTooltips(t *testing.T) {
	a, tt := openGitFixture(t)
	if err := tt.Click("Source Control"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if !pollUntil(tt, func() bool { return len(a.gitState.commits.Peek()) > 0 }) {
		t.Fatal("commits never loaded")
	}
	c := a.gitState.commits.Peek()[0]
	if err := tt.Hover(c.Short + " " + c.Subject); err != nil {
		t.Fatalf("hover commit row: %v", err)
	}
	tt.Advance(time.Second)
	if tt.HasText(c.Short + " · " + c.Author) {
		t.Fatalf("commit row still popped noisy tooltip; texts=%q", tt.Texts())
	}
	if err := tt.Hover("Fetch"); err != nil {
		t.Fatalf("hover Fetch: %v", err)
	}
	tt.Advance(time.Second)
	if tt.HasText("Fetch from all remotes") {
		t.Fatalf("Fetch button still popped redundant tooltip; texts=%q", tt.Texts())
	}
}

func branchShown(a *App, name string) bool {
	for _, b := range a.gitState.branches.Peek() {
		if b.Name == name {
			return true
		}
	}
	return false
}

func writeFile(path, content string) error {
	return os.WriteFile(path, []byte(content), 0o644)
}
