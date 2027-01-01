// Package settings is the pure, UI-free settings model: normalization,
// atomic partition load/save, 3-way merge, and folder preferences.
package settings

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

// SchemaVersion: 4 current (missing=1, 2=single file, 3=split into
// settings.json + state.json, 4=adds Session.Layout + Settings.Windows).
// Load normalizes/migrates; save stamps current.
const SchemaVersion = 4

// FolderSettingsRel is read via the project Transport; only FolderPrefs subset honored.
const FolderSettingsRel = ".vsgo/settings.json"

const (
	defaultSidebarWidth      = 264
	defaultBottomPanelHeight = 180
	defaultAppIconID         = "a3"
)

// MaxProjectShortcuts bounds the title-bar shortcut row.
const MaxProjectShortcuts = 12

// MaxSearchHistory bounds the search query history (most recent first).
const MaxSearchHistory = 20

// MaxCommandRecents bounds the command palette's recent commands (most recent first).
const MaxCommandRecents = 10

// StickyScrollDepthDefault is the pinned scope levels shown when unset.
const StickyScrollDepthDefault = 2

// ClampStickyScrollDepth clamps a pinned-scope depth to 1-3.
func ClampStickyScrollDepth(v int) int {
	if v < 1 {
		return 1
	}
	if v > 3 {
		return 3
	}
	return v
}

// NormalizeStickyScrollDepth clamps a set depth; nil (default 2) stays nil.
func NormalizeStickyScrollDepth(v *int) *int {
	if v == nil {
		return nil
	}
	n := ClampStickyScrollDepth(*v)
	return &n
}

var validAppIconIDs = map[string]bool{
	"a1": true, "a2": true, "a3": true, "a4": true, "a5": true,
	"b1": true, "b2": true, "b3": true, "b4": true, "b5": true,
	"steel-blue-code": true,
}

func normalizeAppIcon(id string) string {
	if validAppIconIDs[id] {
		return id
	}
	return defaultAppIconID
}

func clampSidebarWidth(v float32) float32 {
	if !(v > 0) {
		return defaultSidebarWidth
	}
	if v < 160 {
		return 160
	}
	if v > 600 {
		return 600
	}
	return v
}

func clampBottomPanelHeight(v float32) float32 {
	if !(v > 0) {
		return defaultBottomPanelHeight
	}
	if v < 100 {
		return 100
	}
	if v > 600 {
		return 600
	}
	return v
}

