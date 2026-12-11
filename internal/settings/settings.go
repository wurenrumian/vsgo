// Package settings is the pure, UI-free settings data model:
// persisted state, normalization, atomic partition load/save, and
// folder-preferences parsing. It depends only on the standard
// library so it can be tested and reused without the editor shell.
//
// The app package (internal/app) keeps wrapper types with identical
// JSON tags for compatibility with its many existing call sites
// (including unexported helpers such as RecentProject.key); the app
// layer converts between the two representations at the persistence
// boundary. Serialization is byte-for-byte identical.
package settings

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// SchemaVersion is the current on-disk schema:
// 1 = a historical file with no schemaVersion field,
// 2 = Prefs and State together in the single settings.json,
// 3 = the split: settings.json carries Prefs + schemaVersion,
// state.json (same directory) carries the State group.
// Loading treats a missing/zero value as v1 and normalizes it in
// memory; saving always writes the current version, to both files.
const SchemaVersion = 3

// FolderSettingsRel is a project folder's settings file, read through
// the project's Transport (a remote project's file lives on the remote
// machine). Only the window-independent subset documented on
// FolderPrefs is honored.
const FolderSettingsRel = ".vsgo/settings.json"

// Defaults mirrored from the app shell (resize.go / appicon.go) so
// this package stays free of UI imports. Keep in sync if those change.
const (
	defaultSidebarWidth      = 264
	defaultBottomPanelHeight = 180
	defaultAppIconID         = "a3"
)

var validAppIconIDs = map[string]bool{
	"a1": true, "a2": true, "a3": true, "a4": true, "a5": true,
	"b1": true, "b2": true, "b3": true, "b4": true, "b5": true,
	"steel-blue-code": true,
}

// normalizeAppIcon maps an unknown/empty ID to the default (A3):
// the stored representation of "unset" is the default ID itself.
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

// Settings is the persisted app state, VS Code style. The fields are
// grouped by intent, and since schema v3 the groups live in separate
// files (the in-memory struct and every call site are unchanged, so
// the split touches only load/save):
//
//	Prefs (user preferences): ThemeMode, EditorSoftWrap, EditorTabSize,
//	  EditorFontSize, EditorFontFamily, EditorFontWeight, EditorLineHeight,
//	  EditorFontFeatures, ColumnGuides, PreviewMermaid, UiFontSize,
//	  AppIcon, SidebarHidden, ConfirmBeforeQuit, RestoreLastProject,
//	  ScmAllBranches — written to settings.json with schemaVersion.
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
	AppIcon               string  `json:"appIcon,omitempty"`       // candidate ID; ""/unknown = default a3; user-level only, no folder override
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
	// Scrolls is each open file's first visible line (0-based), keyed
	// by rel path.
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
// byte offset from the start of the line.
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

