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
// history and waits for its stat card (T-0042).
func openCommitCard(t *testing.T, a *App, tt *ui.Tester) {
	t.Helper()
	if err := tt.Click("Source Control"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(150 * time.Millisecond)
	if !pollUntil(tt, func() bool { return len(a.commits.Peek()) > 0 }) {
		t.Fatalf("commits never loaded")
	}
	if err := tt.Click("init"); err != nil {
		t.Fatal(err)
	}
	if !pollUntil(tt, func() bool { return strings.Contains(a.commitStat.Peek(), "init") }) {
		t.Fatalf("commit click did not show stats: %q", a.commitStat.Peek())
	}
	if !tt.HasText("Files (2)") {
		t.Fatalf("commit card missing before switch; texts=%q", tt.Texts())
	}
}

// T-0042: the commit card must not outlive the SCM view. Switching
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
		if a.commitStat.Peek() != "" {
			t.Fatalf("commitStat survived switch to %s: %q", view, a.commitStat.Peek())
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
	if !pollUntil(tt, func() bool { return len(a.commits.Peek()) > 0 }) {
		t.Fatalf("commits never reloaded")
	}
	tt.Advance(150 * time.Millisecond)
	if a.commitStat.Peek() != "" || tt.HasText("Files (2)") {
		t.Fatalf("commit card revived on return to git view; stat=%q texts=%q", a.commitStat.Peek(), tt.Texts())
	}
	// ...but a fresh click reopens it.
	openCommitCard(t, a, tt)
}

// T-0042: switching projects dismisses the previous project's card.
func TestCommitCardClearedOnProjectSwitch(t *testing.T) {
	skipIfShort(t)
	t.Setenv("VSGO_SETTINGS", filepath.Join(t.TempDir(), "settings.json"))
	a, tt := openGitFixture(t)
	openCommitCard(t, a, tt)
	if a.commitStatProject == "" {
		t.Fatalf("commitStatProject not recorded at open")
	}

	lt, err := transport.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a.openProject(lt)
	tt.Advance(200 * time.Millisecond)
	if a.commitStat.Peek() != "" || a.commitStatProject != "" {
		t.Fatalf("commit card survived project switch; stat=%q project=%q", a.commitStat.Peek(), a.commitStatProject)
	}
	if tt.HasText("Files (2)") {
		t.Fatalf("commit card still rendered after project switch; texts=%q", tt.Texts())
	}
}
