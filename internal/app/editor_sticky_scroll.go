package app

import (
	"fmt"
	"sort"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
	"vsgo/internal/lsp"
)

var colStickyBG = colEditorBG

type stickyPin struct {
	line int
	text string
}

type stickyCandidate struct {
	line   int
	indent int
	text   string
}

type stickyIndex struct {
	indents    []int
	blank      []bool
	candidates []stickyCandidate
}

func stickyIndentWidth(line string, tabSize int) int {
	if tabSize <= 0 {
		tabSize = 4
	}
	w := 0
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case ' ':
			w++
		case '\t':
			w = (w/tabSize + 1) * tabSize
		default:
			return w
		}
	}
	return w
}

func isStickyClosingOnly(trimmed string) bool {
	if trimmed == "" {
		return false
	}
	for i := 0; i < len(trimmed); i++ {
		switch trimmed[i] {
		case '}', ')', ']', ',', ';':
		default:
			return false
		}
	}
	return true
}

func isStickyElseContinuation(trimmed string) bool {
	return strings.HasPrefix(trimmed, "} else") ||
		strings.HasPrefix(trimmed, "} catch") ||
		strings.HasPrefix(trimmed, "} finally")
}

func isGoDeclStart(trimmed string) bool {
	for _, p := range []string{"func ", "func\t", "func(", "type ", "type\t", "var (", "var\t(", "const (", "const\t("} {
		if strings.HasPrefix(trimmed, p) {
			return true
		}
	}
	return false
}

func buildStickyIndex(lines []string, isGo bool, tabSize int) stickyIndex {
	idx := stickyIndex{
		indents: make([]int, len(lines)),
		blank:   make([]bool, len(lines)),
	}
	// nextIndent[i] is the indent of the first non-blank line after i, or -1.
	nextIndent := make([]int, len(lines))
	next := -1
	for i := len(lines) - 1; i >= 0; i-- {
		nextIndent[i] = next
		trimmed := strings.TrimSpace(lines[i])
		idx.blank[i] = trimmed == ""
		idx.indents[i] = stickyIndentWidth(lines[i], tabSize)
		if !idx.blank[i] {
			next = idx.indents[i]
		}
	}
	for i, line := range lines {
		if idx.blank[i] {
			continue
		}
		trimmed := strings.TrimSpace(line)
		elseCont := isStickyElseContinuation(trimmed)
		if isStickyClosingOnly(trimmed) && !elseCont {
			continue
		}
		startsClosing := strings.ContainsRune("})]", rune(trimmed[0]))
		cand := false
		if nextIndent[i] >= 0 && nextIndent[i] > idx.indents[i] {
			cand = true
		}
		if isGo && isGoDeclStart(trimmed) {
			cand = true
		}
		if !startsClosing && (strings.HasSuffix(trimmed, "{") || strings.HasSuffix(trimmed, "=>") || strings.HasSuffix(trimmed, ":")) {
			cand = true
		}
		if elseCont {
			cand = true
		}
		if trimmed == "{" || trimmed == "(" || trimmed == "[" {
			cand = false
		}
		if startsClosing && !elseCont {
			cand = false
		}
		if cand {
			idx.candidates = append(idx.candidates, stickyCandidate{line: i, indent: idx.indents[i], text: trimmed})
		}
	}
	return idx
}

func (idx stickyIndex) pinsFor(firstVisible int, depth int) []stickyPin {
	if firstVisible <= 0 || len(idx.candidates) == 0 || firstVisible >= len(idx.indents) {
		return nil
	}
	need := -1
	for i := firstVisible; i < len(idx.indents); i++ {
		if !idx.blank[i] {
			need = idx.indents[i]
			break
		}
	}
	if need <= 0 {
		return nil
	}
	end := sort.Search(len(idx.candidates), func(i int) bool {
		return idx.candidates[i].line >= firstVisible
	})
	var out []stickyPin
	for i := end - 1; i >= 0 && len(out) < depth; i-- {
		c := idx.candidates[i]
		if c.indent < need {
			out = append([]stickyPin{{line: c.line, text: c.text}}, out...)
			need = c.indent
		}
	}
	return out
}

