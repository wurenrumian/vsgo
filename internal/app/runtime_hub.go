package app

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"

	"vsgo/internal/bg"
	"vsgo/internal/locales"
	isettings "vsgo/internal/settings"
)

// runtimeHub is the process-level single writer for settings files:
// one watcher, one 3-way snapshot, broadcasts to registered windows.
// Lock only guards data; UI updates always go through App.postRun.
type runtimeHub struct {
	mu           sync.Mutex
	file         string
	snapPrefs    map[string]json.RawMessage
	snapState    map[string]json.RawMessage
	hash         *settingsHashState
	watchStop    func()
	windows      map[*App]struct{}
	order        []*App
	basis        map[*App]hubBasis
	quitting     bool
	saveTimer    *bg.Timer
	saveSrc      *App
	appSlot      map[*App]string
	projectOwner map[string]string        // projectKey -> owning slot
	projects     map[string]sharedProject // projectKey -> registry entry
	winStates    []isettings.WindowState
}
type hubBasis struct {
	prefs map[string]json.RawMessage
	state map[string]json.RawMessage
}

// NewRuntimeHub creates a hub for file ("" resolves via settingsPath).
func NewRuntimeHub(file string) *runtimeHub { return newRuntimeHub(file) }

func newRuntimeHub(file string) *runtimeHub {
	if file == "" {
		file = settingsPath()
	}
	h := &runtimeHub{
		file:         file,
		hash:         &settingsHashState{},
		windows:      map[*App]struct{}{},
		basis:        map[*App]hubBasis{},
		appSlot:      map[*App]string{},
		projectOwner: map[string]string{},
		projects:     map[string]sharedProject{},
	}
	if file != "" {
		loaded := loadSettings(file)
		prefs, state := partitionSettingsMaps(loaded)
		h.snapPrefs, h.snapState = prefs, state
		// No canonical winStates seed: until an orchestrator captures
		// live windows, top-level fields publish as-is.
		if data, err := os.ReadFile(file); err == nil {
			h.hash.Store(data)
		}
	}
	return h
}

var (
	processHubMu   sync.Mutex
	processHubInst *runtimeHub
)

func processHubFor(file string) *runtimeHub {
	processHubMu.Lock()
	defer processHubMu.Unlock()
	if processHubInst == nil {
		processHubInst = newRuntimeHub(file)
	}
	return processHubInst
}

func (a *App) ensureHub() *runtimeHub {
	if a.hub != nil {
		return a.hub
	}
	if runningUnderTest() {
		a.hub = newRuntimeHub(a.settingsFile)
	} else {
		a.hub = processHubFor(a.settingsFile)
	}
	return a.hub
}

func (h *runtimeHub) register(a *App) {
	if a == nil {
		return
	}
	h.mu.Lock()
	if h.appSlot == nil {
		h.appSlot = map[*App]string{}
	}
	if h.projectOwner == nil {
		h.projectOwner = map[string]string{}
	}
	if a.slot != "" {
		h.appSlot[a] = a.slot
	}
	if _, ok := h.windows[a]; !ok {
		h.windows[a] = struct{}{}
		h.order = append(h.order, a)
	}
	if _, ok := h.basis[a]; !ok {
		prefs, state := partitionSettingsMaps(a.settings)
		h.basis[a] = hubBasis{prefs: prefs, state: state}
	}
	if h.snapPrefs == nil {
		h.snapPrefs, h.snapState = partitionSettingsMaps(a.settings)
	}
	h.mu.Unlock()
	h.startWatch()
}

func (h *runtimeHub) unregister(a *App) {
	if a == nil {
		return
	}
	h.mu.Lock()
	slot := a.slot
	if slot == "" {
		slot = h.appSlot[a]
	}
	if slot == "" {
		slot = "main"
	}
	for k, p := range h.projects {
		if p.OwnerSlot == slot {
			delete(h.projects, k)
		}
	}
	delete(h.windows, a)
	h.order = slices.DeleteFunc(h.order, func(x *App) bool { return x == a })
	delete(h.basis, a)
	delete(h.appSlot, a)
	last := len(h.windows) == 0
	h.mu.Unlock()
	if last {
		h.stop()
	}
}

func (h *runtimeHub) contains(a *App) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, ok := h.windows[a]
	return ok
}

func (h *runtimeHub) windowCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.windows)
}

