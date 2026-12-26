package settings

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
)

// Merge layer: diff-splice saves against the last-synced snapshot so
// instances sharing files keep each other's unrelated changes. The
// snapshot is this instance's own partitions at last load/save —
// never the merged-out partitions (that would mark stale values dirty).

// ErrFutureVersion: disk schemaVersion > SchemaVersion. Merge save
// refuses to touch it (writing would downgrade); other failures fall back.
var ErrFutureVersion = errors.New("settings file is from a newer version")

// PartitionMaps splits s into prefs (settings.json) and state (state.json) raw maps.
func PartitionMaps(s Settings, prefsKeys, stateKeys []string) (prefs, state map[string]json.RawMessage) {
	s.SchemaVersion = SchemaVersion
	if len(s.Sessions) > 0 {
		sessions := make(map[string]Session, len(s.Sessions))
		for k, ses := range s.Sessions {
			mirrorSessionLegacy(&ses)
			sessions[k] = ses
		}
		s.Sessions = sessions
	} // legacy split fields mirrored from Layout on save only
	full := JSONMap(s)
	prefs = map[string]json.RawMessage{"schemaVersion": full["schemaVersion"]}
	known := make(map[string]bool, len(prefsKeys)+len(stateKeys)+1)
	known["schemaVersion"] = true
	for _, k := range prefsKeys {
		known[k] = true
		if v, ok := full[k]; ok {
			prefs[k] = v
		}
	}
	state = make(map[string]json.RawMessage)
	for _, k := range stateKeys {
		known[k] = true
		if v, ok := full[k]; ok {
			state[k] = v
		}
	}
	for k, v := range s.Extra {
		if !known[k] {
			cp := make(json.RawMessage, len(v))
			copy(cp, v)
			prefs[k] = cp
		}
	}
	return prefs, state
}

// WritePartitions writes both partitions atomically, prefs first.
func WritePartitions(path string, prefs, state map[string]json.RawMessage) error {
	_, err := WritePartitionsData(path, prefs, state)
	return err
}

