package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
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

// Settings is the persisted app state (basic experience basics, VS
// Code style): forced theme, sidebar width, recent projects (which
// double as SSH connection profiles — no passwords, ever), the last
// project to reopen at startup, and per-language server overrides.
type Settings struct {
	ThemeMode       string             `json:"themeMode,omitempty"` // "system" (default) | "dark" | "light"
	SidebarWidth    float32            `json:"sidebarWidth,omitempty"`
	Zoom            float32            `json:"zoom,omitempty"`           // window zoom, 0 = 100%
	EditorSoftWrap  *bool              `json:"editorSoftWrap,omitempty"` // nil = framework default (off)
	EditorTabSize   int                `json:"editorTabSize,omitempty"`  // 0 = framework default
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
		switch loaded.ThemeMode {
		case "", "dark", "light", "system":
		default:
			loaded.ThemeMode = "system"
		}
		return loaded
	}
	return s
}

// saveSettingsFile writes s atomically (temp file + rename in the same
// directory), creating the config directory when needed.
func saveSettingsFile(path string, s Settings) error {
	if path == "" {
		return nil
	}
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
	_ = saveSettingsFile(a.settingsFile, a.settings)
}

// saveSettingsSoon debounces settings writes (sidebar drags fire many
// width changes in a row).
func (a *App) saveSettingsSoon() {
	if a.saveTimer != nil {
		a.saveTimer.Stop()
	}
	a.saveTimer = time.AfterFunc(400*time.Millisecond, func() { a.saveSettings() })
}
