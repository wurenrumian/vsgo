package app

import (
	"math"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
)

const (
	minimapWidth       = 80
	minimapWidthMin    = 60
	minimapWidthMax    = 120
	minimapMinLines    = 200
	minimapMinHeight   = 100
	minimapColBudget   = 48
	minimapSliderMinH  = 10
	minimapWindowAlign = 16
)

// minimapWidthForEditor resolves the strip width: default 80, scaled
// with the editor width and clamped to [60,120].
func minimapWidthForEditor(editorW float32) float32 {
	if editorW <= 0 {
		return minimapWidth
	}
	return max(minimapWidthMin, min(minimapWidthMax, editorW/10))
}

// minimapRowH is the strip height of one text line: the editor line
// height over 6, rounded up, at least 2px.
func minimapRowH(st *editor.State) float32 {
	fontSize := st.Font.Size
	if fontSize <= 0 {
		fontSize = 13
	}
	lh := st.LineHeight
	if lh <= 0 {
		lh = 1.5
	}
	return max(2, float32(math.Ceil(float64(fontSize*lh)/6)))
}

// minimapSeg is one token run of a visible-slice line, in columns.
type minimapSeg struct {
	Line     int
	StartCol int
	EndCol   int
	Kind     editor.TokenKind
}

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

// minimapLineAt maps a y within a span of lineCount lines to an offset.
func minimapLineAt(y, h float32, lineCount int) int {
	if lineCount <= 0 || h <= 0 {
		return 0
	}
	y = max(0, min(y, h))
	line := int(float64(y) / float64(h) * float64(lineCount))
	if line >= lineCount {
		line = lineCount - 1
	}
	return line
}

// minimapViewportRange maps a content range onto map pixels.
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

// minimapWindow returns the strip's line window [start,end): fixed
// rowH slices of the content height, centered on the editor viewport
// and clamped to the content; a content that fits shows whole from 0.
func minimapWindow(first, last, count int, panelH, rowH float32) (start, end int) {
	if count <= 0 {
		return 0, 0
	}
	first = max(0, min(first, count-1))
	last = max(first, min(last, count-1))
	panelLines := int(math.Ceil(float64(panelH) / float64(rowH)))
	if panelLines < 1 {
		panelLines = 1
	}
	contentH := float32(count) * rowH
	if contentH <= panelH {
		return 0, count
	}
	viewTop := float32(first) * rowH
	viewH := float32(last-first+1) * rowH
	off := viewTop - (panelH-viewH)/2
	off = max(0, min(off, contentH-panelH))
	if off >= contentH-panelH {
		start = count - panelLines
	} else {
		start = int(off/rowH) / minimapWindowAlign * minimapWindowAlign
	}
	if start > count-1 {
		start = count - 1
	}
	return start, min(count, start+panelLines)
}

func minimapVisualCol(s string) int {
	col := 0
	for _, r := range s {
		if r == '\t' {
			col += 4 - col%4
		} else {
			col++
		}
	}
	return col
}

// minimapSliceSegs tokenizes only lines [start,end) of buf; tokenizer
// state starts at 0, so multi-line constructs mid-slice are approximate.
func minimapSliceSegs(buf *editor.Buffer, start, end int) []minimapSeg {
	segs := make([]minimapSeg, 0, (end-start)*2)
	lang := buf.Language()
	var state uint64
	for i := start; i < end; i++ {
		line := buf.Line(i)
		if lang == nil || lang.Tokenizer == nil {
			if b, ok := minimapLineBlock(line); ok {
				segs = append(segs, minimapSeg{Line: i, StartCol: b.StartCol, EndCol: b.EndCol, Kind: editor.TokenText})
			}
			continue
		}
		toks, next := lang.Tokenizer.Tokenize(line, state, nil)
		state = next
		prev := 0
		for _, tk := range toks {
			if tk.End < prev || tk.End > len(line) {
				break
			}
			s, e := prev, tk.End
			for s < e && (line[s] == ' ' || line[s] == '\t') {
				s++
			}
			for e > s && (line[e-1] == ' ' || line[e-1] == '\t' || line[e-1] == '\r') {
				e--
			}
			if e > s {
				sc, ec := minimapVisualCol(line[:s]), minimapVisualCol(line[:e])
				if sc < minimapColBudget {
					segs = append(segs, minimapSeg{Line: i, StartCol: sc, EndCol: min(ec, minimapColBudget), Kind: tk.Kind})
				}
			}
			prev = tk.End
		}
	}
	return segs
}

