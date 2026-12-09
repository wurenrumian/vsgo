package app

import (
	"fmt"

	"github.com/egoist/mygo/ui"
)

// Window zoom (VS Code: Ctrl+= / Ctrl+- / Ctrl+0): the framework's
// SetZoom scales the whole content crisply, editor included. Levels
// are the usual browser steps; the choice persists in settings.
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
	for i := len(zoomLevels) - 1; i >= 0; i-- {
		if zoomLevels[i] < cur-0.001 {
			return zoomLevels[i]
		}
	}
	return zoomLevels[0]
}

func (a *App) setZoomLevel(z float32) {
	ui.Current().SetZoom(z)
	a.settings.Zoom = z
	a.saveSettingsSoon()
}

func (a *App) zoomBy(dir int) {
	a.setZoomLevel(nextZoomLevel(ui.Current().Zoom(), dir))
}

func (a *App) resetZoom() {
	a.setZoomLevel(1)
}

// zoomPercent renders the current zoom for the status bar ("125%").
func zoomPercent(z float32) string {
	return fmt.Sprintf("%d%%", int(z*100+0.5))
}
