package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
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

// errFutureSettingsVersion marks a disk settings file written by a
// newer build (schemaVersion > settingsSchemaVersion). The merge
// save refuses to touch such a file (writing would silently
// downgrade it); any other disk read/parse failure falls back to
// the historical whole-table write instead.
var errFutureSettingsVersion = errors.New("settings file is from a newer version")

// partitionSettingsMaps splits s into the two on-disk partitions as
// raw per-key values: prefs (settings.json: Prefs keys +
// schemaVersion stamped at the current version) and state
// (state.json: every State key). Shared by saveSettingsFile
// (whole-table write) and the merge save, so both write partitions
// built by exactly the same rule.
func partitionSettingsMaps(s Settings) (prefs, state map[string]json.RawMessage) {
	s.SchemaVersion = settingsSchemaVersion
	full := settingsJSONMap(s)
	prefs = map[string]json.RawMessage{"schemaVersion": full["schemaVersion"]}
	for _, k := range prefsKeys() {
		if v, ok := full[k]; ok {
			prefs[k] = v
		}
	}
	state = make(map[string]json.RawMessage)
	for _, k := range stateSettingKeys() {
		if v, ok := full[k]; ok {
			state[k] = v
		}
	}
	return prefs, state
}

// writeSettingsPartitions writes both partitions atomically (temp
// file + rename in the same directory), creating the config
// directory when needed. Prefs first, then state — the historical
// order of saveSettingsFile.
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
	out := make(map[string]json.RawMessage, len(m))
	for k, v := range m {
		cp := make(json.RawMessage, len(v))
		copy(cp, v)
		out[k] = cp
	}
	return out
}

// canonicalRaw normalizes a raw JSON value for semantic comparison:
// disk values come from MarshalIndent files (pretty whitespace)
// while snapshot/current values come from compact partition
// marshals, so byte equality would over-report changes. Numbers go
// through json.Number so large integers survive the round trip.
func canonicalRaw(raw json.RawMessage) string {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return string(raw)
	}
	out, err := json.Marshal(v)
	if err != nil {
		return string(raw)
	}
	return string(out)
}

// mapKeyEqual reports whether key k has the same semantic presence
// and value in both raw partitions (absent == absent).
func mapKeyEqual(x, y map[string]json.RawMessage, k string) bool {
	xv, xok := x[k]
	yv, yok := y[k]
	if xok != yok {
		return false
	}
	if !xok {
		return true
	}
	return canonicalRaw(xv) == canonicalRaw(yv)
}

// spliceRawPartition overlays this instance's dirty keys (current
// vs snapshot: added, changed, or deleted) onto a clone of the disk
// partition. Keys this instance did not touch keep their disk
// value — including keys a newer/older build or a hand edit put
// there that the snapshot never knew about.
func spliceRawPartition(disk, cur, snap map[string]json.RawMessage) map[string]json.RawMessage {
	out := cloneRawMap(disk)
	keys := make(map[string]bool, len(cur)+len(snap))
	for k := range cur {
		keys[k] = true
	}
	for k := range snap {
		keys[k] = true
	}
	for k := range keys {
		if k == "schemaVersion" {
			continue // stamped by the merge itself, never spliced
		}
		if mapKeyEqual(cur, snap, k) {
			continue
		}
		if v, ok := cur[k]; ok {
			out[k] = v
		} else {
			delete(out, k)
		}
	}
	return out
}

// decodeKeyedRaw decodes partition[key] as a per-entry raw map
// (sessions by projectKey, serverOverrides by host). An absent or
// null value decodes to an empty map; a malformed value errors so
// the caller can fall back to a whole-table write rather than
// guessing.
func decodeKeyedRaw(part map[string]json.RawMessage, key string) (map[string]json.RawMessage, error) {
	raw, ok := part[key]
	if !ok {
		return map[string]json.RawMessage{}, nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("%s: %w", key, err)
	}
	if m == nil {
		return map[string]json.RawMessage{}, nil
	}
	return m, nil
}

// mergeKeyedEntries splices per-entry changes: cur-vs-snap entry
// differences (changed/added/deleted per entry key) are applied
// onto the disk entries, so entries only one side touched survive.
func mergeKeyedEntries(disk, cur, snap map[string]json.RawMessage) map[string]json.RawMessage {
	out := cloneRawMap(disk)
	keys := make(map[string]bool, len(cur)+len(snap))
	for k := range cur {
		keys[k] = true
	}
	for k := range snap {
		keys[k] = true
	}
	for k := range keys {
		if mapKeyEqual(cur, snap, k) {
			continue
		}
		if v, ok := cur[k]; ok {
			out[k] = v
		} else {
			delete(out, k)
		}
	}
	return out
}

