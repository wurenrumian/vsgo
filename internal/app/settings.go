package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/bg"
	"vsgo/internal/transport"
)

// underTest is set by settings_detect_test.go's init (test binaries of
// this package only). Production code must not import testing just to
// ask whether it runs under `go test`.
var underTest bool

// runningUnderTest reports whether this process is a test binary.
// The underTest flag covers this package's own tests; the argv[0]
// suffix covers other packages' test binaries that call app.New
// (e.g. the root main tests) without compiling this package's
// _test.go files.
func runningUnderTest() bool {
	if underTest {
		return true
	}
	base := filepath.Base(os.Args[0])
	return strings.HasSuffix(base, ".test") || strings.HasSuffix(base, ".test.exe")
}

// settingsSchemaVersion is the current on-disk schema:
// 1 = a historical file with no schemaVersion field,
// 2 = Prefs and State together in the single settings.json,
// 3 = the split: settings.json carries Prefs + schemaVersion,
// state.json (same directory) carries the State group.
// Loading treats a missing/zero value as v1 and normalizes it in
// memory; saving always writes the current version, to both files.
const settingsSchemaVersion = 3

// folderSettingsRel is a project folder's settings file, read through
// the project's Transport (a remote project's file lives on the remote
// machine). Only the window-independent subset documented on
// folderPrefs is honored.
const folderSettingsRel = ".vsgo/settings.json"

// Settings is the persisted app state, VS Code style. The fields are
// grouped by intent, and since schema v3 the groups live in separate
// files (the in-memory struct and every a.settings.* call site are
// unchanged, so the split touches only load/save):
//
//	Prefs (user preferences): ThemeMode, EditorSoftWrap, EditorTabSize,
//	  EditorFontSize, EditorFontFamily, EditorFontWeight, EditorLineHeight,
//	  EditorFontFeatures, ColumnGuides, PreviewMermaid, UiFontSize,
//	  AppIcon, SidebarHidden, ConfirmBeforeQuit, RestoreLastProject,
//	  ScmAllBranches — the settingsSchema rows — written to
//	  settings.json with schemaVersion.
//	State (window/session bookkeeping): SidebarWidth, BottomPanelHeight,
//	  Zoom, Recent, Last, Sessions, ServerOverrides. These describe
//	  the window and the projects it has seen, and are written to
//	  state.json beside settings.json.
//	Version: SchemaVersion, written on every save (settings.json).
//
// A pre-v3 single file still loads: State keys come from state.json
// when present, else from the old settings.json body as a fallback;
// the first save after load completes the split.
type Settings struct {
	SchemaVersion int `json:"schemaVersion"` // 0 in old files = v1; always CURRENT on save

	// Prefs: user preferences.
	ThemeMode             string  `json:"themeMode,omitempty"`             // "system" (default) | "dark" | "light"
	EditorSoftWrap        *bool   `json:"editorSoftWrap,omitempty"`        // nil = framework default (off)
	EditorTabSize         int     `json:"editorTabSize,omitempty"`         // 0 = framework default
	EditorFontSize        int     `json:"editorFontSize,omitempty"`        // 0 = framework default (13)
	EditorFontFamily      string  `json:"editorFontFamily,omitempty"`      // stored verbatim; "" = framework default (monospace generic added at apply time)
	EditorFontWeight      int     `json:"editorFontWeight,omitempty"`      // 0 = unset (400)
	EditorLineHeight      float32 `json:"editorLineHeight,omitempty"`      // 0 = unset sentinel, framework default 1.5 applies
	EditorFontFeatures    string  `json:"editorFontFeatures,omitempty"`    // comma-separated OpenType features, e.g. calt=0, liga=0
	ColumnGuides          []int   `json:"columnGuides,omitempty"`          // column ruler positions; empty hides
	PreviewMermaid        *bool   `json:"previewMermaid,omitempty"`        // nil = render enabled (framework behaviour)
	FormatOnSave          *bool   `json:"formatOnSave,omitempty"`          // nil = off; save-chain format step
	OrganizeImportsOnSave *bool   `json:"organizeImportsOnSave,omitempty"` // nil = off; save-chain organize-imports step
	FixAllOnSave          *bool   `json:"fixAllOnSave,omitempty"`          // nil = off; save-chain fix-all step
	ConfirmBeforeQuit     bool    `json:"confirmBeforeQuit,omitempty"`
	RestoreLastProject    *bool   `json:"restoreLastProject,omitempty"` // nil = restore last project on startup
	ScmAllBranches        bool    `json:"scmAllBranches,omitempty"`
	UiFontSize            int     `json:"uiFontSize,omitempty"`    // window UI font size, 0 = framework default (13); window-level like Zoom, no folder override
	AppIcon               string  `json:"appIcon,omitempty"`       // candidate ID (appicon.go); ""/unknown = default a3; user-level only, no folder override
	SidebarHidden         bool    `json:"sidebarHidden,omitempty"` // activity-bar sidebar folded away

	// State: window/session bookkeeping.
	SidebarWidth      float32            `json:"sidebarWidth,omitempty"`
	BottomPanelHeight float32            `json:"bottomPanelHeight,omitempty"` // bottom panel area height, 0 = default (180)
	Zoom              float32            `json:"zoom,omitempty"`              // window zoom, 0 = 100%
	Recent            []RecentProject    `json:"recent,omitempty"`
	Last              *RecentProject     `json:"last,omitempty"`
	Sessions          map[string]Session `json:"sessions,omitempty"`
	ServerOverrides   map[string]string  `json:"serverOverrides,omitempty"`
	// OpenProjects/ActiveProject (T-0061): the resident bundle list
	// in first-open order and the active bundle's session key, so
	// the next launch seeds one stub per project and cold-activates
	// only the active one. Absent in old files = empty (the
	// Last-based restore path then applies).
	OpenProjects  []RecentProject `json:"openProjects,omitempty"`
	ActiveProject string          `json:"activeProject,omitempty"`
	// TrustedProjects (T-0065, trust mode policy A): project keys
	// (projectKeyFor form) the user has trusted. Absent key = never
	// decided. Merges per entry like Sessions.
	TrustedProjects map[string]bool `json:"trustedProjects,omitempty"`
}

