package app

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
)

const (
	minimapWidth     = 12
	minimapMinLines  = 200
	minimapMinHeight = 100
	// minimapColBudget is how many text columns span the strip width.
	minimapColBudget = 48
)

// minimapBlock is one pixel row's merged span, in text columns.
type minimapBlock struct {
	StartCol int
	EndCol   int // exclusive; EndCol <= StartCol marks an empty row
	Comment  bool
}

// minimapLineBlock maps one line to its span: start is the leading
// indentation (tab = to the next multiple of 4), length is the count of
// non-space characters. Blank lines report ok=false.
func minimapLineBlock(line string) (minimapBlock, bool) {
	indent, length := 0, 0
	rest := line
	for len(rest) > 0 {
		switch rest[0] {
		case ' ':
			indent++
		case '\t':
			indent += 4 - indent%4
		default:
			goto body
		}
		rest = rest[1:]
	}
body:
	if strings.TrimSpace(rest) == "" {
		return minimapBlock{}, false
	}
	for _, r := range rest {
		if r != ' ' && r != '\t' && r != '\r' {
			length++
		}
	}
	comment := false
	for _, p := range []string{"//", "#", "/*", "*", "--", ";", "<!--"} {
		if strings.HasPrefix(rest, p) {
			comment = true
			break
		}
	}
	return minimapBlock{StartCol: indent, EndCol: indent + length, Comment: comment}, true
}

// minimapAggregateLines merges lines into rows pixel rows. A row is a
// comment only when every non-blank line in it is one.
func minimapAggregateLines(lines []string, rows int) []minimapBlock {
	return minimapAggregateCount(len(lines), func(i int) string { return lines[i] }, rows)
}

func minimapAggregateCount(count int, lineAt func(int) string, rows int) []minimapBlock {
	if rows <= 0 {
		rows = 1
	}
	out := make([]minimapBlock, rows)
	if count <= 0 {
		return out
	}
	for i := range count {
		b, ok := minimapLineBlock(lineAt(i))
		if !ok {
			continue
		}
		row := i * rows / count
		if out[row].EndCol <= out[row].StartCol {
			out[row] = b
			continue
		}
		if b.StartCol < out[row].StartCol {
			out[row].StartCol = b.StartCol
		}
		if b.EndCol > out[row].EndCol {
			out[row].EndCol = b.EndCol
		}
		out[row].Comment = out[row].Comment && b.Comment
	}
	for i := range out {
		if out[i].StartCol >= minimapColBudget {
			out[i].EndCol = out[i].StartCol
			continue
		}
		if out[i].EndCol > minimapColBudget {
			out[i].EndCol = minimapColBudget
		}
	}
	return out
}

// minimapVisible is the draw-time auto-hide rule.
func minimapVisible(lineCount int, height float32) bool {
	return lineCount >= minimapMinLines && height >= minimapMinHeight
}

// minimapBuildVisible is the build-time rule: the height is the last
// drawn one (0 before the first frame, when the strip shows and Draw
// hides it if the pane is short).
func minimapBuildVisible(lineCount int, lastHeight float32) bool {
	if lineCount < minimapMinLines {
		return false
	}
	return lastHeight <= 0 || lastHeight >= minimapMinHeight
}

// minimapLineAt maps a strip-local y to a line, clamped to the buffer.
func minimapLineAt(y, h float32, lineCount int) int {
	if lineCount <= 0 {
		return 0
	}
	if h <= 0 {
		return 0
	}
	if y < 0 {
		y = 0
	}
	if y > h {
		y = h
	}
	line := int(float64(y) / float64(h) * float64(lineCount))
	if line >= lineCount {
		line = lineCount - 1
	}
	return line
}

// minimapViewportRange maps the editor viewport onto strip pixels.
func minimapViewportRange(scrollY, viewportH, totalH, mapH float32) (top, bottom float32) {
	if totalH <= 0 || mapH <= 0 {
		return 0, 0
	}
	scale := mapH / totalH
	top = scrollY * scale
	bottom = (scrollY + viewportH) * scale
	top = max(0, min(top, mapH))
	bottom = max(top, min(bottom, mapH))
	return top, bottom
}

// minimapCache memoizes aggregated rows per group; keyed by buffer
// version, font size, map height and line count so Draw stays
// O(map height) with no per-frame buffer scan.
type minimapCache struct {
	rel       string
	buffer    *editor.Buffer
	version   uint64
	fontSize  float32
	height    int
	lineCount int
	rows      []minimapBlock

	lastHeight float32
	dragging   bool
	el         ui.Element
}

