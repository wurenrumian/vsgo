package app

// Sidebar width bounds and default. The 264 default is the
// historical settings default; 160..600 keeps the pane grabbable
const (
	sidebarDefaultWidth = 264
	sidebarMinWidth     = 160
	sidebarMaxWidth     = 600
)

// Bottom panel area bounds and default height.
const (
	bottomPanelDefaultHeight = 180
	bottomPanelMinHeight     = 100
	bottomPanelMaxHeight     = 600
)

// clampSidebarWidth maps a stored/dragged width
func clampSidebarWidth(v float32) float32 {
	if !(v > 0) {
		return sidebarDefaultWidth
	}
	if v < sidebarMinWidth {
		return sidebarMinWidth
	}
	if v > sidebarMaxWidth {
		return sidebarMaxWidth
	}
	return v
}

// clampBottomPanelHeight maps a stored/dragged height
func clampBottomPanelHeight(v float32) float32 {
	if !(v > 0) {
		return bottomPanelDefaultHeight
	}
	if v < bottomPanelMinHeight {
		return bottomPanelMinHeight
	}
	if v > bottomPanelMaxHeight {
		return bottomPanelMaxHeight
	}
	return v
}

// setSidebarWidth stores w clamped (load, reload and watcher paths
func (a *App) setSidebarWidth(w float32) {
	if a.sidebarW != nil {
		a.sidebarW.Set(clampSidebarWidth(w))
	}
}

// setBottomPanelHeight stores h clamped (see setSidebarWidth).
func (a *App) setBottomPanelHeight(h float32) {
	if a.bottomPanelH != nil {
		a.bottomPanelH.Set(clampBottomPanelHeight(h))
	}
}

// anyBottomPanelOpen reports whether the bottom panel area is shown
func (a *App) anyBottomPanelOpen() bool {
	return a.showProblems.Get() || a.showErrors.Get() || a.gitState.blameOpen.Get() || (a.showRefs != nil && a.showRefs.Get())
}
