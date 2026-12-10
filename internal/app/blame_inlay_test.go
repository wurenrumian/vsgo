package app

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/gitsvc"
)

// relativeAgo buckets (T-0063): minutes/hours/yesterday/days/weeks/
// months(30d)/years, English copy in the framework-example shape.
func TestRelativeAgoBuckets(t *testing.T) {
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		ago  time.Duration
		want string
	}{
		{10 * time.Second, "just now"},
		{-time.Hour, "just now"}, // clock skew future
		{time.Minute, "1 minute ago"},
		{59 * time.Minute, "59 minutes ago"},
		{time.Hour, "1 hour ago"},
		{5 * time.Hour, "5 hours ago"},
		{24 * time.Hour, "yesterday"},
		{47 * time.Hour, "yesterday"},
		{48 * time.Hour, "2 days ago"},
		{6 * 24 * time.Hour, "6 days ago"},
		{7 * 24 * time.Hour, "1 week ago"},
		{21 * 24 * time.Hour, "3 weeks ago"},
		{30 * 24 * time.Hour, "1 month ago"},
		{60 * 24 * time.Hour, "2 months ago"},
		{364 * 24 * time.Hour, "12 months ago"},
		{365 * 24 * time.Hour, "1 year ago"},
		{800 * 24 * time.Hour, "2 years ago"},
	}
	for _, c := range cases {
		if got := relativeAgo(now.Add(-c.ago), now); got != c.want {
			t.Errorf("relativeAgo(-%v) = %q, want %q", c.ago, got, c.want)
		}
	}
}

// blameInlaysFor: three fake rows, one with an empty subject (the
// merge/not-committed shape) skipped; offsets land on each line's
// end; text carries author, relative time and subject.
func TestBlameInlaysForSkipsEmptySummary(t *testing.T) {
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	buf := editor.NewBuffer("one\ntwo\nthree\n")
	lines := []gitsvc.BlameLine{
		{Line: 1, Author: "Alice", Time: now.Add(-2 * 30 * 24 * time.Hour), Summary: "first subject"},
		{Line: 2, Author: "Bob", Time: now.Add(-time.Hour), Summary: ""},
		{Line: 3, Author: "Carol", Time: now.Add(-90 * time.Second), Summary: "third subject"},
		{Line: 9, Author: "Dan", Time: now, Summary: "past EOF skipped"},
	}
	got := blameInlaysFor(lines, buf.Snapshot(), now)
	if len(got) != 2 {
		t.Fatalf("inlays = %d (%+v), want 2", len(got), got)
	}
	// "one\n" ends at 3; "three" starts at 8 and ends at 13.
	if got[0].Offset != 3 || got[1].Offset != 13 {
		t.Fatalf("offsets = %d, %d, want 3, 13", got[0].Offset, got[1].Offset)
	}
	if !got[0].Trailing || got[0].Ellipsis != "…" {
		t.Fatalf("trailing/ellipsis = %v/%q, want true/…", got[0].Trailing, got[0].Ellipsis)
	}
	if want := "  Alice, 2 months ago • first subject"; got[0].Text != want {
		t.Fatalf("inlay[0].Text = %q, want %q", got[0].Text, want)
	}
	if want := "  Carol, 1 minute ago • third subject"; got[1].Text != want {
		t.Fatalf("inlay[1].Text = %q, want %q", got[1].Text, want)
	}
}

// Loading blame tails every committed line of the active doc;
// closing the panel clears the tail, and editing the doc clears it
// too (the panel then reads as the dirty committed-version note).
func TestBlameInlaysLifecycle(t *testing.T) {
	a, tt, _ := openBlameApp(t)
	d := a.openRel("blame.go", nil, false)
	if d == nil {
		t.Fatal("openRel blame.go = nil")
	}
	tt.Advance(200 * time.Millisecond)
	a.blameFile("blame.go")
	if !pollUntil(tt, func() bool { return a.gitState.blameInlayRel == "blame.go" && len(a.gitState.blameInlays) == 3 }) {
		t.Fatalf("inlays never applied: rel=%q n=%d lines=%v err=%q",
			a.gitState.blameInlayRel, len(a.gitState.blameInlays), a.gitState.blameLines.Peek(), a.gitState.blameErr.Peek())
	}
	for _, in := range a.gitState.blameInlays {
		if !strings.Contains(in.Text, "•") || !(strings.Contains(in.Text, "Alice") || strings.Contains(in.Text, "Bob")) {
			t.Fatalf("unexpected inlay text %q", in.Text)
		}
	}
	// Edit the doc via real input: the tail must clear.
	tt.Type("x")
	if !pollUntil(tt, func() bool { return a.gitState.blameInlays == nil && a.gitState.blameInlayRel == "" }) {
		t.Fatalf("inlays not cleared after edit: rel=%q n=%d", a.gitState.blameInlayRel, len(a.gitState.blameInlays))
	}
	if !a.gitState.blameDirty.Peek() {
		t.Error("blameDirty = false after edit, want true (committed-version note)")
	}
	// Re-blame (panel reload), then close via the panel's own path.
	a.blameFile("blame.go")
	if !pollUntil(tt, func() bool { return len(a.gitState.blameInlays) == 3 }) {
		t.Fatalf("inlays not re-applied: n=%d err=%q", len(a.gitState.blameInlays), a.gitState.blameErr.Peek())
	}
	a.closeBlamePanel()
	if a.gitState.blameOpen.Peek() {
		t.Error("showBlame still true after closeBlamePanel")
	}
	if a.gitState.blameInlayRel != "" || a.gitState.blameInlays != nil {
		t.Errorf("inlays not cleared on panel close: rel=%q n=%d", a.gitState.blameInlayRel, len(a.gitState.blameInlays))
	}
}
