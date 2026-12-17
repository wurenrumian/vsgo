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

func writeSettingsPartitionsData(path string, prefs, state map[string]json.RawMessage) ([]byte, error) {
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Duration(attempt) * 20 * time.Millisecond)
		}
		var data []byte
		if data, err = isettings.WritePartitionsData(path, prefs, state); err == nil {
			return data, nil
		}
	}
	return nil, err
}

func settingsFromPartitionMaps(prefs, state map[string]json.RawMessage) Settings {
	s := isettings.FromPartitionMaps(prefs, state, prefsKeys(), stateSettingKeys())
	s.UiFontFamily = normalizeUIFontFamily(s.UiFontFamily)
	return s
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
