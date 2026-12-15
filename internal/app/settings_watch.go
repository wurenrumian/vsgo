package app

import (
	"crypto/sha256"
	"os"
	"slices"
	"time"

	isettings "vsgo/internal/settings"
)

const settingsWatchSettle = 80 * time.Millisecond

type settingsHashState = isettings.HashState

func (a *App) stopSettingsWatch() {
	if a.hub != nil {
		a.hub.unregister(a)
	}
}

func (a *App) startSettingsWatch() {
	hub := a.ensureHub()
	hub.register(a)
}

// applyWatchedSettings applies an external edit on the UI thread.
// The hub watcher already dropped replays equal to its snapshot;
// here local prefs equality is the no-op check.
func (a *App) applyWatchedSettings(loaded Settings, hash [sha256.Size]byte) {
	data, err := os.ReadFile(a.settingsFile)
	if err != nil || sha256.Sum256(data) != hash {
		return
	}
	if settingsPrefsEqual(loaded, a.settings) {
		a.settingsMod = settingsFileModTime(a.settingsFile)
		return
	}
	a.applySharedPrefs(loaded)
	if a.hub != nil {
		prefs, _ := partitionSettingsMaps(loaded)
		a.hub.mu.Lock()
		a.hub.snapPrefs = prefs
		a.hub.mu.Unlock()
	}
	a.settingsMod = settingsFileModTime(a.settingsFile)
}

func (a *App) mergePrefsFromLoaded(loaded Settings) { a.applySharedPrefs(loaded) }

// applySharedPrefs copies shared Prefs only; window fields
// (sidebarHidden/widths/zoom/open projects) stay local.
func (a *App) applySharedPrefs(loaded Settings) {
	a.settings.ThemeMode = loaded.ThemeMode
	a.settings.EditorSoftWrap = loaded.EditorSoftWrap
	a.settings.EditorTabSize = loaded.EditorTabSize
	a.settings.EditorFontSize = loaded.EditorFontSize
	a.settings.EditorFontFamily = loaded.EditorFontFamily
	a.settings.EditorFontWeight = loaded.EditorFontWeight
	a.settings.EditorLineHeight = loaded.EditorLineHeight
	a.settings.EditorFontFeatures = loaded.EditorFontFeatures
	a.settings.ColumnGuides = slices.Clone(loaded.ColumnGuides)
	a.settings.PreviewMermaid = loaded.PreviewMermaid
	a.settings.EditorStickyScroll = loaded.EditorStickyScroll
	a.settings.EditorStickyScrollDepth = loaded.EditorStickyScrollDepth
	minimapWas := a.effectiveEditorMinimap()
	a.settings.EditorMinimap = loaded.EditorMinimap
	if a.effectiveEditorMinimap() != minimapWas {
		a.bumpLayoutVersion()
	}
	a.settings.FormatOnSave = loaded.FormatOnSave
	a.settings.OrganizeImportsOnSave = loaded.OrganizeImportsOnSave
	a.settings.FixAllOnSave = loaded.FixAllOnSave
	a.settings.AutoSave = loaded.AutoSave
	a.settings.ConfirmBeforeQuit = loaded.ConfirmBeforeQuit
	a.settings.RestoreLastProject = loaded.RestoreLastProject
	a.settings.ExplorerAutoReveal = loaded.ExplorerAutoReveal
	a.settings.ScmAllBranches = loaded.ScmAllBranches
	a.settings.UpdatesAutoCheck = loaded.UpdatesAutoCheck
	a.settings.UpdatesAutoDownload = loaded.UpdatesAutoDownload
	a.settings.UiFontSize = loaded.UiFontSize
	a.settings.AppIcon = loaded.AppIcon
	a.settings.Locale = loaded.Locale
	a.settings.UiDensity = loaded.UiDensity
	if len(loaded.Extra) > 0 {
		a.settings.Extra = isettings.CloneRawMap(loaded.Extra)
	} else {
		a.settings.Extra = nil
	}
	if a.hub != nil {
		prefs, _ := partitionSettingsMaps(a.settings)
		a.hub.mu.Lock()
		b := a.hub.basis[a]
		b.prefs = prefs
		a.hub.basis[a] = b
		a.hub.mu.Unlock()
	}
	a.refreshLSPUserSnapshot()
	a.markPrefsNotified()
	a.applySettingsKey("autoSave")
	a.applySettingsKey("updatesAutoCheck")
	a.applySettingsKey("updatesAutoDownload")
	a.applySettingsKey("editorStickyScroll")
	a.applySettingsKey("editorStickyScrollDepth")
	if a.themeMode != nil {
		a.themeMode.Set(a.settings.ThemeMode)
	}
	a.syncUIDensitySignal()
	a.applyEditorPrefs()
	a.applyThemeNow()
	a.applyAppIcon()
	a.applyLocale()
}