// Session is what reopening a project gives back (Mayoi-style
// per-folder sessions): the files that were open, the active one,
// the explorer folders expanded, and the sidebar view showing.
type Session struct {
	OpenFiles []string `json:"openFiles,omitempty"`
	Transient []string `json:"transient,omitempty"`
	Active    string   `json:"active,omitempty"`
	Expanded  []string `json:"expanded,omitempty"`
	Activity  string   `json:"activity,omitempty"`
	// Cursors is each open file's caret, keyed by rel path.
	Cursors map[string]FileCursor `json:"cursors,omitempty"`
	// Scrolls is each open file's first visible line (0-based, the
	// first value of editor.State.VisibleLines), keyed by rel path.
	Scrolls map[string]int `json:"scrolls,omitempty"`
	// Languages is rel -> user-picked LSP languageID (T-0037 余项),
	// for files whose extension misleads (no-suffix scripts, .txt
	// holding Go). Absent rel = auto-detect.
	Languages map[string]string `json:"languages,omitempty"`
	// Split editor (batch25 W1, T-0022): right pane open, its doc
	// rel, and the divider ratio (0..1 of the editor width). Zero
	// values keep old state.json files compatible (omitempty).
	SplitOpen   bool    `json:"splitOpen,omitempty"`
	SplitSecond string  `json:"splitSecond,omitempty"`
	SplitRatio  float64 `json:"splitRatio,omitempty"`
}

// FileCursor is a caret position in editor.Pos units (the same
// 0-based convention pendingGoto uses): Line counts from 0, Col is a
// byte offset from the start of the line. Captured from
// editor.State.CursorPos and restored through editor.State.GoTo, so
// the two stay in the framework's units by construction.
type FileCursor struct {
	Line int `json:"line"`
	Col  int `json:"col"`
}

// RecentProject is one reopenable project: a local directory, or an
// SSH target sufficient to reconnect (agent/default keys; the password
// is never stored).
type RecentProject struct {
	Kind       string `json:"kind"` // "local" | "ssh"
	Path       string `json:"path,omitempty"`
	Host       string `json:"host,omitempty"`
	User       string `json:"user,omitempty"`
	Port       int    `json:"port,omitempty"`
	Key        string `json:"key,omitempty"`
	Root       string `json:"root,omitempty"`
	LastOpened int64  `json:"lastOpened,omitempty"`
}

func (r RecentProject) key() string {
	if r.Kind == "ssh" {
		return fmt.Sprintf("ssh|%s|%d|%s|%s", r.Host, r.Port, r.User, r.Root)
	}
	return "local|" + r.Path
}

// Label is the one-line display name for recent-project rows.
func (r RecentProject) Label() string {
	if r.Kind == "ssh" {
		return fmt.Sprintf("%s@%s:%s", r.User, r.Host, r.Root)
	}
	return r.Path
}

// settingsPath resolves the settings file: $VSGO_SETTINGS when set
// (tests point it at a temp file), disabled under `go test` otherwise
// so test runs never touch the real user config, else
// <UserConfigDir>/vsgo/settings.json.
func settingsPath() string {
	if p := os.Getenv("VSGO_SETTINGS"); p != "" {
		return p
	}
	if runningUnderTest() {
		return ""
	}
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		return ""
	}
	return filepath.Join(dir, "vsgo", "settings.json")
}

// CrashLogDir is where main's top-level crash handler writes panic
// logs: <dir of settingsPath>/crashlogs, i.e. next to settings.json
// under <UserConfigDir>/vsgo. Deriving it from settingsPath keeps the
// test isolation identical: $VSGO_SETTINGS redirects both, and with
// settings disabled (bare `go test`) it is "" and crash logging is a
// silent no-op.
func CrashLogDir() string {
	p := settingsPath()
	if p == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(p), "crashlogs")
}

func defaultSettings() Settings {
	return Settings{SidebarWidth: sidebarDefaultWidth, BottomPanelHeight: bottomPanelDefaultHeight, AppIcon: defaultAppIconID}
}

// normalizeEditorFontWeight maps an out-of-range weight to the 0
// unset sentinel (negatives included); 0 itself stays 0.
func normalizeEditorFontWeight(v int) int {
	if v < 100 || v > 900 {
		return 0
	}
	return v
}

