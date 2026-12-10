package app

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Tests for the settings merge layer (settings_merge.go, T-0058/A2):
// pure merge-function cases plus two-instance integration saves on a
// temp settings file (always via VSGO_SETTINGS, never the real config).

func decodeMergedSettings(t *testing.T, prefs, state map[string]json.RawMessage) Settings {
	t.Helper()
	all := map[string]json.RawMessage{}
	for k, v := range prefs {
		all[k] = v
	}
	for k, v := range state {
		all[k] = v
	}
	data, err := json.Marshal(all)
	if err != nil {
		t.Fatal(err)
	}
	var s Settings
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func mergeForTest(t *testing.T, diskSettings, curSettings, snapSettings Settings) (map[string]json.RawMessage, map[string]json.RawMessage) {
	t.Helper()
	snapPrefs, snapState := partitionSettingsMaps(snapSettings)
	curPrefs, curState := partitionSettingsMaps(curSettings)
	diskPrefs, diskState := partitionSettingsMaps(diskSettings)
	outPrefs, outState, err := mergeSettingsPartitions(diskPrefs, diskState, curPrefs, curState, snapPrefs, snapState)
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	return outPrefs, outState
}

// A changes themeMode, B changes editorTabSize: neither save may
// overwrite the other's key.
func TestMergePrefsDisjointKeysBothSurvive(t *testing.T) {
	base := Settings{ThemeMode: "dark", EditorTabSize: 4, SidebarWidth: 300}
	cur := base
	cur.ThemeMode = "light"
	disk := base
	disk.EditorTabSize = 8
	outPrefs, _ := mergeForTest(t, disk, cur, base)
	got := decodeMergedSettings(t, outPrefs, map[string]json.RawMessage{})
	if got.ThemeMode != "light" {
		t.Errorf("themeMode = %q, want light (this instance's change)", got.ThemeMode)
	}
	if got.EditorTabSize != 8 {
		t.Errorf("editorTabSize = %d, want 8 (disk/other instance change kept)", got.EditorTabSize)
	}
}

// Deleting a key locally (back to the zero/omitted encoding)
// propagates to disk; a disk-side deletion is likewise preserved
// when this instance did not touch the key.
func TestMergeDeletionPropagates(t *testing.T) {
	base := Settings{ThemeMode: "dark", EditorFontSize: 17}
	cur := base
	cur.EditorFontSize = 0 // key disappears from the partition
	cur.ThemeMode = "light"
	outPrefs, _ := mergeForTest(t, base, cur, base)
	if _, present := outPrefs["editorFontSize"]; present {
		t.Errorf("editorFontSize still present after local deletion: %s", outPrefs["editorFontSize"])
	}
	if got := decodeMergedSettings(t, outPrefs, nil); got.ThemeMode != "light" {
		t.Errorf("themeMode = %q, want light", got.ThemeMode)
	}

	disk := base
	disk.EditorFontSize = 0
	outPrefs, _ = mergeForTest(t, disk, base, base)
	if _, present := outPrefs["editorFontSize"]; present {
		t.Errorf("editorFontSize resurrected from snapshot despite disk-side deletion")
	}
}

// A key this instance never touched keeps whatever value is on disk
// (external hand edit), even while another key is being saved.
func TestMergeUntouchedKeyKeepsDiskValue(t *testing.T) {
	base := Settings{ThemeMode: "dark", Zoom: 1}
	cur := base
	cur.Zoom = 2
	disk := base
	disk.ThemeMode = "light"
	outPrefs, outState := mergeForTest(t, disk, cur, base)
	got := decodeMergedSettings(t, outPrefs, outState)
	if got.ThemeMode != "light" || got.Zoom != 2 {
		t.Errorf("got theme %q zoom %v, want light/2", got.ThemeMode, got.Zoom)
	}
}

// recent: both sides changed since the snapshot -> union by key,
// newest LastOpened wins per key, most-recent-first, last = head.
func TestMergeRecentUnionWhenBothChanged(t *testing.T) {
	aAt := func(ts int64) RecentProject { return RecentProject{Kind: "local", Path: "/a", LastOpened: ts} }
	base := Settings{Recent: []RecentProject{aAt(100)}, Last: new(aAt(100))}
	cur := base
	cur.Recent = []RecentProject{{Kind: "local", Path: "/b", LastOpened: 300}, aAt(100)}
	cur.Last = new(cur.Recent[0])
	disk := base
	disk.Recent = []RecentProject{{Kind: "local", Path: "/c", LastOpened: 200}, aAt(150)}
	disk.Last = new(disk.Recent[0])
	_, outState := mergeForTest(t, disk, cur, base)
	got := decodeMergedSettings(t, nil, outState)
	wantPaths := []string{"/b", "/c", "/a"}
	if len(got.Recent) != len(wantPaths) {
		t.Fatalf("recent = %+v, want paths %v", got.Recent, wantPaths)
	}
	for i, p := range wantPaths {
		if got.Recent[i].Path != p {
			t.Errorf("recent[%d] = %q, want %q (full: %+v)", i, got.Recent[i].Path, p, got.Recent)
		}
	}
	if got.Recent[2].LastOpened != 150 {
		t.Errorf("/a LastOpened = %d, want 150 (newest per key wins)", got.Recent[2].LastOpened)
	}
	if got.Last == nil || got.Last.Path != "/b" {
		t.Errorf("last = %+v, want head /b", got.Last)
	}
}

// recent truncation: union of 6+6 distinct entries caps at 8.
func TestMergeRecentUnionCappedAt8(t *testing.T) {
	mk := func(prefix string, base int64, extra int64) []RecentProject {
		out := []RecentProject{}
		for i := 0; i < 6; i++ {
			out = append(out, RecentProject{Kind: "local", Path: prefix + string(rune('a'+i)), LastOpened: base + int64(i)*10 + extra})
		}
		return out
	}
	base := Settings{Recent: []RecentProject{{Kind: "local", Path: "/old", LastOpened: 1}}}
	cur := base
	cur.Recent = append(mk("/c", 1000, 0), base.Recent...)
	cur.Last = new(cur.Recent[0])
	disk := base
	disk.Recent = append(mk("/d", 1000, 5), base.Recent...)
	disk.Last = new(disk.Recent[0])
	_, outState := mergeForTest(t, disk, cur, base)
	got := decodeMergedSettings(t, nil, outState)
	if len(got.Recent) != 8 {
		t.Fatalf("len(recent) = %d, want capped 8: %+v", len(got.Recent), got.Recent)
	}
	for i := 1; i < len(got.Recent); i++ {
		if got.Recent[i-1].LastOpened < got.Recent[i].LastOpened {
			t.Fatalf("recent not most-recent-first at %d: %+v", i, got.Recent)
		}
	}
	if got.Last == nil || got.Last.Path != got.Recent[0].Path {
		t.Errorf("last = %+v, want recent head %+v", got.Last, got.Recent[0])
	}
}

// recent, single-side changes are taken wholesale (splice outcome):
// a local clear is honoured instead of being union-resurrected, and
// a disk-only addition stands when this instance did not touch it.
func TestMergeRecentSingleSideWholesale(t *testing.T) {
	base := Settings{Recent: []RecentProject{{Kind: "local", Path: "/a", LastOpened: 100}}}
	base.Last = new(base.Recent[0])
	cur := base
	cur.Recent = nil
	cur.Last = nil
	_, outState := mergeForTest(t, base, cur, base)
	if _, ok := outState["recent"]; ok {
		t.Errorf("recent present after single-side clear: %s", outState["recent"])
	}
	if _, ok := outState["last"]; ok {
		t.Errorf("last present after single-side clear")
	}

	disk := base
	disk.Recent = []RecentProject{{Kind: "local", Path: "/z", LastOpened: 500}, base.Recent[0]}
	disk.Last = new(disk.Recent[0])
	_, outState = mergeForTest(t, disk, base, base)
	got := decodeMergedSettings(t, nil, outState)
	if len(got.Recent) != 2 || got.Recent[0].Path != "/z" {
		t.Errorf("disk-only recent change not kept: %+v", got.Recent)
	}
}

// sessions merge per projectKey: this instance's changed/added/
// deleted entries apply onto the disk map; disk-only entries stand.
func TestMergeSessionsPerKey(t *testing.T) {
	base := Settings{Sessions: map[string]Session{
		"p1": {Active: "a"},
		"p2": {Active: "b"},
	}}
	cur := Settings{Sessions: map[string]Session{
		"p1": {Active: "a2"},
		"p3": {Active: "c"},
	}} // p2 deleted locally
	disk := Settings{Sessions: map[string]Session{
		"p1": {Active: "a"},
		"p2": {Active: "b"},
		"p4": {Active: "d"}, // another writer's entry
	}}
	_, outState := mergeForTest(t, disk, cur, base)
	got := decodeMergedSettings(t, nil, outState)
	if got.Sessions["p1"].Active != "a2" {
		t.Errorf("p1 = %+v, want this instance's a2", got.Sessions["p1"])
	}
	if _, ok := got.Sessions["p2"]; ok {
		t.Errorf("p2 present, want locally-deleted entry gone")
	}
	if got.Sessions["p3"].Active != "c" {
		t.Errorf("p3 = %+v, want added c", got.Sessions["p3"])
	}
	if got.Sessions["p4"].Active != "d" {
		t.Errorf("p4 = %+v, want disk-only entry d kept", got.Sessions["p4"])
	}
}

// serverOverrides merge per host key, same rule as sessions.
func TestMergeServerOverridesPerHost(t *testing.T) {
	base := Settings{ServerOverrides: map[string]string{"h1": "u1", "h2": "u2"}}
	cur := Settings{ServerOverrides: map[string]string{"h1": "u1x"}} // h2 deleted
	disk := Settings{ServerOverrides: map[string]string{"h1": "u1", "h2": "u2", "h3": "u3"}}
	_, outState := mergeForTest(t, disk, cur, base)
	got := decodeMergedSettings(t, nil, outState)
	if got.ServerOverrides["h1"] != "u1x" || got.ServerOverrides["h3"] != "u3" {
		t.Errorf("serverOverrides = %v, want h1=u1x h3=u3", got.ServerOverrides)
	}
	if _, ok := got.ServerOverrides["h2"]; ok {
		t.Errorf("h2 present, want deleted")
	}
}

// A malformed typed special-key value on disk must error (caller
// falls back to a whole-table write) rather than being guessed at.
func TestMergeMalformedDiskSessionsErrors(t *testing.T) {
	base := Settings{SidebarWidth: 300}
	snapPrefs, snapState := partitionSettingsMaps(base)
	curPrefs, curState := partitionSettingsMaps(base)
	diskPrefs, diskState := partitionSettingsMaps(base)
	diskState["sessions"] = json.RawMessage(`["not-an-object"]`)
	if _, _, err := mergeSettingsPartitions(diskPrefs, diskState, curPrefs, curState, snapPrefs, snapState); err == nil {
		t.Fatal("merge with malformed disk sessions: want error, got nil")
	}
}

// Disk partition reading: bad JSON is an error (fallback trigger),
// a future schemaVersion is the distinct refusal, and a missing
// state.json next to a v2 settings.json seeds the disk state from
// the embedded State keys (loadSettings' fallback mirror).
func TestReadDiskPartitionsErrorsAndV2Seed(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "settings.json")

	writeSettingsJSON(t, p, "{not json")
	if _, _, err := readDiskPartitions(p); err == nil || errors.Is(err, errFutureSettingsVersion) {
		t.Fatalf("bad JSON: err = %v, want non-nil non-future error", err)
	}
	os.Remove(p)

	writeSettingsJSON(t, p, `{"schemaVersion": 99, "themeMode": "dark"}`)
	if _, _, err := readDiskPartitions(p); !errors.Is(err, errFutureSettingsVersion) {
		t.Fatalf("future version: err = %v, want errFutureSettingsVersion", err)
	}
	os.Remove(p)

	writeSettingsJSON(t, p, `{"schemaVersion": 2, "themeMode": "dark", "sidebarWidth": 321}`)
	_, state, err := readDiskPartitions(p)
	if err != nil {
		t.Fatal(err)
	}
	if string(state["sidebarWidth"]) == "" {
		t.Fatalf("v2 seed: disk state missing embedded sidebarWidth: %v", state)
	}
	// Untouched State keys survive the split-completing merge: the
	// load-time snapshot equals current, and the seeded disk base
	// carries the embedded value through.
	loaded := loadSettings(p)
	if loaded.SidebarWidth != 321 {
		t.Fatalf("loaded sidebarWidth = %v, want 321", loaded.SidebarWidth)
	}
	cur := loaded
	cur.ThemeMode = "light"
	snapPrefs, snapState := partitionSettingsMaps(loaded)
	curPrefs, curState := partitionSettingsMaps(cur)
	_, mergedState, merr := mergeSettingsPartitions(map[string]json.RawMessage{"schemaVersion": json.RawMessage("2"), "themeMode": json.RawMessage(`"dark"`)}, state, curPrefs, curState, snapPrefs, snapState)
	if merr != nil {
		t.Fatal(merr)
	}
	if got := decodeMergedSettings(t, nil, mergedState); got.SidebarWidth != 321 {
		t.Errorf("merged sidebarWidth = %v, want 321 preserved from v2 file", got.SidebarWidth)
	}
}