// WritePartitionsData writes both partitions atomically and returns the
// exact settings.json bytes written, so callers can update self-write
// hashes without re-reading the file.
func WritePartitionsData(path string, prefs, state map[string]json.RawMessage) ([]byte, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	prefsData, err := json.MarshalIndent(prefs, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := WriteFileAtomic(path, prefsData, "settings-*.tmp"); err != nil {
		return nil, err
	}
	stateData, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := WriteFileAtomic(StatePathFor(path), stateData, "state-*.tmp"); err != nil {
		return nil, err
	}
	return prefsData, nil
}

func CloneRawMap(m map[string]json.RawMessage) map[string]json.RawMessage {
	out := make(map[string]json.RawMessage, len(m))
	for k, v := range m {
		cp := make(json.RawMessage, len(v))
		copy(cp, v)
		out[k] = cp
	}
	return out
}

// CanonicalRaw renders raw JSON canonically for semantic comparison
// (whitespace-insensitive; json.Number keeps large integers exact).
func CanonicalRaw(raw json.RawMessage) string {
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

func MapKeyEqual(x, y map[string]json.RawMessage, k string) bool {
	xv, xok := x[k]
	yv, yok := y[k]
	if xok != yok {
		return false
	}
	if !xok {
		return true
	}
	if bytes.Equal(xv, yv) {
		return true
	}
	return CanonicalRaw(xv) == CanonicalRaw(yv)
}

// SpliceRawPartition overlays only dirty keys (cur vs snap, incl.
// deletions) on disk; untouched/unknown disk keys survive.
func SpliceRawPartition(disk, cur, snap map[string]json.RawMessage) map[string]json.RawMessage {
	out := CloneRawMap(disk)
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
		if MapKeyEqual(cur, snap, k) {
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

// decodeKeyedRaw: absent/null = empty; malformed errors (caller falls back).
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

// mergeKeyedEntries splices per-entry changes onto disk entries.
func mergeKeyedEntries(disk, cur, snap map[string]json.RawMessage) map[string]json.RawMessage {
	out := CloneRawMap(disk)
	keys := make(map[string]bool, len(cur)+len(snap))
	for k := range cur {
		keys[k] = true
	}
	for k := range snap {
		keys[k] = true
	}
	for k := range keys {
		if MapKeyEqual(cur, snap, k) {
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

// mergeRecentInto: one-sided change takes that side wholesale
// (deletions included); both changed => union by IdentityKey, capped
// at 8, last = head. Disk-only/no change keeps disk (already in out).
func mergeRecentInto(out, disk, cur, snap map[string]json.RawMessage) error {
	curChanged := !MapKeyEqual(cur, snap, "recent") || !MapKeyEqual(cur, snap, "last")
	diskChanged := !MapKeyEqual(disk, snap, "recent") || !MapKeyEqual(disk, snap, "last")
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
			k := r.IdentityKey()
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
		if a.IdentityKey() < b.IdentityKey() {
			return -1
		}
		if a.IdentityKey() > b.IdentityKey() {
			return 1
		}
		return 0
	})
	if len(merged) > 8 {
		merged = merged[:8]
	}
	return merged, nil
}

// mergeOpenProjectsInto: both changed => union by IdentityKey, cur
// order first, then disk-only. One-sided handled by scalar splice.
func mergeOpenProjectsInto(out, disk, cur, snap map[string]json.RawMessage) error {
	curChanged := !MapKeyEqual(cur, snap, "openProjects")
	diskChanged := !MapKeyEqual(disk, snap, "openProjects")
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
		if k := r.IdentityKey(); !seen[k] {
			seen[k] = true
			merged = append(merged, r)
		}
	}
	for _, r := range diskList {
		if k := r.IdentityKey(); !seen[k] {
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

// MergePartitions (pure): scalar keys dirty-spliced (later save wins
// ties); sessions/serverOverrides/trustedProjects per-entry; recent/last
// and openProjects special-cased; schemaVersion always stamped current.
func MergePartitions(diskPrefs, diskState, curPrefs, curState, snapPrefs, snapState map[string]json.RawMessage) (prefs, state map[string]json.RawMessage, err error) {
	prefs = SpliceRawPartition(diskPrefs, curPrefs, snapPrefs)
	if v, ok := curPrefs["schemaVersion"]; ok {
		prefs["schemaVersion"] = v
	} else {
		prefs["schemaVersion"] = json.RawMessage(strconv.Itoa(SchemaVersion))
	}

	state = SpliceRawPartition(diskState, curState, snapState)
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
	if err := mergeShortcutsInto(state, diskState, curState, snapState); err != nil {
		return nil, nil, err
	}
	return prefs, state, nil
}

// mergeShortcutsInto: both changed => union by IdentityKey, cur order
// first, then disk-only. One-sided handled by scalar splice.
func mergeShortcutsInto(out, disk, cur, snap map[string]json.RawMessage) error {
	const key = "projectShortcuts"
	curChanged := !MapKeyEqual(cur, snap, key)
	diskChanged := !MapKeyEqual(disk, snap, key)
	if !curChanged || !diskChanged {
		return nil
	}
	decode := func(part map[string]json.RawMessage) ([]RecentProject, error) {
		raw, ok := part[key]
		if !ok {
			return nil, nil
		}
		var list []RecentProject
		if err := json.Unmarshal(raw, &list); err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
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
	for _, r := range append(append([]RecentProject{}, curList...), diskList...) {
		if k := r.IdentityKey(); !seen[k] {
			seen[k] = true
			merged = append(merged, r)
		}
	}
	if len(merged) > MaxProjectShortcuts {
		merged = merged[:MaxProjectShortcuts]
	}
	if len(merged) == 0 {
		delete(out, key)
		return nil
	}
	raw, err := json.Marshal(merged)
	if err != nil {
		return err
	}
	out[key] = raw
	return nil
}

// readPartitionFile: missing = empty map, exists=false; other errors propagate.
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

// ReadDiskPartitions: missing state.json with present settings.json seeds
// state from embedded State keys (pre-v3 files); future version errors.
func ReadDiskPartitions(path string, prefsKeys, stateKeys []string) (prefs, state map[string]json.RawMessage, err error) {
	_ = prefsKeys
	prefs, prefsExists, err := readPartitionFile(path)
	if err != nil {
		return nil, nil, err
	}
	if raw, ok := prefs["schemaVersion"]; ok {
		var v int
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, nil, err
		}
		if v > SchemaVersion {
			return nil, nil, ErrFutureVersion
		}
	}
	state, stateExists, err := readPartitionFile(StatePathFor(path))
	if err != nil {
		return nil, nil, err
	}
	if prefsExists && !stateExists {
		for _, k := range stateKeys {
			if v, ok := prefs[k]; ok {
				state[k] = v
			}
		}
	}
	return prefs, state, nil
}

// HashState records bytes last written/processed by this process (self-write suppression).
type HashState struct {
	mu    sync.Mutex
	hash  [sha256.Size]byte
	valid bool
}

func (s *HashState) Store(data []byte) {
	s.mu.Lock()
	s.hash = sha256.Sum256(data)
	s.valid = true
	s.mu.Unlock()
}

func (s *HashState) Load() ([sha256.Size]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hash, s.valid
}