// normalizeEditorLineHeight maps an out-of-range line height to the
// 0 unset sentinel; 0 itself stays 0.
func normalizeEditorLineHeight(v float32) float32 {
	if v < 1 || v > 3 {
		return 0
	}
	return v
}

// normalizeColumnGuides drops non-positive entries, sorts and
// dedupes. It always builds a fresh slice (no shared backing with
// the caller's) and returns nil when nothing survives.
func normalizeColumnGuides(guides []int) []int {
	clean := make([]int, 0, len(guides))
	for _, g := range guides {
		if g > 0 {
			clean = append(clean, g)
		}
	}
	slices.Sort(clean)
	clean = slices.Compact(clean)
	if len(clean) == 0 {
		return nil
	}
	return clean
}

// statePathFor derives the State file paired with a settings.json
// path: always the literal sibling "state.json" in the same
// directory, whatever the settings file itself is named (tests point
// VSGO_SETTINGS at a temp settings.json).
func statePathFor(path string) string {
	return filepath.Join(filepath.Dir(path), "state.json")
}

// readJSONObject reads a JSON object file as raw key/value pairs,
// preserving each value verbatim for the merge in loadSettings. A
// missing, unreadable or malformed file yields nil (the caller then
// falls back per partition, never failing the whole load).
func readJSONObject(path string) map[string]json.RawMessage {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(data, &obj); err != nil {
		return nil
	}
	return obj
}

// loadSettings reads the Prefs file at path and the State file beside
// it (statePathFor), merging them at the raw-key level: Prefs keys
// (the settingsSchema set) come from path, State keys come from
// state.json when present and readable, otherwise from path itself —
// the pre-v3 single-file layout, so a v2 file loads intact and the
// first save completes the split. Either file missing or corrupt
// degrades only its own partition to defaults; unknown keys are
// dropped by the final struct decode. Normalization below is exactly
// the historical single-file behavior.
func loadSettings(path string) Settings {
	s := defaultSettings()
	if path == "" {
		return s
	}
	prefsObj := readJSONObject(path)
	stateObj := readJSONObject(statePathFor(path))
	if prefsObj == nil && stateObj == nil {
		return s
	}
	prefs := prefsKeySet()
	merged := make(map[string]json.RawMessage)
	for k, v := range prefsObj {
		if prefs[k] || k == "schemaVersion" {
			merged[k] = v
		}
	}
	for _, k := range stateSettingKeys() {
		if stateObj != nil {
			if v, ok := stateObj[k]; ok {
				merged[k] = v
				continue
			}
		}
		if v, ok := prefsObj[k]; ok {
			merged[k] = v
		}
	}
	data, err := json.Marshal(merged)
	if err != nil {
		return s
	}
	var loaded Settings
	if err := json.Unmarshal(data, &loaded); err != nil {
		return s
	}
	loaded.SidebarWidth = clampSidebarWidth(loaded.SidebarWidth)
	loaded.BottomPanelHeight = clampBottomPanelHeight(loaded.BottomPanelHeight)
	if loaded.Zoom < 0.25 || loaded.Zoom > 5 {
		loaded.Zoom = 0
	}
	if loaded.EditorTabSize < 0 || loaded.EditorTabSize > 32 {
		loaded.EditorTabSize = 0
	}
	if loaded.EditorFontSize != 0 && (loaded.EditorFontSize < 9 || loaded.EditorFontSize > 24) {
		loaded.EditorFontSize = 0
	}
	if loaded.UiFontSize != 0 && (loaded.UiFontSize < 11 || loaded.UiFontSize > 16) {
		loaded.UiFontSize = 0
	}
	loaded.EditorFontWeight = normalizeEditorFontWeight(loaded.EditorFontWeight)
	loaded.EditorLineHeight = normalizeEditorLineHeight(loaded.EditorLineHeight)
	loaded.ColumnGuides = normalizeColumnGuides(loaded.ColumnGuides)
	loaded.AppIcon = normalizeAppIcon(loaded.AppIcon)
	switch loaded.ThemeMode {
	case "", "dark", "light", "system":
	default:
		loaded.ThemeMode = "system"
	}
	// Versioning: a missing field is a v1 file, v2 is the old single
	// file, and a version newer than this build (3) is loaded
	// tolerantly — known fields keep the normalization above, unknown
	// fields are dropped. Either way the in-memory value is CURRENT,
	// and saveSettingsFile writes it back split across both files:
	// once this build saves a newer file it has downgraded that file.
	// That forward incompatibility is accepted for now (there is no
	// newer writer in the wild); the alternative — refusing to load —
	// would strand users on a settings file they cannot edit.
	loaded.SchemaVersion = settingsSchemaVersion
	return loaded
}

// saveSettingsFile writes s split across the Prefs file at path
// (Prefs keys + schemaVersion) and the State file beside it
// (stateSettingKeys), each atomically (temp file + rename in the same
// directory), creating the config directory when needed. The schema
// version is stamped here, so every save carries it regardless of the
// caller's in-memory value. The partition is data-driven: marshal
// once, then pick keys by the schema — a new field needs only its
// struct tag (State) or struct tag + one schema row (Prefs).
func saveSettingsFile(path string, s Settings) error {
	if path == "" {
		return nil
	}
	prefsObj, stateObj := partitionSettingsMaps(s)
	return writeSettingsPartitions(path, prefsObj, stateObj)
}

