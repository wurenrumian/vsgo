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
)

// Live reload of the user settings file (T-0039 foundation): an
// external edit (a text editor fixing settings.json while vsgo is
// open) applies immediately, instead of waiting for the settings
// panel's open-time mtime check (reloadSettingsIfChanged, which stays
// as the idempotent backstop). Only the prefs file a.settingsFile is
// watched; the state file (split deferred to a later batch) is out of
// scope — its events never match the path filter below.
//
// Threading follows watcher.go: the fsnotify loop only reads and
// hashes the file; everything that touches signals or a.settings is
// marshalled to the UI thread through postRun.

// settingsWatchSettle is the quiet period after the last matching
// event before the file is read (mayoi's Watch precedent): editors
// saving in pieces (or temp+rename) emit bursts, and reading
// mid-write would parse a torn file.
const settingsWatchSettle = 80 * time.Millisecond

// settingsHashState is the shared record of the settings file bytes
// last written (or last fully processed) by this process: the
// self-write suppression key (mayoi's `written`). saveSettings stores
// the hash at write time — not when the watcher gets around to
// reading — because a debounced save's echo can reach the watcher
// after the UI has already moved a.settings on to a newer value for
// the next, still-pending save; comparing against the live settings
// (prefs equality) then misses, and a wholesale replace would roll
// the newer in-memory value back to the echoed bytes. The mutex
// guards the timer/UI-thread stores against the watcher goroutine's
// loads.
type settingsHashState struct {
	mu    sync.Mutex
	hash  [sha256.Size]byte
	valid bool
}

func (s *settingsHashState) store(data []byte) {
	s.mu.Lock()
	s.hash = sha256.Sum256(data)
	s.valid = true
	s.mu.Unlock()
}

func (s *settingsHashState) load() ([sha256.Size]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hash, s.valid
}

// noteSettingsWritten records the hash of the settings file just
// written by saveSettings, so the watcher ignores the echo as our
// own write whatever a.settings has since become. Called from
// saveSettings (settings.go) only on a successful save; a no-op when
// the watcher was never started. The read-back window (an external
// write landing between our save and this read) can mislabel that
// one external content as ours; its next edit still applies.
func (a *App) noteSettingsWritten() {
	if a.settingsHash == nil {
		return
	}
	if data, err := os.ReadFile(a.settingsFile); err == nil {
		a.settingsHash.store(data)
	}
}

// stopSettingsWatch stops this instance's settings watcher and its
// pending debounced save (idempotent; nil-safe). Window close via
// the orchestrator calls it so a closed skeleton window's watcher
// cannot post into a dead App (T-0050 A4 tranche 1). Production
// process exit never calls it — the OS reclaims the watcher.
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
// for external edits. It is a no-op when settings are disabled
// (a.settingsFile == "", e.g. under bare `go test`) and when a watcher
// is already running. The stop func is stored in
// a.settingsWatchStop and is idempotent. Any setup failure is logged
// and leaves the mtime-on-open path as the fallback.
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
	// Watch the directory, not the file: saveSettingsFile (and most
	// editors) replace settings.json via rename, which would drop a
	// file watch after the first save.
	if err := w.Add(dir); err != nil {
		w.Close()
		log.Printf("settings watch: %v", err)
		return
	}
	// Seed the hash state with the bytes loaded at startup: a rewrite
	// of identical content then never echoes (insurance 1).
	if data, err := os.ReadFile(a.settingsFile); err == nil {
		a.settingsHash.store(data)
	}
	var stopOnce sync.Once
	a.settingsWatchStop = func() {
		stopOnce.Do(func() { w.Close() })
	}
	go a.settingsWatchLoop(w)
}

// settingsWatchLoop consumes fsnotify events until the watcher is
// closed (stop) or errors. A panic here is recovered and logged: a
// settings watcher must never take the editor down.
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
// period. Read/parse failures (torn write, bad JSON, file gone) keep
// the in-memory settings and deliberately do NOT advance the stored
// hash, so the next valid save is still seen as a change. Bytes
// hashing equal to the stored hash are our own write (recorded at
// save time by noteSettingsWritten, or processed on an earlier
// event) and are ignored. A changed, parseable file advances the
// stored hash and posts the apply to the UI thread.
func (a *App) settingsWatchEdited() {
	data, err := os.ReadFile(a.settingsFile)
	if err != nil {
		return
	}
	hash := sha256.Sum256(data)
	if cur, ok := a.settingsHash.load(); ok && cur == hash {
		return // our own write, or already processed: no echo
	}
	var probe Settings
	if json.Unmarshal(data, &probe) != nil {
		return // bad JSON: keep old values, keep the stored hash put
	}
	a.settingsHash.store(data)
	loaded := loadSettings(a.settingsFile)
	a.postRun(func() { a.applyWatchedSettings(loaded, hash) })
}

// applyWatchedSettings runs on the UI thread (via postRun) with the
// settings loaded from an external edit, plus the hash of the bytes
// they were loaded from. Two short-circuits, in order:
//
//   - Stale: the file's current hash differs from hash — a newer
//     write (ours, pending in a debounced save's a.settings, or a
//     further external edit with its own watcher event coming) has
//     superseded this snapshot. Applying it would roll newer state
//     back, so drop it.
//   - Prefs-equal: the loaded Prefs face is identical to the live
//     a.settings (the echo of our own save whose bytes were not the
//     ones recorded at save time, e.g. the startup seed). Record the
//     new mtime only, no apply frame.
//
// Otherwise only the Prefs fields of loaded are copied into
// a.settings (State fields keep their live in-memory values, so an
// external settings.json edit can never clobber State changes still
// pending in the debounced save), only settingsSnapPrefs is
// advanced, and the result is applied in reloadSettingsIfChanged's
// order.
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

// mergePrefsFromLoaded copies only Prefs fields from loaded into
// a.settings, advances only the Prefs merge snapshot, and refreshes
// the LSP snapshot (marking the new Prefs as the notified hash so
// the next State-only save does not re-notify). UI thread. Shared
// by applyWatchedSettings and reloadSettingsIfChanged.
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
// Settings encodes identically (schema-driven, so new Prefs fields
// are covered automatically; *bool nil vs false stay distinct).
func settingsPrefsEqual(x, y Settings) bool {
	xm, ym := settingsJSONMap(x), settingsJSONMap(y)
	for _, k := range prefsKeys() {
		if string(xm[k]) != string(ym[k]) {
			return false
		}
	}
	return true
}
