package settings

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"testing"
)

var (
	testPrefsKeys = []string{
		"themeMode", "editorTabSize", "editorFontSize", "uiFontSize", "uiFontFamily",
		"appIcon", "sidebarHidden", "editorSoftWrap", "editorFontFamily",
		"editorFontWeight", "editorLineHeight", "editorFontFeatures",
		"columnGuides", "previewMermaid", "formatOnSave",
		"editorStickyScroll", "editorStickyScrollDepth",
		"organizeImportsOnSave", "fixAllOnSave", "confirmBeforeQuit",
		"restoreLastProject", "explorerAutoReveal", "scmAllBranches", "autoSave", "locale", "uiDensity",
	}
	testStateKeys = []string{
		"sidebarWidth", "bottomPanelHeight", "zoom", "recent", "last",
		"sessions", "serverOverrides", "openProjects", "activeProject",
		"trustedProjects", "windows",
	}
)

func readFileMap(t *testing.T, path string) map[string]json.RawMessage {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("unmarshal %s: %v", path, err)
	}
	return m
}

func TestSaveLoadRoundTripV3Split(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	wrap := true
	in := Settings{
		ThemeMode: "dark", EditorTabSize: 4, SidebarWidth: 300,
		BottomPanelHeight: 200, Zoom: 1.5, EditorSoftWrap: &wrap,
		Recent: []RecentProject{{Kind: "local", Path: "/proj", LastOpened: 42}},
	}
	if err := SaveFile(path, in, testPrefsKeys, testStateKeys); err != nil {
		t.Fatalf("SaveFile: %v", err)
	}
	prefs := readFileMap(t, path)
	if string(prefs["themeMode"]) != `"dark"` {
		t.Errorf("prefs themeMode = %s, want dark", prefs["themeMode"])
	}
	if string(prefs["schemaVersion"]) != strconv.Itoa(SchemaVersion) {
		t.Errorf("prefs schemaVersion = %s, want %d", prefs["schemaVersion"], SchemaVersion)
	}
	if _, ok := prefs["zoom"]; ok {
		t.Errorf("prefs must not carry zoom (state key)")
	}
	state := readFileMap(t, StatePathFor(path))
	if string(state["zoom"]) != "1.5" {
		t.Errorf("state zoom = %s, want 1.5", state["zoom"])
	}
	if _, ok := state["themeMode"]; ok {
		t.Errorf("state must not carry themeMode (pref key)")
	}
	out := Load(path, testPrefsKeys, testStateKeys)
	if out.ThemeMode != "dark" || out.EditorTabSize != 4 || out.Zoom != 1.5 ||
		out.SidebarWidth != 300 || out.SchemaVersion != SchemaVersion {
		t.Errorf("round-trip = %+v", out)
	}
	if len(out.Recent) != 1 || out.Recent[0].Path != "/proj" {
		t.Errorf("round-trip recent = %+v", out.Recent)
	}
	if out.EditorSoftWrap == nil || !*out.EditorSoftWrap {
		t.Errorf("round-trip softWrap = %v", out.EditorSoftWrap)
	}
}

func TestLoadV2SingleFileFallback(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	body := `{"schemaVersion":2,"themeMode":"light","zoom":2,"sidebarWidth":320}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	out := Load(path, testPrefsKeys, testStateKeys)
	if out.ThemeMode != "light" || out.Zoom != 2 || out.SidebarWidth != 320 || out.SchemaVersion != SchemaVersion {
		t.Errorf("v2 load = %+v", out)
	}
	// First save after load completes the split.
	if err := SaveFile(path, out, testPrefsKeys, testStateKeys); err != nil {
		t.Fatalf("SaveFile: %v", err)
	}
	state := readFileMap(t, StatePathFor(path))
	if string(state["zoom"]) != "2" {
		t.Errorf("split state zoom = %s", state["zoom"])
	}
}

func TestLoadV1Normalization(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	body := `{"themeMode":"bogus","editorTabSize":99,"editorFontWeight":50,` +
		`"editorLineHeight":9,"columnGuides":[100,80,80,-1,0],"appIcon":"nope",` +
		`"zoom":99,"editorFontSize":99,"unknownKey":123}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	out := Load(path, testPrefsKeys, testStateKeys)
	if out.SchemaVersion != SchemaVersion {
		t.Errorf("schemaVersion = %d, want %d", out.SchemaVersion, SchemaVersion)
	}
	if out.ThemeMode != "system" || out.EditorTabSize != 0 || out.EditorFontWeight != 0 ||
		out.EditorLineHeight != 0 || out.Zoom != 0 || out.EditorFontSize != 0 {
		t.Errorf("normalized = %+v", out)
	}
	if !slices.Equal(out.ColumnGuides, []int{80, 100}) {
		t.Errorf("guides = %v, want [80 100]", out.ColumnGuides)
	}
	if out.AppIcon != "a3" {
		t.Errorf("appIcon = %q, want a3", out.AppIcon)
	}
	if out.SidebarWidth != defaultSidebarWidth || out.BottomPanelHeight != defaultBottomPanelHeight {
		t.Errorf("defaults = %v/%v", out.SidebarWidth, out.BottomPanelHeight)
	}
}