func (h *runtimeHub) isWatching() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.watchStop != nil
}

func (h *runtimeHub) setSlot(a *App, slot string) {
	if a == nil || slot == "" {
		return
	}
	h.mu.Lock()
	if h.appSlot == nil {
		h.appSlot = map[*App]string{}
	}
	h.appSlot[a] = slot
	h.mu.Unlock()
}

func (h *runtimeHub) slotFor(a *App) string {
	if a != nil && a.slot != "" {
		return a.slot
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if s := h.appSlot[a]; s != "" {
		return s
	}
	return "main"
}

func (h *runtimeHub) appForSlot(slot string) *App {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, a := range h.order {
		if h.appSlot[a] == slot || (slot == "main" && (h.appSlot[a] == "" || a.slot == "")) {
			return a
		}
	}
	return nil
}

// claimProject records slot as key's owner when unowned or already
// its owner; it returns the owning slot either way.
func (h *runtimeHub) claimProject(slot, key string) string {
	if key == "" {
		return ""
	}
	if slot == "" {
		slot = "main"
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.projectOwner == nil {
		h.projectOwner = map[string]string{}
	}
	if owner, ok := h.projectOwner[key]; ok {
		return owner
	}
	h.projectOwner[key] = slot
	return slot
}

func (h *runtimeHub) projectOwnerSlot(key string) (string, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	owner, ok := h.projectOwner[key]
	return owner, ok
}

func (h *runtimeHub) releaseProject(slot, key string) {
	if slot == "" {
		slot = "main"
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.projectOwner[key] == slot {
		delete(h.projectOwner, key)
	}
}

func (h *runtimeHub) releaseAllProjects(slot string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for k, owner := range h.projectOwner {
		if owner == slot {
			delete(h.projectOwner, k)
		}
	}
}

func (h *runtimeHub) setWindowStates(states []isettings.WindowState) {
	h.mu.Lock()
	h.winStates = cloneWindowStates(states)
	h.mu.Unlock()
}

func (h *runtimeHub) windowStates() []isettings.WindowState {
	h.mu.Lock()
	defer h.mu.Unlock()
	return cloneWindowStates(h.winStates)
}

func (h *runtimeHub) dropWindowState(slot string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.winStates = slices.DeleteFunc(h.winStates, func(w isettings.WindowState) bool { return w.ID == slot })
}

func (h *runtimeHub) isQuitting() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.quitting
}

func (h *runtimeHub) setQuitting(v bool) {
	h.mu.Lock()
	h.quitting = v
	h.mu.Unlock()
}

func (h *runtimeHub) snapshotPrefs() map[string]json.RawMessage {
	h.mu.Lock()
	defer h.mu.Unlock()
	return cloneRawMap(h.snapPrefs)
}

func (h *runtimeHub) snapshotState() map[string]json.RawMessage {
	h.mu.Lock()
	defer h.mu.Unlock()
	return cloneRawMap(h.snapState)
}

func (h *runtimeHub) targets() []*App {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]*App(nil), h.order...)
}

// publishPrefs writes src's dirty partitions (see publishAll).
func (h *runtimeHub) publishPrefs(src *App) { h.publishAll(src) }

// publishState writes src's dirty partitions (see publishAll).
func (h *runtimeHub) publishState(src *App) { h.publishAll(src) }

