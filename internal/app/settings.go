package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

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

// settingsSchemaVersion is the current on-disk schema (T-0018):
// 1 = a historical file with no schemaVersion field, 2 = this build.
// Loading treats a missing/zero value as v1 and normalizes it in
// memory; saving always writes the current version.
const settingsSchemaVersion = 2

// folderSettingsRel is a project folder's settings file, read through
// the project's Transport (a remote project's file lives on the remote
// machine). Only the window-independent subset documented on
// folderPrefs is honored.
const folderSettingsRel = ".vsgo/settings.json"

// Settings is the persisted app state, VS Code style. The fields are
// grouped by intent (a step toward the T-0018 Prefs/State split):
//
//	Prefs (user preferences): ThemeMode, EditorSoftWrap, EditorTabSize,
//	  EditorFontSize, UiFontSize, SidebarHidden. These could move to prefs.json untouched.
//	State (window/session bookkeeping): SidebarWidth, Zoom, Recent,
//	  Last, Sessions, ServerOverrides. These describe the window and
//	  the projects it has seen.
//	Version: SchemaVersion, written on every save.
//
// The full Prefs/State split into separate files is deferred (it would
// touch every direct a.settings read in app.go); this grouping is the
// no-risk first step.
type Settings struct {
	SchemaVersion int `json:"schemaVersion"` // 0 in old files = v1; always CURRENT on save

	// Prefs: user preferences.
	ThemeMode      string `json:"themeMode,omitempty"`      // "system" (default) | "dark" | "light"
	EditorSoftWrap *bool  `json:"editorSoftWrap,omitempty"` // nil = framework default (off)
	EditorTabSize  int    `json:"editorTabSize,omitempty"`  // 0 = framework default
	EditorFontSize int    `json:"editorFontSize,omitempty"` // 0 = framework default (13)
	UiFontSize     int    `json:"uiFontSize,omitempty"`     // window UI font size, 0 = framework default (13); window-level like Zoom, no folder override
	SidebarHidden  bool   `json:"sidebarHidden,omitempty"`  // activity-bar sidebar folded away

	// State: window/session bookkeeping.
	SidebarWidth    float32            `json:"sidebarWidth,omitempty"`
	Zoom            float32            `json:"zoom,omitempty"` // window zoom, 0 = 100%
	Recent          []RecentProject    `json:"recent,omitempty"`
	Last            *RecentProject     `json:"last,omitempty"`
	Sessions        map[string]Session `json:"sessions,omitempty"`
	ServerOverrides map[string]string  `json:"serverOverrides,omitempty"`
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
	return Settings{SidebarWidth: 264}
}

func loadSettings(path string) Settings {
	s := defaultSettings()
	if path == "" {
		return s
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return s
	}
	var loaded Settings
	if err := json.Unmarshal(data, &loaded); err == nil {
		loaded.SidebarWidth = func() float32 {
			if loaded.SidebarWidth <= 0 {
				return 264
			}
			return loaded.SidebarWidth
		}()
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
		switch loaded.ThemeMode {
		case "", "dark", "light", "system":
		default:
			loaded.ThemeMode = "system"
		}
		// T-0018 versioning: a missing field is a v1 file, and a
		// version newer than this build is loaded tolerantly — known
		// fields keep the normalization above, unknown fields are
		// dropped. Either way the in-memory value is CURRENT, and
		// saveSettingsFile writes it back: once this build saves a
		// newer file it has downgraded that file. That forward
		// incompatibility is accepted for now (there is no newer
		// writer in the wild); the alternative — refusing to load —
		// would strand users on a settings file they cannot edit.
		loaded.SchemaVersion = settingsSchemaVersion
		return loaded
	}
	return s
}

// saveSettingsFile writes s atomically (temp file + rename in the same
// directory), creating the config directory when needed. The schema
// version is stamped here, so every save carries it regardless of the
// caller's in-memory value.
func saveSettingsFile(path string, s Settings) error {
	if path == "" {
		return nil
	}
	s.SchemaVersion = settingsSchemaVersion
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "settings-*.tmp")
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

// saveSettings persists the app's current settings snapshot. Errors are
// deliberately quiet: a settings write failure must never interrupt
// editing (callers may run on drag/toggle paths).
func (a *App) saveSettings() {
	if err := saveSettingsFile(a.settingsFile, a.settings); err == nil {
		a.settingsMod = settingsFileModTime(a.settingsFile)
		a.noteSettingsWritten() // watcher ignores this echo (settings_watch.go)
	}
}

// saveSettingsSoon debounces settings writes (sidebar drags fire many
// width changes in a row).
func (a *App) saveSettingsSoon() {
	if a.saveTimer != nil {
		a.saveTimer.Stop()
	}
	a.saveTimer = time.AfterFunc(400*time.Millisecond, func() { a.saveSettings() })
}

// settingsFileModTime is the settings file's mtime, zero when it does
// not exist. The settings panel uses it to notice an external edit and
// reload (the MVP stand-in for fsnotify, T-0018 deferred).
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
	hasTheme    bool
	ThemeMode   string
	hasSoftWrap bool
	SoftWrap    bool
	hasTabSize  bool
	TabSize     int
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
// which subset fields were actually present. Invalid values drop the
// field rather than overriding with garbage.
func parseFolderPrefs(data []byte) (folderPrefs, error) {
	var present map[string]json.RawMessage
	if err := json.Unmarshal(data, &present); err != nil {
		return folderPrefs{}, err
	}
	var s Settings
	if err := json.Unmarshal(data, &s); err != nil {
		return folderPrefs{}, err
	}
	var fp folderPrefs
	if _, ok := present["themeMode"]; ok {
		switch s.ThemeMode {
		case "system", "dark", "light":
			fp.hasTheme = true
			fp.ThemeMode = s.ThemeMode
		}
	}
	if _, ok := present["editorSoftWrap"]; ok && s.EditorSoftWrap != nil {
		fp.hasSoftWrap = true
		fp.SoftWrap = *s.EditorSoftWrap
	}
	if _, ok := present["editorTabSize"]; ok && s.EditorTabSize >= 0 && s.EditorTabSize <= 32 {
		fp.hasTabSize = true
		fp.TabSize = s.EditorTabSize
	}
	return fp, nil
}

// effectiveThemeMode is the theme in force: the folder's override when
// it set one, else the user's choice.
func (a *App) effectiveThemeMode() string {
	if a.folder.hasTheme {
		return a.folder.ThemeMode
	}
	return a.themeMode.Peek()
}

// effectiveThemeModeBound is effectiveThemeMode for bindings: it reads
// the signal with Get so a Dynamic re-runs when the user changes mode.
func (a *App) effectiveThemeModeBound() string {
	if a.folder.hasTheme {
		return a.folder.ThemeMode
	}
	return a.themeMode.Get()
}

// effectiveSoftWrapPtr is the persisted wrap preference in force, or
// nil when neither the folder nor the user set one (framework default).
func (a *App) effectiveSoftWrapPtr() *bool {
	if a.folder.hasSoftWrap {
		v := a.folder.SoftWrap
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
	if a.folder.hasTabSize {
		return a.folder.TabSize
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
		d.State.Refresh()
	}
}
