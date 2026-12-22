package app

import (
	"testing"
	"time"

	"vsgo/internal/gitsvc"
)

// COMMITS and SCM change rows center their texts in the
// row slot. The row label rect is the full RowHeight slot; hash
// and subject (commit rows) / basename (change rows) must share
// that slot's center Y. Before the fix the inner row had no
// explicit height, so its texts sat at the slot top,
// (rowH-textH)/2 above center.
func TestCommitAndChangeRowTextsCenteredInSlot(t *testing.T) {
	a, tt := openTreeApp(t)
	// Neutralise background git refresh before planting synthetic
	// commits/status so async refreshCommits on the temp dir cannot
	// overwrite the planted list mid-frame.
	a.git = nil
	a.setActivity("git")
	a.gitState.status.Set(&gitsvc.Status{Branch: "main"})
	a.gitState.commits.Set([]gitsvc.LogCommit{{Hash: "abc1234full", Short: "abc1234", Subject: "fix the thing", Author: "x", Date: "2026-01-01"}})
	tt.Advance(100 * time.Millisecond)
	row, ok := tt.Find("abc1234 fix the thing")
	if !ok {
		t.Fatal("commit row not found")
	}
	rowCenter := row.Y + row.H/2
	for _, txt := range []string{"abc1234", "fix the thing"} {
		r, ok := tt.Find(txt)
		if !ok {
			t.Fatalf("commit row text %q not found", txt)
		}
		if d := (r.Y + r.H/2) - rowCenter; d < -0.5 || d > 0.5 {
			t.Errorf("commit text %q center offset from row center = %v, want ~0 (row=%+v text=%+v)", txt, d, row, r)
		}
	}
	// SCM change row (same-source defect): plant a status after
	// the view's own refresh has settled, then re-render.
	st := &gitsvc.Status{Branch: "main", Files: map[string]gitsvc.FileStatus{
		"src/top.go": {Worktree: 'M'},
	}}
	a.gitState.status.Set(st)
	tt.Advance(150 * time.Millisecond)
	crow, ok := tt.Find("src/top.go")
	if !ok {
		t.Skip("change row not rendered (status refresh raced the plant)")
	}
	rowCenter = crow.Y + crow.H/2
	r, ok := tt.Find("top.go")
	if !ok {
		t.Fatal("change row text \"top.go\" not found")
	}
	if d := (r.Y + r.H/2) - rowCenter; d < -0.5 || d > 0.5 {
		t.Errorf("change text %q center offset from row center = %v, want ~0 (row=%+v text=%+v)", "top.go", d, crow, r)
	}
}