// publishAll is the single-writer save: 3-way splice src's dirty keys
// onto disk under the hub lock, advance snapshots, then broadcast the
// merged result to other windows. Per-window basis (src's partitions
// at its last publish) keeps stale shared keys in other windows from
// looking dirty when they publish before the broadcast is pumped.
func (h *runtimeHub) publishAll(src *App) {
	if src == nil || h.file == "" {
		return
	}
	refusedFuture := false
	h.mu.Lock()
	// Publish a copy: the canonical Windows snapshot and its main
	// top-level mirror belong on disk, but src's own window fields
	// (its settings copy drives its signals) must survive publish.
	pubSettings := src.settings
	if len(h.winStates) > 0 {
		pubSettings.Windows = cloneWindowStates(h.winStates)
		pubSettings.ApplyMainWindowMirror()
		src.settings.Windows = pubSettings.Windows
	}
	curPrefs, curState := partitionSettingsMaps(pubSettings)
	basis := h.basis[src]
	snapPrefs := basis.prefs
	if snapPrefs == nil {
		snapPrefs = h.snapPrefs
	}
	snapState := basis.state
	if snapState == nil {
		snapState = h.snapState
	}
	if snapPrefs == nil {
		snapPrefs = map[string]json.RawMessage{}
	}
	if snapState == nil {
		snapState = map[string]json.RawMessage{}
	}

	writeWhole := func() bool {
		if err := saveSettingsFile(h.file, pubSettings); err != nil {
			return false
		}
		prefs, state := partitionSettingsMaps(pubSettings)
		h.snapPrefs, h.snapState = prefs, state
		h.basis[src] = hubBasis{prefs: cloneRawMap(curPrefs), state: cloneRawMap(curState)}
		src.settingsMod = settingsFileModTime(h.file)
		h.noteWrittenLocked()
		return true
	}

	diskPrefs, diskState, err := readDiskPartitions(h.file)
	var loaded Settings
	switch {
	case err != nil && isFutureVersion(err):
		refusedFuture = true
	case err != nil:
		if !writeWhole() {
			h.mu.Unlock()
			return
		}
		loaded = loadSettings(h.file)
	default:
		outPrefs, outState, merr := mergeSettingsPartitions(diskPrefs, diskState, curPrefs, curState, snapPrefs, snapState)
		if merr != nil {
			if !writeWhole() {
				h.mu.Unlock()
				return
			}
			loaded = loadSettings(h.file)
			break
		}
		if werr := writeSettingsPartitions(h.file, outPrefs, outState); werr != nil {
			h.mu.Unlock()
			return
		}
		h.snapPrefs, h.snapState = cloneRawMap(outPrefs), cloneRawMap(outState)
		h.basis[src] = hubBasis{prefs: cloneRawMap(curPrefs), state: cloneRawMap(curState)}
		src.settingsMod = settingsFileModTime(h.file)
		h.noteWrittenLocked()
		loaded = loadSettings(h.file)
	}
	if h.saveSrc == src && h.saveTimer != nil {
		h.saveTimer.Stop()
		h.saveTimer = nil
		h.saveSrc = nil
	}
	targets := append([]*App(nil), h.order...)
	h.mu.Unlock()

	if refusedFuture {
		msg := locales.ToastSettingsNotSavedNewer(h.file)
		src.postRun(func() { src.toastMsg(msg) })
		return
	}
	for _, other := range targets {
		if other == src {
			continue
		}
		other.postRun(func() { other.applyBroadcast(loaded) })
	}
}

func isFutureVersion(err error) bool {
	return errors.Is(err, isettings.ErrFutureVersion)
}

func (h *runtimeHub) noteWrittenLocked() {
	if data, err := os.ReadFile(h.file); err == nil {
		h.hash.Store(data)
	}
}

func (h *runtimeHub) scheduleSave(src *App) {
	if src == nil {
		return
	}
	h.mu.Lock()
	if h.saveTimer != nil {
		h.saveTimer.Stop()
	}
	h.saveSrc = src
	h.saveTimer = bg.AfterFunc(400*time.Millisecond, func() {
		h.mu.Lock()
		pending := h.saveSrc
		h.mu.Unlock()
		if pending != nil {
			pending.postRun(func() { pending.saveSettings() })
		}
	})
	h.mu.Unlock()
}

func (h *runtimeHub) hasPendingSave(a *App) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.saveTimer != nil && h.saveSrc == a
}

// cancelPendingSave drops a's debounced save; reports whether one was pending.
func (h *runtimeHub) cancelPendingSave(a *App) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.saveTimer == nil || h.saveSrc != a {
		return false
	}
	h.saveTimer.Stop()
	h.saveTimer = nil
	h.saveSrc = nil
	return true
}

func (h *runtimeHub) stop() {
	h.mu.Lock()
	if h.saveTimer != nil {
		h.saveTimer.Stop()
		h.saveTimer = nil
		h.saveSrc = nil
	}
	stopFn := h.watchStop
	h.watchStop = nil
	h.mu.Unlock()
	if stopFn != nil {
		stopFn()
	}
}