// Settings: Prefs -> settings.json, State -> state.json (v3+); schemaVersion
// stamped per save (v4 adds Session.Layout + Settings.Windows). Pre-v3 single
// files still load (first save splits).
type Settings struct {
	SchemaVersion int `json:"schemaVersion"` // 0 in old files = v1; always CURRENT on save

	ThemeMode               string   `json:"themeMode,omitempty"`               // "system" (default) | "dark" | "light"
	EditorSoftWrap          *bool    `json:"editorSoftWrap,omitempty"`          // nil = framework default (off)
	EditorTabSize           int      `json:"editorTabSize,omitempty"`           // 0 = framework default
	EditorFontSize          int      `json:"editorFontSize,omitempty"`          // 0 = framework default (13)
	EditorFontFamily        string   `json:"editorFontFamily,omitempty"`        // stored verbatim; "" = framework default (monospace generic added at apply time)
	EditorFontWeight        int      `json:"editorFontWeight,omitempty"`        // 0 = unset (400)
	EditorLineHeight        float32  `json:"editorLineHeight,omitempty"`        // 0 = unset sentinel, framework default 1.5 applies
	EditorFontFeatures      string   `json:"editorFontFeatures,omitempty"`      // comma-separated OpenType features, e.g. calt=0, liga=0
	ColumnGuides            []int    `json:"columnGuides,omitempty"`            // column ruler positions; empty hides
	PreviewMermaid          *bool    `json:"previewMermaid,omitempty"`          // nil = render enabled (framework behaviour)
	EditorStickyScroll      *bool    `json:"editorStickyScroll,omitempty"`      // nil = sticky scroll on
	EditorStickyScrollDepth *int     `json:"editorStickyScrollDepth,omitempty"` // nil = 2 levels; clamped 1-3 when set
	EditorMinimap           *bool    `json:"editorMinimap,omitempty"`           // nil = off; window-level, no folder override
	FormatOnSave            *bool    `json:"formatOnSave,omitempty"`            // nil = off; save-chain format step
	OrganizeImportsOnSave   *bool    `json:"organizeImportsOnSave,omitempty"`   // nil = off; save-chain organize-imports step
	FixAllOnSave            *bool    `json:"fixAllOnSave,omitempty"`            // nil = off; save-chain fix-all step
	ConfirmBeforeQuit       bool     `json:"confirmBeforeQuit,omitempty"`
	AutoSave                string   `json:"autoSave,omitempty"`           // ""/"off" (default) | "afterDelay" | "onFocusChange"
	RestoreLastProject      *bool    `json:"restoreLastProject,omitempty"` // nil = restore last project on startup
	ExplorerAutoReveal      *bool    `json:"explorerAutoReveal,omitempty"` // nil = auto-reveal active file in Explorer
	ScmAllBranches          bool     `json:"scmAllBranches,omitempty"`
	UiFontSize              int      `json:"uiFontSize,omitempty"`          // window UI font size, 0 = framework default (13); window-level like Zoom, no folder override
	UiFontFamily            *string  `json:"uiFontFamily,omitempty"`        // nil/empty = system default; window-level, no folder override
	AppIcon                 string   `json:"appIcon,omitempty"`             // candidate ID; ""/unknown = default a3; user-level only, no folder override
	Locale                  string   `json:"locale,omitempty"`              // "" follow system | "en" | "zh-Hans"; user-level only, no folder override
	UiDensity               string   `json:"uiDensity,omitempty"`           // ""/"comfortable" (default) | "compact"; user-level only, no folder override
	SidebarHidden           bool     `json:"sidebarHidden,omitempty"`       // activity-bar sidebar folded away
	UpdatesAutoCheck        bool     `json:"updatesAutoCheck,omitempty"`    // background update checks; off = no network until manual check
	UpdatesAutoDownload     bool     `json:"updatesAutoDownload,omitempty"` // install found updates without asking; needs UpdatesAutoCheck
	SearchHistory           []string `json:"searchHistory,omitempty"`       // last 20 queries, most recent first
	SearchOpenMode          string   `json:"searchOpenMode,omitempty"`      // ""/"side" (default) | "float"; search-result click target, user-level only
	MarkdownPreviewMode     string   `json:"markdownPreviewMode,omitempty"` // ""/"tab" (default) | "pane" | "side"; eye-button preview placement, user-level only

	SidebarWidth      float32         `json:"sidebarWidth,omitempty"`
	BottomPanelHeight float32         `json:"bottomPanelHeight,omitempty"` // bottom panel area height, 0 = default (180)
	Zoom              float32         `json:"zoom,omitempty"`              // window zoom, 0 = 100%
	Recent            []RecentProject `json:"recent,omitempty"`
	Last              *RecentProject  `json:"last,omitempty"`
	// CommandRecents: last 10 executed command IDs, most recent first; state partition (user-level, no folder override, no settings row).
	CommandRecents  []string           `json:"commandRecents,omitempty"`
	Sessions        map[string]Session `json:"sessions,omitempty"`
	ServerOverrides map[string]string  `json:"serverOverrides,omitempty"`
	// OpenProjects/ActiveProject: resident bundles in first-open order; absent = empty.
	OpenProjects  []RecentProject `json:"openProjects,omitempty"`
	ActiveProject string          `json:"activeProject,omitempty"`
	// ProjectShortcuts: the title-bar shortcut chips, in user order. A chip
	// is a project the user pinned; it stays after the project closes.
	ProjectShortcuts []RecentProject `json:"projectShortcuts,omitempty"`
	// TrustedProjects: trusted project keys; absent = never decided.
	TrustedProjects map[string]bool `json:"trustedProjects,omitempty"`
	Windows         []WindowState   `json:"windows,omitempty"`        // v4 multi-window snapshots; "main" mirrors top-level window fields
	LastRunVersion  string          `json:"lastRunVersion,omitempty"` // version last launched on; drives the one-time updated notice
	// Extra preserves unknown top-level keys from settings.json (e.g. LSP sections
	// like "gopls", "python.analysis") across load/save and feeds workspace/configuration.
	Extra map[string]json.RawMessage `json:"-"`
}

