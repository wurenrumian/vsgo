package app

import (
	"slices"
	"strings"
	"sync/atomic"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"vsgo/internal/gitsvc"
)

// sameLogCommits compares the log including parents and ref decorations.
func sameLogCommits(x, y []gitsvc.LogCommit) bool {
	if len(x) != len(y) {
		return false
	}
	for i := range x {
		a, b := x[i], y[i]
		if a.Hash != b.Hash || a.Short != b.Short || a.Author != b.Author ||
			a.Date != b.Date || a.Subject != b.Subject ||
			!slices.Equal(a.Parents, b.Parents) || !slices.Equal(a.Refs, b.Refs) {
			return false
		}
	}
	return true
}

var commitListModelSeq atomic.Uint64

// foldedCommit holds the lowercased search haystack for one commit, built
// once per log load instead of on every filter keystroke.
type foldedCommit struct {
	subject string
	author  string
	hash    string
	short   string
	refs    []string
}

func foldCommit(c gitsvc.LogCommit) foldedCommit {
	refs := make([]string, len(c.Refs))
	for i, r := range c.Refs {
		refs[i] = strings.ToLower(r.Name)
	}
	return foldedCommit{
		subject: strings.ToLower(c.Subject),
		author:  strings.ToLower(c.Author),
		hash:    strings.ToLower(c.Hash),
		short:   strings.ToLower(c.Short),
		refs:    refs,
	}
}

func foldedCommitMatches(f foldedCommit, q string) bool {
	if strings.Contains(f.subject, q) || strings.Contains(f.author, q) ||
		strings.Contains(f.hash, q) || strings.Contains(f.short, q) {
		return true
	}
	for _, ref := range f.refs {
		if strings.Contains(ref, q) {
			return true
		}
	}
	return false
}

// commitListModel is the memoized COMMITS / Git Graph input: the log and its
// derived lane geometry, recomputed only when the log changes.
type commitListModel struct {
	commits   []gitsvc.LogCommit
	folded    []foldedCommit
	graph     []gitGraphRow
	hashIndex map[string]int
	lanes     int
	rev       uint64
}

func buildCommitListModel(commits []gitsvc.LogCommit) commitListModel {
	folded := make([]foldedCommit, len(commits))
	for i, c := range commits {
		folded[i] = foldCommit(c)
	}
	return buildCommitListModelFolded(commits, folded)
}

func buildCommitListModelFolded(commits []gitsvc.LogCommit, folded []foldedCommit) commitListModel {
	graph := gitGraphRows(commits)
	hashIndex := make(map[string]int, len(commits))
	for i, c := range commits {
		if _, seen := hashIndex[c.Hash]; !seen {
			hashIndex[c.Hash] = i
		}
	}
	lanes := 1
	for _, g := range graph {
		if g.Lanes > lanes {
			lanes = g.Lanes
		}
	}
	if lanes > 8 {
		lanes = 8
	}
	return commitListModel{
		commits:   commits,
		folded:    folded,
		graph:     graph,
		hashIndex: hashIndex,
		lanes:     lanes,
		rev:       commitListModelSeq.Add(1),
	}
}

// filterCommitListModel narrows a pre-folded model by query and rebuilds only
// the graph for the matching subset; an empty query returns the base model.
func filterCommitListModel(base commitListModel, query string) commitListModel {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" || len(base.commits) == 0 {
		return base
	}
	folded := base.folded
	if len(folded) != len(base.commits) {
		folded = make([]foldedCommit, len(base.commits))
		for i, c := range base.commits {
			folded[i] = foldCommit(c)
		}
	}
	idx := make([]int, 0, len(base.commits))
	for i := range base.commits {
		if foldedCommitMatches(folded[i], q) {
			idx = append(idx, i)
		}
	}
	if len(idx) == len(base.commits) {
		return base
	}
	commits := make([]gitsvc.LogCommit, len(idx))
	matched := make([]foldedCommit, len(idx))
	for j, i := range idx {
		commits[j] = base.commits[i]
		matched[j] = folded[i]
	}
	return buildCommitListModelFolded(commits, matched)
}