func TestStickyScrollDepthClampAndFolder(t *testing.T) {
	if got := Default().EditorStickyScrollDepth; got != nil {
		t.Fatalf("default depth = %v, want nil (effective 2)", *got)
	}
	for in, want := range map[int]int{0: 1, 1: 1, 2: 2, 3: 3, 99: 3, -5: 1} {
		v := in
		if got := *NormalizeStickyScrollDepth(&v); got != want {
			t.Errorf("Normalize(%d) = %d, want %d", in, got, want)
		}
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, []byte(`{"editorStickyScrollDepth":99}`), 0o644); err != nil {
		t.Fatal(err)
	}
	out := Load(path, testPrefsKeys, testStateKeys)
	if out.EditorStickyScrollDepth == nil || *out.EditorStickyScrollDepth != 3 {
		t.Fatalf("loaded depth = %v, want clamped 3", out.EditorStickyScrollDepth)
	}
	fp, err := ParseFolderPrefs([]byte(`{"editorStickyScrollDepth":1}`))
	if err != nil || !fp.HasStickyScrollDepth || fp.StickyScrollDepth != 1 {
		t.Fatalf("folder depth = %+v err=%v, want 1", fp, err)
	}
	fp, err = ParseFolderPrefs([]byte(`{"editorStickyScrollDepth":99}`))
	if err != nil || !fp.HasStickyScrollDepth || fp.StickyScrollDepth != 3 {
		t.Fatalf("folder depth 99 = %+v err=%v, want clamped 3", fp, err)
	}
}

func TestLoadMissingAndEmptyPath(t *testing.T) {
	dir := t.TempDir()
	out := Load(filepath.Join(dir, "absent.json"), testPrefsKeys, testStateKeys)
	if out.SidebarWidth != defaultSidebarWidth || out.AppIcon != "a3" {
		t.Errorf("missing load = %+v, want defaults", out)
	}
	if got := Load("", testPrefsKeys, testStateKeys); got.SidebarWidth != defaultSidebarWidth {
		t.Errorf("empty-path load = %+v", got)
	}
	if err := SaveFile("", Settings{}, testPrefsKeys, testStateKeys); err != nil {
		t.Errorf("SaveFile empty path err = %v, want nil", err)
	}
}

func TestNormalizeHelpers(t *testing.T) {
	for in, want := range map[int]int{0: 0, 100: 100, 400: 400, 900: 900, 99: 0, 901: 0, -5: 0} {
		if got := NormalizeEditorFontWeight(in); got != want {
			t.Errorf("NormalizeEditorFontWeight(%d) = %d, want %d", in, got, want)
		}
	}
	for in, want := range map[float32]float32{0: 0, 1: 1, 1.5: 1.5, 3: 3, 0.5: 0, 3.1: 0} {
		if got := NormalizeEditorLineHeight(in); got != want {
			t.Errorf("NormalizeEditorLineHeight(%v) = %v, want %v", in, got, want)
		}
	}
	if got := NormalizeColumnGuides([]int{100, 80, 80, -1}); !slices.Equal(got, []int{80, 100}) {
		t.Errorf("guides = %v", got)
	}
	if got := NormalizeColumnGuides([]int{0, -3}); got != nil {
		t.Errorf("empty guides = %v, want nil", got)
	}
	src := []int{90, 80}
	got := NormalizeColumnGuides(src)
	got[0] = 1
	if src[0] != 90 {
		t.Errorf("NormalizeColumnGuides shares backing with input")
	}
}

