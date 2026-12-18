package app

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// Matches MyGo's ui/wheel.go duration and cubic ease-out curve.
const editorWheelGlideDuration = 150 * time.Millisecond

type editorWheelGlide struct {
	st         *editor.State
	onScrolled func()
	loop       *ui.FrameLoop
	active     bool
	start      time.Time
	dx         float32
	dy         float64
	toX        float32
	toY        float64
	lastX      float32
	lastY      float64
}

func (g *editorWheelGlide) eased(now time.Time) float64 {
	el := now.Sub(g.start)
	if el >= editorWheelGlideDuration {
		return 1
	}
	f := float64(max(el, 0)) / float64(editorWheelGlideDuration)
	return 1 - (1-f)*(1-f)*(1-f)
}

func (g *editorWheelGlide) cancel() {
	g.active = false
	if g.loop != nil {
		g.loop.Stop()
	}
}

func (g *editorWheelGlide) addNotch(now time.Time, dx, dy float32) bool {
	curX, curY := g.st.ScrollX(), g.st.ScrollY()
	if !g.active {
		if (dy == 0 || (dy < 0 && curY <= 0)) && (dx == 0 || (dx < 0 && curX <= 0)) {
			return false
		}
		g.start = now
		g.toX = max(0, curX+dx)
		g.toY = max(0, curY+float64(dy))
		g.dx = g.toX - curX
		g.dy = g.toY - curY
		g.lastX, g.lastY = curX, curY
		g.active = true
		if g.loop != nil {
			g.loop.Start()
		}
		return true
	}
	// Adjust target for any external offset shift since last frame.
	if curX != g.lastX || curY != g.lastY {
		g.toX = max(0, g.toX+(curX-g.lastX))
		g.toY = max(0, g.toY+(curY-g.lastY))
		g.lastX, g.lastY = curX, curY
	}
	rest := 1 - g.eased(now)
	fx := g.toX - float32(float64(g.dx)*rest)
	fy := g.toY - g.dy*rest
	if (g.toX-fx)*dx < 0 {
		fx, g.toX = curX, curX
	}
	if (g.toY-fy)*float64(dy) < 0 {
		fy, g.toY = curY, curY
	}
	g.start = now
	g.toX = max(0, g.toX+dx)
	g.toY = max(0, g.toY+float64(dy))
	g.dx = g.toX - fx
	g.dy = g.toY - fy
	if g.loop != nil {
		g.loop.Start()
	}
	return true
}

func (g *editorWheelGlide) step(f ui.Frame) bool {
	if !g.active {
		return false
	}
	curX, curY := g.st.ScrollX(), g.st.ScrollY()
	// Yield immediately if scrollbar drag, keyboard, or GoTo moved the viewport.
	if math.Abs(curY-g.lastY) > 0.5 || math.Abs(float64(curX-g.lastX)) > 0.5 {
		g.active = false
		return false
	}
	if f.Now.Before(g.start) {
		g.start = f.Now
	}
	e := g.eased(f.Now)
	nx, ny := g.toX, g.toY
	if e < 1 {
		nx = g.toX - float32(float64(g.dx)*(1-e))
		ny = g.toY - g.dy*(1-e)
	}
	if g.dy != 0 {
		g.st.SetScrollY(ny)
	}
	if g.dx != 0 && !g.st.SoftWrap {
		g.st.SetScrollX(nx)
	}
	g.st.Refresh()
	afterX, afterY := g.st.ScrollX(), g.st.ScrollY()
	moved := afterX != curX || afterY != curY
	if moved && g.onScrolled != nil {
		g.onScrolled()
	}
	g.lastX, g.lastY = afterX, afterY
	if e >= 1 {
		g.active = false
		return false
	}
	if !moved && (math.Abs(ny-curY) > 0.5 || math.Abs(float64(nx-curX)) > 0.5) {
		g.active = false
		return false
	}
	return true
}

// attachDiffSmoothScroll installs the same 150ms cubic ease-out wheel
// glide on a DiffView, plus Cmd/Ctrl+wheel zoom when onZoom is set.
func attachDiffSmoothScroll(el ui.Element, ds *editor.DiffState, onZoom func(int)) {
	if ds == nil {
		return
	}
	c := ui.Current()
	g := &diffWheelGlide{ds: ds}
	g.loop = ui.OnFrame(g.step)
	g.loop.Stop()
	el.OnScroll(func(ev ui.ScrollEvent) bool {
		dx, dy := ev.Distance()
		if onZoom != nil && ev.Mods&ui.Cmd != 0 && dy != 0 {
			g.cancel()
			if dy < 0 {
				onZoom(1)
			} else {
				onZoom(-1)
			}
			return true
		}
		if ev.Mods&ui.Shift != 0 && dx == 0 {
			dx, dy = dy, 0
		}
		if dx != 0 && dy == 0 {
			return false // horizontal: DiffState has no public API
		}
		if dy == 0 {
			return false
		}
		if ev.Precise || c.Preferences().ReduceMotion || c.Instant() {
			g.cancel()
			before := ds.ScrollY()
			ds.SetScrollY(before + float64(dy))
			return ds.ScrollY() != before
		}
		return g.addNotch(c.Now(), dy)
	})
}

type diffWheelGlide struct {
	ds     *editor.DiffState
	loop   *ui.FrameLoop
	active bool
	start  time.Time
	dy     float64
	toY    float64
	lastY  float64
}

func (g *diffWheelGlide) eased(now time.Time) float64 {
	el := now.Sub(g.start)
	if el >= editorWheelGlideDuration {
		return 1
	}
	f := float64(max(el, 0)) / float64(editorWheelGlideDuration)
	return 1 - (1-f)*(1-f)*(1-f)
}