func stickyPinsForLines(lines []string, firstVisible int, depth int, isGo bool, tabSize int) []stickyPin {
	return buildStickyIndex(lines, isGo, tabSize).pinsFor(firstVisible, depth)
}

// stickyPinsFromSymbols derives enclosing scope pins from cached LSP document
// symbols when multi-line container symbols cover firstVisible.
func stickyPinsFromSymbols(syms []lsp.Symbol, snap editor.Snapshot, firstVisible int, depth int) []stickyPin {
	if len(syms) == 0 || firstVisible <= 0 || depth <= 0 {
		return nil
	}
	count := snap.LineCount()
	var enclosing []lsp.Symbol
	for _, sy := range syms {
		if sy.Line < firstVisible && sy.EndLine >= firstVisible && sy.EndLine > sy.Line && sy.Line >= 0 && sy.Line < count {
			enclosing = append(enclosing, sy)
		}
	}
	if len(enclosing) == 0 {
		return nil
	}
	sort.SliceStable(enclosing, func(i, j int) bool {
		if enclosing[i].Line != enclosing[j].Line {
			return enclosing[i].Line < enclosing[j].Line
		}
		return enclosing[i].EndLine > enclosing[j].EndLine
	})
	var pins []stickyPin
	lastLine := -1
	for _, sy := range enclosing {
		if sy.Line == lastLine {
			continue
		}
		text := strings.TrimSpace(strings.TrimRight(snap.Line(sy.Line), "\r\n"))
		if text == "" {
			continue
		}
		pins = append(pins, stickyPin{line: sy.Line, text: text})
		lastLine = sy.Line
	}
	if len(pins) > depth {
		pins = pins[len(pins)-depth:]
	}
	return pins
}