// applySharedState overlays shared State; per-key maps preserve
// local-only entries (e.g. this window's pending session).
func (a *App) applySharedState(loaded Settings) {
	if loaded.Sessions != nil {
		if a.settings.Sessions == nil {
			a.settings.Sessions = map[string]Session{}
		}
		for k, v := range loaded.Sessions {
			a.settings.Sessions[k] = cloneSession(v)
		}
	}
	if loaded.Recent != nil {
		a.settings.Recent = slices.Clone(loaded.Recent)
	}
	if loaded.ProjectShortcuts != nil {
		a.settings.ProjectShortcuts = slices.Clone(loaded.ProjectShortcuts)
	}
	if loaded.Last == nil {
		a.settings.Last = nil
	} else {
		last := *loaded.Last
		a.settings.Last = &last
	}
	if loaded.TrustedProjects != nil {
		if a.settings.TrustedProjects == nil {
			a.settings.TrustedProjects = map[string]bool{}
		}
		for k, v := range loaded.TrustedProjects {
			a.settings.TrustedProjects[k] = v
		}
	}
	if loaded.ServerOverrides != nil {
		if a.settings.ServerOverrides == nil {
			a.settings.ServerOverrides = map[string]string{}
		}
		for k, v := range loaded.ServerOverrides {
			a.settings.ServerOverrides[k] = v
		}
	}
	if loaded.LastRunVersion != "" {
		a.settings.LastRunVersion = loaded.LastRunVersion
	}
}

func cloneSession(s Session) Session {
	s.OpenFiles = slices.Clone(s.OpenFiles)
	s.Transient = slices.Clone(s.Transient)
	s.Expanded = slices.Clone(s.Expanded)
	s.Languages = cloneStringMap(s.Languages)
	s.Cursors = cloneCursorMap(s.Cursors)
	s.Scrolls = cloneIntMap(s.Scrolls)
	return s
}

func cloneStringMap(m map[string]string) map[string]string {
	if m == nil {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func cloneCursorMap(m map[string]FileCursor) map[string]FileCursor {
	if m == nil {
		return nil
	}
	out := make(map[string]FileCursor, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func cloneIntMap(m map[string]int) map[string]int {
	if m == nil {
		return nil
	}
	out := make(map[string]int, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// applyBroadcast is the hub publish arrival path (UI thread).
func (a *App) applyBroadcast(loaded Settings) {
	a.applySharedPrefs(loaded)
	a.applySharedState(loaded)
	// The shortcut row is settings-driven: bump so each window rebuilds
	// its chips when another window pins or unpins a project.
	a.bumpBundlesVer()
	a.settingsMod = settingsFileModTime(a.settingsFile)
	if a.settingsOpen != nil && a.settingsOpen.Peek() {
		a.panelSyncSignals()
		a.panelBump()
	}
}

func settingsPrefsEqual(x, y Settings) bool {
	xm, ym := settingsJSONMap(x), settingsJSONMap(y)
	for _, k := range prefsKeys() {
		if !mapKeyEqual(xm, ym, k) {
			return false
		}
	}
	for k := range x.Extra {
		if !mapKeyEqual(xm, ym, k) {
			return false
		}
	}
	for k := range y.Extra {
		if !mapKeyEqual(xm, ym, k) {
			return false
		}
	}
	return true
}
