package app

import (
	"fmt"
	"slices"

	"github.com/egoist/mygo/ui"
)

// Window zoom (VS Code: Ctrl+= / Ctrl+- / Ctrl+0): the framework's
var zoomLevels = []float32{0.5, 0.6, 0.7, 0.8, 0.9, 1, 1.1, 1.25, 1.5, 1.75, 2, 2.5, 3, 4, 5}

// nextZoomLevel steps one level up (dir>0) or down from cur.
func nextZoomLevel(cur float32, dir int) float32 {
	if dir > 0 {
		for _, l := range zoomLevels {
			if l > cur+0.001 {
				return l
			}
		}
		return zoomLevels[len(zoomLevels)-1]
	}
	for _, zoomLevel := range slices.Backward(zoomLevels) {
		if zoomLevel < cur-0.001 {
			return zoomLevel
		}
	}
	return zoomLevels[0]
}

// zoomContext is the window context a's own zoom applies to: the
// mounted view context, else the ambient current context.
func (a *App) zoomContext() *ui.Context {
	if a.viewCtx != nil {
		return a.viewCtx
	}
	return ui.Current()
}

// applyZoomLevel sets a's level on a's own UI thread (callers marshal
// cross-window calls through postRun / editor-window Post).
func (a *App) applyZoomLevel(z float32) {
	a.settings.Zoom = z
	if a.viewCtx != nil {
		a.viewCtx.SetZoom(z)
	}
}

// zoomPeers lists the other workbench Apps sharing a's hub and/or
// orchestrator, deduplicated.
func (a *App) zoomPeers() []*App {
	seen := map[*App]bool{a: true}
	var out []*App
	add := func(o *App) {
		if o != nil && !seen[o] {
			seen[o] = true
			out = append(out, o)
		}
	}
	if a.hub != nil {
		for _, o := range a.hub.targets() {
			add(o)
		}
	}
	if a.orchestrator != nil {
		for _, o := range a.orchestrator.apps() {
			add(o)
		}
	}
	return out
}

// broadcastZoom pushes z to every peer workbench window and every
// editor-only window on its own UI thread, never writing another
// window's context or signals from this goroutine. Peers keep their
// settings in sync without saving: the source window already saves,
// and captureAllWindows reads each peer's updated level at flush.
func (a *App) broadcastZoom(z float32) {
	peers := a.zoomPeers()
	for _, o := range peers {
		peer := o
		peer.postRun(func() { peer.applyZoomLevel(z) })
	}
	seen := map[*editorWindow]bool{}
	applyTo := func(ew *editorWindow) {
		if ew == nil || seen[ew] || ew.ctx == nil {
			return
		}
		seen[ew] = true
		ctx := ew.ctx
		ctx.Post(func() { ctx.SetZoom(z) })
	}
	if a.orchestrator != nil {
		for _, ew := range slices.Clone(a.orchestrator.editorWindows) {
			applyTo(ew)
		}
	}
	for _, o := range peers {
		if o.orchestrator != nil {
			for _, ew := range slices.Clone(o.orchestrator.editorWindows) {
				applyTo(ew)
			}
		}
	}
}

func (a *App) setZoomLevel(z float32) {
	if c := a.zoomContext(); c != nil {
		c.SetZoom(z)
	}
	a.settings.Zoom = z
	a.saveSettingsSoon()
	a.broadcastZoom(z)
}

func (a *App) zoomBy(dir int) {
	a.setZoomLevel(nextZoomLevel(a.zoomContext().Zoom(), dir))
}

func (a *App) resetZoom() {
	a.setZoomLevel(1)
}

// zoomPercent renders the current zoom for the status bar ("125%").
func zoomPercent(z float32) string {
	return fmt.Sprintf("%d%%", int(z*100+0.5))
}