// gitGraphSeg is one half-row directed segment from lane From to lane To,
// carrying a stable branch color index and unique lineage ID.
type gitGraphSeg struct {
	From  int
	To    int
	Color int
	Line  int
}

// gitGraphRow is one commit's lane geometry in the SCM and Git Graph views.
// Slots are stable: a lane keeps its x while it lives, and a new parent
// takes the commit's freed slot or the first free one, so pass-through
// lines never shift sideways.
type gitGraphRow struct {
	Lane    int           // the commit's slot
	Lanes   int           // slots allocated when the row was built
	Color   int           // commit lineage color index (0..7)
	Line    int           // unique lineage ID for branch-focus highlighting
	Before  []bool        // slot occupied entering the row
	After   []bool        // slot occupied leaving the row
	Parents []int         // parent slots, newest first
	Up      []gitGraphSeg // upper half-row segments (top edge -> mid)
	Down    []gitGraphSeg // lower half-row segments (mid -> bottom edge)
	IsHead  bool          // commit has HEAD / detached HEAD ref
	IsMerge bool          // commit has >1 parent
}

type graphLaneSlot struct {
	waiting string
	color   int
	line    int
}

const gitGraphColorCount = 8

// gitGraphRows assigns stable lanes, lineage IDs, colors, and up/down half-row
// segments for a newest-first commit list (Winc-inspired DAG layout). A parent
// outside the list keeps its lane open toward commits not yet loaded.
func gitGraphRows(commits []gitsvc.LogCommit) []gitGraphRow {
	rows := make([]gitGraphRow, len(commits))
	var lanes []graphLaneSlot
	nextColor := 0
	nextLine := 1
	allocLine := func() (int, int) {
		c := nextColor % gitGraphColorCount
		nextColor++
		l := nextLine
		nextLine++
		return c, l
	}
	freeLane := func() int {
		for j, slot := range lanes {
			if slot.waiting == "" {
				return j
			}
		}
		lanes = append(lanes, graphLaneSlot{})
		return len(lanes) - 1
	}

	for i, c := range commits {
		var waiting []int
		for j, slot := range lanes {
			if slot.waiting == c.Hash {
				waiting = append(waiting, j)
			}
		}
		before := make([]bool, len(lanes))
		for j, slot := range lanes {
			before[j] = slot.waiting != ""
		}

		var lane, color, line int
		if len(waiting) > 0 {
			lane = waiting[0]
			color = lanes[lane].color
			line = lanes[lane].line
		} else {
			lane = freeLane()
			if lane >= len(before) {
				before = append(before, false)
			}
			color, line = allocLine()
		}

		// Upper half-row: every active lane waiting on this commit converges
		// into its dot; every other active lane passes straight through.
		var up []gitGraphSeg
		for j, slot := range lanes {
			if slot.waiting == "" {
				continue
			}
			to := j
			if slot.waiting == c.Hash {
				to = lane
			}
			up = append(up, gitGraphSeg{From: j, To: to, Color: slot.color, Line: slot.line})
		}

		// Clear every lane that converged into this commit.
		for _, j := range waiting {
			lanes[j] = graphLaneSlot{}
		}

		var parents []int
		var down []gitGraphSeg
		// Pass-through lanes from upper half continue straight down.
		for _, seg := range up {
			if seg.From == seg.To && seg.To != lane {
				down = append(down, seg)
			}
		}

		for pi, p := range c.Parents {
			if p == "" {
				continue
			}
			at := -1
			for j, slot := range lanes {
				if slot.waiting == p {
					at = j
					break
				}
			}
			var segColor, segLine int
			if at >= 0 {
				segColor = lanes[at].color
				segLine = lanes[at].line
			} else {
				if pi == 0 && lanes[lane].waiting == "" {
					at = lane
					segColor, segLine = color, line
				} else {
					at = freeLane()
					segColor, segLine = allocLine()
				}
				lanes[at] = graphLaneSlot{waiting: p, color: segColor, line: segLine}
			}
			parents = append(parents, at)
			down = append(down, gitGraphSeg{From: lane, To: at, Color: segColor, Line: segLine})
		}

		after := make([]bool, len(lanes))
		for j, slot := range lanes {
			after[j] = slot.waiting != ""
		}
		isHead := false
		for _, ref := range c.Refs {
			if ref.Kind == gitsvc.RefHead || ref.Kind == gitsvc.RefDetached {
				isHead = true
				break
			}
		}
		rows[i] = gitGraphRow{
			Lane:    lane,
			Lanes:   len(lanes),
			Color:   color,
			Line:    line,
			Before:  before,
			After:   after,
			Parents: parents,
			Up:      up,
			Down:    down,
			IsHead:  isHead,
			IsMerge: len(c.Parents) > 1,
		}
	}
	return rows
}