// stopSettingsWatchForMergeTest stops an App's watcher so merge
// tests exercise the merge layer in isolation: in production the
// watcher would also sync the instances, but the merge must not
// depend on it.
func stopSettingsWatchForMergeTest(a *App) {
	if a.settingsWatchStop != nil {
		a.settingsWatchStop()
	}
}

func newMergeTestApp(t *testing.T) *App {
	t.Helper()
	a := New()
	closeAppOnCleanup(t, a)
	stopSettingsWatchForMergeTest(a)
	return a
}

// Two instances loaded from the same seed file: disjoint Prefs
// edits and disjoint State edits both survive sequential saves.
func TestMergeSaveTwoInstances(t *testing.T) {
	p := tempSettingsFile(t)
	seed := Settings{ThemeMode: "dark", SidebarWidth: 280, BottomPanelHeight: 200}
	if err := saveSettingsFile(p, seed); err != nil {
		t.Fatal(err)
	}
	a := newMergeTestApp(t)
	b := newMergeTestApp(t)

	a.settings.ThemeMode = "light"
	a.saveSettings()
	b.settings.Zoom = 1.5
	b.saveSettings()
	got := loadSettings(p)
	if got.ThemeMode != "light" {
		t.Errorf("themeMode = %q, want light (instance A's save kept)", got.ThemeMode)
	}
	if got.Zoom != 1.5 {
		t.Errorf("zoom = %v, want 1.5 (instance B's save kept)", got.Zoom)
	}

	a.settings.SidebarWidth = 321
	a.saveSettings()
	b.settings.BottomPanelHeight = 260
	b.saveSettings()
	got = loadSettings(p)
	if got.SidebarWidth != 321 || got.BottomPanelHeight != 260 {
		t.Errorf("state widths = %v/%v, want 321/260", got.SidebarWidth, got.BottomPanelHeight)
	}
	if got.ThemeMode != "light" || got.Zoom != 1.5 {
		t.Errorf("prefs regressed: theme %q zoom %v", got.ThemeMode, got.Zoom)
	}
}