// minimapSlider expands a strip range to a clickable minimum height,
// centered on it and clamped to the strip.
func minimapSlider(top, bottom, mapH float32) (y, h float32) {
	if mapH <= 0 {
		return 0, 0
	}
	h = max(minimapSliderMinH, bottom-top)
	y = (top+bottom)/2 - h/2
	if y < 0 {
		y = 0
	}
	if y+h > mapH {
		y = max(0, mapH-h)
	}
	return y, min(h, mapH)
}

// minimapCache memoizes the visible slice per group; keyed by buffer
// version, width, row height and window start line so Draw costs
// O(panelH/rowH) lines and never rescans the buffer.
type minimapCache struct {
	width     float32
	lastWidth float32

	sliceRel     string
	sliceBuf     *editor.Buffer
	sliceVersion uint64
	sliceFont    float32
	sliceLang    *editor.Language
	sliceWidth   int
	sliceRowH    float32
	sliceStart   int
	sliceEnd     int
	slice        []minimapSeg
	sliceBuilds  int
	sliceLines   int

	lastHeight    float32
	winStart      int
	winEnd        int
	rowH          float32
	dragging      bool
	sliderDrag    bool
	pressY        float32
	dragFirst     int
	pressWinStart int
	pressWinLines int
	sliderY       float32
	sliderH       float32
	hoverY        float32
	hover         bool
	el            ui.Element
}

func (a *App) minimapStateFor(g *editorGroup) *minimapCache {
	if g.minimap == nil {
		g.minimap = &minimapCache{}
	}
	return g.minimap
}

// minimapSlice returns the cached token segments for the strip window
// around the editor's visible lines.
func minimapSlice(c *minimapCache, doc *buffers.Doc, st *editor.State, panelH, rowH, width float32) []minimapSeg {
	buf := doc.Buffer
	if st.Buffer != nil {
		buf = st.Buffer
	}
	count := buf.LineCount()
	first, last := st.VisibleLines()
	start, end := minimapWindow(first, last, count, panelH, rowH)
	c.winStart, c.winEnd = start, end
	c.rowH = rowH
	lang := buf.Language()
	if c.slice != nil && c.sliceRel == doc.Rel && c.sliceBuf == buf && c.sliceVersion == buf.Version() &&
		c.sliceFont == st.Font.Size && c.sliceLang == lang && c.sliceWidth == int(width) &&
		c.sliceRowH == rowH && c.sliceStart == start && c.sliceEnd == end {
		return c.slice
	}
	c.sliceRel, c.sliceBuf, c.sliceVersion, c.sliceFont, c.sliceLang = doc.Rel, buf, buf.Version(), st.Font.Size, lang
	c.sliceWidth, c.sliceRowH, c.sliceStart, c.sliceEnd = int(width), rowH, start, end
	c.slice = minimapSliceSegs(buf, start, end)
	c.sliceBuilds++
	c.sliceLines = end - start
	return c.slice
}

// minimapTokenColor maps a token kind onto the editor theme color.
func minimapTokenColor(t *ui.Theme, kind editor.TokenKind) s.Color {
	if col := classicEditorTheme.Tokens[kind].Color; col.IsSet() {
		return col
	}
	return t.Text
}

// minimapNavigateLine centers a line in the editor viewport.
func minimapNavigateLine(st *editor.State, line int) {
	if st == nil || st.Buffer == nil {
		return
	}
	line = max(0, min(line, st.Buffer.LineCount()-1))
	target := st.LineTop(line) - st.ViewportHeight()/2
	if target < 0 {
		target = 0
	}
	st.SetScrollY(target)
	st.Refresh()
}