// 8-color vibrant, theme-aware Git Graph lane palette.
var gitGraphPalette = [gitGraphColorCount]s.Color{
	s.LightDark(s.Hex("#2563eb"), s.Hex("#58a6ff")), // blue
	s.LightDark(s.Hex("#16a34a"), s.Hex("#3fb950")), // green
	s.LightDark(s.Hex("#d97706"), s.Hex("#d29922")), // amber
	s.LightDark(s.Hex("#9333ea"), s.Hex("#bc8cff")), // purple
	s.LightDark(s.Hex("#e11d48"), s.Hex("#f778ba")), // rose
	s.LightDark(s.Hex("#0891b2"), s.Hex("#39c5cf")), // cyan
	s.LightDark(s.Hex("#ea580c"), s.Hex("#f0883e")), // orange
	s.LightDark(s.Hex("#4f46e5"), s.Hex("#8b949e")), // indigo/slate
}

func gitLaneColor(idx int, faded bool) s.Color {
	col := gitGraphPalette[((idx%gitGraphColorCount)+gitGraphColorCount)%gitGraphColorCount]
	if !faded {
		return col
	}
	return s.LightDark(s.RGBA(120, 125, 135, 0.28), s.RGBA(160, 170, 185, 0.24))
}

// gitGraphCell is the compact painted column in the SCM sidebar COMMITS list.
func gitGraphCell(g gitGraphRow, lanes int) {
	maxLanes := min(lanes, 6)
	ui.Box().Style(s.Width(float32(maxLanes*11+8)), s.Height(24), s.NoShrink(true), s.Overflow(s.Clip)).
		Draw(func(p *ui.Painter, r ui.Rect) { drawGitGraphStyled(p, r, g, maxLanes, 11, 1.75, 0, colSidebarBG) })
}

// gitGraphWideCell is the full-sized curved graph column in the Git Graph tab.
// It resolves the commit's row by hash at paint time and repaints reactively
// when sel or the graph model changes without rebuilding rows.
func gitGraphWideCell(hash string, rowH float32, sel *ui.Signal[string], modelSig func() commitListModel, modelPeek func() commitListModel) {
	const step = float32(14)
	widthFn := func() float32 {
		lanes := min(max(modelSig().lanes, 1), 8)
		return float32(lanes)*step + 10
	}
	cell := ui.Box().Style(s.Width(widthFn), s.Height(rowH), s.NoShrink(true), s.Overflow(s.Clip))
	cell.Draw(func(p *ui.Painter, r ui.Rect) {
		m := modelPeek()
		idx, ok := m.hashIndex[hash]
		if !ok || idx < 0 || idx >= len(m.graph) {
			return
		}
		selHash := ""
		if sel != nil {
			selHash = sel.Peek()
		}
		maxLanes := min(max(m.lanes, 1), 8)
		focusLine := gitGraphFocusLine(m, selHash)
		drawGitGraphStyled(p, r, m.graph[idx], maxLanes, step, 2.0, focusLine, colEditorBG)
	})
	if sel != nil {
		ui.Watch(func() string { return sel.Get() }, func(_, _ string) { cell.Repaint() })
	}
	ui.Watch(func() uint64 { return modelSig().rev }, func(_, _ uint64) { cell.Repaint() })
}

