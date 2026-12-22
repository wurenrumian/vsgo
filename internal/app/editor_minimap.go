package app

import (
	"image"
	"math"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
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

// minimapCache memoizes the visible slice per group; keyed by buffer
// version, width, row height and window start line so Draw costs
// O(panelH/rowH) lines and never rescans the buffer.
type minimapCache struct {
	width     float32
	lastWidth float32
	st        *editor.State // state currently shown, for repaint-on-scroll

	sliceRel     string
	sliceBuf     *editor.Buffer
	sliceVersion uint64
	sliceFont    float32
	sliceLang    *editor.Language
	sliceWidth   int
	sliceRowH    float32
	sliceStart   int
	sliceEnd     int
	slice        []minimapBar
	sliceBuilds  int
	sliceLines   int

	bm        *ui.Bitmap
	bmBuilds  int
	bmW, bmH  int
	bmScale   float32
	bmCodeCol s.Color
	bmCommCol s.Color
	bmStart   int
	bmMainW   float32
	bmRowH    float32
	bmBarH    float32

	lastHeight    float32
	winStart      int
	winEnd        int
	rowH          float32
	dragging      bool
	sliderDrag    bool
	sbDrag        bool
	sbHover       bool
	pressY        float32
	dragFirst     int
	pressWinStart int
	pressWinLines int
	sliderY       float32
	sliderH       float32
	sbY           float32
	sbH           float32
	sbAlpha       float32
	sbAlphaFrom   float32
	sbAlphaTarget float32
	sbAlphaStart  time.Time
	sbAlphaLoop   *ui.FrameLoop
	sbIdleCancel  func()
	pressScrollY  float64
	hoverY        float32
	hover         bool
	el            ui.Element
	draws         int // Draw calls; test observability for repaint dedupe
	repaintQueued bool
	nbState       *editor.State // state the NoScrollbars sync last saw
	nbValue       bool
	nbPending     bool
	nbPendingSt   *editor.State
	caretLine     int
	caretSt       *editor.State
	caretPending  bool
}

func (a *App) minimapStateFor(g *editorGroup) *minimapCache {
	if g.minimap == nil {
		g.minimap = &minimapCache{
			sbAlpha:       minimapThumbIdleAlpha,
			sbAlphaFrom:   minimapThumbIdleAlpha,
			sbAlphaTarget: minimapThumbIdleAlpha,
		}
	}
	return g.minimap
}

// syncMinimapOnSetting mirrors the effective setting into the reactive
// signal the editor views watch, without remounting the editor area.
func (a *App) syncMinimapOnSetting() {
	if a.minimapOn == nil {
		return
	}
	on := a.effectiveEditorMinimap()
	if a.minimapOn.Peek() == on {
		return
	}
	a.minimapOn.Set(on)
	if a.layout == nil || a.bufs == nil {
		return
	}
	walkGroups(a.layout, func(g *editorGroup) {
		if g == nil {
			return
		}
		t, ok := g.activeTab()
		if !ok || t.Kind != tabFile {
			return
		}
		doc, ok := a.bufs.Get(t.Rel)
		if !ok || doc == nil || doc.State == nil {
			return
		}
		show := on && doc.Buffer != nil && minimapBuildVisible(doc.Buffer.LineCount(), a.minimapStateFor(g).lastHeight)
		a.syncMinimapNoScrollbars(g, doc.State, show)
	})
}

func (c *minimapCache) stopThumbMotion() {
	if c == nil {
		return
	}
	if c.sbIdleCancel != nil {
		c.sbIdleCancel()
		c.sbIdleCancel = nil
	}
	if c.sbAlphaLoop != nil {
		c.sbAlphaLoop.Stop()
		c.sbAlphaLoop = nil
	}
	c.sbAlpha, c.sbAlphaFrom, c.sbAlphaTarget = minimapThumbIdleAlpha, minimapThumbIdleAlpha, minimapThumbIdleAlpha
	c.dragging, c.sliderDrag, c.sbDrag, c.sbHover = false, false, false, false
}

func (a *App) setMinimapThumbGoal(c *minimapCache, target float32) {
	if c == nil {
		return
	}
	if c.sbAlpha == target && c.sbAlphaLoop == nil {
		c.sbAlphaTarget = target
		return
	}
	if motionSnapsNow() {
		if c.sbAlphaLoop != nil {
			c.sbAlphaLoop.Stop()
			c.sbAlphaLoop = nil
		}
		c.sbAlpha, c.sbAlphaFrom, c.sbAlphaTarget = target, target, target
		c.requestRepaint()
		return
	}
	c.sbAlphaFrom = c.sbAlpha
	c.sbAlphaTarget = target
	c.sbAlphaStart = ui.Current().Now()
	if c.sbAlphaLoop == nil {
		c.sbAlphaLoop = ui.OnFrame(func(f ui.Frame) bool {
			if c.sbAlphaLoop == nil {
				return false
			}
			t := float32(f.Now.Sub(c.sbAlphaStart)) / float32(minimapThumbAnimDur)
			if t >= 1 {
				c.sbAlpha = c.sbAlphaTarget
				c.sbAlphaLoop = nil
				c.requestRepaint()
				return false
			}
			e := 1 - (1-t)*(1-t)*(1-t)
			c.sbAlpha = c.sbAlphaFrom + (c.sbAlphaTarget-c.sbAlphaFrom)*e
			c.requestRepaint()
			return true
		})
	}
}

func (a *App) touchMinimapThumb(c *minimapCache, armIdle bool) {
	if c == nil {
		return
	}
	goal := minimapThumbShowAlpha
	if c.sbDrag {
		goal = minimapThumbDragAlpha
	} else if c.sbHover {
		goal = minimapThumbHoverAlpha
	}
	a.setMinimapThumbGoal(c, goal)
	if c.sbIdleCancel != nil {
		c.sbIdleCancel()
		c.sbIdleCancel = nil
	}
	if armIdle && !c.dragging && !c.sbDrag && !c.sbHover {
		c.sbIdleCancel = ui.Current().After(minimapThumbIdleDelay, func() {
			c.sbIdleCancel = nil
			if c.dragging || c.sbDrag || c.sbHover || !c.el.Valid() {
				return
			}
			a.setMinimapThumbGoal(c, minimapThumbIdleAlpha)
		})
	}
}

// minimapSlice returns the cached line bars for the strip window
// around the editor's visible lines.
func minimapSlice(c *minimapCache, doc *buffers.Doc, st *editor.State, panelH, rowH, width float32) []minimapBar {
	buf := doc.Buffer
	if st.Buffer != nil {
		buf = st.Buffer
	}
	count := buf.LineCount()
	first, last := minimapVisibleRange(st, count)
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
	c.slice = minimapSliceBars(buf, start, end)
	c.sliceBuilds++
	c.sliceLines = end - start
	return c.slice
}

// requestRepaint marks the strip dirty at most once until its next
// Draw: input, wheel-glide and sticky-publish paths can all fire in
// one frame, and the queued Draw reads the latest scroll state anyway.
func (c *minimapCache) requestRepaint() {
	if c.repaintQueued || !c.el.Valid() {
		return
	}
	c.repaintQueued = true
	c.el.Repaint()
}

// syncMinimapNoScrollbars applies the editor-native-scrollbar hide
// matching show. Called from the view body: set the flag only on a
// real change, and Refresh once frame-post (deduped) instead of
// synchronously in the build, which fed back into the same build.
func (a *App) syncMinimapNoScrollbars(g *editorGroup, st *editor.State, show bool) {
	if st == nil {
		return
	}
	c := a.minimapStateFor(g)
	if !show {
		c.stopThumbMotion()
	}
	if c.nbState == st && c.nbValue == show {
		if st.NoScrollbars != show {
			st.NoScrollbars = show
		}
		return
	}
	c.nbState, c.nbValue = st, show
	st.NoScrollbars = show
	if c.nbPending && c.nbPendingSt == st {
		return
	}
	c.nbPending, c.nbPendingSt = true, st
	a.postRun(func() {
		if c.nbPendingSt == st {
			c.nbPending, c.nbPendingSt = false, nil
		}
		st.Refresh()
	})
}

// repaintMinimapForState marks the strip showing st dirty. The strip
// is a sibling element: editor scrolls (wheel, keys) repaint only the
// editor, so without this its viewport box stays where it was.
func (a *App) repaintMinimapForState(st *editor.State) {
	if st == nil || !a.effectiveEditorMinimap() {
		return
	}
	walkGroups(a.layout, func(g *editorGroup) {
		if g.minimap != nil && g.minimap.st == st && g.minimap.el.Valid() {
			g.minimap.requestRepaint()
		}
	})
}

// scheduleMinimapCaretSync refreshes the cached caret line outside Draw
// because st.CursorPos calls st.ensure -> ed.update.
func (a *App) scheduleMinimapCaretSync(st *editor.State) {
	if st == nil || !a.effectiveEditorMinimap() {
		return
	}
	walkGroups(a.layout, func(g *editorGroup) {
		c := g.minimap
		if c == nil || c.st != st || c.caretPending {
			return
		}
		c.caretPending = true
		a.postRun(func() {
			c.caretPending = false
			if c.st != st || !c.el.Valid() {
				return
			}
			line := st.CursorPos().Line
			if line != c.caretLine {
				c.caretLine = line
				c.requestRepaint()
			}
		})
	})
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

// minimapBarColors returns the code and comment bar colors for the
// current theme: code stays in theme text, while comments take the
// editor theme's comment token color so comment blocks stand out.
func minimapBarColors(t *ui.Theme, st *editor.State) (code, comment s.Color) {
	code = t.Text.Alpha(minimapCodeAlpha)
	var et *editor.Theme
	if st != nil {
		et = st.Theme
	}
	if et == nil {
		et = editor.DefaultTheme(t)
	}
	c := t.Resolve(et.TokenColor(editor.TokenComment))
	if c.A == 0 {
		c = t.TextMuted
	}
	return code, c.Alpha(minimapCommentAlpha)
}

func premulColor(c s.Color) (r, g, b, a uint8) {
	af := uint32(c.A)
	return uint8((uint32(c.R)*af + 127) / 255),
		uint8((uint32(c.G)*af + 127) / 255),
		uint8((uint32(c.B)*af + 127) / 255),
		c.A
}

// minimapBarsBitmap rasterizes the visible code/comment bars into one cached
// bitmap so drawing the minimap emits a single image op instead of hundreds of
// fill ops (which stall MyGo's GPU renderer during nearby animations).
func minimapBarsBitmap(c *minimapCache, bars []minimapBar, mainW, panelH, rowH, barH, scale float32, codeCol, commentCol s.Color) *ui.Bitmap {
	if scale <= 0 {
		scale = 1
	}
	pw := int(math.Round(float64(mainW * scale)))
	ph := int(math.Round(float64(panelH * scale)))
	if pw <= 0 || ph <= 0 {
		return nil
	}
	if c.bm != nil && c.bmBuilds == c.sliceBuilds && c.bmW == pw && c.bmH == ph &&
		c.bmScale == scale && c.bmCodeCol == codeCol && c.bmCommCol == commentCol &&
		c.bmStart == c.winStart && c.bmMainW == mainW && c.bmRowH == rowH && c.bmBarH == barH {
		return c.bm
	}
	img := image.NewRGBA(image.Rect(0, 0, pw, ph))
	cr, cg, cb, ca := premulColor(codeCol)
	mr, mg, mb, ma := premulColor(commentCol)
	pix := img.Pix
	stride := img.Stride
	for _, b := range bars {
		x0 := int(math.Floor(float64(float32(b.StartCol) / minimapColBudget * mainW * scale)))
		x1 := int(math.Ceil(float64(float32(b.EndCol) / minimapColBudget * mainW * scale)))
		if x1 <= x0 {
			x1 = x0 + 1
		}
		if x0 < 0 {
			x0 = 0
		}
		if x1 > pw {
			x1 = pw
		}
		if x0 >= x1 {
			continue
		}
		y0 := int(math.Round(float64(float32(b.Line-c.winStart) * rowH * scale)))
		y1 := int(math.Round(float64((float32(b.Line-c.winStart)*rowH + barH) * scale)))
		if y1 <= y0 {
			y1 = y0 + 1
		}
		if y0 < 0 {
			y0 = 0
		}
		if y1 > ph {
			y1 = ph
		}
		r, g, bl, al := cr, cg, cb, ca
		if b.Comment {
			r, g, bl, al = mr, mg, mb, ma
		}
		roundCorners := y1-y0 >= 3 && x1-x0 >= 3
		for y := y0; y < y1; y++ {
			sx0, sx1 := x0, x1
			if roundCorners && (y == y0 || y == y1-1) {
				sx0++
				sx1--
			}
			row := y * stride
			for x := sx0; x < sx1; x++ {
				off := row + x*4
				pix[off] = r
				pix[off+1] = g
				pix[off+2] = bl
				pix[off+3] = al
			}
		}
	}
	if c.bm == nil {
		c.bm = ui.NewBitmap(img)
	} else {
		c.bm.Update(img)
	}
	c.bmBuilds, c.bmW, c.bmH = c.sliceBuilds, pw, ph
	c.bmScale, c.bmCodeCol, c.bmCommCol = scale, codeCol, commentCol
	c.bmStart, c.bmMainW, c.bmRowH, c.bmBarH = c.winStart, mainW, rowH, barH
	return c.bm
}

func drawMinimap(p *ui.Painter, r ui.Rect, c *minimapCache, doc *buffers.Doc, st *editor.State) {
	c.lastHeight = r.H
	c.lastWidth = r.W
	c.st = st
	c.repaintQueued = false
	c.draws++
	if doc.Buffer == nil || st == nil {
		return
	}
	count := doc.Buffer.LineCount()
	if !minimapVisible(count, r.H) {
		return
	}
	rowH := minimapRowH(st)
	t := p.Theme()
	mainW := max(0, r.W-minimapScrollbarW)
	barH := max(1, rowH-1)
	first, last := minimapVisibleRange(st, count)
	codeCol, commentCol := minimapBarColors(t, st)
	bars := minimapSlice(c, doc, st, r.H, rowH, mainW)
	if bm := minimapBarsBitmap(c, bars, mainW, r.H, rowH, barH, p.Scale(), codeCol, commentCol); bm != nil {
		p.Image(bm, ui.Rect{X: r.X, Y: r.Y, W: mainW, H: r.H}, ui.FillBox)
	}
	if c.hover {
		y := r.Y + max(0, min(c.hoverY, r.H))
		p.Fill(ui.Rect{X: r.X, Y: y, W: mainW, H: max(barH, 2)}, t.Text.Alpha(0.14), 0)
	}
	top := float32(first-c.winStart) * rowH
	bottom := float32(last+1-c.winStart) * rowH
	sy, sh := minimapSlider(top, bottom, r.H)
	c.sliderY, c.sliderH = sy, sh
	if sh > 0 {
		p.Fill(ui.Rect{X: r.X, Y: r.Y + sy, W: mainW, H: sh}, t.Accent.Alpha(0.15), 2)
	}
	// Self-drawn scrollbar on the strip's right edge, mapping the
	// whole content (the editor's native bars are hidden while the
	// strip shows, so this is the only bar, at the window's edge).
	sbX := r.X + mainW
	p.Fill(ui.Rect{X: sbX, Y: r.Y, W: minimapScrollbarW, H: r.H}, t.TextMuted.Alpha(0.12), 0)
	drawMinimapOverviewMarks(p, ui.Rect{X: sbX, Y: r.Y, W: minimapScrollbarW, H: r.H}, doc, c.caretLine, count, t)
	vpTop, vpBottom := minimapViewportRange(float32(st.ScrollY()), float32(st.ViewportHeight()), minimapContentH(st, count), r.H)
	ty, th := minimapSlider(vpTop, vpBottom, r.H)
	c.sbY, c.sbH = ty, th
	if th > 0 {
		alpha := c.sbAlpha
		if alpha <= 0 {
			alpha = minimapThumbIdleAlpha
		}
		p.Fill(ui.Rect{X: sbX, Y: r.Y + ty, W: minimapScrollbarW, H: th}, t.TextMuted.Alpha(alpha), minimapScrollbarW/2)
	}
}

// drawMinimapOverviewMarks paints diagnostic and caret position ticks onto
// the minimap scrollbar track so enabling minimap retains overview cues.
func drawMinimapOverviewMarks(p *ui.Painter, sb ui.Rect, doc *buffers.Doc, caretLine int, count int, t *ui.Theme) {
	if count <= 0 || sb.H <= 0 || doc == nil || doc.Buffer == nil {
		return
	}
	buf := doc.Buffer
	denom := float32(max(count, 1))
	for _, dg := range doc.Diagnostics() {
		pos := buf.Pos(dg.Start)
		y := sb.Y + float32(pos.Line)/denom*sb.H
		if y > sb.Y+sb.H-3 {
			y = sb.Y + sb.H - 3
		}
		var col s.Color
		switch dg.Severity {
		case editor.SeverityError:
			col = s.Hex("#e51400").Alpha(0.85)
		case editor.SeverityWarning:
			col = s.Hex("#e9a700").Alpha(0.85)
		default:
			col = t.Accent.Alpha(0.75)
		}
		p.Fill(ui.Rect{X: sb.X + 1, Y: y, W: max(sb.W-2, 2), H: 3}, col, 1)
	}
	if caretLine >= 0 && caretLine < count {
		y := sb.Y + float32(caretLine)/denom*sb.H
		p.Fill(ui.Rect{X: sb.X, Y: y, W: sb.W, H: 2}, t.Accent.Alpha(0.85), 0)
	}
}

// minimapView is the fixed-width strip right of the editor: a press
// on the viewport slider drags relatively, a press on the right-edge
// scrollbar thumb drags by content pixels (track clicks page), a
// press elsewhere in the strip jumps to that line. Every press, move
// and release repaints the strip so its viewport box follows at once.
func (a *App) minimapView(g *editorGroup, doc *buffers.Doc, st *editor.State) ui.Element {
	c := a.minimapStateFor(g)
	c.st = st
	if c.caretSt != st {
		c.caretSt = st
		c.caretLine = -1
		a.scheduleMinimapCaretSync(st)
	}
	w := c.width
	if w <= 0 {
		w = minimapWidth
	}
	el := ui.Box().Style(
		s.Width(w), s.Height(s.Fill),
		s.Background(colEditorBG), s.Cursor(s.CursorPointer),
		styleMinimapMotion,
	).Draw(func(p *ui.Painter, r ui.Rect) { drawMinimap(p, r, c, doc, st) })
	el.Label("editor-minimap")
	c.el = el
	c.repaintQueued = false
	el.OnHover(func(in bool) {
		c.hover = in && !c.sbHover
		if !in {
			c.sbHover = false
		}
		if c.el.Valid() {
			a.touchMinimapThumb(c, true)
		}
		c.requestRepaint()
	})
	el.OnPointerMove(func(x, y float32) {
		if c.dragging {
			return
		}
		width := c.lastWidth
		if b := el.Bounds(); b.W > 0 {
			width = b.W
		}
		inScrollbar := width > minimapScrollbarW && x >= width-minimapScrollbarW
		c.sbHover = inScrollbar
		c.hover = !inScrollbar
		c.hoverY = y
		if c.el.Valid() {
			a.touchMinimapThumb(c, true)
		}
		c.requestRepaint()
	})
	el.OnPointer(func(ev ui.PointerEvent) {
		h := c.lastHeight
		width := c.lastWidth
		if b := el.Bounds(); b.H > 0 {
			h = b.H
			width = b.W
		}
		count := 0
		if doc.Buffer != nil {
			count = doc.Buffer.LineCount()
		}
		inScrollbar := width > minimapScrollbarW && ev.X >= width-minimapScrollbarW
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			c.dragging = true
			c.pressY = ev.Y
			c.pressScrollY = st.ScrollY()
			c.dragFirst, _ = minimapVisibleRange(st, count)
			c.pressWinStart, c.pressWinLines = c.winStart, c.winEnd-c.winStart
			if inScrollbar {
				c.sbDrag = true
				a.touchMinimapThumb(c, false)
				if ev.Y < c.sbY {
					st.SetScrollY(max(0, c.pressScrollY-st.ViewportHeight()))
					st.Refresh()
				} else if ev.Y > c.sbY+c.sbH {
					st.SetScrollY(c.pressScrollY + st.ViewportHeight())
					st.Refresh()
				}
				c.requestRepaint()
				return
			}
			if c.sliderH > 0 && ev.Y >= c.sliderY && ev.Y <= c.sliderY+c.sliderH {
				c.sliderDrag = true
				a.touchMinimapThumb(c, false)
				c.requestRepaint()
				return
			}
			c.sliderDrag = false
			a.touchMinimapThumb(c, false)
			minimapNavigateLine(st, c.pressWinStart+minimapLineAt(ev.Y, h, c.pressWinLines))
			c.requestRepaint()
		case ui.PointerRelease, ui.PointerCancel:
			c.dragging = false
			c.sliderDrag = false
			c.sbDrag = false
			a.touchMinimapThumb(c, true)
			c.requestRepaint()
		case ui.PointerMove:
			if !c.dragging {
				c.sbHover = inScrollbar
				c.hover = !inScrollbar
				c.hoverY = ev.Y
				a.touchMinimapThumb(c, true)
				c.requestRepaint()
				return
			}
			if c.sbDrag {
				if h > 0 && count > 0 {
					delta := float64(ev.Y-c.pressY) * float64(minimapContentH(st, count)) / float64(h)
					st.SetScrollY(c.pressScrollY + delta)
					st.Refresh()
				}
			} else if c.sliderDrag {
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
			a.touchMinimapThumb(c, false)
			c.requestRepaint()
		default:
			return
		}
	})
	return el
}