// Session is per-folder reopen state (open files, active, expanded, view).
type Session struct {
	OpenFiles []string              `json:"openFiles,omitempty"`
	Transient []string              `json:"transient,omitempty"`
	Active    string                `json:"active,omitempty"`
	Expanded  []string              `json:"expanded,omitempty"`
	Activity  string                `json:"activity,omitempty"`
	Cursors   map[string]FileCursor `json:"cursors,omitempty"`
	Scrolls   map[string]int        `json:"scrolls,omitempty"`
	// Languages: rel -> picked languageID; absent = auto-detect.
	Languages   map[string]string `json:"languages,omitempty"`
	SplitOpen   bool              `json:"splitOpen,omitempty"`
	SplitSecond string            `json:"splitSecond,omitempty"`
	SplitRatio  float64           `json:"splitRatio,omitempty"`
	Layout      *LayoutSnapshot   `json:"layout,omitempty"`
	// Recent: most-recently-opened project-relative files, newest first.
	Recent []string `json:"recent,omitempty"`
}

// FileCursor: 0-based line, byte column.
type FileCursor struct {
	Line int `json:"line"`
	Col  int `json:"col"`
}

// RecentProject: local dir, SSH, or WSL reconnect target (passwords
// are never stored).
type RecentProject struct {
	Kind       string `json:"kind"` // "local" | "ssh" | "wsl"
	Path       string `json:"path,omitempty"`
	Host       string `json:"host,omitempty"`
	User       string `json:"user,omitempty"`
	Port       int    `json:"port,omitempty"`
	Key        string `json:"key,omitempty"`
	Distro     string `json:"distro,omitempty"`
	Root       string `json:"root,omitempty"`
	LastOpened int64  `json:"lastOpened,omitempty"`
}

// IdentityKey deduplicates recent/merge entries.
func (r RecentProject) IdentityKey() string {
	switch r.Kind {
	case "ssh":
		return fmt.Sprintf("ssh|%s|%d|%s|%s", r.Host, r.Port, r.User, r.Root)
	case "wsl":
		return fmt.Sprintf("wsl|%s|%s|%s", r.Distro, r.User, r.Root)
	}
	return "local|" + r.Path
}

func (r RecentProject) Label() string {
	switch r.Kind {
	case "ssh":
		return fmt.Sprintf("%s@%s:%s", r.User, r.Host, r.Root)
	case "wsl":
		if r.User != "" {
			return fmt.Sprintf("%s@%s:%s", r.User, r.Distro, r.Root)
		}
		return fmt.Sprintf("%s:%s", r.Distro, r.Root)
	}
	return r.Path
}

func Default() Settings {
	s := Settings{SidebarWidth: defaultSidebarWidth, BottomPanelHeight: defaultBottomPanelHeight, AppIcon: defaultAppIconID}
	s.Windows = []WindowState{mainWindowStateFrom(s)}
	return s
}

func NormalizeEditorFontWeight(v int) int {
	if v < 100 || v > 900 {
		return 0
	}
	return v
}

func NormalizeEditorLineHeight(v float32) float32 {
	if v < 1 || v > 3 {
		return 0
	}
	return v
}