// writeFileAtomic writes data to path via a temp file + rename in the
// same directory, so a crash mid-write never leaves a torn file.
func writeFileAtomic(path string, data []byte, pattern string) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op after a successful rename
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// recordRecentLocked folds r into Recent (most-recent-first, capped)
// and Last. Caller saves.
func (s *Settings) recordRecent(r RecentProject) {
	r.LastOpened = time.Now().Unix()
	k := r.key()
	out := []RecentProject{r}
	for _, e := range s.Recent {
		if e.key() != k {
			out = append(out, e)
		}
	}
	if len(out) > 8 {
		out = out[:8]
	}
	s.Recent = out
	cp := r
	s.Last = &cp
}

// saveSettings persists the app's current settings snapshot through
// the lightweight merge layer (settings_merge.go): changes made
// since the last synced snapshot are spliced into the on-disk
// partitions instead of overwriting them wholesale, so a second
// instance's or a hand editor's unrelated edits survive. Errors
// are deliberately quiet (a future-version refusal toasts instead):
// a settings write failure must never interrupt editing (callers
// may run on drag/toggle paths). A disabled settings path (""
// under bare `go test`) is a no-op, as saveSettingsFile's was.
func (a *App) saveSettings() {
	if a.settingsFile == "" {
		return
	}
	a.saveSettingsMerged()
	// UI thread (saveSettingsSoon posts here): refresh the LSP
	// snapshot and the active bundle's snapshot (a trust flip lands
	// here via its debounced save) before any notify.
	a.refreshLSPUserSnapshot()
	a.refreshLSPBundleSnapshot(a.activeBundle)
	// T-0036: after the write lands, tell the active bundle's
	// servers to re-pull workspace/configuration — but ONLY when
	// the Prefs partition changed. State-only saves (tab clicks,
	// session saves, sidebar drags) must not spam every server on
	// every switch.
	if !a.prefsChangedSinceNotified() {
		return
	}
	mgr := a.lspm
	if a.activeBundle != nil && a.activeBundle.lspm != nil {
		mgr = a.activeBundle.lspm
	}
	if mgr != nil {
		mgr.NotifyDidChangeConfiguration()
	}
}

// saveSettingsSoon debounces settings writes (sidebar drags fire many
// width changes in a row).
func (a *App) saveSettingsSoon() {
	if a.saveTimer != nil {
		a.saveTimer.Stop()
	}
	// The timer fires off-UI-thread: never touch a.settings, signals
	// or LSP state there. postRun lands the save on the UI thread
	// (inline only when no post func is wired, i.e. headless tests).
	a.saveTimer = bg.AfterFunc(400*time.Millisecond, func() {
		a.postRun(func() { a.saveSettings() })
	})
}

// settingsFileModTime is the settings (Prefs) file's mtime, zero when
// it does not exist. The settings panel uses it to notice an external
// edit and reload (the MVP stand-in for fsnotify, T-0018 deferred).
// It deliberately tracks only the Prefs file: external State edits
// are not a panel concern, and our own saves update both files.
func settingsFileModTime(path string) time.Time {
	if path == "" {
		return time.Time{}
	}
	info, err := os.Stat(path)
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}

// folderPrefs is the subset of a project folder's .vsgo/settings.json
// that may override user preferences. Window-level fields (zoom,
// sidebar, recents, sessions) deliberately never come from a folder.
// The has* flags record explicit presence, so "the folder did not set
// TabSize" is distinct from "the folder set TabSize to the default".
type folderPrefs struct {
	hasTheme                 bool
	ThemeMode                string
	hasSoftWrap              bool
	SoftWrap                 bool
	hasTabSize               bool
	TabSize                  int
	hasColumnGuides          bool
	ColumnGuides             []int
	hasFormatOnSave          bool
	FormatOnSave             bool
	hasOrganizeImportsOnSave bool
	OrganizeImportsOnSave    bool
	hasFixAllOnSave          bool
	FixAllOnSave             bool
}

// loadFolderPrefs reads .vsgo/settings.json through the project's own
// Transport: a remote project's folder settings live on the remote
// machine, so os.ReadFile would be wrong. A missing, unreadable or
// malformed file is ignored silently (the project still opens).
func loadFolderPrefs(t transport.Transport) folderPrefs {
	if t == nil {
		return folderPrefs{}
	}
	data, err := t.Read(folderSettingsRel)
	if err != nil {
		return folderPrefs{}
	}
	fp, err := parseFolderPrefs(data)
	if err != nil {
		return folderPrefs{}
	}
	return fp
}

