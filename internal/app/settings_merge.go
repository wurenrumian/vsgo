package app

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	isettings "vsgo/internal/settings"
)

// Invariant: the snapshot equals a.settings as of the last load/save/watcher-replace;
// after a write it is this instance's partitions, not the merged-out ones.

// errFutureSettingsVersion is isettings.ErrFutureVersion under the
// app-local name existing tests use.
var errFutureSettingsVersion = isettings.ErrFutureVersion

func partitionSettingsMaps(s Settings) (prefs, state map[string]json.RawMessage) {
	return isettings.PartitionMaps(s, prefsKeys(), stateSettingKeys())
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
func (a *App) captureSyncSnapshot(s Settings) {
	a.settingsMergeMu.Lock()
	defer a.settingsMergeMu.Unlock()
	a.captureSyncSnapshotLocked(s)
}

// saveSettingsMerged is App.saveSettings' merge path: read disk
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