func drawMinimap(p *ui.Painter, r ui.Rect, c *minimapCache, doc *buffers.Doc, st *editor.State) {
	c.lastHeight = r.H
	c.lastWidth = r.W
	if doc.Buffer == nil || st == nil {
		return
	}
	count := doc.Buffer.LineCount()
	if !minimapVisible(count, r.H) {
		return
	}
	rowH := minimapRowH(st)
	t := p.Theme()
	segH := max(1, rowH-1)
	first, last := st.VisibleLines()
	for _, sg := range minimapSlice(c, doc, st, r.H, rowH, r.W) {
		x0 := r.X + float32(sg.StartCol)/minimapColBudget*r.W
		x1 := r.X + float32(sg.EndCol)/minimapColBudget*r.W
		if x1-x0 < 1 {
			x1 = x0 + 1
		}
		if x1 > r.X+r.W {
			x1 = r.X + r.W
		}
		y := r.Y + float32(sg.Line-c.winStart)*rowH
		p.Fill(ui.Rect{X: x0, Y: y, W: x1 - x0, H: segH}, minimapTokenColor(t, sg.Kind).Alpha(0.85), 0)
	}
	if c.hover {
		y := r.Y + max(0, min(c.hoverY, r.H))
		p.Fill(ui.Rect{X: r.X, Y: y, W: r.W, H: max(segH, 2)}, t.Text.Alpha(0.18), 0)
	}
	top := float32(first-c.winStart) * rowH
	bottom := float32(last+1-c.winStart) * rowH
	sy, sh := minimapSlider(top, bottom, r.H)
	c.sliderY, c.sliderH = sy, sh
	if sh > 0 {
		p.Fill(ui.Rect{X: r.X, Y: r.Y + sy, W: r.W, H: sh}, t.Accent.Alpha(0.3), 2)
	}
}

// minimapView is the fixed-width strip right of the editor; press on
// the slider drags relatively, press elsewhere jumps to that line.
func (a *App) minimapView(g *editorGroup, doc *buffers.Doc, st *editor.State) ui.Element {
	c := a.minimapStateFor(g)
	w := c.width
	if w <= 0 {
		w = minimapWidth
	}
	el := ui.Box().Style(
		s.Width(w), s.Height(s.Fill),
		s.Background(colEditorBG), s.Cursor(s.CursorPointer),
	).Draw(func(p *ui.Painter, r ui.Rect) { drawMinimap(p, r, c, doc, st) })
	el.Label("editor-minimap")
	c.el = el
	el.OnHover(func(in bool) {
		c.hover = in
		el.Repaint()
	})
	el.OnPointer(func(ev ui.PointerEvent) {
		h := c.lastHeight
		if b := el.Bounds(); b.H > 0 {
			h = b.H
		}
		count := 0
		if doc.Buffer != nil {
			count = doc.Buffer.LineCount()
		}
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			c.dragging = true
			c.pressY = ev.Y
			c.dragFirst, _ = st.VisibleLines()
			c.pressWinStart, c.pressWinLines = c.winStart, c.winEnd-c.winStart
			if c.sliderH > 0 && ev.Y >= c.sliderY && ev.Y <= c.sliderY+c.sliderH {
				c.sliderDrag = true
				return
			}
			c.sliderDrag = false
			minimapNavigateLine(st, c.pressWinStart+minimapLineAt(ev.Y, h, c.pressWinLines))
		case ui.PointerRelease, ui.PointerCancel:
			c.dragging = false
			c.sliderDrag = false
			return
		case ui.PointerMove:
			if !c.dragging {
				c.hover = true
				c.hoverY = ev.Y
				el.Repaint()
				return
			}
			if c.sliderDrag {
				rowH := c.rowH
				if rowH <= 0 {
					rowH = minimapRowH(st)
				}
				line := max(0, min(c.dragFirst+int((ev.Y-c.pressY)/rowH), max(0, count-1)))
				st.SetScrollY(st.LineTop(line))
				st.Refresh()
			} else {
				minimapNavigateLine(st, c.pressWinStart+minimapLineAt(ev.Y, h, c.pressWinLines))
			}
			el.Repaint()
		default:
			return
		}
	})
	return el
}