// parseFolderPrefs decodes a folder settings file into folderPrefs.
// It unmarshals the same Settings struct the user file uses (so field
// names stay identical), and reads the raw keys separately to record
// which subset fields were actually present. Only keys the schema
// marks Folder (folderKeys: themeMode, editorSoftWrap,
// editorTabSize, columnGuides) are honored; invalid values drop the
// field rather than overriding with garbage. columnGuides is decoded
// separately (and stripped from the struct decode) so a bad guides
// value drops only that field instead of poisoning the whole parse.
func parseFolderPrefs(data []byte) (folderPrefs, error) {
	var present map[string]json.RawMessage
	if err := json.Unmarshal(data, &present); err != nil {
		return folderPrefs{}, err
	}
	guidesRaw, hasGuidesKey := present["columnGuides"]
	delete(present, "columnGuides")
	filtered, err := json.Marshal(present)
	if err != nil {
		return folderPrefs{}, err
	}
	var s Settings
	if err := json.Unmarshal(filtered, &s); err != nil {
		return folderPrefs{}, err
	}
	var fp folderPrefs
	if _, ok := present["themeMode"]; ok && isFolderKey("themeMode") {
		switch s.ThemeMode {
		case "system", "dark", "light":
			fp.hasTheme = true
			fp.ThemeMode = s.ThemeMode
		}
	}
	if _, ok := present["editorSoftWrap"]; ok && isFolderKey("editorSoftWrap") && s.EditorSoftWrap != nil {
		fp.hasSoftWrap = true
		fp.SoftWrap = *s.EditorSoftWrap
	}
	if _, ok := present["formatOnSave"]; ok && isFolderKey("formatOnSave") && s.FormatOnSave != nil {
		fp.hasFormatOnSave = true
		fp.FormatOnSave = *s.FormatOnSave
	}
	if _, ok := present["organizeImportsOnSave"]; ok && isFolderKey("organizeImportsOnSave") && s.OrganizeImportsOnSave != nil {
		fp.hasOrganizeImportsOnSave = true
		fp.OrganizeImportsOnSave = *s.OrganizeImportsOnSave
	}
	if _, ok := present["fixAllOnSave"]; ok && isFolderKey("fixAllOnSave") && s.FixAllOnSave != nil {
		fp.hasFixAllOnSave = true
		fp.FixAllOnSave = *s.FixAllOnSave
	}
	if _, ok := present["editorTabSize"]; ok && isFolderKey("editorTabSize") && s.EditorTabSize >= 0 && s.EditorTabSize <= 32 {
		fp.hasTabSize = true
		fp.TabSize = s.EditorTabSize
	}
	if hasGuidesKey && isFolderKey("columnGuides") {
		var guides []int
		if err := json.Unmarshal(guidesRaw, &guides); err == nil {
			fp.hasColumnGuides = true
			fp.ColumnGuides = normalizeColumnGuides(guides)
		}
	}
	return fp, nil
}

// effectiveThemeMode is the theme in force: the folder's override when
// it set one, else the user's choice.
func (a *App) effectiveThemeMode() string {
	if f := a.folderEffective(); f.hasTheme {
		return f.ThemeMode
	}
	return a.themeMode.Peek()
}

// effectiveThemeModeBound is effectiveThemeMode for bindings: it reads
// the signal with Get so a Dynamic re-runs when the user changes mode.
func (a *App) effectiveThemeModeBound() string {
	if f := a.folderEffective(); f.hasTheme {
		return f.ThemeMode
	}
	return a.themeMode.Get()
}

// effectiveSoftWrapPtr is the persisted wrap preference in force, or
// nil when neither the folder nor the user set one (framework default).
func (a *App) effectiveSoftWrapPtr() *bool {
	if f := a.folderEffective(); f.hasSoftWrap {
		v := f.SoftWrap
		return &v
	}
	return a.settings.EditorSoftWrap
}

// effectiveSoftWrapOn reports the wrap state with the framework's
// default (off) applied.
func (a *App) effectiveSoftWrapOn() bool {
	p := a.effectiveSoftWrapPtr()
	return p != nil && *p
}

// effectiveTabSize is the tab width in force: folder, else user, else
// 0 meaning the editor's per-language/auto default.
func (a *App) effectiveTabSize() int {
	if f := a.folderEffective(); f.hasTabSize {
		return f.TabSize
	}
	return a.settings.EditorTabSize
}

// effectiveEditorFontSize is the user editor font size in force:
// 0 meaning the framework default (13). User-level only (no folder
// override in this batch).
func (a *App) effectiveEditorFontSize() int {
	return a.settings.EditorFontSize
}

// effectiveUiFontSize is the user window font size in force: 0 meaning
// the framework default (13). Window-level only (like Zoom): no folder
// override, by design.
func (a *App) effectiveUiFontSize() int {
	return a.settings.UiFontSize
}

// effectiveColumnGuides is the ruler in force: the folder's value
// when it set one (an explicit empty hides the user's), else the
// user's. The result is a clone; nil/empty hides the guides.
func (a *App) effectiveColumnGuides() []int {
	if f := a.folderEffective(); f.hasColumnGuides {
		return slices.Clone(f.ColumnGuides)
	}
	return slices.Clone(a.settings.ColumnGuides)
}

// genericFontFamilies are the CSS generic families that already
// guarantee a monospace (or system) fallback tail.
var genericFontFamilies = map[string]bool{
	"monospace": true, "ui-monospace": true, "system-ui": true,
	"serif": true, "sans-serif": true, "cursive": true, "fantasy": true,
}

