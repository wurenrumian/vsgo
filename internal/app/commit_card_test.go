package app

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"vsgo/internal/transport"
)

// openCommitCard clicks the fixture's "init" commit in the SCM
// history and waits for its stat card .
func openCommitCard(t *testing.T, a *App, tt *ui.Tester) {
	t.Helper()
	if a.activity.Peek() != "git" || !a.sidebarVisible.Peek() {
		if err := tt.Click("Source Control"); err != nil {
			t.Fatal(err)
		}
	}
	tt.Advance(150 * time.Millisecond)
	if !pollUntil(tt, func() bool { return len(a.gitState.commits.Peek()) > 0 }) {
		t.Fatalf("commits never loaded")
	}
	if err := tt.Click("init"); err != nil {
		t.Fatal(err)
	}
	if !pollUntil(tt, func() bool { return strings.Contains(a.gitState.commitStat.Peek(), "init") }) {
		t.Fatalf("commit click did not show stats: %q", a.gitState.commitStat.Peek())
	}
	if !tt.HasText("Files (2)") {
		t.Fatalf("commit card missing before switch; texts=%q", tt.Texts())
	}
}

// the commit card must not outlive the SCM view. Switching
// to Explorer/Search dismisses it, returning to Source Control does
// not revive it, and clicking a commit again reopens it.
func TestCommitCardDismissedOnViewSwitch(t *testing.T) {
	skipIfShort(t)
	t.Setenv("VSGO_SETTINGS", filepath.Join(t.TempDir(), "settings.json"))
	a, tt := openGitFixture(t)
	openCommitCard(t, a, tt)

	for _, view := range []string{"Explorer", "Search"} {
		// Reopen for the second view (Search test needs a card again).
		if view == "Search" {
			if err := tt.Click("Source Control"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(150 * time.Millisecond)
			openCommitCard(t, a, tt)
		}
		if err := tt.Click(view); err != nil {
			t.Fatalf("click %s: %v; texts=%q", view, err, tt.Texts())
		}
		tt.Advance(200 * time.Millisecond)
		if a.gitState.commitStat.Peek() != "" {
			t.Fatalf("commitStat survived switch to %s: %q", view, a.gitState.commitStat.Peek())
		}
		if tt.HasText("Files (2)") {
			t.Fatalf("commit card still rendered in %s view; texts=%q", view, tt.Texts())
		}
	}

	// Back in Source Control the old card must not resurrect...
	if err := tt.Click("Source Control"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(200 * time.Millisecond)
	if !pollUntil(tt, func() bool { return len(a.gitState.commits.Peek()) > 0 }) {
		t.Fatalf("commits never reloaded")
	}
	tt.Advance(150 * time.Millisecond)
	if a.gitState.commitStat.Peek() != "" || tt.HasText("Files (2)") {
		t.Fatalf("commit card revived on return to git view; stat=%q texts=%q", a.gitState.commitStat.Peek(), tt.Texts())
	}
	// ...but a fresh click reopens it.
	openCommitCard(t, a, tt)
}

// switching projects dismisses the previous project's card.
func TestCommitCardClearedOnProjectSwitch(t *testing.T) {
	skipIfShort(t)
	t.Setenv("VSGO_SETTINGS", filepath.Join(t.TempDir(), "settings.json"))
	a, tt := openGitFixture(t)
	openCommitCard(t, a, tt)
	if a.gitState.commitStatProject == "" {
		t.Fatalf("commitStatProject not recorded at open")
	}

	lt, err := transport.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a.openProject(lt)
	tt.Advance(200 * time.Millisecond)
	if a.gitState.commitStat.Peek() != "" || a.gitState.commitStatProject != "" {
		t.Fatalf("commit card survived project switch; stat=%q project=%q", a.gitState.commitStat.Peek(), a.gitState.commitStatProject)
	}
	if tt.HasText("Files (2)") {
		t.Fatalf("commit card still rendered after project switch; texts=%q", tt.Texts())
	}
}

// a click outside the commit card closes it (the
// picker-pattern transparent scrim, which consumes the click:
// the card closes and nothing underneath activates), Esc
// still closes it, and a click on a file row inside the card
// still opens that file's diff.
func TestCommitCardClickOutsideCloses(t *testing.T) {
	skipIfShort(t)
	t.Setenv("VSGO_SETTINGS", filepath.Join(t.TempDir(), "settings.json"))
	a, tt := openGitFixture(t)
	openCommitCard(t, a, tt)

	// Inside click: the first file row opens its diff (and the
	// diff path closes the card, as before the scrim).
	files := a.gitState.commitFiles.Peek()
	if len(files) == 0 {
		t.Fatalf("commit card has no files to click; stat=%q", a.gitState.commitStat.Peek())
	}
	if err := tt.Click(files[0].Path); err != nil {
		t.Fatal(err)
	}
	if !pollUntil(tt, func() bool { return a.gitState.commitDiff.Peek() == files[0].Path }) {
		t.Fatalf("file-row click inside the card did not open its diff; commitDiff=%q texts=%q", a.gitState.commitDiff.Peek(), tt.Texts())
	}
	if a.gitState.commitStat.Peek() != "" {
		t.Fatalf("card still open after diff opened; stat=%q", a.gitState.commitStat.Peek())
	}

	// Reopen, then Esc closes it.
	openCommitCard(t, a, tt)
	tt.Key(0, ui.KeyEscape)
	tt.Advance(150 * time.Millisecond)
	if a.gitState.commitStat.Peek() != "" || tt.HasText("Files (2)") {
		t.Fatalf("Esc did not close the commit card; stat=%q texts=%q", a.gitState.commitStat.Peek(), tt.Texts())
	}

	// Reopen, then a click well below/right of the card (in
	// the editor area the scrim covers) closes it without
	// activating anything underneath.
	openCommitCard(t, a, tt)
	anchor, ok := tt.Find("Files (2)")
	if !ok {
		t.Fatalf("Files anchor not found; texts=%q", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: anchor.X + 590, Y: anchor.Y + 250})
	tt.Advance(150 * time.Millisecond)
	if a.gitState.commitStat.Peek() != "" || tt.HasText("Files (2)") {
		t.Fatalf("click outside the card did not close it; stat=%q texts=%q", a.gitState.commitStat.Peek(), tt.Texts())
	}
	if a.gitState.commitSel.Peek() != "" {
		t.Fatalf("outside click leaked selection state; commitSel=%q", a.gitState.commitSel.Peek())
	}
}

func TestCommitCardNumstat(t *testing.T) {
	skipIfShort(t)
	t.Setenv("VSGO_SETTINGS", filepath.Join(t.TempDir(), "settings.json"))
	a, tt := openGitFixture(t)
	openCommitCard(t, a, tt)
	tt.Advance(150 * time.Millisecond)

	stats := a.gitState.commitNumstat.Peek()
	if len(stats) == 0 {
		t.Fatalf("commitNumstat not landed; stat=%q texts=%q", a.gitState.commitStat.Peek(), tt.Texts())
	}
	// Fixture "init" commit: go.mod 3 lines, main.go 3 lines, no deletions.
	if st := stats["main.go"]; st.Additions != 3 || st.Deletions != 0 {
		t.Fatalf("main.go stat = %+v, want +3 -0 (map %+v)", st, stats)
	}
	if st := stats["go.mod"]; st.Additions != 3 || st.Deletions != 0 {
		t.Fatalf("go.mod stat = %+v, want +3 -0 (map %+v)", st, stats)
	}
	if add, del := commitNumstatTotals(stats); add != 6 || del != 0 {
		t.Fatalf("totals = +%d -%d, want +6 -0", add, del)
	}
	if !tt.HasText("+3") || !tt.HasText("+6") {
		t.Fatalf("card missing per-file/header stats; texts=%q", tt.Texts())
	}
	// Exact node compare: substring HasText("-0") also hits commit dates like 2027-01-01.
	for _, txt := range tt.Texts() {
		if strings.TrimSpace(txt) == "-0" {
			t.Fatalf("zero deletions rendered; texts=%q", tt.Texts())
		}
	}

	a.closeCommitStat()
	tt.Advance(150 * time.Millisecond)
	if got := a.gitState.commitNumstat.Peek(); len(got) != 0 {
		t.Fatalf("commitNumstat survived card close: %+v", got)
	}
}