// NormalizeColumnGuides drops non-positive, sorts, dedupes; nil if none survive.
func NormalizeColumnGuides(guides []int) []int {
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

// NormalizeAutoSave keeps known modes; unknown values collapse to "" (off).
func NormalizeAutoSave(v string) string {
	switch v {
	case "", "off", "afterDelay", "onFocusChange":
		return v
	default:
		return ""
	}
}

// NormalizeSearchOpenMode keeps known targets; unknown values collapse to "" (side).
func NormalizeSearchOpenMode(v string) string {
	switch v {
	case "", "side", "float":
		return v
	default:
		return ""
	}
}

// EffectiveSearchOpenMode resolves the stored target: "" means side.
func (s Settings) EffectiveSearchOpenMode() string {
	if s.SearchOpenMode == "float" {
		return "float"
	}
	return "side"
}

// NormalizeMarkdownPreviewMode keeps known modes; unknown values collapse to "" (tab).
func NormalizeMarkdownPreviewMode(v string) string {
	switch v {
	case "", "pane", "tab", "side":
		return v
	default:
		return ""
	}
}

// EffectiveMarkdownPreviewMode resolves the stored mode: "" means tab.
func (s Settings) EffectiveMarkdownPreviewMode() string {
	switch s.MarkdownPreviewMode {
	case "pane", "side":
		return s.MarkdownPreviewMode
	}
	return "tab"
}

// NormalizeLocale keeps known UI languages; unknown values collapse to "" (follow system).
func NormalizeLocale(v string) string {
	switch v {
	case "", "en", "zh-Hans":
		return v
	default:
		return ""
	}
}

// NormalizeUIDensity keeps known densities; unknown values collapse to "" (comfortable).
func NormalizeUIDensity(v string) string {
	switch v {
	case "", "comfortable", "compact":
		return v
	default:
		return ""
	}
}

// NormalizeUIFontFamily trims the stored UI font family; nil/empty (system default) stays nil.
func NormalizeUIFontFamily(v *string) *string {
	if v == nil {
		return nil
	}
	s := strings.TrimSpace(*v)
	if s == "" {
		return nil
	}
	return &s
}

// NormalizeUIFontFamilyAllowed drops a family not in allowed (unknown/removed fonts fall back to system default).
func NormalizeUIFontFamilyAllowed(v *string, allowed []string) *string {
	s := NormalizeUIFontFamily(v)
	if s == nil || slices.Contains(allowed, *s) {
		return s
	}
	return nil
}

// NormalizeSearchHistory trims, drops empties, dedupes case-sensitively
// (keeping the first occurrence), and caps at MaxSearchHistory.
func NormalizeSearchHistory(hist []string) []string {
	var out []string
	seen := make(map[string]bool, len(hist))
	for _, q := range hist {
		q = strings.TrimSpace(q)
		if q == "" || seen[q] {
			continue
		}
		seen[q] = true
		out = append(out, q)
		if len(out) >= MaxSearchHistory {
			break
		}
	}
	return out
}

// PushSearchHistory folds q to the front (most recent first), deduped and capped.
func PushSearchHistory(hist []string, q string) []string {
	q = strings.TrimSpace(q)
	if q == "" {
		return NormalizeSearchHistory(hist)
	}
	return NormalizeSearchHistory(append([]string{q}, hist...))
}

// NormalizeCommandRecents trims, drops empties, dedupes (keeping the first occurrence), and caps at MaxCommandRecents.
func NormalizeCommandRecents(ids []string) []string {
	var out []string
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
		if len(out) >= MaxCommandRecents {
			break
		}
	}
	return out
}

// PushCommandRecents folds id to the front (most recent first), deduped and capped.
func PushCommandRecents(ids []string, id string) []string {
	id = strings.TrimSpace(id)
	if id == "" {
		return NormalizeCommandRecents(ids)
	}
	return NormalizeCommandRecents(append([]string{id}, ids...))
}

// StatePathFor returns the sibling state.json paired with a settings path.
func StatePathFor(path string) string {
	return filepath.Join(filepath.Dir(path), "state.json")
}