// monoFallback returns the effective font-family value for a stored
// one: trimmed, quotes stripped per token for comparison, and a
// ", monospace" tail appended when no generic family is present.
// An empty stored value stays empty (the framework supplies its own
// monospace default). The stored value itself is never rewritten.
func monoFallback(stored string) string {
	trimmed := strings.TrimSpace(stored)
	if trimmed == "" {
		return ""
	}
	for _, tok := range strings.Split(trimmed, ",") {
		name := strings.TrimSpace(tok)
		name = strings.Trim(name, `"'`)
		name = strings.TrimSpace(name)
		if genericFontFamilies[strings.ToLower(name)] {
			return trimmed
		}
	}
	return trimmed + ", monospace"
}

// effectiveFontFamily is the stored editor font family with the
// monospace fallback applied (see monoFallback).
func (a *App) effectiveFontFamily() string {
	return monoFallback(a.settings.EditorFontFamily)
}

// effectivePreviewMermaid reports whether Mermaid diagrams render in
// the Markdown preview: nil keeps the framework behaviour (render).
func (a *App) effectivePreviewMermaid() bool {
	if a.settings.PreviewMermaid == nil {
		return true
	}
	return *a.settings.PreviewMermaid
}

// folderOrUserBool resolves a *bool save-chain pref: the folder's
// explicit value wins, else the user value, else false (nil).
func folderOrUserBool(has bool, folderVal bool, user *bool) bool {
	if has {
		return folderVal
	}
	return user != nil && *user
}

// effectiveFormatOnSave reports whether saving runs the format step.
func (a *App) effectiveFormatOnSave() bool {
	f := a.folderEffective()
	return folderOrUserBool(f.hasFormatOnSave, f.FormatOnSave, a.settings.FormatOnSave)
}

// effectiveOrganizeImportsOnSave reports whether saving runs the
// organize-imports step.
func (a *App) effectiveOrganizeImportsOnSave() bool {
	f := a.folderEffective()
	return folderOrUserBool(f.hasOrganizeImportsOnSave, f.OrganizeImportsOnSave, a.settings.OrganizeImportsOnSave)
}

// effectiveFixAllOnSave reports whether saving runs the fix-all step.
func (a *App) effectiveFixAllOnSave() bool {
	f := a.folderEffective()
	return folderOrUserBool(f.hasFixAllOnSave, f.FixAllOnSave, a.settings.FixAllOnSave)
}

// restoreLastEnabled reports whether startup reopens the last
// project: nil means yes.
func (a *App) restoreLastEnabled() bool {
	if a.settings.RestoreLastProject == nil {
		return true
	}
	return *a.settings.RestoreLastProject
}

// applyFontPrefsToState pushes the five font/ruler preferences onto
// an editor state (shared by applyFontPrefsToState's callers:
// applyEditorPrefs and wireEditor). Family/Weight/LineHeight/
// Features use the non-empty/non-zero guard (framework defaults
// stay when unset); WrapGuides is always set, so clearing the
// guides hides them on already-open docs.
func (a *App) applyFontPrefsToState(st *editor.State) {
	if st == nil {
		return
	}
	if fam := a.effectiveFontFamily(); fam != "" {
		st.Font.Family = fam
	}
	if w := a.settings.EditorFontWeight; w > 0 {
		st.Font.Weight = w
	}
	if f := a.settings.EditorFontFeatures; f != "" {
		st.Font.Features = f
	}
	if lh := a.settings.EditorLineHeight; lh > 0 {
		st.LineHeight = lh
	}
	st.WrapGuides = a.effectiveColumnGuides()
}

// applyEditorFontToDiffState fills a DiffState's font/line-height
// from the effective editor preferences (DiffState has no
// WrapGuides field, so rulers are not carried over).
func (a *App) applyEditorFontToDiffState(ds *editor.DiffState) {
	if ds == nil {
		return
	}
	ds.Font.Family = a.effectiveFontFamily()
	if fs := a.effectiveEditorFontSize(); fs > 0 {
		ds.Font.Size = float32(fs)
	}
	if w := a.settings.EditorFontWeight; w > 0 {
		ds.Font.Weight = w
	}
	if f := a.settings.EditorFontFeatures; f != "" {
		ds.Font.Features = f
	}
	if lh := a.settings.EditorLineHeight; lh > 0 {
		ds.LineHeight = lh
	}
}

// applyEditorPrefs pushes the effective wrap/tab preferences onto every
// open document (the settings panel's edit path; wireEditor does the
// same for newly opened docs).
func (a *App) applyEditorPrefs() {
	if a.bufs == nil {
		return
	}
	wrap := a.effectiveSoftWrapOn()
	tab := a.effectiveTabSize()
	for _, d := range a.bufs.Docs() {
		if d.State == nil {
			continue
		}
		d.State.SoftWrap = wrap
		d.State.TabSize = tab
		d.State.Font.Size = float32(a.effectiveEditorFontSize())
		a.applyFontPrefsToState(d.State)
		d.State.Refresh()
	}
}

// --- Prefs accessors (settings panel read/write paths) ---