func TestAutoSaveNormalizeAndLoad(t *testing.T) {
	for in, want := range map[string]string{"": "", "off": "off", "afterDelay": "afterDelay", "onFocusChange": "onFocusChange", "bogus": "", "afterdelay": ""} {
		if got := NormalizeAutoSave(in); got != want {
			t.Errorf("NormalizeAutoSave(%q) = %q, want %q", in, got, want)
		}
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, []byte(`{"autoSave":"bogus"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := Load(path, testPrefsKeys, testStateKeys).AutoSave; got != "" {
		t.Errorf("Load bogus autoSave = %q, want empty", got)
	}
	if err := SaveFile(path, Settings{AutoSave: "afterDelay"}, testPrefsKeys, testStateKeys); err != nil {
		t.Fatal(err)
	}
	if got := Load(path, testPrefsKeys, testStateKeys).AutoSave; got != "afterDelay" {
		t.Errorf("Load autoSave = %q, want afterDelay", got)
	}
	if _, ok := readFileMap(t, StatePathFor(path))["autoSave"]; ok {
		t.Error("autoSave leaked into state.json")
	}
}

func TestMonoFallback(t *testing.T) {
	cases := map[string]string{
		"":                          "",
		"  ":                        "",
		"JetBrains Mono":            "JetBrains Mono, monospace",
		"JetBrains Mono, monospace": "JetBrains Mono, monospace",
		`"Fira Code", SERIF`:        `"Fira Code", SERIF`,
		" ui-monospace ":            "ui-monospace",
	}
	for in, want := range cases {
		if got := MonoFallback(in); got != want {
			t.Errorf("MonoFallback(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseFolderPrefs(t *testing.T) {
	fp, err := ParseFolderPrefs([]byte(
		`{"themeMode":"dark","editorSoftWrap":false,"editorTabSize":3,` +
			`"columnGuides":[100,80,80],"formatOnSave":true,"editorFontSize":20}`))
	if err != nil {
		t.Fatalf("ParseFolderPrefs: %v", err)
	}
	if !fp.HasTheme || fp.ThemeMode != "dark" || !fp.HasSoftWrap || fp.SoftWrap ||
		!fp.HasTabSize || fp.TabSize != 3 || !fp.HasFormatOnSave || !fp.FormatOnSave {
		t.Errorf("folderPrefs = %+v", fp)
	}
	if !fp.HasColumnGuides || !slices.Equal(fp.ColumnGuides, []int{80, 100}) {
		t.Errorf("guides = %+v", fp)
	}

	// Invalid values drop only their own field.
	fp, err = ParseFolderPrefs([]byte(`{"themeMode":"bogus","editorTabSize":99,"columnGuides":"no"}`))
	if err != nil {
		t.Fatalf("ParseFolderPrefs invalid-values: %v", err)
	}
	if fp.HasTheme || fp.HasTabSize || fp.HasColumnGuides {
		t.Errorf("invalid fields must be dropped: %+v", fp)
	}

	if _, err := ParseFolderPrefs([]byte("{not json")); err == nil {
		t.Errorf("malformed JSON must error")
	}
	// Non-object JSON also errors via the raw-map decode.
	if _, err := ParseFolderPrefs([]byte(`[1,2]`)); err == nil {
		t.Errorf("array JSON must error")
	}
}

func TestParseFolderPrefsServerOverrides(t *testing.T) {
	fp, err := ParseFolderPrefs([]byte(`{"serverOverrides":{"clangd":"/usr/lib/llvm-20/bin/clangd","empty":""," ":"/bad"}}`))
	if err != nil {
		t.Fatalf("ParseFolderPrefs: %v", err)
	}
	if !fp.HasServerOverrides || len(fp.ServerOverrides) != 1 || fp.ServerOverrides["clangd"] != "/usr/lib/llvm-20/bin/clangd" {
		t.Fatalf("ServerOverrides = %+v, want only clangd", fp.ServerOverrides)
	}

	fp, err = ParseFolderPrefs([]byte(`{"serverOverrides":"invalid"}`))
	if err != nil {
		t.Fatalf("ParseFolderPrefs invalid serverOverrides: %v", err)
	}
	if fp.HasServerOverrides {
		t.Fatalf("invalid serverOverrides must be dropped: %+v", fp.ServerOverrides)
	}
}

func TestWriteFileAtomicAndReadJSONObject(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "x.json")
	if err := WriteFileAtomic(path, []byte(`{"a":1}`), "x-*.tmp"); err != nil {
		t.Fatalf("WriteFileAtomic: %v", err)
	}
	m := ReadJSONObject(path)
	if string(m["a"]) != "1" {
		t.Errorf("ReadJSONObject = %v", m)
	}
	if err := WriteFileAtomic(path, []byte(`{"a":2}`), "x-*.tmp"); err != nil {
		t.Fatalf("overwrite: %v", err)
	}
	if got := ReadJSONObject(path); string(got["a"]) != "2" {
		t.Errorf("after overwrite = %v", got)
	}
	if got := ReadJSONObject(filepath.Join(dir, "missing.json")); got != nil {
		t.Errorf("missing file = %v, want nil", got)
	}
	if FileModTime(path).IsZero() {
		t.Errorf("FileModTime should be set")
	}
	if !FileModTime(filepath.Join(dir, "missing.json")).IsZero() {
		t.Errorf("missing FileModTime should be zero")
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if filepath.Ext(e.Name()) == ".tmp" {
			t.Errorf("leftover temp file %s", e.Name())
		}
	}
}

func rawPart(t *testing.T, s string) map[string]json.RawMessage {
	t.Helper()
	var m map[string]json.RawMessage
	if s != "" {
		if err := json.Unmarshal([]byte(s), &m); err != nil {
			t.Fatal(err)
		}
	}
	if m == nil {
		m = map[string]json.RawMessage{}
	}
	return m
}

func TestMergePartitionsDisjointPrefsAndDeletion(t *testing.T) {
	snapPrefs := rawPart(t, `{"schemaVersion":3,"themeMode":"dark","editorTabSize":2}`)
	diskPrefs := rawPart(t, `{"schemaVersion":3,"themeMode":"light","editorTabSize":2}`)
	curPrefs := rawPart(t, `{"schemaVersion":3,"themeMode":"dark","editorTabSize":4}`)
	outPrefs, _, err := MergePartitions(diskPrefs, rawPart(t, ""), curPrefs, rawPart(t, ""), snapPrefs, rawPart(t, ""))
	if err != nil {
		t.Fatalf("MergePartitions: %v", err)
	}
	if string(outPrefs["themeMode"]) != `"light"` {
		t.Errorf("disk disjoint pref lost: %s", outPrefs["themeMode"])
	}
	if string(outPrefs["editorTabSize"]) != "4" {
		t.Errorf("cur pref lost: %s", outPrefs["editorTabSize"])
	}

	// Deletion propagates: cur dropped editorTabSize vs snapshot.
	curDel := rawPart(t, `{"schemaVersion":3,"themeMode":"dark"}`)
	outPrefs, _, err = MergePartitions(snapPrefs, rawPart(t, ""), curDel, rawPart(t, ""), snapPrefs, rawPart(t, ""))
	if err != nil {
		t.Fatalf("MergePartitions delete: %v", err)
	}
	if _, ok := outPrefs["editorTabSize"]; ok {
		t.Errorf("deleted key resurrected: %v", outPrefs)
	}
}

func recentsJSON(list []RecentProject) json.RawMessage {
	data, _ := json.Marshal(list)
	return data
}

func TestMergePartitionsRecentUnionCappedAt8(t *testing.T) {
	mk := func(prefix string, base int64, n int) []RecentProject {
		var out []RecentProject
		for i := 0; i < n; i++ {
			out = append(out, RecentProject{Kind: "local", Path: prefix + string(rune('0'+i)), LastOpened: base + int64(i)})
		}
		return out
	}
	snapState := map[string]json.RawMessage{"recent": recentsJSON(mk("s", 1, 1))}
	diskState := map[string]json.RawMessage{"recent": recentsJSON(mk("d", 10, 6))}
	curState := map[string]json.RawMessage{"recent": recentsJSON(mk("c", 20, 6))}
	diskState["last"], _ = json.Marshal(mk("d", 10, 6)[5])
	curState["last"], _ = json.Marshal(mk("c", 20, 6)[5])
	_, outState, err := MergePartitions(rawPart(t, ""), diskState, rawPart(t, ""), curState, rawPart(t, ""), snapState)
	if err != nil {
		t.Fatalf("MergePartitions: %v", err)
	}
	var merged []RecentProject
	if err := json.Unmarshal(outState["recent"], &merged); err != nil {
		t.Fatal(err)
	}
	if len(merged) != 8 {
		t.Fatalf("union len = %d, want cap 8 (%v)", len(merged), merged)
	}
	if merged[0].LastOpened != 25 || merged[0].Path != "c5" {
		t.Errorf("union head = %+v, want c5 newest", merged[0])
	}
	for i := 1; i < len(merged); i++ {
		if merged[i-1].LastOpened < merged[i].LastOpened {
			t.Errorf("union not sorted desc: %v", merged)
		}
	}
	var last RecentProject
	if err := json.Unmarshal(outState["last"], &last); err != nil || last.Path != merged[0].Path {
		t.Errorf("union last = %+v (%v), want head", last, err)
	}
}

func TestMergePartitionsSessionsAndTrustedPerKey(t *testing.T) {
	snapState := rawPart(t, `{"sessions":{"a":{"active":"1"},"b":{"active":"2"}},"trustedProjects":{"x":true}}`)
	diskState := rawPart(t, `{"sessions":{"a":{"active":"disk"},"b":{"active":"2"},"c":{"active":"3"}},"trustedProjects":{"x":true,"y":true}}`)
	curState := rawPart(t, `{"sessions":{"a":{"active":"1"},"b":{"active":"cur"}},"trustedProjects":{"x":false}}`)
	_, outState, err := MergePartitions(rawPart(t, ""), diskState, rawPart(t, ""), curState, rawPart(t, ""), snapState)
	if err != nil {
		t.Fatalf("MergePartitions: %v", err)
	}
	var sessions map[string]Session
	if err := json.Unmarshal(outState["sessions"], &sessions); err != nil {
		t.Fatal(err)
	}
	if sessions["a"].Active != "disk" {
		t.Errorf("disk-only session a = %+v, want disk", sessions["a"])
	}
	if sessions["b"].Active != "cur" {
		t.Errorf("cur-changed session b = %+v, want cur", sessions["b"])
	}
	if sessions["c"].Active != "3" {
		t.Errorf("disk-added session c missing: %+v", sessions)
	}
	var trusted map[string]bool
	if err := json.Unmarshal(outState["trustedProjects"], &trusted); err != nil {
		t.Fatal(err)
	}
	if trusted["x"] || !trusted["y"] {
		t.Errorf("trusted merge = %v, want x:false y:true", trusted)
	}
}

func TestMergePartitionsShortcutsUnion(t *testing.T) {
	snap := rawPart(t, `{"projectShortcuts":[{"kind":"local","path":"/a"}]}`)
	disk := rawPart(t, `{"projectShortcuts":[{"kind":"local","path":"/b"},{"kind":"local","path":"/a"}]}`)
	cur := rawPart(t, `{"projectShortcuts":[{"kind":"local","path":"/c"},{"kind":"local","path":"/a"}]}`)
	_, outState, err := MergePartitions(rawPart(t, ""), disk, rawPart(t, ""), cur, rawPart(t, ""), snap)
	if err != nil {
		t.Fatalf("MergePartitions: %v", err)
	}
	var merged []RecentProject
	if err := json.Unmarshal(outState["projectShortcuts"], &merged); err != nil {
		t.Fatal(err)
	}
	want := []string{"/c", "/a", "/b"}
	if len(merged) != len(want) {
		t.Fatalf("merged = %+v, want %v", merged, want)
	}
	for i, p := range want {
		if merged[i].Path != p {
			t.Fatalf("merged[%d] = %q, want %q (cur order first, then disk-only)", i, merged[i].Path, p)
		}
	}
}

func TestReadDiskPartitionsFutureVersion(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, []byte(`{"schemaVersion":99}`), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, err := ReadDiskPartitions(path, testPrefsKeys, testStateKeys)
	if !errors.Is(err, ErrFutureVersion) {
		t.Errorf("err = %v, want ErrFutureVersion", err)
	}
}

func TestHashStateConcurrent(t *testing.T) {
	var h HashState
	if _, ok := h.Load(); ok {
		t.Fatalf("fresh HashState must be invalid")
	}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			for j := range 100 {
				h.Store([]byte{byte(n), byte(j)})
				h.Load()
			}
		}(i)
	}
	wg.Wait()
	h.Store([]byte("final"))
	got, ok := h.Load()
	if !ok || got != sha256.Sum256([]byte("final")) {
		t.Errorf("final Load = %v,%v", got, ok)
	}
}

func TestRecordRecentDedupAndCap(t *testing.T) {
	var s Settings
	for i := range 10 {
		s.RecordRecent(RecentProject{Kind: "local", Path: filepath.Join("p", string(rune('0'+i)))})
	}
	if len(s.Recent) != 8 {
		t.Fatalf("recordRecent cap = %d, want 8", len(s.Recent))
	}
	s.RecordRecent(RecentProject{Kind: "local", Path: filepath.Join("p", "9")})
	if len(s.Recent) != 8 || s.Recent[0].Path != filepath.Join("p", "9") {
		t.Errorf("dedup head = %+v", s.Recent[0])
	}
	if s.Last == nil || s.Last.Path != filepath.Join("p", "9") {
		t.Errorf("Last = %+v", s.Last)
	}
	ssh := RecentProject{Kind: "ssh", Host: "h", Port: 22, User: "u", Root: "/r"}
	if ssh.IdentityKey() != "ssh|h|22|u|/r" {
		t.Errorf("ssh IdentityKey = %q", ssh.IdentityKey())
	}
	if ssh.Label() != "u@h:/r" {
		t.Errorf("ssh Label = %q", ssh.Label())
	}
}

func TestPartitionMapsCloneCanonicalHelpers(t *testing.T) {
	prefs, state := PartitionMaps(Settings{ThemeMode: "dark", Zoom: 2, SchemaVersion: 1}, testPrefsKeys, testStateKeys)
	if string(prefs["schemaVersion"]) != strconv.Itoa(SchemaVersion) {
		t.Errorf("PartitionMaps stamps schemaVersion, got %s", prefs["schemaVersion"])
	}
	if _, ok := state["zoom"]; !ok {
		t.Errorf("state partition missing zoom: %v", state)
	}
	orig := map[string]json.RawMessage{"k": json.RawMessage(`{"a": 1}`)}
	cp := CloneRawMap(orig)
	cp["k"][0] = 'x'
	if string(orig["k"]) != `{"a": 1}` {
		t.Errorf("CloneRawMap shares backing")
	}
	if CanonicalRaw(json.RawMessage(`{ "a" : 1 }`)) != CanonicalRaw(json.RawMessage(`{"a":1}`)) {
		t.Errorf("CanonicalRaw whitespace-insensitive failed")
	}
	if !MapKeyEqual(orig, orig, "k") || MapKeyEqual(orig, orig, "missing") == false {
		t.Errorf("MapKeyEqual sanity failed")
	}
	out := SpliceRawPartition(orig, map[string]json.RawMessage{"k": json.RawMessage("2")}, orig)
	if string(out["k"]) != "2" {
		t.Errorf("SpliceRawPartition = %v", out)
	}
}

func TestLocaleRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	if err := SaveFile(path, Settings{Locale: "zh-Hans"}, testPrefsKeys, testStateKeys); err != nil {
		t.Fatalf("SaveFile: %v", err)
	}
	prefs := readFileMap(t, path)
	if string(prefs["locale"]) != `"zh-Hans"` {
		t.Errorf("prefs locale = %s, want zh-Hans", prefs["locale"])
	}
	state := readFileMap(t, StatePathFor(path))
	if _, ok := state["locale"]; ok {
		t.Errorf("state partition contains locale: %v", state)
	}
	if got := Load(path, testPrefsKeys, testStateKeys); got.Locale != "zh-Hans" {
		t.Errorf("Load locale = %q, want zh-Hans", got.Locale)
	}
	// Unknown stored values fall back to follow-system.
	bad := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(bad, []byte(`{"locale":"fr"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := Load(bad, testPrefsKeys, testStateKeys); got.Locale != "" {
		t.Errorf("Load unknown locale = %q, want \"\"", got.Locale)
	}
}

func TestUIDensityRoundTrip(t *testing.T) {
	for _, v := range []string{"", "comfortable", "compact"} {
		if got := NormalizeUIDensity(v); got != v {
			t.Errorf("NormalizeUIDensity(%q) = %q, want %q", v, got, v)
		}
	}
	for _, v := range []string{"cozy", "COMPACT", "Compact"} {
		if got := NormalizeUIDensity(v); got != "" {
			t.Errorf("NormalizeUIDensity(%q) = %q, want \"\" (comfortable)", v, got)
		}
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	if err := SaveFile(path, Settings{UiDensity: "compact"}, testPrefsKeys, testStateKeys); err != nil {
		t.Fatalf("SaveFile: %v", err)
	}
	prefs := readFileMap(t, path)
	if string(prefs["uiDensity"]) != `"compact"` {
		t.Errorf("prefs uiDensity = %s, want compact", prefs["uiDensity"])
	}
	if _, ok := readFileMap(t, StatePathFor(path))["uiDensity"]; ok {
		t.Error("state partition contains uiDensity")
	}
	if got := Load(path, testPrefsKeys, testStateKeys); got.UiDensity != "compact" {
		t.Errorf("Load uiDensity = %q, want compact", got.UiDensity)
	}
	bad := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(bad, []byte(`{"uiDensity":"cozy"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := Load(bad, testPrefsKeys, testStateKeys); got.UiDensity != "" {
		t.Errorf("Load unknown uiDensity = %q, want \"\" (comfortable)", got.UiDensity)
	}
}

func TestUIFontFamilyRoundTrip(t *testing.T) {
	fam := "Some Sans"
	if got := NormalizeUIFontFamilyAllowed(&fam, []string{"Some Sans"}); got == nil || *got != fam {
		t.Errorf("NormalizeUIFontFamilyAllowed(known) = %v, want %q", got, fam)
	}
	if got := NormalizeUIFontFamilyAllowed(&fam, []string{"Other Sans"}); got != nil {
		t.Errorf("NormalizeUIFontFamilyAllowed(unknown) = %v, want nil (system default)", got)
	}
	blank := "  "
	if got := NormalizeUIFontFamily(&blank); got != nil {
		t.Errorf("NormalizeUIFontFamily(blank) = %q, want nil", *got)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	if err := SaveFile(path, Settings{UiFontFamily: &fam}, testPrefsKeys, testStateKeys); err != nil {
		t.Fatalf("SaveFile: %v", err)
	}
	prefs := readFileMap(t, path)
	if string(prefs["uiFontFamily"]) != `"Some Sans"` {
		t.Errorf("prefs uiFontFamily = %s, want Some Sans", prefs["uiFontFamily"])
	}
	if _, ok := readFileMap(t, StatePathFor(path))["uiFontFamily"]; ok {
		t.Error("state partition contains uiFontFamily")
	}
	if got := Load(path, testPrefsKeys, testStateKeys).UiFontFamily; got == nil || *got != fam {
		t.Errorf("Load uiFontFamily = %v, want %q", got, fam)
	}
	// Empty/blank stored values normalize to nil (system default) on load.
	for _, raw := range []string{`{"uiFontFamily":""}`, `{"uiFontFamily":"  "}`} {
		bad := filepath.Join(dir, "bad.json")
		if err := os.WriteFile(bad, []byte(raw), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := Load(bad, testPrefsKeys, testStateKeys).UiFontFamily; got != nil {
			t.Errorf("Load %s uiFontFamily = %q, want nil", raw, *got)
		}
	}
}

func TestExtraKeysRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	raw := `{"themeMode":"dark","gopls":{"staticcheck":true},"python.analysis":{"typeCheckingMode":"basic"}}`
	if err := os.WriteFile(path, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	loaded := Load(path, testPrefsKeys, testStateKeys)
	if len(loaded.Extra) != 2 {
		t.Fatalf("Extra keys = %d, want 2: %v", len(loaded.Extra), loaded.Extra)
	}
	if err := SaveFile(path, loaded, testPrefsKeys, testStateKeys); err != nil {
		t.Fatalf("SaveFile: %v", err)
	}
	reloaded := Load(path, testPrefsKeys, testStateKeys)
	if CanonicalRaw(reloaded.Extra["gopls"]) != `{"staticcheck":true}` {
		t.Fatalf("reloaded Extra[gopls] = %s", reloaded.Extra["gopls"])
	}
	if _, ok := readFileMap(t, StatePathFor(path))["gopls"]; ok {
		t.Fatal("state partition unexpectedly contains Extra key gopls")
	}
	jm := JSONMap(reloaded)
	if _, ok := jm["python.analysis"]; !ok {
		t.Fatal("JSONMap missing Extra key python.analysis")
	}
}
