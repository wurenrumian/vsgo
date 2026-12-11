package app

import (
	"crypto/sha256"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"

	isettings "vsgo/internal/settings"
)

// settingsWatchSettle is the quiet period after the last matching
const settingsWatchSettle = 80 * time.Millisecond

// settingsHashState aliases isettings.HashState: the shared record
type settingsHashState = isettings.HashState

// noteSettingsWritten records the hash at write time so the watcher ignores our own echo.
func (a *App) noteSettingsWritten() {
	if a.settingsHash == nil {
		return
	}
	if data, err := os.ReadFile(a.settingsFile); err == nil {
		a.settingsHash.Store(data)
	}
}

// stopSettingsWatch stops this instance's settings watcher
func (a *App) stopSettingsWatch() {
	if a.settingsWatchStop != nil {
		a.settingsWatchStop()
		a.settingsWatchStop = nil
	}
	if a.saveTimer != nil {
		a.saveTimer.Stop()
		a.saveTimer = nil
	}
}

// startSettingsWatch starts watching the directory of a.settingsFile
func (a *App) startSettingsWatch() {
	if a.settingsFile == "" || a.settingsWatchStop != nil {
		return
	}
	if a.settingsHash == nil {
		a.settingsHash = &settingsHashState{}
	}
	dir := filepath.Dir(a.settingsFile)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Printf("settings watch: create dir: %v", err)
		return
	}
	w, err := fsnotify.NewWatcher()
	if err != nil {
		log.Printf("settings watch: %v", err)
		return
	}
	// Watch the directory, not the file: rename-replace saves would drop a file watch.
	if err := w.Add(dir); err != nil {
		w.Close()
		log.Printf("settings watch: %v", err)
		return
	}
	if data, err := os.ReadFile(a.settingsFile); err == nil {
		a.settingsHash.Store(data)
	}
	var stopOnce sync.Once
	a.settingsWatchStop = func() {
		stopOnce.Do(func() { w.Close() })
	}
	go a.settingsWatchLoop(w)
}

// settingsWatchLoop consumes fsnotify events until the watcher
func (a *App) settingsWatchLoop(w *fsnotify.Watcher) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("settings watch: panic: %v", r)
		}
		_ = w.Close()
	}()
	cleanPath := filepath.Clean(a.settingsFile)
	pathMatches := func(name string) bool {
		cleaned := filepath.Clean(name)
		if runtime.GOOS == "windows" {
			return strings.EqualFold(cleaned, cleanPath)
		}
		return cleaned == cleanPath
	}
	var settle <-chan time.Time
	for {
		select {
		case ev, ok := <-w.Events:
			if !ok {
				return
			}
			if pathMatches(ev.Name) && ev.Op&(fsnotify.Write|fsnotify.Create|fsnotify.Rename) != 0 {
				settle = time.After(settingsWatchSettle)
			}
		case err, ok := <-w.Errors:
			if !ok {
				return
			}
			log.Printf("settings watch: %v", err)
		case <-settle:
			settle = nil
			a.settingsWatchEdited()
		}
	}
}

// settingsWatchEdited runs on the watcher goroutine after the quiet
func (a *App) settingsWatchEdited() {
	data, err := os.ReadFile(a.settingsFile)
	if err != nil {
		return
	}
	hash := sha256.Sum256(data)
	if cur, ok := a.settingsHash.Load(); ok && cur == hash {
		return // our own write, or already processed: no echo
	}
	var probe Settings
	if json.Unmarshal(data, &probe) != nil {
		return // bad JSON: keep old values, keep the stored hash put
	}
	a.settingsHash.Store(data)
	loaded := loadSettings(a.settingsFile)
	a.postRun(func() { a.applyWatchedSettings(loaded, hash) })
}

// applyWatchedSettings runs on the UI thread (via postRun) with the
// settings loaded from an external edit, plus the hash of the bytes
func (a *App) applyWatchedSettings(loaded Settings, hash [sha256.Size]byte) {
	data, err := os.ReadFile(a.settingsFile)
	if err != nil || sha256.Sum256(data) != hash {
		return
	}
	if settingsPrefsEqual(loaded, a.settings) {
		a.settingsMod = settingsFileModTime(a.settingsFile)
		return
	}
	a.mergePrefsFromLoaded(loaded)
	a.settingsMod = settingsFileModTime(a.settingsFile)
	a.setSidebarWidth(a.settings.SidebarWidth)
	a.setBottomPanelHeight(a.settings.BottomPanelHeight)
	a.sidebarVisible.Set(!a.settings.SidebarHidden)
	a.themeMode.Set(a.settings.ThemeMode)
	a.applyEditorPrefs()
	a.applyThemeNow()
	a.applyAppIcon()
}

// mergePrefsFromLoaded copies only Prefs fields from loaded
func (a *App) mergePrefsFromLoaded(loaded Settings) {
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
	a.settings.FormatOnSave = loaded.FormatOnSave
	a.settings.OrganizeImportsOnSave = loaded.OrganizeImportsOnSave
	a.settings.FixAllOnSave = loaded.FixAllOnSave
	a.settings.ConfirmBeforeQuit = loaded.ConfirmBeforeQuit
	a.settings.RestoreLastProject = loaded.RestoreLastProject
	a.settings.ScmAllBranches = loaded.ScmAllBranches
	a.settings.UiFontSize = loaded.UiFontSize
	a.settings.AppIcon = loaded.AppIcon
	a.settings.SidebarHidden = loaded.SidebarHidden
	prefs, _ := partitionSettingsMaps(a.settings)
	a.settingsMergeMu.Lock()
	a.settingsSnapPrefs = prefs
	a.settingsMergeMu.Unlock()
	a.refreshLSPUserSnapshot()
	a.markPrefsNotified()
}

// settingsPrefsEqual reports whether every Prefs field of two
func settingsPrefsEqual(x, y Settings) bool {
	xm, ym := settingsJSONMap(x), settingsJSONMap(y)
	for _, k := range prefsKeys() {
		if !mapKeyEqual(xm, ym, k) {
			return false
		}
	}
	return true
}
