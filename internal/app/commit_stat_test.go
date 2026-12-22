package app

import (
	"testing"
	"time"

	"vsgo/internal/gitsvc"
)

// follow-up / SCM: parseCommitStat lifts the header and the
func TestCommitStatClearsStaleAndShowsLoading(t *testing.T) {
	skipIfShort(t)
	a, tt := openGitFixture(t)
	hash := execGit(t, a.proj.T.RootAbs(), false, "rev-parse", "HEAD")
	a.activity.Set("git")
	a.gitState.commitStat.Set("stale subject")
	a.gitState.commitFiles.Set([]gitsvc.CommitFile{{Path: "stale.txt", Status: 'M'}})
	a.gitState.commitStatProject = a.currentProjectID()
	a.gitState.commitStatHash = "stale-hash"

	a.showCommitStat(hash)
	if a.gitState.commitStat.Peek() != "" || len(a.gitState.commitFiles.Peek()) != 0 {
		t.Fatalf("stale commit card data kept: stat=%q files=%+v", a.gitState.commitStat.Peek(), a.gitState.commitFiles.Peek())
	}
	if !a.gitState.commitStatLoading.Peek() || !a.commitStatVisible() {
		t.Fatalf("commit card not loading/visible: loading=%v visible=%v", a.gitState.commitStatLoading.Peek(), a.commitStatVisible())
	}
	if !pollUntil(tt, func() bool {
		return !a.gitState.commitStatLoading.Peek() && a.gitState.commitStatHash == hash &&
			a.gitState.commitStat.Peek() != "" && len(a.gitState.commitFiles.Peek()) > 0
	}) {
		t.Fatalf("commit card never loaded: stat=%q files=%+v", a.gitState.commitStat.Peek(), a.gitState.commitFiles.Peek())
	}
	tt.Advance(100 * time.Millisecond)
	if tt.HasText("stale subject") || tt.HasText("stale.txt") {
		t.Fatalf("stale commit card text still rendered; texts=%q", tt.Texts())
	}
}

// follow-up / SCM: parseCommitStat lifts the header and the
// totals line out of the raw `git show --stat` text; per-file stat
// lines are dropped (the card lists those paths itself).
func TestParseCommitStat(t *testing.T) {
	text := "860d7a1 fix: picker card moved below the breadcrumb\n" +
		"Author: wurenrumian\n" +
		"Date:   2026-12-10\n" +
		"\n" +
		" internal/app/picker.go | 6 ++++--\n" +
		" 1 file changed, 4 insertions(+), 2 deletions(-)\n"
	info := parseCommitStat(text)
	if info.Short != "860d7a1" || info.Subject != "fix: picker card moved below the breadcrumb" {
		t.Errorf("head = %q %q", info.Short, info.Subject)
	}
	if info.Author != "wurenrumian" || info.Date != "2026-12-10" {
		t.Errorf("meta = %q %q", info.Author, info.Date)
	}
	if info.Summary != "1 file changed, 4 insertions(+), 2 deletions(-)" {
		t.Errorf("summary = %q", info.Summary)
	}
	if empty := parseCommitStat(""); empty.Subject != "" || empty.Summary != "" {
		t.Errorf("empty parse = %+v", empty)
	}
	// A stat block without a totals line (possible for empty
	// commits) leaves Summary empty, not garbage.
	noTotals := parseCommitStat("abc1234 empty commit\nAuthor: A\nDate:   2026-01-01\n")
	if noTotals.Summary != "" {
		t.Errorf("noTotals summary = %q, want empty", noTotals.Summary)
	}
	chip := func(b byte) string {
		s, _ := commitFileChip(gitsvc.CommitFile{Status: b})
		return s
	}
	if chip('A') != "A" || chip('M') != "M" || chip('D') != "D" || chip('R') != "R" || chip('C') != "R" {
		t.Errorf("chips wrong: A=%q M=%q D=%q R=%q C=%q", chip('A'), chip('M'), chip('D'), chip('R'), chip('C'))
	}
}
