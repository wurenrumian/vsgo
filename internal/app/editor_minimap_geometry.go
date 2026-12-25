package app

import (
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui/editor"
)

const (
	minimapWidth     = 80
	minimapWidthMin  = 60
	minimapWidthMax  = 120
	minimapMinLines  = 200
	minimapMinHeight = 100
	minimapColBudget = 48
	// Bars narrower than this many visual columns are single- and
	// two-character lines (a lone brace, `if`); at strip width they
	// read as stray dots, so they are not drawn at all.
	minimapMinBarCols = 3
	minimapSliderMinH = 10
	// minimapScrollbarW is the self-drawn scrollbar at the strip's
	// right edge; the editor's native bars are hidden while shown.
	minimapScrollbarW = 8
	// Self-drawn scrollbar thumb opacity: idle, active, hover and drag.
	minimapThumbIdleAlpha  float32 = 0.28
	minimapThumbShowAlpha  float32 = 0.45
	minimapThumbHoverAlpha float32 = 0.6
	minimapThumbDragAlpha  float32 = 0.7
	minimapThumbAnimDur            = 140 * time.Millisecond
	minimapThumbIdleDelay          = 900 * time.Millisecond
	// Two ink classes only: code in theme text, comments in the
	// editor theme's comment token color.
	minimapCodeAlpha    = 0.45
	minimapCommentAlpha = 0.42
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

// minimapBar is one line's rounded bar in the visible slice, in
// visual columns: first non-blank character to the trimmed line end.
type minimapBar struct {
	Line     int
	StartCol int
	EndCol   int // exclusive; clamped to the column budget
	Comment  bool
}

// minimapBlock is one line's span, in visual columns.
type minimapBlock struct {
	StartCol int
	EndCol   int // exclusive; EndCol <= StartCol marks a blank line
	Comment  bool
}

// minimapLineBlock maps one line to its span: start is the visual
// column of the first non-blank character (tab = to the next multiple
// of 4), end is the visual column at the trimmed line end. Blank
// lines report ok=false; a line is a comment when its first
// non-blank text opens a comment.
func minimapLineBlock(line string) (minimapBlock, bool) {
	trimmed := strings.TrimRight(line, " \t\r")
	i := 0
	for i < len(trimmed) && (trimmed[i] == ' ' || trimmed[i] == '\t') {
		i++
	}
	if i >= len(trimmed) {
		return minimapBlock{}, false
	}
	comment := false
	for _, p := range []string{"//", "#", "/*", "*", "--", ";", "<!--"} {
		if strings.HasPrefix(trimmed[i:], p) {
			comment = true
			break
		}
	}
	return minimapBlock{StartCol: minimapVisualCol(trimmed[:i]), EndCol: minimapVisualCol(trimmed), Comment: comment}, true
}

// minimapSliceBars builds the bars for lines [start,end) of buf.
// Blank lines, lines indented past the column budget and lines too
// short to read as a bar are skipped; ends clamp to the budget.
func minimapSliceBars(buf *editor.Buffer, start, end int) []minimapBar {
	bars := make([]minimapBar, 0, max(0, end-start))
	for i := start; i < end; i++ {
		b, ok := minimapLineBlock(buf.Line(i))
		if !ok || b.StartCol >= minimapColBudget {
			continue
		}
		endCol := min(b.EndCol, minimapColBudget)
		if endCol-b.StartCol < minimapMinBarCols {
			continue
		}
		bars = append(bars, minimapBar{Line: i, StartCol: b.StartCol, EndCol: endCol, Comment: b.Comment})
	}
	return bars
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
	// 1-line step: the window start follows the viewport line by
	// line, so strip content and the viewport box move continuously.
	// (Aligning to a quantum made both jump a quantum at a time.)
	start = int(off / rowH)
	if maxStart := count - panelLines; start > maxStart {
		start = max(0, maxStart)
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

// minimapEditorLineH returns the nominal editor line height in DIPs
// without calling st.ensure(), so Draw never triggers an editor relayout.
func minimapEditorLineH(st *editor.State) float64 {
	fontSize := st.Font.Size
	if fontSize <= 0 {
		fontSize = 13
	}
	lh := st.LineHeight
	if lh <= 0 {
		lh = 1.5
	}
	return float64(fontSize * lh)
}

// minimapVisibleRange derives the editor's visible lines from ScrollY
// and nominal line height without calling st.LineTop (which invokes
// st.ensure -> ed.update and stalls long-doc frames inside Draw).
func minimapVisibleRange(st *editor.State, count int) (first, last int) {
	if st == nil || count <= 0 {
		return 0, 0
	}
	lineH := minimapEditorLineH(st)
	vh := st.ViewportHeight()
	if vh <= 0 || lineH <= 0 {
		first, last = st.VisibleLines()
		return max(0, min(first, count-1)), max(0, min(last, count-1))
	}
	scrollY := max(0, st.ScrollY())
	first = max(0, min(int(scrollY/lineH), count-1))
	last = max(first, min(int((scrollY+vh)/lineH), count-1))
	return first, last
}

// minimapContentH estimates the editor content height in pixels from
// nominal line height so Draw never calls st.LineTop / st.ensure.
func minimapContentH(st *editor.State, count int) float32 {
	if st == nil || count <= 0 {
		return 0
	}
	return float32(float64(count) * minimapEditorLineH(st))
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
