package app

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

const (
	editorFindDeferLines   = 1000
	editorFindOpenDefer    = motionSlow
	editorFindTypeDebounce = 90 * time.Millisecond
)

// editorJumpScroll glides an editor state's viewport to a programmatic
// jump (Find match, Go to Line preview/commit/cancel) over motionScroll.
// It yields to any external scroll change and is replaced by a newer jump.
type editorJumpScroll struct {
	loop *ui.FrameLoop
}

func (a *App) cancelEditorJumpScroll(st *editor.State) {
	if a == nil || a.jumpScrolls == nil || st == nil {
		return
	}
	if g := a.jumpScrolls[st]; g != nil {
		delete(a.jumpScrolls, st)
		if g.loop != nil {
			g.loop.Stop()
			g.loop = nil
		}
	}
}

func (a *App) notifyEditorScrolled(st *editor.State) {
	if a == nil || st == nil {
		return
	}
	a.repaintMinimapForState(st)
	for _, c := range a.stickyControllers {
		if c.st == st {
			c.publish(a)
		}
	}
}

// glideEditorScroll moves st from fromY to toY. The target is clamped
// before starting; a jump from the old scroll position is required so a
// pending reveal does not snap. onY receives every shown position.
func (a *App) glideEditorScroll(st *editor.State, fromY, toY float64, onY func(float64)) {
	if st == nil {
		return
	}
	a.cancelEditorJumpScroll(st)
	st.SetScrollY(toY)
	toY = st.ScrollY()
	if onY != nil {
		onY(fromY)
	}
	if math.Abs(toY-fromY) < 0.5 {
		if onY != nil {
			onY(toY)
		}
		st.Refresh()
		a.notifyEditorScrolled(st)
		return
	}
	if a == nil || a.viewCtx == nil || a.viewCtx.Preferences().ReduceMotion || a.viewCtx.Instant() {
		if onY != nil {
			onY(toY)
		}
		st.Refresh()
		a.notifyEditorScrolled(st)
		return
	}
	if a.jumpScrolls == nil {
		a.jumpScrolls = map[*editor.State]*editorJumpScroll{}
	}
	g := &editorJumpScroll{}
	a.jumpScrolls[st] = g
	st.SetScrollY(fromY)
	st.Refresh()
	start := a.viewCtx.Now()
	lastY := fromY
	a.postRun(func() {
		if a.jumpScrolls[st] != g {
			return
		}
		g.loop = ui.OnFrame(func(f ui.Frame) bool {
			if a.jumpScrolls[st] != g {
				return false
			}
			if math.Abs(st.ScrollY()-lastY) > 0.5 {
				delete(a.jumpScrolls, st)
				g.loop = nil
				return false
			}
			if f.Now.Before(start) {
				start = f.Now
			}
			elapsed := f.Now.Sub(start)
			ny := toY
			if elapsed < motionScroll {
				p := float64(max(elapsed, 0)) / float64(motionScroll)
				e := 1 - (1-p)*(1-p)*(1-p)
				ny = fromY + (toY-fromY)*e
			}
			st.SetScrollY(ny)
			st.Refresh()
			lastY = st.ScrollY()
			if onY != nil {
				onY(lastY)
			}
			a.notifyEditorScrolled(st)
			if elapsed >= motionScroll {
				delete(a.jumpScrolls, st)
				g.loop = nil
				return false
			}
			return true
		})
	})
}

// editorGoToCenterY is where MyGo's Go to Line preview centers a line.
func editorGoToCenterY(st *editor.State, line int) float64 {
	if st == nil {
		return 0
	}
	line = max(line, 0)
	top := st.LineTop(line)
	h := st.LineTop(line+1) - top
	if h <= 0 {
		h = 1
	}
	vh := st.ViewportHeight()
	if vh <= 0 {
		return max(0, top)
	}
	return max(0, top-(vh-min(h, vh))/2)
}

// editorFindRevealY mirrors revealCenter for the newest caret: only an
// off-screen match scrolls, centered in the viewport.
func editorFindRevealY(st *editor.State, fromY float64) (float64, bool) {
	if st == nil {
		return fromY, false
	}
	curY := st.ScrollY()
	r, ok := st.Rect(st.Cursor())
	if !ok {
		return fromY, false
	}
	top := curY + float64(r.Y)
	h := float64(r.H)
	vh := st.ViewportHeight()
	if vh <= 0 || top >= fromY && top+h <= fromY+vh {
		return fromY, false
	}
	return max(0, top-(vh-min(h, vh))/2), true
}

func (a *App) scheduleFindQueryJump(st *editor.State, f *editor.FindBar, anim *editorTopBarAnim) {
	if st == nil || f == nil {
		return
	}
	if anim == nil || !a.topBarMotionOn() || st.Buffer == nil || st.Buffer.LineCount() < editorFindDeferLines {
		if anim != nil {
			anim.cancelPendingSearch()
		}
		a.animatedFindQuery(st, f)
		return
	}
	if anim.closing.Peek() || f.Query().Peek() == "" {
		anim.cancelPendingSearch()
		return
	}
	if anim.cancelSearch != nil {
		anim.cancelSearch()
		anim.cancelSearch = nil
	}
	delay := editorFindTypeDebounce
	if a.viewCtx != nil {
		if elapsed := a.viewCtx.Now().Sub(anim.openedAt); elapsed >= 0 && elapsed < motionSlow {
			delay = max(delay, editorFindOpenDefer-elapsed)
		}
	}
	anim.searching.Set(true)
	anim.cancelSearch = a.viewCtx.After(delay, func() {
		anim.cancelSearch = nil
		if anim.closing.Peek() {
			anim.searching.Set(false)
			return
		}
		a.animatedFindQuery(st, f)
		anim.searching.Set(false)
	})
}

func (a *App) animatedFindQuery(st *editor.State, f *editor.FindBar) {
	if st == nil || f == nil || !a.topBarMotionOn() {
		return
	}
	q := f.Query().Peek()
	if q == "" {
		return
	}
	fromY := st.ScrollY()
	// Take ownership of the query's reveal so MyGo keeps layout, while
	// the app selects the nearest match and glides to it.
	st.SetFindQuery(editor.FindQuery{
		Text:          q,
		CaseSensitive: f.CaseSensitive().Peek(),
		WholeWord:     f.WholeWord().Peek(),
		Regexp:        f.Regexp().Peek(),
	})
	// Nearest match at or after the caret matches the framework's
	// update path: Previous then Next lands on that same match.
	f.Previous()
	f.Next()
	targetY, needed := editorFindRevealY(st, fromY)
	if !needed {
		return
	}
	a.glideEditorScroll(st, fromY, targetY, nil)
}

func (a *App) animatedFindStep(st *editor.State, f *editor.FindBar, dir int) {
	if st == nil || f == nil {
		return
	}
	if a != nil && a.findBarAnims != nil {
		if anim := a.findBarAnims[f]; anim != nil {
			anim.cancelPendingSearch()
		}
	}
	fromY := st.ScrollY()
	if dir > 0 {
		f.Next()
	} else {
		f.Previous()
	}
	targetY, needed := editorFindRevealY(st, fromY)
	if !needed {
		return
	}
	a.glideEditorScroll(st, fromY, targetY, nil)
}