// A State-only external edit (the watcher Prefs-equal case) must
// survive this instance's next save: the snapshot still matches the
// local State, so the key is not dirty and the splice keeps disk.
func TestMergeSaveStateOnlyExternalEditPreserved(t *testing.T) {
	p := tempSettingsFile(t)
	if err := saveSettingsFile(p, Settings{ThemeMode: "dark", SidebarWidth: 280}); err != nil {
		t.Fatal(err)
	}
	a := newMergeTestApp(t)
	stateObj := readJSONObject(statePathFor(p))
	stateObj["sidebarWidth"] = json.RawMessage("345")
	data, err := json.MarshalIndent(stateObj, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePathFor(p), data, 0o644); err != nil {
		t.Fatal(err)
	}
	a.settings.EditorTabSize = 3 // Prefs-only change in this instance
	a.saveSettings()
	got := loadSettings(p)
	if got.SidebarWidth != 345 {
		t.Errorf("sidebarWidth = %v, want 345 (external edit preserved)", got.SidebarWidth)
	}
	if got.EditorTabSize != 3 {
		t.Errorf("editorTabSize = %d, want 3", got.EditorTabSize)
	}
	// And again: the post-save snapshot equals this instance's
	// in-memory partitions, so the preserved external value is
	// still not ours to overwrite on a later unrelated save.
	a.settings.EditorTabSize = 4
	a.saveSettings()
	got = loadSettings(p)
	if got.SidebarWidth != 345 {
		t.Errorf("second save: sidebarWidth = %v, want 345 still preserved", got.SidebarWidth)
	}
	if got.EditorTabSize != 4 {
		t.Errorf("second save: editorTabSize = %d, want 4", got.EditorTabSize)
	}
}