// settingsJSONMap marshals s and splits it into raw per-key values.
func settingsJSONMap(s Settings) map[string]json.RawMessage {
	data, err := json.Marshal(s)
	if err != nil {
		return map[string]json.RawMessage{}
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(data, &m); err != nil {
		return map[string]json.RawMessage{}
	}
	return m
}

// prefJSONValue returns the current user-level encoding of a Prefs
// key, or "null" when the field is absent (its zero value).
func (a *App) prefJSONValue(key string) json.RawMessage {
	if v, ok := settingsJSONMap(a.settings)[key]; ok {
		return v
	}
	return json.RawMessage("null")
}

// decodePrefJSON decodes raw into a T; a JSON null yields T's zero
// value (the reset-to-default path).
func decodePrefJSON[T any](raw json.RawMessage) (T, error) {
	var z T
	var p *T
	if err := json.Unmarshal(raw, &p); err != nil {
		return z, err
	}
	if p == nil {
		return z, nil
	}
	return *p, nil
}

// normalizeUserPref applies loadSettings' range rules to the one
// field setUserPref just wrote.
func (a *App) normalizeUserPref(key string) {
	switch key {
	case "themeMode":
		switch a.settings.ThemeMode {
		case "", "dark", "light", "system":
		default:
			a.settings.ThemeMode = "system"
		}
	case "editorTabSize":
		if a.settings.EditorTabSize < 0 || a.settings.EditorTabSize > 32 {
			a.settings.EditorTabSize = 0
		}
	case "editorFontSize":
		if v := a.settings.EditorFontSize; v != 0 && (v < 9 || v > 24) {
			a.settings.EditorFontSize = 0
		}
	case "uiFontSize":
		if v := a.settings.UiFontSize; v != 0 && (v < 11 || v > 16) {
			a.settings.UiFontSize = 0
		}
	case "appIcon":
		a.settings.AppIcon = normalizeAppIcon(a.settings.AppIcon)
	case "editorFontWeight":
		a.settings.EditorFontWeight = normalizeEditorFontWeight(a.settings.EditorFontWeight)
	case "editorLineHeight":
		a.settings.EditorLineHeight = normalizeEditorLineHeight(a.settings.EditorLineHeight)
	case "columnGuides":
		a.settings.ColumnGuides = normalizeColumnGuides(a.settings.ColumnGuides)
	}
}

// setUserPref decodes raw into the user-level field for a schema
// key, normalizes it like loadSettings, persists (debounced) and
// applies side effects. Unknown keys and decode failures error
// without changing state.
func (a *App) setUserPref(key string, raw json.RawMessage) error {
	switch key {
	case "themeMode":
		v, err := decodePrefJSON[string](raw)
		if err != nil {
			return err
		}
		a.settings.ThemeMode = v
	case "editorSoftWrap":
		v, err := decodePrefJSON[*bool](raw)
		if err != nil {
			return err
		}
		a.settings.EditorSoftWrap = v
	case "editorTabSize":
		v, err := decodePrefJSON[int](raw)
		if err != nil {
			return err
		}
		a.settings.EditorTabSize = v
	case "editorFontSize":
		v, err := decodePrefJSON[int](raw)
		if err != nil {
			return err
		}
		a.settings.EditorFontSize = v
	case "uiFontSize":
		v, err := decodePrefJSON[int](raw)
		if err != nil {
			return err
		}
		a.settings.UiFontSize = v
	case "appIcon":
		v, err := decodePrefJSON[string](raw)
		if err != nil {
			return err
		}
		a.settings.AppIcon = v
	case "sidebarHidden":
		v, err := decodePrefJSON[bool](raw)
		if err != nil {
			return err
		}
		a.settings.SidebarHidden = v
	case "editorFontFamily":
		v, err := decodePrefJSON[string](raw)
		if err != nil {
			return err
		}
		a.settings.EditorFontFamily = v
	case "editorFontWeight":
		v, err := decodePrefJSON[int](raw)
		if err != nil {
			return err
		}
		a.settings.EditorFontWeight = v
	case "editorLineHeight":
		v, err := decodePrefJSON[float32](raw)
		if err != nil {
			return err
		}
		a.settings.EditorLineHeight = v
	case "editorFontFeatures":
		v, err := decodePrefJSON[string](raw)
		if err != nil {
			return err
		}
		a.settings.EditorFontFeatures = v
	case "columnGuides":
		v, err := decodePrefJSON[[]int](raw)
		if err != nil {
			return err
		}
		a.settings.ColumnGuides = v
	case "previewMermaid":
		v, err := decodePrefJSON[*bool](raw)
		if err != nil {
			return err
		}
		a.settings.PreviewMermaid = v
	case "formatOnSave":
		v, err := decodePrefJSON[*bool](raw)
		if err != nil {
			return err
		}
		a.settings.FormatOnSave = v
	case "organizeImportsOnSave":
		v, err := decodePrefJSON[*bool](raw)
		if err != nil {
			return err
		}
		a.settings.OrganizeImportsOnSave = v
	case "fixAllOnSave":
		v, err := decodePrefJSON[*bool](raw)
		if err != nil {
			return err
		}
		a.settings.FixAllOnSave = v
	case "confirmBeforeQuit":
		v, err := decodePrefJSON[bool](raw)
		if err != nil {
			return err
		}
		a.settings.ConfirmBeforeQuit = v
	case "restoreLastProject":
		v, err := decodePrefJSON[*bool](raw)
		if err != nil {
			return err
		}
		a.settings.RestoreLastProject = v
	case "scmAllBranches":
		v, err := decodePrefJSON[bool](raw)
		if err != nil {
			return err
		}
		a.settings.ScmAllBranches = v
	default:
		return fmt.Errorf("unknown setting key %q", key)
	}
	a.normalizeUserPref(key)
	a.refreshLSPUserSnapshot()
	a.saveSettingsSoon()
	a.applySettingsKey(key)
	return nil
}

// applySettingsKey runs a Prefs key's immediate side effects.
// Keys with no live consumer (previewMermaid, confirmBeforeQuit,
// restoreLastProject, scmAllBranches) intentionally do nothing.
func (a *App) applySettingsKey(key string) {
	switch key {
	case "themeMode":
		if a.themeMode != nil {
			a.themeMode.Set(a.settings.ThemeMode)
		}
		a.applyThemeNow()
	case "editorSoftWrap", "editorTabSize", "editorFontSize",
		"editorFontFamily", "editorFontWeight", "editorLineHeight",
		"editorFontFeatures", "columnGuides":
		a.applyEditorPrefs()
	case "uiFontSize":
		a.applyThemeNow()
	case "appIcon":
		a.applyAppIcon()
	case "sidebarHidden":
		if a.sidebarVisible != nil {
			a.sidebarVisible.Set(!a.settings.SidebarHidden)
		}
	}
}

// isPrefDefault reports whether a Prefs key's current user encoding
// equals defaultSettings()' (absent == "null" on both sides; a
// *bool false encodes "false", distinct from the nil default).
func (a *App) isPrefDefault(key string) bool {
	if _, ok := fieldOf(key); !ok {
		return false
	}
	def := json.RawMessage("null")
	if v, ok := settingsJSONMap(defaultSettings())[key]; ok {
		def = v
	}
	return string(a.prefJSONValue(key)) == string(def)
}

// folderHas reports whether the current folder explicitly sets a
// folder-scoped key. Restricted projects (T-0065) report no folder
// overrides: the folder layer is not in force, so the settings
// panel shows user values and no folder badge.
func (a *App) folderHas(key string) bool {
	f := a.folderEffective()
	switch key {
	case "themeMode":
		return f.hasTheme
	case "editorSoftWrap":
		return f.hasSoftWrap
	case "editorTabSize":
		return f.hasTabSize
	case "columnGuides":
		return f.hasColumnGuides
	case "formatOnSave":
		return f.hasFormatOnSave
	case "organizeImportsOnSave":
		return f.hasOrganizeImportsOnSave
	case "fixAllOnSave":
		return f.hasFixAllOnSave
	}
	return false
}

func isNotExistErr(err error) bool {
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "no such file") || strings.Contains(msg, "does not exist")
}