func (a *App) minimapStateFor(g *editorGroup) *minimapCache {
	if g.minimap == nil {
		g.minimap = &minimapCache{}
	}
	return g.minimap
}

func minimapRows(c *minimapCache, doc *buffers.Doc, st *editor.State, h float32) []minimapBlock {
	buf := doc.Buffer
	if st.Buffer != nil {
		buf = st.Buffer
	}
	count := buf.LineCount()
	key := minimapCache{rel: doc.Rel, buffer: buf, version: buf.Version(), fontSize: st.Font.Size, height: int(h), lineCount: count}
	if c.rows != nil && c.rel == key.rel && c.buffer == key.buffer && c.version == key.version && c.fontSize == key.fontSize && c.height == key.height && c.lineCount == key.lineCount {
		return c.rows
	}
	c.rel, c.buffer, c.version, c.fontSize, c.height, c.lineCount = key.rel, key.buffer, key.version, key.fontSize, key.height, key.lineCount
	c.rows = minimapAggregateCount(count, func(i int) string { return buf.Line(i) }, int(h))
	return c.rows
}

// minimapNavigate centers the line under strip-local y in the editor.
func minimapNavigate(st *editor.State, y, h float32, lineCount int) {
	if st == nil || st.Buffer == nil {
		return
	}
	line := minimapLineAt(y, h, lineCount)
	target := st.LineTop(line) - st.ViewportHeight()/2
	if target < 0 {
		target = 0
	}
	st.SetScrollY(target)
	st.Refresh()
}

func drawMinimap(p *ui.Painter, r ui.Rect, c *minimapCache, doc *buffers.Doc, st *editor.State) {
	c.lastHeight = r.H
	if doc.Buffer == nil || st == nil {
		return
	}
	count := doc.Buffer.LineCount()
	if !minimapVisible(count, r.H) {
		return
	}
	rows := minimapRows(c, doc, st, r.H)
	if len(rows) == 0 {
		return
	}
	t := p.Theme()
	rowH := r.H / float32(len(rows))
	for i, b := range rows {
		if b.EndCol <= b.StartCol {
			continue
		}
		x0 := r.X + float32(b.StartCol)/minimapColBudget*r.W
		x1 := r.X + float32(b.EndCol)/minimapColBudget*r.W
		if x1-x0 < 1 {
			x1 = x0 + 1
		}
		if x1 > r.X+r.W {
			x1 = r.X + r.W
		}
		col := t.Text.Alpha(0.55)
		if b.Comment {
			col = t.TextMuted.Alpha(0.55)
		}
		p.Fill(ui.Rect{X: x0, Y: r.Y + float32(i)*rowH, W: x1 - x0, H: max(1, rowH)}, col, 0)
	}
	total := float32(st.LineTop(count))
	if total <= 0 {
		fontSize := st.Font.Size
		if fontSize <= 0 {
			fontSize = 13
		}
		lh := st.LineHeight
		if lh <= 0 {
			lh = 1.5
		}
		total = float32(count) * fontSize * lh
	}
	top, bottom := minimapViewportRange(float32(st.ScrollY()), float32(st.ViewportHeight()), total, r.H)
	if bottom > top {
		p.Fill(ui.Rect{X: r.X, Y: r.Y + top, W: r.W, H: max(2, bottom-top)}, t.Accent.Alpha(0.18), 2)
	}
}

// minimapView is the fixed-width strip right of the editor; press and
// drag map the pointer's strip-local y onto the editor scroll.
func (a *App) minimapView(g *editorGroup, doc *buffers.Doc, st *editor.State) ui.Element {
	c := a.minimapStateFor(g)
	el := ui.Box().Style(
		s.Width(minimapWidth), s.Height(s.Fill),
		s.Background(colEditorBG), s.Cursor(s.CursorPointer),
	).Draw(func(p *ui.Painter, r ui.Rect) { drawMinimap(p, r, c, doc, st) })
	el.Label("editor-minimap")
	c.el = el
	el.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			c.dragging = true
		case ui.PointerRelease, ui.PointerCancel:
			c.dragging = false
			return
		case ui.PointerMove:
			if !c.dragging {
				return
			}
		default:
			return
		}
		h := c.lastHeight
		if b := el.Bounds(); b.H > 0 {
			h = b.H
		}
		count := 0
		if doc.Buffer != nil {
			count = doc.Buffer.LineCount()
		}
		minimapNavigate(st, ev.Y, h, count)
	})
	return el
}