func (g *diffWheelGlide) cancel() {
	g.active = false
	if g.loop != nil {
		g.loop.Stop()
	}
}

func (g *diffWheelGlide) addNotch(now time.Time, dy float32) bool {
	cur := g.ds.ScrollY()
	if !g.active {
		if dy == 0 || (dy < 0 && cur <= 0) {
			return false
		}
		g.start = now
		g.toY = max(0, cur+float64(dy))
		g.dy = g.toY - cur
		g.lastY = cur
		g.active = true
		if g.loop != nil {
			g.loop.Start()
		}
		return true
	}
	if cur != g.lastY {
		g.toY = max(0, g.toY+(cur-g.lastY))
		g.lastY = cur
	}
	rest := 1 - g.eased(now)
	fy := g.toY - g.dy*rest
	if (g.toY-fy)*float64(dy) < 0 {
		fy, g.toY = cur, cur
	}
	g.start = now
	g.toY = max(0, g.toY+float64(dy))
	g.dy = g.toY - fy
	if g.loop != nil {
		g.loop.Start()
	}
	return true
}

func (g *diffWheelGlide) step(f ui.Frame) bool {
	if !g.active {
		return false
	}
	cur := g.ds.ScrollY()
	if math.Abs(cur-g.lastY) > 0.5 {
		g.active = false // scrollbar drag, keys or GoToHunk moved it
		return false
	}
	if f.Now.Before(g.start) {
		g.start = f.Now
	}
	e := g.eased(f.Now)
	next := g.toY
	if e < 1 {
		next = g.toY - g.dy*(1-e)
	}
	g.ds.SetScrollY(next)
	after := g.ds.ScrollY()
	moved := after != cur
	g.lastY = after
	if e >= 1 {
		g.active = false
		return false
	}
	if !moved && math.Abs(next-cur) > 0.5 {
		g.active = false
		return false
	}
	return true
}

// smoothScrollEditorToLine glides the editor viewport to targetLine over
// motionScroll (130ms cubic ease-out), matching Winc's jump-scroll glide.
// Snaps immediately under ReduceMotion/Instant or when no UI context is live.
func (a *App) smoothScrollEditorToLine(st *editor.State, targetLine int, onScrolled func()) {
	if st == nil {
		return
	}
	if a == nil || a.viewCtx == nil || a.viewCtx.Preferences().ReduceMotion || a.viewCtx.Instant() {
		st.ScrollTo(targetLine)
		if onScrolled != nil {
			onScrolled()
		}
		return
	}
	fromY := st.ScrollY()
	toY := max(0.0, st.LineTop(targetLine))
	if math.Abs(toY-fromY) < 1 {
		st.ScrollTo(targetLine)
		if onScrolled != nil {
			onScrolled()
		}
		return
	}
	start := a.viewCtx.Now()
	lastY := fromY
	ui.OnFrame(func(f ui.Frame) bool {
		curY := st.ScrollY()
		if math.Abs(curY-lastY) > 0.5 {
			return false
		}
		if f.Now.Before(start) {
			start = f.Now
		}
		el := f.Now.Sub(start)
		if el >= motionScroll {
			st.SetScrollY(toY)
			st.Refresh()
			if onScrolled != nil {
				onScrolled()
			}
			return false
		}
		p := float64(max(el, 0)) / float64(motionScroll)
		e := 1 - (1-p)*(1-p)*(1-p)
		ny := fromY + (toY-fromY)*e
		st.SetScrollY(ny)
		st.Refresh()
		lastY = st.ScrollY()
		if onScrolled != nil {
			onScrolled()
		}
		return true
	})
}

// attachEditorSmoothScroll installs a 150ms cubic ease-out wheel glide on el,
// matching MyGo's ScrollView feel, plus Cmd/Ctrl+wheel zoom when onZoom is set.
func attachEditorSmoothScroll(el ui.Element, st *editor.State, onZoom func(int), onScrolled ...func()) {
	c := ui.Current()
	g := &editorWheelGlide{st: st}
	if len(onScrolled) > 0 {
		g.onScrolled = onScrolled[0]
	}
	// Register loop inside the editor's reactive owner so unmount disposes it,
	// then stop immediately for zero idle CPU until a wheel event arrives.
	g.loop = ui.OnFrame(g.step)
	g.loop.Stop()

	el.OnScroll(func(ev ui.ScrollEvent) bool {
		dx, dy := ev.Distance()
		if onZoom != nil && ev.Mods&ui.Cmd != 0 && dy != 0 {
			g.cancel()
			if dy < 0 {
				onZoom(1)
			} else {
				onZoom(-1)
			}
			return true
		}
		if ev.Mods&ui.Shift != 0 && dx == 0 {
			dx, dy = dy, 0
		}
		if st.SoftWrap {
			dx = 0
		}
		if dx == 0 && dy == 0 {
			return false
		}
		if ev.Precise || c.Preferences().ReduceMotion || c.Instant() {
			g.cancel()
			beforeX, beforeY := st.ScrollX(), st.ScrollY()
			if dy != 0 {
				st.SetScrollY(beforeY + float64(dy))
			}
			if dx != 0 {
				st.SetScrollX(beforeX + dx)
			}
			moved := st.ScrollX() != beforeX || st.ScrollY() != beforeY
			if moved {
				st.Refresh()
				if g.onScrolled != nil {
					g.onScrolled()
				}
			}
			return moved
		}
		return g.addNotch(c.Now(), dx, dy)
	})
}
