package app

// Resizable splits (T-0047/T-0048): the sidebar width and the bottom
// panel area height. The framework's Split owns the drag itself
// (pointer, keyboard, double-click Reset, Limits); these helpers own
// the app-side contract every write path shares — clamp range,
// defaults, and the signal setters — so a loaded file, a settings
// reload and a drag all land in the same range.
//
// Framework facts this relies on (ui/split.go, beta.9):
//   - SplitLimits bound both panes and are applied by the split to
//     drags, arrow keys and layout alike (a minimum wins over room).
//   - Reset(v) makes a double-click on the divider restore v.
//   - The grip the pointer drags is max(6, gap) DIPs thick, laid over
//     the divider and a few DIPs over either pane; with Gap(0) the
//     panes stay flush and the framework paints a 1 DIP accent line
//     on the divider while it is hovered or dragged. There is no
//     app-facing style hook for the handle, so that built-in hover
//     line is the affordance (no fork, no vendoring).
//   - SplitVertical is the same split rotated (first above second);
//     Second() makes the signal measure the second (bottom) pane.

// Sidebar width bounds and default (T-0047). The 264 default is the
// historical settings default; 160..600 keeps the pane grabbable and
// the editor usable at any window size.
const (
	sidebarDefaultWidth = 264
	sidebarMinWidth     = 160
	sidebarMaxWidth     = 600
)

// Bottom panel area bounds and default (T-0048). The area's height is
// shared by whichever of Problems/Errors/Blame are open: a single
// panel takes all of it, several split it equally (Grow(1) each).
const (
	bottomPanelDefaultHeight = 180
	bottomPanelMinHeight     = 100
	bottomPanelMaxHeight     = 600
)

// clampSidebarWidth maps a stored/dragged width into
// sidebarMinWidth..sidebarMaxWidth; a non-positive value (an absent
// or zero field) means the default.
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

// clampBottomPanelHeight maps a stored/dragged height into
// bottomPanelMinHeight..bottomPanelMaxHeight; a non-positive value
// (an absent or zero field) means the default.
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
// all funnel here; the drag path is clamped by the split's Limits
// and again by the View watcher before persisting).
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

// anyBottomPanelOpen reports whether the bottom panel area is shown;
// it reads all three signals so a Show bound on it re-runs when any
// panel toggles.
func (a *App) anyBottomPanelOpen() bool {
	return a.showProblems.Get() || a.showErrors.Get() || a.gitState.blameOpen.Get()
}