// A future-version settings file is refused: nothing is written and
// the user gets a toast saying the file is from a newer version.
func TestMergeSaveFutureVersionRefused(t *testing.T) {
	p := tempSettingsFile(t)
	writeSettingsJSON(t, p, `{"schemaVersion": 99, "themeMode": "dark"}`)
	writeSettingsJSON(t, statePathFor(p), `{}`)
	a := newMergeTestApp(t)
	var toasts []string
	a.toast = func(m string) { toasts = append(toasts, m) }
	before, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	stateBefore, err := os.ReadFile(statePathFor(p))
	if err != nil {
		t.Fatal(err)
	}
	a.settings.ThemeMode = "light"
	a.saveSettings()
	after, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Errorf("future-version settings.json was rewritten:\nbefore %s\nafter  %s", before, after)
	}
	stateAfter, err := os.ReadFile(statePathFor(p))
	if err != nil {
		t.Fatal(err)
	}
	if string(stateAfter) != string(stateBefore) {
		t.Errorf("future-version state.json was rewritten")
	}
	joined := strings.Join(toasts, "\n")
	if !strings.Contains(joined, "newer version") || !strings.Contains(joined, "not saved") {
		t.Errorf("toasts = %q, want newer-version refusal message", joined)
	}
}

// Bad disk JSON falls back to the historical whole-table write:
// the save still lands with this instance's values.
func TestMergeSaveBadDiskJSONFallsBack(t *testing.T) {
	p := tempSettingsFile(t)
	if err := saveSettingsFile(p, Settings{ThemeMode: "dark", SidebarWidth: 280}); err != nil {
		t.Fatal(err)
	}
	a := newMergeTestApp(t)
	writeSettingsJSON(t, statePathFor(p), "{corrupt")
	a.settings.ThemeMode = "light"
	a.saveSettings()
	got := loadSettings(p)
	if got.ThemeMode != "light" {
		t.Errorf("themeMode = %q, want light via whole-table fallback", got.ThemeMode)
	}
	if got.SidebarWidth != 280 {
		t.Errorf("sidebarWidth = %v, want 280 from whole-table fallback", got.SidebarWidth)
	}
}

