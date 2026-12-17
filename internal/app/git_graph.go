package app

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"vsgo/internal/gitsvc"
)

// sameLogCommits compares the log without the old comparable-only
// slices.Equal, which Parents (a slice) rules out.
func sameLogCommits(x, y []gitsvc.LogCommit) bool {
	if len(x) != len(y) {
		return false
	}
	for i := range x {
		a, b := x[i], y[i]
		if a.Hash != b.Hash || a.Short != b.Short || a.Author != b.Author ||
			a.Date != b.Date || a.Subject != b.Subject || !slices.Equal(a.Parents, b.Parents) {
			return false
		}
	}
	return true
}

// commitListModel is the memoized COMMITS list input: the log and its
// derived lane geometry, recomputed only when the log changes.
type commitListModel struct {
	commits []gitsvc.LogCommit
	graph   []gitGraphRow
	lanes   int
}

func buildCommitListModel(commits []gitsvc.LogCommit) commitListModel {
	graph := gitGraphRows(commits)
	lanes := 1
	for _, g := range graph {
		if g.Lanes > lanes {
			lanes = g.Lanes
		}
	}
	if lanes > 6 {
		lanes = 6
	}
	return commitListModel{commits: commits, graph: graph, lanes: lanes}
}

// gitGraphRow is one commit's lane geometry in the SCM history graph.
// Slots are stable: a lane keeps its x while it lives, and a new parent
// takes the commit's freed slot or the first free one, so pass-through
// lines never shift sideways.
type gitGraphRow struct {
	Lane    int    // the commit's slot
	Lanes   int    // slots allocated when the row was built
	Before  []bool // slot occupied entering the row
	After   []bool // slot occupied leaving the row
	Parents []int  // parent slots, newest first
}

// gitGraphRows assigns lanes for a newest-first commit list. A parent
// outside the list (truncated history) keeps its lane open, drawing the
// line toward commits not shown.
func gitGraphRows(commits []gitsvc.LogCommit) []gitGraphRow {
	rows := make([]gitGraphRow, len(commits))
	var lanes []string
	for i, c := range commits {
		idx := -1
		for j, h := range lanes {
			if h == c.Hash {
				idx = j
				break
			}
		}
		before := make([]bool, len(lanes))
		for j, h := range lanes {
			before[j] = h != ""
		}
		if idx < 0 {
			for j, h := range lanes {
				if h == "" {
					idx = j
					break
				}
			}
			if idx < 0 {
				idx = len(lanes)
				lanes = append(lanes, "")
				before = append(before, false)
			}
		}
		lane := idx
		lanes[idx] = ""
		var parents []int
		for _, p := range c.Parents {
			if p == "" {
				continue
			}
			at := -1
			for j, h := range lanes {
				if h == p {
					at = j
					break
				}
			}
			if at < 0 {
				at = lane
				if lanes[at] != "" {
					at = -1
					for j, h := range lanes {
						if h == "" {
							at = j
							break
						}
					}
				}
				if at < 0 {
					at = len(lanes)
					lanes = append(lanes, "")
				}
				lanes[at] = p
			}
			parents = append(parents, at)
		}
		after := make([]bool, len(lanes))
		for j, h := range lanes {
			after[j] = h != ""
		}
		rows[i] = gitGraphRow{Lane: lane, Lanes: len(lanes), Before: before, After: after, Parents: parents}
	}
	return rows
}

// gitGraphCell is the fixed-width painted column before the hash.
func gitGraphCell(g gitGraphRow, lanes int) {
	ui.Box().Style(s.Width(float32(lanes*10+8)), s.Height(24), s.NoShrink(true), s.Overflow(s.Clip)).
		Draw(func(p *ui.Painter, r ui.Rect) { drawGitGraph(p, r, g) })
}

func drawGitGraph(p *ui.Painter, r ui.Rect, g gitGraphRow) {
	const gap = 10
	x := func(i int) float32 { return r.X + 5 + float32(i)*gap }
	mid := r.Y + r.H/2
	t := p.Theme()
	palette := [...]s.Color{t.Accent, t.Success, t.Warning, t.Danger, t.TextMuted}
	col := func(i int) s.Color { return palette[i%len(palette)] }

	for i := 0; i < g.Lanes; i++ {
		if i == g.Lane || i >= len(g.Before) || i >= len(g.After) {
			continue
		}
		if g.Before[i] && g.After[i] {
			p.Line(x(i), r.Y, x(i), r.Y+r.H, 1.5, col(i))
		}
	}
	if g.Lane < len(g.Before) && g.Before[g.Lane] {
		p.Line(x(g.Lane), r.Y, x(g.Lane), mid, 1.5, col(g.Lane))
	}
	for _, pi := range g.Parents {
		p.Line(x(g.Lane), mid, x(pi), r.Y+r.H, 1.5, col(g.Lane))
	}
	p.Fill(ui.Rect{X: x(g.Lane) - 3, Y: mid - 3, W: 6, H: 6}, col(g.Lane), 3)
}
