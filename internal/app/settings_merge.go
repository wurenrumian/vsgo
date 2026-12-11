package app

import (
	"encoding/json"
	"time"

	isettings "vsgo/internal/settings"
)

var errFutureSettingsVersion = isettings.ErrFutureVersion

func partitionSettingsMaps(s Settings) (prefs, state map[string]json.RawMessage) {
	return isettings.PartitionMaps(s, prefsKeys(), stateSettingKeys())
}

func writeSettingsPartitions(path string, prefs, state map[string]json.RawMessage) error {
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Duration(attempt) * 20 * time.Millisecond)
		}
		if err = isettings.WritePartitions(path, prefs, state); err == nil {
			return nil
		}
	}
	return err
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
