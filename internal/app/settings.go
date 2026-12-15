package app

import (
	"context"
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

	isettings "vsgo/internal/settings"
	"vsgo/internal/transport"
)

// underTest is set by settings_detect_test.go's init; production code must not import testing to check it.
var underTest bool

// runningUnderTest reports whether this process is a test binary.
func runningUnderTest() bool {
	if underTest {
		return true
	}
	base := filepath.Base(os.Args[0])
	return strings.HasSuffix(base, ".test") || strings.HasSuffix(base, ".test.exe")
}

// settingsSchemaVersion is the current on-disk schema:
// 1 = a historical file with no schemaVersion field
const settingsSchemaVersion = isettings.SchemaVersion

// folderSettingsRel is a project folder's settings file, read through
const folderSettingsRel = isettings.FolderSettingsRel

// Settings, Session, FileCursor, and RecentProject are direct type
// aliases to the standalone vsgo/internal/settings package: zero
type Settings = isettings.Settings

type Session = isettings.Session

type FileCursor = isettings.FileCursor

type RecentProject = isettings.RecentProject

// settingsPath resolves the settings file: $VSGO_SETTINGS when set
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
func CrashLogDir() string {
	p := settingsPath()
	if p == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(p), "crashlogs")
}

func normalizeStickyScrollDepth(v *int) *int { return isettings.NormalizeStickyScrollDepth(v) }
func clampStickyScrollDepth(v int) int       { return isettings.ClampStickyScrollDepth(v) }

func defaultSettings() Settings {
	return Settings{SidebarWidth: sidebarDefaultWidth, BottomPanelHeight: bottomPanelDefaultHeight, AppIcon: defaultAppIconID}
}

func normalizeEditorFontWeight(v int) int { return isettings.NormalizeEditorFontWeight(v) }

func normalizeEditorLineHeight(v float32) float32 {
	return isettings.NormalizeEditorLineHeight(v)
}

func normalizeColumnGuides(guides []int) []int { return isettings.NormalizeColumnGuides(guides) }
func normalizeAutoSave(v string) string        { return isettings.NormalizeAutoSave(v) }
func normalizeUIDensity(v string) string       { return isettings.NormalizeUIDensity(v) }
func normalizeMarkdownPreviewMode(v string) string {
	return isettings.NormalizeMarkdownPreviewMode(v)
}

// effectiveMarkdownPreviewMode is the remembered eye-button placement.
func (a *App) effectiveMarkdownPreviewMode() string {
	return a.settings.EffectiveMarkdownPreviewMode()
}

func statePathFor(path string) string { return isettings.StatePathFor(path) }

func readJSONObject(path string) map[string]json.RawMessage { return isettings.ReadJSONObject(path) }

// loadSettings delegates to isettings.Load, then drops unknown UI font families.
func loadSettings(path string) Settings {
	s := isettings.Load(path, prefsKeys(), stateSettingKeys())
	s.UiFontFamily = normalizeUIFontFamily(s.UiFontFamily)
	return s
}

func saveSettingsFile(path string, s Settings) error {
	return isettings.SaveFile(path, s, prefsKeys(), stateSettingKeys())
}

// saveSettings persists through the hub's single writer.
func (a *App) saveSettings() {
	hub := a.ensureHub()
	if hub.file == "" {
		return
	}
	hub.publishAll(a)
	a.refreshLSPUserSnapshot()
	a.refreshLSPBundleSnapshot(a.activeBundle)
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

// saveSettingsSoon debounces through the hub (400ms).
func (a *App) saveSettingsSoon() {
	a.ensureHub().scheduleSave(a)
}

func settingsFileModTime(path string) time.Time { return isettings.FileModTime(path) }

// folderPrefs is the subset of a project folder's .vsgo/settings.json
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
	hasStickyScroll          bool
	StickyScroll             bool
	hasStickyScrollDepth     bool
	StickyScrollDepth        int
	hasServerOverrides       bool
	ServerOverrides          map[string]string
}

// loadFolderPrefs reads .vsgo/settings.json through the project's own transport.
func loadFolderPrefs(t transport.Transport) folderPrefs {
	return loadFolderPrefsCtx(context.Background(), t)
}

