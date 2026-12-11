package app

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	isettings "vsgo/internal/settings"
)

// Lightweight settings merge layer (T-0058 / design A2): diff-splice
// saves so two instances (or an instance and a hand editor) sharing
// the same settings files no longer overwrite each other's unrelated
// changes. The mechanism is data-driven at the JSON-map level: the
// App keeps the last-synced partition snapshot (prefs/state raw maps),
// each save splices only the keys this instance changed relative to
// that snapshot into the current on-disk maps, and three keys whose
// values are collections (recent/last, sessions, serverOverrides)
// get per-entry merge semantics instead of whole-value replacement.
//
// The snapshot is updated at exactly three points:
//   - initial load (App.New, from the loaded Settings),
//   - after this instance successfully writes (snapshot := this
//     instance's current partitions, NOT the merged-out partitions:
//     the written files may carry another writer's values for keys
//     this instance holds stale, and snapshotting those would mark
//     the stale in-memory values "dirty" on the next save and
//     overwrite the other writer — the exact loss this layer
//     exists to prevent. Invariant: the snapshot always equals
//     a.settings as of the last load/save/watcher-replace),
//   - when the watcher actually replaces a.settings
//     (applyWatchedSettings' main path — never its Prefs-equal
//     short-circuit, see settings_watch.go for why State-only
//     external edits must stay "dirty-free" against the old snapshot
//     so the next save preserves the disk value instead of
//     overwriting it with the stale in-memory one).
//
// saveSettingsFile (whole-table write) is unchanged as the test and
// fallback path; only App.saveSettings goes through the merge.
// The project folder file (.vsgo/settings.json) is deliberately out
// of scope: its multi-instance race is recorded, not solved, here.

// errFutureSettingsVersion is isettings.ErrFutureVersion under the
// app-local name existing tests use.
var errFutureSettingsVersion = isettings.ErrFutureVersion

func partitionSettingsMaps(s Settings) (prefs, state map[string]json.RawMessage) {
	return isettings.PartitionMaps(toPkgSettings(s), prefsKeys(), stateSettingKeys())
}

func writeSettingsPartitions(path string, prefs, state map[string]json.RawMessage) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	prefsData, err := json.MarshalIndent(prefs, "", "  ")
	if err != nil {
		return err
	}
	if err := writeFileAtomic(path, prefsData, "settings-*.tmp"); err != nil {
		return err
	}
	stateData, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(statePathFor(path), stateData, "state-*.tmp")
}

func cloneRawMap(m map[string]json.RawMessage) map[string]json.RawMessage {
	return isettings.CloneRawMap(m)
}

func canonicalRaw(raw json.RawMessage) string { return isettings.CanonicalRaw(raw) }

func mapKeyEqual(x, y map[string]json.RawMessage, k string) bool {
	return isettings.MapKeyEqual(x, y, k)
}


func mergeSettingsPartitions(diskPrefs, diskState, curPrefs, curState, snapPrefs, snapState map[string]json.RawMessage) (prefs, state map[string]json.RawMessage, err error) {
	return isettings.MergePartitions(diskPrefs, diskState, curPrefs, curState, snapPrefs, snapState)
}

func readDiskPartitions(path string) (prefs, state map[string]json.RawMessage, err error) {
	return isettings.ReadDiskPartitions(path, prefsKeys(), stateSettingKeys())
}

// captureSyncSnapshotLocked records s's partitions as the
// last-synced snapshot. Caller must hold a.settingsMergeMu.
func (a *App) captureSyncSnapshotLocked(s Settings) {
	prefs, state := partitionSettingsMaps(s)
	a.settingsSnapPrefs = prefs
	a.settingsSnapState = state
}

// captureSyncSnapshot records s's partitions as the last-synced
// snapshot (initial load and watcher-replace entry points).
func (a *App) captureSyncSnapshot(s Settings) {
	a.settingsMergeMu.Lock()
	defer a.settingsMergeMu.Unlock()
	a.captureSyncSnapshotLocked(s)
}

// saveSettingsMerged is App.saveSettings' merge path: read disk,
// refuse future-version files, splice this instance's dirty keys
// into the disk partitions, write atomically, then advance the
// snapshot to this instance's current partitions (see the
// invariant at the top of this file) and restore the historical
// settingsMod/noteSettingsWritten bookkeeping. Any disk
// read/parse failure (other than a missing file) falls back to
// the whole-table write, whose snapshot advance is the same
// current-partitions capture.
//
// Locking: the whole read-splice-write-snapshot cycle runs under
// settingsMergeMu. saveSettings can fire from the debounced timer
// goroutine as well as the UI thread, and two overlapping cycles
// could otherwise interleave disk reads against a snapshot that
// has already advanced, resurrecting stale dirty sets. The files
// are tiny local JSON, so holding the lock across the IO is the
// boring correct choice; no UI signal is set under the lock (the
// future-version toast is deferred until after it is released).
// a.settings itself is read without the lock, exactly as the
// historical saveSettingsFile read it — the lock serializes saves
// against each other and against snapshot updates, it does not
// make a.settings itself safe to mutate concurrently.
func (a *App) saveSettingsMerged() {
	refusedFuture := false
	a.settingsMergeMu.Lock()
	curPrefs, curState := partitionSettingsMaps(a.settings)
	snapPrefs := a.settingsSnapPrefs
	snapState := a.settingsSnapState
	if snapPrefs == nil {
		snapPrefs = map[string]json.RawMessage{}
	}
	if snapState == nil {
		snapState = map[string]json.RawMessage{}
	}

	writeWholeTable := func() bool {
		if err := saveSettingsFile(a.settingsFile, a.settings); err != nil {
			return false
		}
		a.captureSyncSnapshotLocked(a.settings)
		a.settingsMod = settingsFileModTime(a.settingsFile)
		a.noteSettingsWritten()
		return true
	}

	diskPrefs, diskState, err := readDiskPartitions(a.settingsFile)
	switch {
	case errors.Is(err, errFutureSettingsVersion):
		refusedFuture = true
	case err != nil:
		writeWholeTable()
	default:
		outPrefs, outState, merr := mergeSettingsPartitions(diskPrefs, diskState, curPrefs, curState, snapPrefs, snapState)
		if merr != nil {
			writeWholeTable()
			break
		}
		if werr := writeSettingsPartitions(a.settingsFile, outPrefs, outState); werr == nil {
			// Snapshot := current (pre-merge) partitions, not
			// out*: see the invariant at the top of this file.
			a.settingsSnapPrefs = cloneRawMap(curPrefs)
			a.settingsSnapState = cloneRawMap(curState)
			a.settingsMod = settingsFileModTime(a.settingsFile)
			a.noteSettingsWritten()
		}
	}
	a.settingsMergeMu.Unlock()

	if refusedFuture {
		msg := "Settings not saved: " + a.settingsFile + " was written by a newer version of VSGO; this build left it untouched."
		a.postRun(func() { a.toastMsg(msg) })
	}
}
