package app

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/gitsvc"
)

// committed line also gets a muted " Author, relative time • subject"
const maxBlameInlays = 4000

// relativeAgo formats t as the English relative-time tail of a blame
func relativeAgo(t, now time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		n := int(d / time.Minute)
		if n == 1 {
			return "1 minute ago"
		}
		return fmt.Sprintf("%d minutes ago", n)
	case d < 24*time.Hour:
		n := int(d / time.Hour)
		if n == 1 {
			return "1 hour ago"
		}
		return fmt.Sprintf("%d hours ago", n)
	case d < 48*time.Hour:
		return "yesterday"
	}
	days := int(d / (24 * time.Hour))
	switch {
	case days < 7:
		if days == 1 {
			return "1 day ago"
		}
		return fmt.Sprintf("%d days ago", days)
	case days < 30:
		n := days / 7
		if n == 1 {
			return "1 week ago"
		}
		return fmt.Sprintf("%d weeks ago", n)
	case days < 365:
		n := days / 30
		if n == 1 {
			return "1 month ago"
		}
		return fmt.Sprintf("%d months ago", n)
	default:
		n := days / 365
		if n == 1 {
			return "1 year ago"
		}
		return fmt.Sprintf("%d years ago", n)
	}
}

// blameInlaysFor builds the trailing inlays for lines over snap: one
func blameInlaysFor(lines []gitsvc.BlameLine, snap editor.Snapshot, now time.Time) []editor.Inlay {
	var out []editor.Inlay
	for _, bl := range lines {
		if len(out) >= maxBlameInlays {
			break
		}
		if bl.Summary == "" || bl.Line < 1 || bl.Line > snap.LineCount() {
			continue
		}
		li := bl.Line - 1
		end := snap.LineEnd(li)
		if start := snap.LineStart(li); end > start && snap.Slice(end-1, end) == "\r" {
			end--
		}
		out = append(out, editor.Inlay{
			Offset:   end,
			Text:     fmt.Sprintf("  %s, %s • %s", bl.Author, relativeAgo(bl.Time, now), bl.Summary),
			Trailing: true,
			Ellipsis: "…",
		})
	}
	return out
}

// applyBlameInlays sets the editor trailing inlays from the loaded
func (a *App) applyBlameInlays() {
	rel := a.gitState.blameRel.Peek()
	if !a.gitState.blameOpen.Peek() || rel == "" || rel != a.focusedFileRel() || a.bufs == nil {
		a.clearBlameInlays()
		return
	}
	d, ok := a.bufs.Get(rel)
	if !ok || d.State == nil || d.IsImage {
		a.clearBlameInlays()
		return
	}
	inlays := blameInlaysFor(a.gitState.blameLines.Peek(), d.Buffer.Snapshot(), time.Now())
	a.forEachEditorState(rel, func(st *editor.State) {
		st.SetInlays(inlays)
	})
	a.gitState.blameInlayRel = rel
	a.gitState.blameInlays = inlays
}

// clearBlameInlays resets every view of the file whose inlays it set.
func (a *App) clearBlameInlays() {
	if a.gitState.blameInlayRel != "" && a.bufs != nil {
		if _, ok := a.bufs.Get(a.gitState.blameInlayRel); ok {
			a.forEachEditorState(a.gitState.blameInlayRel, func(st *editor.State) {
				st.SetInlays(nil)
			})
		}
	}
	a.gitState.blameInlayRel = ""
	a.gitState.blameInlays = nil
}

// closeBlamePanel is the Blame panel's close path (the header ×):
// hides the panel and clears the editor trailing inlays with it.
func (a *App) closeBlamePanel() {
	a.gitState.blameOpen.Set(false)
	a.clearBlameInlays()
}