// ReadJSONObject returns raw key/values or nil on missing/corrupt (per-partition fallback).
func ReadJSONObject(path string) map[string]json.RawMessage {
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

// Load merges Prefs keys from path and State keys from state.json
// (fallback: embedded in path, pre-v3); corrupt partition = defaults.
func Load(path string, prefsKeys, stateKeys []string) Settings {
	if path == "" {
		return Default()
	}
	prefsObj := ReadJSONObject(path)
	stateObj := ReadJSONObject(StatePathFor(path))
	if prefsObj == nil && stateObj == nil {
		return Default()
	}
	return FromPartitionMaps(prefsObj, stateObj, prefsKeys, stateKeys)
}

// FromPartitionMaps decodes and normalizes Settings from already-read
// prefs/state maps, without touching disk.
func FromPartitionMaps(prefsObj, stateObj map[string]json.RawMessage, prefsKeys, stateKeys []string) Settings {
	s := Default()
	if prefsObj == nil && stateObj == nil {
		return s
	}
	prefs := make(map[string]bool, len(prefsKeys))
	for _, k := range prefsKeys {
		prefs[k] = true
	}
	stateSet := make(map[string]bool, len(stateKeys))
	for _, k := range stateKeys {
		stateSet[k] = true
	}
	merged := make(map[string]json.RawMessage)
	var extra map[string]json.RawMessage
	for k, v := range prefsObj {
		if prefs[k] || k == "schemaVersion" {
			merged[k] = v
		} else if !stateSet[k] {
			if extra == nil {
				extra = make(map[string]json.RawMessage)
			}
			cp := make(json.RawMessage, len(v))
			copy(cp, v)
			extra[k] = cp
		}
	}
	for _, k := range stateKeys {
		if stateObj != nil {
			if v, ok := stateObj[k]; ok {
				merged[k] = v
				continue
			}
		}
		if prefsObj != nil {
			if v, ok := prefsObj[k]; ok {
				merged[k] = v
			}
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
	loaded.EditorFontWeight = NormalizeEditorFontWeight(loaded.EditorFontWeight)
	loaded.EditorLineHeight = NormalizeEditorLineHeight(loaded.EditorLineHeight)
	loaded.EditorStickyScrollDepth = NormalizeStickyScrollDepth(loaded.EditorStickyScrollDepth)
	loaded.ColumnGuides = NormalizeColumnGuides(loaded.ColumnGuides)
	loaded.AppIcon = normalizeAppIcon(loaded.AppIcon)
	loaded.Locale = NormalizeLocale(loaded.Locale)
	loaded.UiDensity = NormalizeUIDensity(loaded.UiDensity)
	loaded.UiFontFamily = NormalizeUIFontFamily(loaded.UiFontFamily)
	loaded.SearchHistory = NormalizeSearchHistory(loaded.SearchHistory)
	loaded.CommandRecents = NormalizeCommandRecents(loaded.CommandRecents)
	loaded.AutoSave = NormalizeAutoSave(loaded.AutoSave)
	loaded.SearchOpenMode = NormalizeSearchOpenMode(loaded.SearchOpenMode)
	loaded.MarkdownPreviewMode = NormalizeMarkdownPreviewMode(loaded.MarkdownPreviewMode)
	switch loaded.ThemeMode {
	case "", "dark", "light", "system":
	default:
		loaded.ThemeMode = "system"
	}
	for key, ses := range loaded.Sessions {
		loaded.Sessions[key] = normalizeSessionLayout(ses)
	}
	loaded.Windows = NormalizeWindows(loaded.Windows)
	if len(loaded.Windows) == 0 {
		loaded.Windows = []WindowState{mainWindowStateFrom(loaded)}
	}
	loaded.SchemaVersion = SchemaVersion
	loaded.Extra = extra
	return loaded
}

// SaveFile writes split partitions atomically, schemaVersion stamped here.
func SaveFile(path string, s Settings, prefsKeys, stateKeys []string) error {
	if path == "" {
		return nil
	}
	prefsObj, stateObj := PartitionMaps(s, prefsKeys, stateKeys)
	return WritePartitions(path, prefsObj, stateObj)
}

// WriteFileAtomic: same-dir temp + rename (crash never leaves torn file).
func WriteFileAtomic(path string, data []byte, pattern string) error {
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
	return renameWithRetry(tmpName, path)
}

// renameWithRetry rides out short Windows sharing violations: a
// reader or another atomic writer may hold the destination briefly.
func renameWithRetry(oldName, newName string) error {
	var err error
	for attempt := range 8 {
		if err = os.Rename(oldName, newName); err == nil {
			return nil
		}
		if !renameTransient(err) {
			return err
		}
		time.Sleep(time.Duration(5+attempt*5) * time.Millisecond)
	}
	return err
}

func renameTransient(err error) bool {
	if os.IsPermission(err) {
		return true
	}
	return runtime.GOOS == "windows" && strings.Contains(err.Error(), "being used by another process")
}

// RecordRecent folds r into Recent (most-recent-first, cap 8) and Last.
func (s *Settings) RecordRecent(r RecentProject) {
	r.LastOpened = time.Now().Unix()
	k := r.IdentityKey()
	out := []RecentProject{r}
	for _, e := range s.Recent {
		if e.IdentityKey() != k {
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

func FileModTime(path string) time.Time {
	if path == "" {
		return time.Time{}
	}
	info, err := os.Stat(path)
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}

// FolderPrefs: whitelisted folder overrides only (never window-level
// fields); Has* records explicit presence vs unset.
type FolderPrefs struct {
	HasTheme                 bool
	ThemeMode                string
	HasSoftWrap              bool
	SoftWrap                 bool
	HasTabSize               bool
	TabSize                  int
	HasColumnGuides          bool
	ColumnGuides             []int
	HasStickyScroll          bool
	StickyScroll             bool
	HasStickyScrollDepth     bool
	StickyScrollDepth        int
	HasFormatOnSave          bool
	FormatOnSave             bool
	HasOrganizeImportsOnSave bool
	OrganizeImportsOnSave    bool
	HasFixAllOnSave          bool
	FixAllOnSave             bool
	HasServerOverrides       bool
	ServerOverrides          map[string]string
}

// folderKeysSet whitelists Prefs keys a folder file may override.
var folderKeysSet = map[string]bool{
	"themeMode": true, "editorSoftWrap": true, "editorTabSize": true,
	"columnGuides": true, "formatOnSave": true,
	"organizeImportsOnSave": true, "fixAllOnSave": true, "editorStickyScroll": true, "editorStickyScrollDepth": true,
}

// ParseFolderPrefs honors whitelisted keys only; a bad columnGuides
// drops only that field instead of failing the whole parse.
func ParseFolderPrefs(data []byte) (FolderPrefs, error) {
	var present map[string]json.RawMessage
	if err := json.Unmarshal(data, &present); err != nil {
		return FolderPrefs{}, err
	}
	guidesRaw, hasGuidesKey := present["columnGuides"]
	overridesRaw, hasOverridesKey := present["serverOverrides"]
	allowed := make(map[string]json.RawMessage, len(present))
	for k, v := range present {
		if k == "columnGuides" || k == "serverOverrides" {
			continue
		}
		if folderKeysSet[k] {
			allowed[k] = v
		}
	}
	filtered, err := json.Marshal(allowed)
	if err != nil {
		return FolderPrefs{}, err
	}
	var s Settings
	if err := json.Unmarshal(filtered, &s); err != nil {
		return FolderPrefs{}, err
	}
	var fp FolderPrefs
	if _, ok := present["themeMode"]; ok && folderKeysSet["themeMode"] {
		switch s.ThemeMode {
		case "system", "dark", "light":
			fp.HasTheme = true
			fp.ThemeMode = s.ThemeMode
		}
	}
	if _, ok := present["editorSoftWrap"]; ok && folderKeysSet["editorSoftWrap"] && s.EditorSoftWrap != nil {
		fp.HasSoftWrap = true
		fp.SoftWrap = *s.EditorSoftWrap
	}
	if _, ok := present["formatOnSave"]; ok && folderKeysSet["formatOnSave"] && s.FormatOnSave != nil {
		fp.HasFormatOnSave = true
		fp.FormatOnSave = *s.FormatOnSave
	}
	if _, ok := present["organizeImportsOnSave"]; ok && folderKeysSet["organizeImportsOnSave"] && s.OrganizeImportsOnSave != nil {
		fp.HasOrganizeImportsOnSave = true
		fp.OrganizeImportsOnSave = *s.OrganizeImportsOnSave
	}
	if _, ok := present["fixAllOnSave"]; ok && folderKeysSet["fixAllOnSave"] && s.FixAllOnSave != nil {
		fp.HasFixAllOnSave = true
		fp.FixAllOnSave = *s.FixAllOnSave
	}
	if _, ok := present["editorStickyScroll"]; ok && folderKeysSet["editorStickyScroll"] && s.EditorStickyScroll != nil {
		fp.HasStickyScroll = true
		fp.StickyScroll = *s.EditorStickyScroll
	}
	if _, ok := present["editorStickyScrollDepth"]; ok && folderKeysSet["editorStickyScrollDepth"] && s.EditorStickyScrollDepth != nil {
		fp.HasStickyScrollDepth = true
		fp.StickyScrollDepth = ClampStickyScrollDepth(*s.EditorStickyScrollDepth)
	}
	if _, ok := present["editorTabSize"]; ok && folderKeysSet["editorTabSize"] && s.EditorTabSize >= 0 && s.EditorTabSize <= 32 {
		fp.HasTabSize = true
		fp.TabSize = s.EditorTabSize
	}
	if hasGuidesKey && folderKeysSet["columnGuides"] {
		var guides []int
		if err := json.Unmarshal(guidesRaw, &guides); err == nil {
			fp.HasColumnGuides = true
			fp.ColumnGuides = NormalizeColumnGuides(guides)
		}
	}
	if hasOverridesKey {
		var raw map[string]string
		if err := json.Unmarshal(overridesRaw, &raw); err == nil {
			clean := map[string]string{}
			for k, v := range raw {
				k = strings.TrimSpace(k)
				v = strings.TrimSpace(v)
				if k != "" && v != "" {
					clean[k] = v
				}
			}
			if len(clean) > 0 {
				fp.HasServerOverrides = true
				fp.ServerOverrides = clean
			}
		}
	}
	return fp, nil
}

var genericFontFamilies = map[string]bool{
	"monospace": true, "ui-monospace": true, "system-ui": true,
	"serif": true, "sans-serif": true, "cursive": true, "fantasy": true,
}

// MonoFallback appends ", monospace" unless a generic family is present;
// empty stored value stays empty.
func MonoFallback(stored string) string {
	trimmed := strings.TrimSpace(stored)
	if trimmed == "" {
		return ""
	}
	for tok := range strings.SplitSeq(trimmed, ",") {
		name := strings.TrimSpace(tok)
		name = strings.Trim(name, `"'`)
		name = strings.TrimSpace(name)
		if genericFontFamilies[strings.ToLower(name)] {
			return trimmed
		}
	}
	return trimmed + ", monospace"
}

func JSONMap(s Settings) map[string]json.RawMessage {
	data, err := json.Marshal(s)
	if err != nil {
		return map[string]json.RawMessage{}
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(data, &m); err != nil {
		return map[string]json.RawMessage{}
	}
	for k, v := range s.Extra {
		if _, exists := m[k]; !exists {
			cp := make(json.RawMessage, len(v))
			copy(cp, v)
			m[k] = cp
		}
	}
	return m
}
