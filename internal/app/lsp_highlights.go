package app

import (
	"context"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/bg"
	"vsgo/internal/buffers"
	"vsgo/internal/lsp"
)

const docHighlightDebounce = 180 * time.Millisecond

type docHighlightState struct {
	docHLTimer  *bg.Timer
	docHLGen    bg.Gen
	docHLSource func(context.Context, string, int) ([]lsp.DocumentHighlight, error)
}

func (a *App) stopDocHighlights() {
	if a.docHLTimer != nil {
		a.docHLTimer.Stop()
		a.docHLTimer = nil
	}
	a.docHLGen.Bump()
}

// scheduleDocHighlights debounces a semantic documentHighlight request for
// the caret in st and paints read/write occurrences via st.TextBackgrounds.
func (a *App) scheduleDocHighlights(d *buffers.Doc, st *editor.State) {
	if !a.activeTrusted() || d == nil || st == nil || d.Buffer == nil || d.External() || d.Untitled() || d.IsImage || d.IsBinary || d.Truncated {
		return
	}
	if a.lspm == nil && a.docHLSource == nil {
		return
	}
	if a.docHLTimer != nil {
		a.docHLTimer.Stop()
		a.docHLTimer = nil
	}
	tk := a.docHLGen.Next()
	bundle := a.activeBundle
	a.docHLTimer = bg.AfterFunc(docHighlightDebounce, func() {
		a.postRun(func() {
			if !tk.Current() || !a.bundleIsActive(bundle) || d.Buffer == nil {
				return
			}
			a.fetchDocHighlights(d, st, tk)
		})
	})
}

func (a *App) fetchDocHighlights(d *buffers.Doc, st *editor.State, tk bg.Ticket) {
	if !a.activeTrusted() || d == nil || st == nil || d.Buffer == nil {
		return
	}
	mgr := a.lspm
	src := a.docHLSource
	if mgr == nil && src == nil {
		return
	}
	off := st.Cursor()
	ver := d.Buffer.Version()
	uri := d.URI()
	bundle := a.activeBundle
	ctx := a.lspCtx
	if ctx == nil {
		ctx = a.rootContext()
	}
	bg.Go(func() {
		reqCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		var (
			hls []lsp.DocumentHighlight
			err error
		)
		if src != nil {
			hls, err = src(reqCtx, uri, off)
		} else {
			hls, err = mgr.DocumentHighlights(reqCtx, uri, off)
		}
		if err != nil {
			return
		}
		a.postRun(func() {
			if !tk.Current() || !a.bundleIsActive(bundle) || d.Buffer == nil || d.Buffer.Version() != ver {
				return
			}
			applyDocHighlights(st, hls)
		})
	})
}

func applyDocHighlights(st *editor.State, hls []lsp.DocumentHighlight) {
	if st == nil {
		return
	}
	if len(hls) == 0 {
		if len(st.TextBackgrounds) > 0 {
			st.TextBackgrounds = nil
			st.Refresh()
		}
		return
	}
	bgs := make([]editor.TextBackground, 0, len(hls))
	for _, h := range hls {
		if h.End <= h.Start {
			continue
		}
		col := s.LightDark(s.RGBA(14, 99, 156, 0.14), s.RGBA(86, 156, 214, 0.22))
		if h.Kind == 3 {
			// Write occurrence: slightly warmer/stronger tint.
			col = s.LightDark(s.RGBA(190, 92, 0, 0.18), s.RGBA(206, 145, 120, 0.26))
		}
		bgs = append(bgs, editor.TextBackground{Start: h.Start, End: h.End, Color: col})
	}
	st.TextBackgrounds = bgs
	st.Refresh()
}