func loadFolderPrefsCtx(ctx context.Context, t transport.Transport) folderPrefs {
	if t == nil {
		return folderPrefs{}
	}
	data, err := t.Read(ctx, folderSettingsRel)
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
		hasStickyScroll: p.HasStickyScroll, StickyScroll: p.StickyScroll,
		hasStickyScrollDepth: p.HasStickyScrollDepth, StickyScrollDepth: p.StickyScrollDepth,
		hasServerOverrides: p.HasServerOverrides, ServerOverrides: p.ServerOverrides,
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

// effectiveThemeModeBound is effectiveThemeMode for bindings: subscribes
// to themeMode and the window Theme signal so folder overrides repaint too.
func (a *App) effectiveThemeModeBound() string {
	_ = a.themeMode.Get()
	if a.viewCtx != nil {
		_ = a.viewCtx.Theme()
	}
	if f := a.folderEffective(); f.hasTheme {
		return f.ThemeMode
	}
	return a.themeMode.Peek()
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
func (a *App) effectiveSoftWrapOn() bool {
	p := a.effectiveSoftWrapPtr()
	return p != nil && *p
}

// effectiveTabSize is the tab width in force: folder, else user, else
func (a *App) effectiveTabSize() int {
	if f := a.folderEffective(); f.hasTabSize {
		return f.TabSize
	}
	return a.settings.EditorTabSize
}

// effectiveEditorFontSize is the user editor font size in force:
// 0 meaning the framework default (13). User-level only (no folder
func (a *App) effectiveEditorFontSize() int {
	return a.settings.EditorFontSize
}

// effectiveUiFontSize is the user window font size in force: 0 meaning
func (a *App) effectiveUiFontSize() int {
	return a.settings.UiFontSize
}

// effectiveUIFontFamily is the stored interface font family, or "" (system default) when unset.
func (a *App) effectiveUIFontFamily() string {
	if a.settings.UiFontFamily == nil {
		return ""
	}
	return strings.TrimSpace(*a.settings.UiFontFamily)
}

// effectiveColumnGuides is the ruler in force: the folder's value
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

// effectivePreviewMermaid reports whether Mermaid diagrams render
func (a *App) effectivePreviewMermaid() bool {
	if a.settings.PreviewMermaid == nil {
		return true
	}
	return *a.settings.PreviewMermaid
}

// effectiveEditorStickyScroll reports whether pinned scope rows show:
// the folder override when set, else the user value (nil = on).
func (a *App) effectiveEditorStickyScroll() bool {
	if f := a.folderEffective(); f.hasStickyScroll {
		return f.StickyScroll
	}
	return a.settings.EditorStickyScroll == nil || *a.settings.EditorStickyScroll
}

// effectiveEditorStickyScrollDepth is the pinned levels in force:
// folder, else user, else 2; always clamped to 1-3.
func (a *App) effectiveEditorStickyScrollDepth() int {
	if f := a.folderEffective(); f.hasStickyScrollDepth {
		return clampStickyScrollDepth(f.StickyScrollDepth)
	}
	if a.settings.EditorStickyScrollDepth != nil {
		return clampStickyScrollDepth(*a.settings.EditorStickyScrollDepth)
	}
	return isettings.StickyScrollDepthDefault
}

// effectiveEditorMinimap reports whether the minimap strip shows;
// absent/nil means off.
func (a *App) effectiveEditorMinimap() bool {
	return a.settings.EditorMinimap != nil && *a.settings.EditorMinimap
}

// folderOrUserBool resolves a *bool save-chain pref: the folder's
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
func (a *App) restoreLastEnabled() bool {
	if a.settings.RestoreLastProject == nil {
		return true
	}
	return *a.settings.RestoreLastProject
}

// explorerAutoRevealEnabled reports whether activating a file tab reveals
// and selects it in the Explorer tree (opt-in; absent = off).
func (a *App) explorerAutoRevealEnabled() bool {
	return a.settings.ExplorerAutoReveal != nil && *a.settings.ExplorerAutoReveal
}

// applyFontPrefsToState pushes the five font/ruler preferences onto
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
		a.forEachEditorState(d, func(st *editor.State) {
			st.SoftWrap = wrap
			st.TabSize = tab
			st.Font.Size = float32(a.effectiveEditorFontSize())
			a.applyFontPrefsToState(st)
			st.Refresh()
		})
	}
}

// settingsJSONMap marshals s and splits it into raw per-key values.
func settingsJSONMap(s Settings) map[string]json.RawMessage {
	return isettings.JSONMap(s)
}

// prefJSONValue returns the current user-level encoding of a Prefs
func (a *App) prefJSONValue(key string) json.RawMessage {
	if v, ok := settingsJSONMap(a.settings)[key]; ok {
		return v
	}
	return json.RawMessage("null")
}

// decodePrefJSON decodes raw into a T; a JSON null yields T's zero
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
	case "uiFontFamily":
		a.settings.UiFontFamily = normalizeUIFontFamily(a.settings.UiFontFamily)
	case "appIcon":
		a.settings.AppIcon = normalizeAppIcon(a.settings.AppIcon)
	case "editorFontWeight":
		a.settings.EditorFontWeight = normalizeEditorFontWeight(a.settings.EditorFontWeight)
	case "editorLineHeight":
		a.settings.EditorLineHeight = normalizeEditorLineHeight(a.settings.EditorLineHeight)
	case "columnGuides":
		a.settings.ColumnGuides = normalizeColumnGuides(a.settings.ColumnGuides)
	case "locale":
		a.settings.Locale = normalizeLocale(a.settings.Locale)
	case "uiDensity":
		a.settings.UiDensity = normalizeUIDensity(a.settings.UiDensity)
	case "autoSave":
		a.settings.AutoSave = normalizeAutoSave(a.settings.AutoSave)
	case "markdownPreviewMode":
		a.settings.MarkdownPreviewMode = normalizeMarkdownPreviewMode(a.settings.MarkdownPreviewMode)
	case "searchHistory":
		a.settings.SearchHistory = isettings.NormalizeSearchHistory(a.settings.SearchHistory)
	case "editorStickyScrollDepth":
		a.settings.EditorStickyScrollDepth = normalizeStickyScrollDepth(a.settings.EditorStickyScrollDepth)
	}
}