// mergeRecentInto resolves the recent+last pair in out (already a
// disk-based clone). Trigger rule, chosen to be provably equivalent
// to a plain splice whenever only one side diverged from the
// snapshot:
//
//   - neither side changed: leave disk (== snapshot == current);
//   - only current changed: take current wholesale, deletions
//     included (a union here would resurrect entries this instance
//     dropped — e.g. fell off the cap — from the snapshot);
//   - only disk changed: keep disk wholesale (the other writer's
//     recents stand; this instance did not touch the list);
//   - BOTH changed: union by RecentProject.key(), newest
//     LastOpened wins per key, sorted most-recent-first, capped at
//     8, last = union head (both keys removed when empty).
//
// The both-changed case is the only one where neither wholesale
// choice can represent both writers' additions, hence the union.
func mergeRecentInto(out, disk, cur, snap map[string]json.RawMessage) error {
	curChanged := !mapKeyEqual(cur, snap, "recent") || !mapKeyEqual(cur, snap, "last")
	diskChanged := !mapKeyEqual(disk, snap, "recent") || !mapKeyEqual(disk, snap, "last")
	switch {
	case curChanged && diskChanged:
		merged, err := unionRecent(disk, cur)
		if err != nil {
			return err
		}
		if len(merged) == 0 {
			delete(out, "recent")
			delete(out, "last")
			return nil
		}
		recentRaw, err := json.Marshal(merged)
		if err != nil {
			return err
		}
		out["recent"] = recentRaw
		lastRaw, err := json.Marshal(merged[0])
		if err != nil {
			return err
		}
		out["last"] = lastRaw
	case curChanged:
		for _, k := range []string{"recent", "last"} {
			if v, ok := cur[k]; ok {
				out[k] = v
			} else {
				delete(out, k)
			}
		}
	default:
		// Disk-only change or no change: disk values already in out.
	}
	return nil
}

func unionRecent(disk, cur map[string]json.RawMessage) ([]RecentProject, error) {
	byKey := map[string]RecentProject{}
	add := func(part map[string]json.RawMessage) error {
		raw, ok := part["recent"]
		if !ok {
			return nil
		}
		var list []RecentProject
		if err := json.Unmarshal(raw, &list); err != nil {
			return fmt.Errorf("recent: %w", err)
		}
		for _, r := range list {
			k := r.key()
			if prev, seen := byKey[k]; !seen || r.LastOpened >= prev.LastOpened {
				byKey[k] = r
			}
		}
		return nil
	}
	if err := add(disk); err != nil {
		return nil, err
	}
	if err := add(cur); err != nil {
		return nil, err
	}
	merged := make([]RecentProject, 0, len(byKey))
	for _, r := range byKey {
		merged = append(merged, r)
	}
	slices.SortFunc(merged, func(a, b RecentProject) int {
		if a.LastOpened != b.LastOpened {
			if a.LastOpened > b.LastOpened {
				return -1
			}
			return 1
		}
		if a.key() < b.key() {
			return -1
		}
		if a.key() > b.key() {
			return 1
		}
		return 0
	})
	if len(merged) > 8 {
		merged = merged[:8]
	}
	return merged, nil
}

// mergeOpenProjectsInto resolves openProjects when both writers
// changed it since the snapshot (T-0061): union by
// RecentProject.key(), cur entries first in cur order (the latest
// writer's order wins), then disk-only entries in disk order.
// One-sided changes are already handled by the scalar splice in
// mergeSettingsPartitions (cur-only takes cur wholesale, disk-only
// keeps disk), and activeProject rides that same scalar splice —
// the later save wins, mirroring how "last" resolves one-sidedly.
func mergeOpenProjectsInto(out, disk, cur, snap map[string]json.RawMessage) error {
	curChanged := !mapKeyEqual(cur, snap, "openProjects")
	diskChanged := !mapKeyEqual(disk, snap, "openProjects")
	if !curChanged || !diskChanged {
		return nil
	}
	decode := func(part map[string]json.RawMessage) ([]RecentProject, error) {
		raw, ok := part["openProjects"]
		if !ok {
			return nil, nil
		}
		var list []RecentProject
		if err := json.Unmarshal(raw, &list); err != nil {
			return nil, fmt.Errorf("openProjects: %w", err)
		}
		return list, nil
	}
	curList, err := decode(cur)
	if err != nil {
		return err
	}
	diskList, err := decode(disk)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	merged := make([]RecentProject, 0, len(curList)+len(diskList))
	for _, r := range curList {
		if k := r.key(); !seen[k] {
			seen[k] = true
			merged = append(merged, r)
		}
	}
	for _, r := range diskList {
		if k := r.key(); !seen[k] {
			seen[k] = true
			merged = append(merged, r)
		}
	}
	if len(merged) == 0 {
		delete(out, "openProjects")
		return nil
	}
	raw, err := json.Marshal(merged)
	if err != nil {
		return err
	}
	out["openProjects"] = raw
	return nil
}

