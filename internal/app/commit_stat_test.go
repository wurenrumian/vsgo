package app

import (
	"testing"

	"vsgo/internal/gitsvc"
)

// T-0033 follow-up / SCM: parseCommitStat lifts the header and the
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