// setUserPref decodes raw into the user-level field for a schema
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
	case "uiFontFamily":
		v, err := decodePrefJSON[*string](raw)
		if err != nil {
			return err
		}
		a.settings.UiFontFamily = v
	case "appIcon":
		v, err := decodePrefJSON[string](raw)
		if err != nil {
			return err
		}
		a.settings.AppIcon = v
	case "locale":
		v, err := decodePrefJSON[string](raw)
		if err != nil {
			return err
		}
		a.settings.Locale = v
	case "uiDensity":
		v, err := decodePrefJSON[string](raw)
		if err != nil {
			return err
		}
		a.settings.UiDensity = v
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
	case "editorStickyScroll":
		v, err := decodePrefJSON[*bool](raw)
		if err != nil {
			return err
		}
		a.settings.EditorStickyScroll = v
	case "editorStickyScrollDepth":
		v, err := decodePrefJSON[*int](raw)
		if err != nil {
			return err
		}
		a.settings.EditorStickyScrollDepth = v
	case "editorMinimap":
		v, err := decodePrefJSON[*bool](raw)
		if err != nil {
			return err
		}
		a.settings.EditorMinimap = v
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
	case "explorerAutoReveal":
		v, err := decodePrefJSON[*bool](raw)
		if err != nil {
			return err
		}
		a.settings.ExplorerAutoReveal = v
	case "scmAllBranches":
		v, err := decodePrefJSON[bool](raw)
		if err != nil {
			return err
		}
		a.settings.ScmAllBranches = v
	case "updatesAutoCheck":
		v, err := decodePrefJSON[bool](raw)
		if err != nil {
			return err
		}
		a.settings.UpdatesAutoCheck = v
	case "updatesAutoDownload":
		v, err := decodePrefJSON[bool](raw)
		if err != nil {
			return err
		}
		a.settings.UpdatesAutoDownload = v
	case "searchHistory":
		v, err := decodePrefJSON[[]string](raw)
		if err != nil {
			return err
		}
		a.settings.SearchHistory = v
	case "autoSave":
		v, err := decodePrefJSON[string](raw)
		if err != nil {
			return err
		}
		a.settings.AutoSave = v
	case "markdownPreviewMode":
		v, err := decodePrefJSON[string](raw)
		if err != nil {
			return err
		}
		a.settings.MarkdownPreviewMode = v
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
	case "uiFontSize", "uiFontFamily":
		a.applyThemeNow()
	case "appIcon":
		a.applyAppIcon()
	case "locale":
		a.applyLocale()
	case "uiDensity":
		a.applyUIDensity()
	case "sidebarHidden":
		if a.sidebarVisible != nil {
			a.sidebarVisible.Set(!a.settings.SidebarHidden)
		}
	case "editorMinimap":
		a.bumpLayoutVersion()
	case "autoSave":
		if a.effectiveAutoSave() != "afterDelay" {
			a.cancelAutoSaveTimer()
		}
	case "markdownPreviewMode":
		a.bumpLayoutVersion()
	case "updatesAutoCheck":
		updaterSetAutomaticChecks(a.settings.UpdatesAutoCheck)
	case "updatesAutoDownload":
		updaterSetAutomaticDownloads(a.settings.UpdatesAutoDownload)
	case "editorStickyScroll", "editorStickyScrollDepth":
		a.publishStickyScroll()
	}
}

// isPrefDefault reports whether a Prefs key's current user encoding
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

// folderHas reports whether the current folder explicitly sets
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
	case "editorStickyScroll":
		return f.hasStickyScroll
	case "editorStickyScrollDepth":
		return f.hasStickyScrollDepth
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
func readFolderSettingsMap(t transport.Transport) (map[string]json.RawMessage, error) {
	return readFolderSettingsMapCtx(context.Background(), t)
}

func readFolderSettingsMapCtx(ctx context.Context, t transport.Transport) (map[string]json.RawMessage, error) {
	data, err := t.Read(ctx, folderSettingsRel)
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

// mutateFolderPref sets (raw != nil) or deletes (clear) one key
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
	ctx := a.gitCtx()
	m, err := readFolderSettingsMapCtx(ctx, t)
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
	if err := t.Write(ctx, folderSettingsRel, data); err != nil {
		return err
	}
	a.folder = loadFolderPrefsCtx(ctx, t)
	a.refreshLSPBundleSnapshot(a.activeBundle)
	a.invalidateLSPFolderCache(a.activeBundle)
	a.applySettingsKey(key)
	return nil
}

// setFolderPref writes one key of the current project's
func (a *App) setFolderPref(key string, raw json.RawMessage) error {
	return a.mutateFolderPref(key, raw, false)
}

// clearFolderPref deletes one key from the folder settings file
func (a *App) clearFolderPref(key string) error {
	return a.mutateFolderPref(key, nil, true)
}