// mergeSettingsPartitions is the pure merge: disk partitions (just
// read) + this instance's current partitions + the last-synced
// snapshot partitions -> the partitions to write. Scalar keys are
// dirty-spliced (same key changed on both sides: the later save —
// this one — wins, which is the accepted semantics); sessions and
// serverOverrides merge per entry key; recent/last follow
// mergeRecentInto's rule. schemaVersion is always stamped at this
// build's version. A typed-decode failure on a special key returns
// an error so the caller falls back to a whole-table write.
func mergeSettingsPartitions(diskPrefs, diskState, curPrefs, curState, snapPrefs, snapState map[string]json.RawMessage) (prefs, state map[string]json.RawMessage, err error) {
	prefs = spliceRawPartition(diskPrefs, curPrefs, snapPrefs)
	if v, ok := curPrefs["schemaVersion"]; ok {
		prefs["schemaVersion"] = v
	} else {
		prefs["schemaVersion"] = json.RawMessage(strconv.Itoa(settingsSchemaVersion))
	}

	state = spliceRawPartition(diskState, curState, snapState)
	for _, key := range []string{"sessions", "serverOverrides", "trustedProjects"} {
		diskEntries, err := decodeKeyedRaw(diskState, key)
		if err != nil {
			return nil, nil, err
		}
		curEntries, err := decodeKeyedRaw(curState, key)
		if err != nil {
			return nil, nil, err
		}
		snapEntries, err := decodeKeyedRaw(snapState, key)
		if err != nil {
			return nil, nil, err
		}
		merged := mergeKeyedEntries(diskEntries, curEntries, snapEntries)
		if len(merged) == 0 {
			delete(state, key)
		} else {
			raw, err := json.Marshal(merged)
			if err != nil {
				return nil, nil, err
			}
			state[key] = raw
		}
	}
	if err := mergeRecentInto(state, diskState, curState, snapState); err != nil {
		return nil, nil, err
	}
	if err := mergeOpenProjectsInto(state, diskState, curState, snapState); err != nil {
		return nil, nil, err
	}
	return prefs, state, nil
}

// readPartitionFile reads one partition file as raw key/value
// pairs. A missing file reports exists=false with an empty map (the
// normal first-launch case, and the v2-migration case for
// state.json); any other read error or malformed JSON errors so
// the caller falls back to a whole-table write.
func readPartitionFile(path string) (m map[string]json.RawMessage, exists bool, err error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return map[string]json.RawMessage{}, false, nil
		}
		return nil, false, err
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(data, &obj); err != nil {
		return nil, true, err
	}
	if obj == nil {
		obj = map[string]json.RawMessage{}
	}
	return obj, true, nil
}

// readDiskPartitions reads both on-disk partitions for a merge
// save. A state.json that does not exist while settings.json does
// (a pre-v3 single file) seeds the disk state from the State keys
// embedded in settings.json — mirroring loadSettings' fallback —
// so untouched State keys survive the split-completing save instead
// of being dropped against an empty base map. A disk schemaVersion
// newer than this build returns errFutureSettingsVersion.
func readDiskPartitions(path string) (prefs, state map[string]json.RawMessage, err error) {
	prefs, prefsExists, err := readPartitionFile(path)
	if err != nil {
		return nil, nil, err
	}
	if raw, ok := prefs["schemaVersion"]; ok {
		var v int
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, nil, err
		}
		if v > settingsSchemaVersion {
			return nil, nil, errFutureSettingsVersion
		}
	}
	state, stateExists, err := readPartitionFile(statePathFor(path))
	if err != nil {
		return nil, nil, err
	}
	if prefsExists && !stateExists {
		for _, k := range stateSettingKeys() {
			if v, ok := prefs[k]; ok {
				state[k] = v
			}
		}
	}
	return prefs, state, nil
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