// The watcher's Prefs-equal short-circuit must not advance the
// merge snapshot (see applyWatchedSettings): a State-only external
// edit stays unapplied locally and un-dirtied against the snapshot.
func TestApplyWatchedPrefsEqualDoesNotAdvanceSnapshot(t *testing.T) {
	p := tempSettingsFile(t)
	if err := saveSettingsFile(p, Settings{ThemeMode: "dark", SidebarWidth: 280}); err != nil {
		t.Fatal(err)
	}
	a := newMergeTestApp(t)
	// External State-only edit: state.json changes, settings.json
	// bytes (and therefore Prefs) stay identical.
	stateObj := readJSONObject(statePathFor(p))
	stateObj["sidebarWidth"] = json.RawMessage("345")
	data, err := json.MarshalIndent(stateObj, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePathFor(p), data, 0o644); err != nil {
		t.Fatal(err)
	}
	snapBefore := canonicalRawMapForTest(a.settingsSnapState)
	loaded := loadSettings(p)
	if !settingsPrefsEqual(loaded, a.settings) {
		t.Fatalf("test setup: loaded Prefs should equal live Prefs")
	}
	prefsData, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	a.applyWatchedSettings(loaded, sha256.Sum256(prefsData))
	if a.settings.SidebarWidth == 345 {
		t.Errorf("State-only edit was applied despite Prefs-equal short-circuit")
	}
	if got := canonicalRawMapForTest(a.settingsSnapState); got != snapBefore {
		t.Errorf("snapshot advanced on Prefs-equal path:\nbefore %s\nafter  %s", snapBefore, got)
	}
}

func canonicalRawMapForTest(m map[string]json.RawMessage) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var sb strings.Builder
	for _, k := range keys {
		sb.WriteString(k)
		sb.WriteString("=")
		sb.WriteString(canonicalRaw(m[k]))
		sb.WriteString(";")
	}
	return sb.String()
}
