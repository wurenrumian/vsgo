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
	isettings "vsgo/internal/settings"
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
const settingsSchemaVersion = isettings.SchemaVersion

// folderSettingsRel is a project folder's settings file, read through
// the project's Transport (a remote project's file lives on the remote
// machine). Only the window-independent subset documented on
// folderPrefs is honored.
const folderSettingsRel = isettings.FolderSettingsRel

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

// Session and FileCursor are aliased to the standalone settings
// package: they have no unexported fields or methods, so aliasing is
// source-compatible. Settings/RecentProject/folderPrefs below stay
// app-local types because unowned app files call unexported helpers
// on them (picker.go: r.key(), session.go: a.settings.recordRecent,
// and has* folderPrefs fields) which cannot be defined on a type
// alias of a foreign type; the app layer converts via JSON at the
// persistence boundary (toPkgSettings/fromPkgSettings).
type Session = isettings.Session

type FileCursor = isettings.FileCursor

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

// IdentityKey is key() under the settings package's exported name.
func (r RecentProject) IdentityKey() string { return r.key() }

// toPkgSettings converts the app-local Settings to the standalone
// package's type. The JSON tags are identical, so a round trip is
// lossless (and settings files are tiny; this runs only at the
// persistence boundary).
func toPkgSettings(s Settings) isettings.Settings {
	data, err := json.Marshal(s)
	if err != nil {
		return isettings.Settings{}
	}
	var out isettings.Settings
	_ = json.Unmarshal(data, &out)
	return out
}

func fromPkgSettings(s isettings.Settings) Settings {
	data, err := json.Marshal(s)
	if err != nil {
		return Settings{}
	}
	var out Settings
	_ = json.Unmarshal(data, &out)
	return out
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

func normalizeEditorFontWeight(v int) int { return isettings.NormalizeEditorFontWeight(v) }

func normalizeEditorLineHeight(v float32) float32 {
	return isettings.NormalizeEditorLineHeight(v)
}

func normalizeColumnGuides(guides []int) []int { return isettings.NormalizeColumnGuides(guides) }

func statePathFor(path string) string { return isettings.StatePathFor(path) }

func readJSONObject(path string) map[string]json.RawMessage { return isettings.ReadJSONObject(path) }

// loadSettings delegates to the standalone package (see
// isettings.Load for the v1/v2/v3 semantics) and converts the
// result to the app-local Settings type.
func loadSettings(path string) Settings {
	return fromPkgSettings(isettings.Load(path, prefsKeys(), stateSettingKeys()))
}

func saveSettingsFile(path string, s Settings) error {
	return isettings.SaveFile(path, toPkgSettings(s), prefsKeys(), stateSettingKeys())
}

func writeFileAtomic(path string, data []byte, pattern string) error {
	return isettings.WriteFileAtomic(path, data, pattern)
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

func settingsFileModTime(path string) time.Time { return isettings.FileModTime(path) }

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

// parseFolderPrefs delegates to isettings.ParseFolderPrefs and
// converts the exported Has* flags to the app-local has* fields.
func parseFolderPrefs(data []byte) (folderPrefs, error) {
	p, err := isettings.ParseFolderPrefs(data)
	if err != nil {
		return folderPrefs{}, err
	}
	return folderPrefs{
		hasTheme: p.HasTheme, ThemeMode: p.ThemeMode,
		hasSoftWrap: p.HasSoftWrap, SoftWrap: p.SoftWrap,
		hasTabSize: p.HasTabSize, TabSize: p.TabSize,
		hasColumnGuides: p.HasColumnGuides, ColumnGuides: p.ColumnGuides,
		hasFormatOnSave: p.HasFormatOnSave, FormatOnSave: p.FormatOnSave,
		hasOrganizeImportsOnSave: p.HasOrganizeImportsOnSave, OrganizeImportsOnSave: p.OrganizeImportsOnSave,
		hasFixAllOnSave: p.HasFixAllOnSave, FixAllOnSave: p.FixAllOnSave,
	}, nil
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

func monoFallback(stored string) string { return isettings.MonoFallback(stored) }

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
	return isettings.JSONMap(toPkgSettings(s))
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