func stickyFirstVisible(st *editor.State, count int) int {
	if count <= 0 {
		return 0
	}
	y := st.ScrollY()
	if y <= 0 {
		return 0
	}
	lo, hi := 0, count
	for lo < hi {
		mid := (lo + hi) / 2
		if st.LineTop(mid) <= y {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	fv := lo - 1
	if fv < 0 {
		return 0
	}
	if fv > count-1 {
		return count - 1
	}
	return fv
}

func stickyPinsKey(pins []stickyPin) string {
	var b strings.Builder
	for _, p := range pins {
		fmt.Fprintf(&b, "%d\x00%s\n", p.line, p.text)
	}
	return b.String()
}

type stickyController struct {
	sig          *ui.Signal[string]
	pins         []stickyPin
	st           *editor.State
	doc          *buffers.Doc
	buf          *editor.Buffer
	index        stickyIndex
	indexVer     uint64
	indexOK      bool
	memoFirst    int
	memoVer      uint64
	memoOK       bool
	memoCount    int
	memoDepth    int
	memoSymCount int
}

func newStickyController() *stickyController {
	return &stickyController{sig: ui.NewSignal(""), memoFirst: -1}
}

func (a *App) stickyFor(groupID int) *stickyController {
	if a.stickyControllers == nil {
		a.stickyControllers = map[int]*stickyController{}
	}
	c := a.stickyControllers[groupID]
	if c == nil {
		c = newStickyController()
		a.stickyControllers[groupID] = c
	}
	return c
}

func (a *App) editorTopBarOpen(st *editor.State) bool {
	return st != nil && a.editorTopBars[st] > 0
}

func (a *App) editorTopBarLayoutFor(st *editor.State) *editorTopBarLayout {
	if a.topBarLayouts == nil {
		a.topBarLayouts = map[*editor.State]*editorTopBarLayout{}
	}
	if l, ok := a.topBarLayouts[st]; ok {
		return l
	}
	l := newEditorTopBarLayout()
	a.topBarLayouts[st] = l
	return l
}

func (a *App) adjustEditorTopBar(st *editor.State, delta int) {
	if st == nil {
		return
	}
	if a.editorTopBars == nil {
		a.editorTopBars = map[*editor.State]int{}
	}
	next := a.editorTopBars[st] + delta
	if next <= 0 {
		delete(a.editorTopBars, st)
	} else {
		a.editorTopBars[st] = next
	}
	a.postRun(func() { a.publishStickyScroll() })
}

// bindStickyTopBarGuards wires the editor's top overlays (Find / Go to Line)
// so sticky scroll yields the top edge, hover cursors stay accurate, and
// repeated Find/Replace shortcuts toggle the bar closed.
func (a *App) bindStickyTopBarGuards(st *editor.State) {
	if st == nil || st.RenderFindBar != nil || st.RenderGoToLine != nil {
		return
	}
	layout := a.editorTopBarLayoutFor(st)
	st.RenderFindBar = func(bar ui.Element, f *editor.FindBar) {
		a.adjustEditorTopBar(st, 1)
		if a.openFindBars == nil {
			a.openFindBars = map[*editor.State]*editor.FindBar{}
		}
		a.openFindBars[st] = f
		anim := a.bindFindBarAnim(f)
		ui.Watch(func() bool { return f.Replacing().Get() }, func(replacing, _ bool) {
			layout.findOpen.Set(true)
			layout.findReplacing.Set(replacing)
		})
		ui.OnCleanup(func() {
			if a.openFindBars[st] == f {
				delete(a.openFindBars, st)
			}
			a.releaseFindBarAnim(f, anim)
			a.adjustEditorTopBar(st, -1)
			a.postRun(func() {
				layout.findOpen.Set(false)
				layout.findReplacing.Set(false)
			})
		})
		actions := editorTopBarActions{
			closeFind:   func() { a.requestFindClose(f) },
			queryJump:   func() { a.scheduleFindQueryJump(st, f, anim) },
			findStep:    func(dir int) bool { return a.findStepForState(st, dir) },
			findCommand: func(cmd editor.Command, repeat bool) bool { return a.handleFindBarCommand(f, cmd, repeat) },
			goToCommand: func(repeat bool) bool { return a.goToCommandForState(st, repeat) },
		}
		renderEditorFindBar(bar, f, func() []editor.Binding { return st.Bindings }, anim, actions)
	}
	st.RenderGoToLine = func(bar ui.Element, g *editor.GoToLineBar) {
		a.adjustEditorTopBar(st, 1)
		if a.openGoToBars == nil {
			a.openGoToBars = map[*editor.State]*editor.GoToLineBar{}
		}
		a.openGoToBars[st] = g
		y := ui.Untrack(func() float64 { return st.ScrollY() })
		state := &editorGoToBarState{
			st:     st,
			anim:   newEditorTopBarAnim(a.topBarNow()),
			shownY: y,
			savedY: y,
		}
		a.bindGoToBarState(g, state)
		ui.OnCleanup(func() {
			if a.openGoToBars[st] == g {
				delete(a.openGoToBars, st)
			}
			a.releaseGoToBarState(g, state)
			a.adjustEditorTopBar(st, -1)
		})
		noTrack := func() bool { return st.NoScrollbars || st.FitContent }
		actions := editorTopBarActions{
			closeGoTo:   func() { a.cancelGoToBar(g, state) },
			commitGoTo:  func() { a.commitGoToBar(g, state) },
			previewGoTo: func() { a.previewGoToBar(g, state) },
			findStep:    func(dir int) bool { return a.findStepForState(st, dir) },
			findCommand: func(cmd editor.Command, repeat bool) bool { return a.findCommandForState(st, cmd, repeat) },
			goToCommand: func(repeat bool) bool { return a.goToCommandForState(st, repeat) },
		}
		renderEditorGoToLine(bar, g, editorGoToLineOffset(layout), editorGoToLineRightInset(noTrack),
			func() []editor.Binding { return st.Bindings }, state.anim, actions)
	}
}

func (a *App) publishStickyScroll() {
	for _, c := range a.stickyControllers {
		c.publish(a)
	}
}

func (c *stickyController) publish(a *App) {
	_, key := c.compute(a)
	if key != c.sig.Peek() {
		c.sig.Set(key)
	}
}

func (c *stickyController) compute(a *App) ([]stickyPin, string) {
	st, doc := c.st, c.doc
	if st == nil || doc == nil || doc.Buffer == nil || !a.effectiveEditorStickyScroll() || a.editorTopBarOpen(st) {
		c.pins = nil
		c.memoOK = false
		return nil, ""
	}
	snap := doc.Buffer.Snapshot()
	ver := snap.Version()
	count := snap.LineCount()
	// Cheap exits first: never build the whole-file index for an empty
	// doc, a short doc, or while scrolled to the top.
	if count == 0 {
		c.pins = nil
		c.memoOK = false
		return nil, ""
	}
	vh := st.ViewportHeight()
	if vh <= 0 || st.LineTop(count) <= 2*vh {
		c.pins = nil
		c.memoOK = false
		return nil, ""
	}
	fv := stickyFirstVisible(st, count)
	if fv <= 0 {
		c.pins = nil
		c.memoOK = false
		return nil, ""
	}
	depth := a.effectiveEditorStickyScrollDepth()
	symCount := len(a.docSyms[doc.Rel])
	if c.memoOK && c.memoFirst == fv && c.memoVer == ver && c.memoCount == count && c.memoDepth == depth && c.memoSymCount == symCount {
		return c.pins, stickyPinsKey(c.pins)
	}
	pins := stickyPinsFromSymbols(a.docSyms[doc.Rel], snap, fv, depth)
	if len(pins) == 0 {
		// Indentation fallback only: skip the whole-file scan whenever
		// LSP symbols already cover the viewport.
		if !c.indexOK || c.buf != doc.Buffer || ver != c.indexVer {
			lines := make([]string, count)
			for i := range lines {
				lines[i] = snap.Line(i)
			}
			tabSize := st.TabSize
			isGo := doc.LanguageID() == "go" || strings.HasSuffix(doc.Rel, ".go")
			c.index = buildStickyIndex(lines, isGo, tabSize)
			c.buf = doc.Buffer
			c.indexVer = ver
			c.indexOK = true
		}
		pins = c.index.pinsFor(fv, depth)
	}
	c.pins = pins
	c.memoFirst, c.memoVer, c.memoCount, c.memoDepth, c.memoSymCount, c.memoOK = fv, ver, count, depth, symCount, true
	return pins, stickyPinsKey(pins)
}

func (a *App) stickyOverlay(ctrl *stickyController, st *editor.State, doc *buffers.Doc) {
	ctrl.st, ctrl.doc = st, doc
	ui.Dynamic(func() {
		// Rebuild only when the published pin key changes (scroll and
		// settings push it via ctrl.sig); reading st.Version here would
		// rebuild the overlay on every keystroke/cursor move.
		_ = ctrl.sig.Get()
		pins, _ := ctrl.compute(a)
		if len(pins) == 0 {
			return
		}
		fontSize := float32(13)
		if st.Font.Size > 0 {
			fontSize = st.Font.Size
		}
		lineH := max(fontSize*1.45, 20)
		if doc.Buffer != nil && doc.Buffer.LineCount() > 1 {
			if h := float32(st.LineTop(1) - st.LineTop(0)); h > 0 && h <= fontSize*2.2 {
				lineH = h
			}
		}
		left := st.TextX()
		ui.Column().Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.ZIndex(30),
			ui.Animate(motionFade), s.Enter(s.Opacity(0))).Label("sticky-overlay").Children(func() {
			for _, pin := range pins {
				pin := pin
				ui.Row().Style(s.Height(lineH), s.Padding(0, 8, 0, left), s.Align(s.Center),
					s.Background(colStickyBG), s.Hover(s.Background(colChromeHover)), ui.Animate(motionMicro), s.Cursor(s.CursorPointer)).
					Label(fmt.Sprintf("sticky:%d", pin.line)).
					OnClick(func() {
						a.pushCurrent()
						a.smoothScrollEditorToLine(st, pin.line, func() { ctrl.publish(a); a.repaintMinimapForState(st) })
					}).Children(func() {
					ui.Text(pin.text).Style(s.FontSize(fontSize), s.TextColor(colChromeMuted),
						s.SingleLine(true), s.Grow(1), s.MinWidth(0))
				})
			}
		})
	})
}