// readFolderSettingsMap reads .vsgo/settings.json as raw key/value
// pairs, preserving unknown keys. A missing file starts empty;
// other read errors and malformed JSON propagate (never clobbered).
func readFolderSettingsMap(t transport.Transport) (map[string]json.RawMessage, error) {
	data, err := t.Read(folderSettingsRel)
	if err != nil {
		if isNotExistErr(err) {
			return map[string]json.RawMessage{}, nil
		}
		return nil, err
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return map[string]json.RawMessage{}, nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	if m == nil {
		m = map[string]json.RawMessage{}
	}
	return m, nil
}

// mutateFolderPref sets (raw != nil) or deletes (clear) one key in
// the current project's folder settings file, then refreshes
// a.folder and applies side effects. Transport.Write creates its
// temp file in the target directory (local: os.CreateTemp, SSH:
// sftp Create) and fails when it is missing, so .vsgo is created
// first via the interface's MkdirAll.
func (a *App) mutateFolderPref(key string, raw json.RawMessage, clear bool) error {
	if a.proj == nil || a.proj.T == nil {
		return fmt.Errorf("no project open")
	}
	if !a.activeTrusted() {
		return fmt.Errorf("project not trusted — trust it to edit folder settings")
	}
	if !clear && !json.Valid(raw) {
		return fmt.Errorf("invalid JSON for %q", key)
	}
	t := a.proj.T
	m, err := readFolderSettingsMap(t)
	if err != nil {
		return err
	}
	if clear {
		delete(m, key)
	} else {
		m[key] = append(json.RawMessage(nil), raw...)
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := t.MkdirAll(path.Dir(folderSettingsRel)); err != nil {
		return err
	}
	if err := t.Write(folderSettingsRel, data); err != nil {
		return err
	}
	a.folder = loadFolderPrefs(t)
	a.refreshLSPBundleSnapshot(a.activeBundle)
	a.invalidateLSPFolderCache(a.activeBundle)
	a.applySettingsKey(key)
	return nil
}

// setFolderPref writes one key of the current project's
// .vsgo/settings.json through its Transport.
func (a *App) setFolderPref(key string, raw json.RawMessage) error {
	return a.mutateFolderPref(key, raw, false)
}

// clearFolderPref deletes one key from the folder settings file,
// inheriting the user value again.
func (a *App) clearFolderPref(key string) error {
	return a.mutateFolderPref(key, nil, true)
}