// drawGitGraphStyled paints rounded-corner lane curves (Winc lane_edge style),
// pass-through lines, HEAD hollow ring, merge commit node, and optional
// lineage focus highlighting.
func drawGitGraphStyled(p *ui.Painter, r ui.Rect, g gitGraphRow, maxLanes int, step, strokeW float32, focusLine int, holeBG s.Color) {
	if maxLanes < 1 {
		maxLanes = 1
	}
	laneX := func(i int) float32 {
		if i >= maxLanes {
			i = maxLanes - 1
		}
		if i < 0 {
			i = 0
		}
		return r.X + step/2 + 2 + float32(i)*step
	}
	mid := r.Y + r.H/2
	cornerR := min(step*0.48, r.H*0.36)
	faded := func(line int) bool {
		return focusLine > 0 && line != focusLine
	}
	beyond := func(seg gitGraphSeg) bool {
		return seg.From >= maxLanes && seg.To >= maxLanes
	}

	// Paint faded lanes underneath highlighted lanes so active lineage always stays crisp on top.
	for _, passFaded := range []bool{true, false} {
		for _, seg := range g.Up {
			if beyond(seg) || faded(seg.Line) != passFaded {
				continue
			}
			strokeGraphEdge(p, laneX(seg.From), r.Y, laneX(seg.To), mid, cornerR, true, strokeW, gitLaneColor(seg.Color, passFaded))
		}
		for _, seg := range g.Down {
			if beyond(seg) || faded(seg.Line) != passFaded {
				continue
			}
			strokeGraphEdge(p, laneX(seg.From), mid, laneX(seg.To), r.Y+r.H, cornerR, false, strokeW, gitLaneColor(seg.Color, passFaded))
		}
	}

	cx := laneX(g.Lane)
	dotCol := gitLaneColor(g.Color, faded(g.Line))
	switch {
	case g.IsHead:
		// HEAD: larger hollow ring.
		rad := float32(4.5)
		p.Fill(ui.Rect{X: cx - rad, Y: mid - rad, W: rad * 2, H: rad * 2}, dotCol, rad)
		hole := rad - strokeW
		if hole > 0.8 {
			p.Fill(ui.Rect{X: cx - hole, Y: mid - hole, W: hole * 2, H: hole * 2}, holeBG, hole)
		}
	case g.IsMerge:
		// Merge commit: outer ring + compact inner dot.
		rad := float32(3.8)
		p.Fill(ui.Rect{X: cx - rad, Y: mid - rad, W: rad * 2, H: rad * 2}, dotCol, rad)
		hole := float32(2.1)
		p.Fill(ui.Rect{X: cx - hole, Y: mid - hole, W: hole * 2, H: hole * 2}, holeBG, hole)
		core := float32(1.1)
		p.Fill(ui.Rect{X: cx - core, Y: mid - core, W: core * 2, H: core * 2}, dotCol, core)
	default:
		rad := float32(3.25)
		p.Fill(ui.Rect{X: cx - rad, Y: mid - rad, W: rad * 2, H: rad * 2}, dotCol, rad)
	}
}

// strokeGraphEdge draws one half-row graph edge: straight vertical for same
// lane, or a smooth quadratic rounded corner when changing lanes.
func strokeGraphEdge(p *ui.Painter, ax, ay, bx, by, cornerR float32, intoDot bool, strokeW float32, col s.Color) {
	dx := bx - ax
	if dx > -0.5 && dx < 0.5 {
		p.Line(ax, ay, bx, by, strokeW, col)
		return
	}
	absDX := dx
	side := float32(1)
	if absDX < 0 {
		absDX = -absDX
		side = -1
	}
	dy := by - ay
	if dy < 0 {
		dy = -dy
	}
	r := min(cornerR, min(absDX, dy))
	var path ui.Path
	path.MoveTo(ax, ay)
	if intoDot {
		// Vertical down to corner, round smoothly into horizontal toward commit dot.
		path.LineTo(ax, by-r)
		path.QuadTo(ax, by, ax+side*r, by)
		path.LineTo(bx, by)
	} else {
		// Horizontal out from commit dot, round smoothly into vertical down to parent lane.
		path.LineTo(bx-side*r, ay)
		path.QuadTo(bx, ay, bx, ay+r)
		path.LineTo(bx, by)
	}
	p.StrokePath(&path, strokeW, col)
}