// IdentityKey is the identity key for deduplication and merge union.
// (Named IdentityKey, not Key, because the Key field — the SSH key
// path — occupies that name.)
func (r RecentProject) IdentityKey() string {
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

// Default returns the out-of-the-box settings.
func Default() Settings {
	return Settings{SidebarWidth: defaultSidebarWidth, BottomPanelHeight: defaultBottomPanelHeight, AppIcon: defaultAppIconID}
}

// NormalizeEditorFontWeight maps an out-of-range weight to the 0
// unset sentinel (negatives included); 0 itself stays 0.
func NormalizeEditorFontWeight(v int) int {
	if v < 100 || v > 900 {
		return 0
	}
	return v
}

// NormalizeEditorLineHeight maps an out-of-range line height to the
// 0 unset sentinel; 0 itself stays 0.
func NormalizeEditorLineHeight(v float32) float32 {
	if v < 1 || v > 3 {
		return 0
	}
	return v
}

// NormalizeColumnGuides drops non-positive entries, sorts and
// dedupes. It always builds a fresh slice (no shared backing with
// the caller's) and returns nil when nothing survives.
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

// StatePathFor derives the State file paired with a settings.json
// path: always the literal sibling "state.json" in the same
// directory, whatever the settings file itself is named.
func StatePathFor(path string) string {
	return filepath.Join(filepath.Dir(path), "state.json")
}

// ReadJSONObject reads a JSON object file as raw key/value pairs,
// preserving each value verbatim for the merge in Load. A missing,
// unreadable or malformed file yields nil (the caller then falls
// back per partition, never failing the whole load).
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

// Load reads the Prefs file at path and the State file beside it
// (StatePathFor), merging them at the raw-key level: Prefs keys
// (prefsKeys) come from path, State keys (stateKeys) come from
// state.json when present and readable, otherwise from path itself —
// the pre-v3 single-file layout, so a v2 file loads intact and the
// first save completes the split. Either file missing or corrupt
// degrades only its own partition to defaults; unknown keys are
// dropped by the final struct decode. Normalization is exactly the
// historical single-file behavior.
func Load(path string, prefsKeys, stateKeys []string) Settings {
	s := Default()
	if path == "" {
		return s
	}
	prefsObj := ReadJSONObject(path)
	stateObj := ReadJSONObject(StatePathFor(path))
	if prefsObj == nil && stateObj == nil {
		return s
	}
	prefs := make(map[string]bool, len(prefsKeys))
	for _, k := range prefsKeys {
		prefs[k] = true
	}
	merged := make(map[string]json.RawMessage)
	for k, v := range prefsObj {
		if prefs[k] || k == "schemaVersion" {
			merged[k] = v
		}
	}
	for _, k := range stateKeys {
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
	loaded.EditorFontWeight = NormalizeEditorFontWeight(loaded.EditorFontWeight)
	loaded.EditorLineHeight = NormalizeEditorLineHeight(loaded.EditorLineHeight)
	loaded.ColumnGuides = NormalizeColumnGuides(loaded.ColumnGuides)
	loaded.AppIcon = normalizeAppIcon(loaded.AppIcon)
	switch loaded.ThemeMode {
	case "", "dark", "light", "system":
	default:
		loaded.ThemeMode = "system"
	}
	// Versioning: a missing field is a v1 file, v2 is the old single
	// file, and a version newer than this build is loaded tolerantly
	// — known fields keep the normalization above, unknown fields
	// are dropped. Either way the in-memory value is CURRENT, and
	// SaveFile writes it back split across both files.
	loaded.SchemaVersion = SchemaVersion
	return loaded
}

// SaveFile writes s split across the Prefs file at path (Prefs keys +
// schemaVersion) and the State file beside it (stateKeys), each
// atomically, creating the config directory when needed. The schema
// version is stamped here, so every save carries it regardless of the
// caller's in-memory value.
func SaveFile(path string, s Settings, prefsKeys, stateKeys []string) error {
	if path == "" {
		return nil
	}
	prefsObj, stateObj := PartitionMaps(s, prefsKeys, stateKeys)
	return WritePartitions(path, prefsObj, stateObj)
}

// WriteFileAtomic writes data to path via a temp file + rename in the
// same directory, so a crash mid-write never leaves a torn file.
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
	return os.Rename(tmpName, path)
}

// RecordRecent folds r into Recent (most-recent-first, capped at 8)
// and Last. Caller saves.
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

// FileModTime is the settings (Prefs) file's mtime, zero when it does
// not exist.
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

// FolderPrefs is the subset of a project folder's
// .vsgo/settings.json that may override user preferences.
// Window-level fields (zoom, sidebar, recents, sessions)
// deliberately never come from a folder. The Has* flags record
// explicit presence, so "the folder did not set TabSize" is distinct
// from "the folder set TabSize to the default".
type FolderPrefs struct {
	HasTheme                 bool
	ThemeMode                string
	HasSoftWrap              bool
	SoftWrap                 bool
	HasTabSize               bool
	TabSize                  int
	HasColumnGuides          bool
	ColumnGuides             []int
	HasFormatOnSave          bool
	FormatOnSave             bool
	HasOrganizeImportsOnSave bool
	OrganizeImportsOnSave    bool
	HasFixAllOnSave          bool
	FixAllOnSave             bool
}

// folderKeysSet is the whitelist of Prefs keys a folder settings file
// may override (mirrors the app schema's Folder rows).
var folderKeysSet = map[string]bool{
	"themeMode": true, "editorSoftWrap": true, "editorTabSize": true,
	"columnGuides": true, "formatOnSave": true,
	"organizeImportsOnSave": true, "fixAllOnSave": true,
}

// ParseFolderPrefs decodes a folder settings file into FolderPrefs.
// It unmarshals the same Settings struct the user file uses (so field
// names stay identical), and reads the raw keys separately to record
// which subset fields were actually present. Only folder-whitelisted
// keys are honored; invalid values drop the field rather than
// overriding with garbage. columnGuides is decoded separately (and
// stripped from the struct decode) so a bad guides value drops only
// that field instead of poisoning the whole parse.
func ParseFolderPrefs(data []byte) (FolderPrefs, error) {
	var present map[string]json.RawMessage
	if err := json.Unmarshal(data, &present); err != nil {
		return FolderPrefs{}, err
	}
	guidesRaw, hasGuidesKey := present["columnGuides"]
	delete(present, "columnGuides")
	filtered, err := json.Marshal(present)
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
	return fp, nil
}

// genericFontFamilies are the CSS generic families that already
// guarantee a monospace (or system) fallback tail.
var genericFontFamilies = map[string]bool{
	"monospace": true, "ui-monospace": true, "system-ui": true,
	"serif": true, "sans-serif": true, "cursive": true, "fantasy": true,
}

// MonoFallback returns the effective font-family value for a stored
// one: trimmed, quotes stripped per token for comparison, and a
// ", monospace" tail appended when no generic family is present.
// An empty stored value stays empty (the framework supplies its own
// monospace default). The stored value itself is never rewritten.
func MonoFallback(stored string) string {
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

// JSONMap marshals s and splits it into raw per-key values.
func JSONMap(s Settings) map[string]json.RawMessage {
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
