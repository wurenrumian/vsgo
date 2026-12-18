package app

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
)

const (
	searchJumpScrollDuration = 190 * time.Millisecond
	searchJumpPulseDuration  = 620 * time.Millisecond
)

var colSearchJumpLine = s.LightDark(s.RGBA(255, 193, 7, 0.34), s.RGBA(255, 205, 90, 0.30))

// searchJumpAnim owns the scroll glide and target-line pulse for rapid
// repeated search-result clicks on one editor state.
type searchJumpAnim struct {
	loops  []*ui.FrameLoop
	active int
}

func (a *App) cancelSearchJump(st *editor.State) {
	if a.searchJumps == nil || st == nil {
		return
	}
	if anim := a.searchJumps[st]; anim != nil {
		for _, loop := range anim.loops {
			if loop != nil {
				loop.Stop()
			}
		}
		delete(a.searchJumps, st)
		st.LineBackgrounds = nil
		st.Refresh()
	}
}

func (a *App) finishSearchJumpLoop(st *editor.State, anim *searchJumpAnim) {
	anim.active--
	if anim.active <= 0 && a.searchJumps != nil && a.searchJumps[st] == anim {
		delete(a.searchJumps, st)
	}
}

// applyPendingGoto lands a stored goto request on st, selects an optional
// match span, and animates search jumps (both cross-file and same-file
// location changes) with a viewport glide plus a fading target-line pulse.
func (a *App) applyPendingGoto(st *editor.State, doc *buffers.Doc, pos editor.Pos, selLen int, animate bool) {
	if st == nil {
		return
	}
	fromY := st.ScrollY()
	st.GoTo(pos)
	if selLen > 0 && doc != nil && doc.Buffer != nil {
		start := st.Cursor()
		end := min(start+selLen, doc.Buffer.Len())
		if end > start {
			st.Select(start, end)
		}
	}
	if !animate {
		return
	}
	lineTop := st.LineTop(pos.Line)
	lineH := st.LineTop(pos.Line+1) - lineTop
	ready := st.ViewportHeight() > 0 && (pos.Line == 0 || lineTop > 0 || lineH > 0)
	if !ready {
		// The editor has not laid out its first frame yet: keep GoTo's
		// pending reveal so the mount lands on the target line, and only
		// play the target-line pulse now.
		a.animateSearchJump(st, pos.Line, fromY, fromY)
		return
	}
	targetY := max(0.0, lineTop-(st.ViewportHeight()-max(0.0, lineH))/2)
	st.SetScrollY(targetY) // clamp and drop GoTo's instant reveal
	toY := st.ScrollY()
	a.animateSearchJump(st, pos.Line, fromY, toY)
}

func (a *App) animateSearchJump(st *editor.State, line int, fromY, toY float64) {
	if st == nil {
		return
	}
	a.cancelSearchJump(st)
	if line < 0 || a == nil || a.viewCtx == nil || a.viewCtx.Preferences().ReduceMotion || a.viewCtx.Instant() {
		return
	}
	if a.searchJumps == nil {
		a.searchJumps = map[*editor.State]*searchJumpAnim{}
	}
	anim := &searchJumpAnim{}
	a.searchJumps[st] = anim

	doScroll := math.Abs(toY-fromY) >= 1
	if doScroll {
		st.SetScrollY(fromY)
	}
	st.LineBackgrounds = []editor.LineBackground{{First: line, Last: line, Color: colSearchJumpLine}}
	st.Refresh()
	start := a.viewCtx.Now()
	a.postRun(func() {
		if a.searchJumps[st] != anim {
			return
		}
		if doScroll {
			lastY := fromY
			scrollLoop := ui.OnFrame(func(f ui.Frame) bool {
				if cur := st.ScrollY(); math.Abs(cur-lastY) > 0.5 {
					a.finishSearchJumpLoop(st, anim)
					return false
				}
				if f.Now.Before(start) {
					start = f.Now
				}
				elapsed := f.Now.Sub(start)
				if elapsed >= searchJumpScrollDuration {
					st.SetScrollY(toY)
					st.Refresh()
					a.repaintMinimapForState(st)
					a.finishSearchJumpLoop(st, anim)
					return false
				}
				p := float64(max(elapsed, 0)) / float64(searchJumpScrollDuration)
				e := 1 - (1-p)*(1-p)*(1-p)
				st.SetScrollY(fromY + (toY-fromY)*e)
				st.Refresh()
				lastY = st.ScrollY()
				a.repaintMinimapForState(st)
				return true
			})
			anim.loops = append(anim.loops, scrollLoop)
			anim.active++
		}
		pulseLoop := ui.OnFrame(func(f ui.Frame) bool {
			if cur := a.searchJumps[st]; cur != anim {
				return false
			}
			if f.Now.Before(start) {
				start = f.Now
			}
			elapsed := f.Now.Sub(start)
			if elapsed >= searchJumpPulseDuration {
				st.LineBackgrounds = nil
				st.Refresh()
				a.finishSearchJumpLoop(st, anim)
				return false
			}
			t := float32(max(elapsed, 0)) / float32(searchJumpPulseDuration)
			rest := 1 - t
			st.LineBackgrounds = []editor.LineBackground{{First: line, Last: line, Color: colSearchJumpLine.Alpha(rest * rest)}}
			st.Refresh()
			return true
		})
		anim.loops = append(anim.loops, pulseLoop)
		anim.active++
	})
}
