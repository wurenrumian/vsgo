package app

import "github.com/egoist/mygo/ui"

// editorWindowDropOnHost reports whether local (editor-window content
// coordinates) falls inside the host window's screen rect.
func editorWindowDropOnHost(local ui.Point, ewRect, hostRect screenRect) bool {
	return hostRect.contains(ewRect.X+int(local.X), ewRect.Y+int(local.Y))
}

func editorWindowScreenRect(ew *editorWindow) screenRect {
	if ew == nil || ew.win == nil {
		return screenRect{}
	}
	b := ew.win.ContentBounds()
	return screenRect{X: b.X, Y: b.Y, W: b.Width, H: b.Height}
}

func (a *App) editorWindowDropOnHostWindow(ew *editorWindow, local ui.Point) bool {
	if a == nil {
		return false
	}
	return editorWindowDropOnHost(local, editorWindowScreenRect(ew), a.windowScreenRect())
}

// editorWindowTabPointer is the editor chip's pointer path: a press
// may become a drag back to the host window; a plain click activates.
func (a *App) editorWindowTabPointer(ew *editorWindow, t *editorWindowTab, ev ui.PointerEvent) {
	if ew == nil || t == nil {
		return
	}
	switch ev.Kind {
	case ui.PointerPress:
		if ev.Button == 2 {
			a.closeEditorWindowTab(ew, t.rel)
			return
		}
		if ev.Button != 0 {
			return
		}
		ew.dragRel = t.rel
		ew.dragStart = ev.Window
		ew.dragActive = false
	case ui.PointerMove:
		if ew.dragRel != t.rel {
			return
		}
		if !ew.dragActive {
			dx, dy := ev.Window.X-ew.dragStart.X, ev.Window.Y-ew.dragStart.Y
			if dx*dx+dy*dy < 36 {
				return
			}
			ew.dragActive = true
		}
	case ui.PointerRelease:
		rel, active := ew.dragRel, ew.dragActive
		ew.dragRel, ew.dragActive = "", false
		if rel != t.rel {
			return
		}
		if !active {
			ew.activateTab(t.rel)
			ew.focusEditor()
			return
		}
		if a.editorWindowDropOnHostWindow(ew, ev.Window) {
			a.returnEditorWindowTabToHost(ew, rel)
		}
	case ui.PointerCancel:
		ew.dragRel, ew.dragActive = "", false
	}
}