func (h *runtimeHub) startWatch() {
	kbPath := keybindingsPath()
	h.mu.Lock()
	if h.watchStop != nil || (h.file == "" && kbPath == "") {
		h.mu.Unlock()
		return
	}
	h.mu.Unlock()
	w, err := fsnotify.NewWatcher()
	if err != nil {
		log.Printf("settings watch: %v", err)
		return
	}
	seen := map[string]bool{}
	added := 0
	watchDir := func(file string, required bool) bool {
		if file == "" {
			return true
		}
		dir := filepath.Dir(file)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			log.Printf("settings watch: create dir: %v", err)
			return !required
		}
		key := filepath.Clean(dir)
		if runtime.GOOS == "windows" {
			key = strings.ToLower(key)
		}
		if seen[key] {
			return true
		}
		seen[key] = true
		if err := w.Add(dir); err != nil {
			log.Printf("settings watch: %v", err)
			return !required
		}
		added++
		return true
	}
	if !watchDir(h.file, true) || !watchDir(kbPath, false) || added == 0 {
		w.Close()
		return
	}
	if h.file != "" {
		if data, err := os.ReadFile(h.file); err == nil {
			h.hash.Store(data)
		}
	}
	var once sync.Once
	stopFn := func() { once.Do(func() { w.Close() }) }
	h.mu.Lock()
	if h.watchStop != nil {
		h.mu.Unlock()
		w.Close()
		return
	}
	h.watchStop = stopFn
	h.mu.Unlock()
	go h.watchLoop(w, kbPath)
}

func (h *runtimeHub) watchLoop(w *fsnotify.Watcher, kbPath string) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("settings watch: panic: %v", r)
		}
		_ = w.Close()
	}()
	cleanTarget := func(p string) string {
		if p == "" {
			return ""
		}
		return filepath.Clean(p)
	}
	settingsClean := cleanTarget(h.file)
	kbClean := cleanTarget(kbPath)
	pathMatches := func(name, target string) bool {
		if target == "" {
			return false
		}
		cleaned := filepath.Clean(name)
		if runtime.GOOS == "windows" {
			return strings.EqualFold(cleaned, target)
		}
		return cleaned == target
	}
	var settle <-chan time.Time
	settingsDirty, kbDirty := false, false
	for {
		select {
		case ev, ok := <-w.Events:
			if !ok {
				return
			}
			if ev.Op&(fsnotify.Write|fsnotify.Create|fsnotify.Rename) != 0 {
				s := pathMatches(ev.Name, settingsClean)
				k := pathMatches(ev.Name, kbClean)
				if s || k {
					settingsDirty = settingsDirty || s
					kbDirty = kbDirty || k
					settle = time.After(settingsWatchSettle)
				}
			}
		case err, ok := <-w.Errors:
			if !ok {
				return
			}
			log.Printf("settings watch: %v", err)
		case <-settle:
			settle = nil
			s, k := settingsDirty, kbDirty
			settingsDirty, kbDirty = false, false
			if s {
				h.settingsEdited()
			}
			if k {
				h.keybindingsEdited()
			}
		}
	}
}

func (h *runtimeHub) settingsEdited() {
	data, err := os.ReadFile(h.file)
	if err != nil {
		return
	}
	hash := sha256.Sum256(data)
	if cur, ok := h.hash.Load(); ok && cur == hash {
		return
	}
	var probe Settings
	if json.Unmarshal(data, &probe) != nil {
		return
	}
	loaded := loadSettings(h.file)
	loadedPrefs, _ := partitionSettingsMaps(loaded)
	h.mu.Lock()
	equal := h.snapPrefs != nil
	if equal {
		for _, k := range prefsKeys() {
			if !mapKeyEqual(loadedPrefs, h.snapPrefs, k) {
				equal = false
				break
			}
		}
	}
	targets := append([]*App(nil), h.order...)
	h.mu.Unlock()
	h.hash.Store(data)
	if equal {
		return
	}
	for _, a := range targets {
		a.postRun(func() { a.applyWatchedSettings(loaded, hash) })
	}
}

func (h *runtimeHub) keybindingsEdited() {
	for _, a := range h.targets() {
		a.postRun(func() { a.requestKeybindingsReload() })
	}
}

// confirmAllQuit runs the quit confirm across hub windows once;
// quitting short-circuits repeat calls.
func (h *runtimeHub) confirmAllQuit() bool {
	h.mu.Lock()
	if h.quitting {
		h.mu.Unlock()
		return true
	}
	targets := append([]*App(nil), h.order...)
	h.mu.Unlock()
	if !confirmAllQuitApps(targets) {
		return false
	}
	h.mu.Lock()
	h.quitting = true
	h.mu.Unlock()
	return true
}
