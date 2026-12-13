package app

import (
	"fmt"
	"slices"

	isettings "vsgo/internal/settings"
)

// slotForNum maps a 1-based slot number to its stable string id.
func slotForNum(n int) string {
	if n <= 1 {
		return "main"
	}
	return fmt.Sprintf("main-%d", n)
}

func cloneWindowStates(in []isettings.WindowState) []isettings.WindowState {
	if len(in) == 0 {
		return nil
	}
	out := make([]isettings.WindowState, len(in))
	for i, w := range in {
		w.OpenProjects = slices.Clone(w.OpenProjects)
		out[i] = w
	}
	return out
}

// activeProjectFirst moves the window's active project to the front so
// a one-project-per-window restore lands on the project last in use.
func activeProjectFirst(descs []RecentProject, active string) []RecentProject {
	if active == "" || len(descs) < 2 {
		return descs
	}
	out := make([]RecentProject, 0, len(descs))
	for _, d := range descs {
		if sessionKeyForDesc(d) == active {
			out = append(out, d)
			break
		}
	}
	if len(out) == 0 {
		return descs
	}
	for _, d := range descs {
		if sessionKeyForDesc(d) != active {
			out = append(out, d)
		}
	}
	return out
}

// slotID is a's stable window slot; unregistered apps are "main".
func (a *App) slotID() string {
	if a == nil {
		return "main"
	}
	if a.slot != "" {
		return a.slot
	}
	if a.hub != nil {
		return a.hub.slotFor(a)
	}
	return slotForNum(a.windowID)
}

// captureWindowState snapshots a's window-level persisted fields only;
// shared Prefs/State stay hub-owned.
func captureWindowState(a *App) isettings.WindowState {
	st := isettings.WindowState{ID: a.slotID()}
	for _, b := range a.bundles {
		if b == nil || b.destroyed || b.editorRoot {
			continue
		}
		st.OpenProjects = append(st.OpenProjects, b.desc)
	}
	if a.activeBundle != nil && !a.activeBundle.editorRoot {
		st.ActiveProject = a.activeBundle.key
	}
	st.SidebarWidth = a.settings.SidebarWidth
	if a.sidebarW != nil && a.sidebarW.Peek() > 0 {
		st.SidebarWidth = a.sidebarW.Peek()
	}
	st.SidebarWidth = clampSidebarWidth(st.SidebarWidth)
	st.SidebarHidden = a.settings.SidebarHidden
	if a.sidebarVisible != nil {
		st.SidebarHidden = !a.sidebarVisible.Peek()
	}
	st.BottomPanelHeight = a.settings.BottomPanelHeight
	if a.bottomPanelH != nil && a.bottomPanelH.Peek() > 0 {
		st.BottomPanelHeight = a.bottomPanelH.Peek()
	}
	st.BottomPanelHeight = clampBottomPanelHeight(st.BottomPanelHeight)
	st.Zoom = a.settings.Zoom
	return st
}

// applyWindowState restores a's window-level fields from a snapshot.
func (a *App) applyWindowState(st isettings.WindowState) {
	if st.SidebarWidth != 0 {
		a.settings.SidebarWidth = clampSidebarWidth(st.SidebarWidth)
		a.setSidebarWidth(st.SidebarWidth)
	}
	a.settings.SidebarHidden = st.SidebarHidden
	if a.sidebarVisible != nil {
		a.sidebarVisible.Set(!st.SidebarHidden)
	}
	if st.BottomPanelHeight != 0 {
		a.settings.BottomPanelHeight = clampBottomPanelHeight(st.BottomPanelHeight)
		a.setBottomPanelHeight(st.BottomPanelHeight)
	}
	a.settings.Zoom = st.Zoom
}
