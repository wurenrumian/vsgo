package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/app"
	"vsgo/internal/bg"
	"vsgo/internal/launch"
)

// The shell view runs without a window in tests.
func TestShellView(t *testing.T) {
	a := app.New()
	tt := ui.NewTester(a.View, 1000, 700)
	if !tt.HasText("Open Folder…") {
		t.Errorf("toolbar missing; texts %q", tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("signals read once, outside any binding, at %v", u)
	}
}

func TestEditorPositionsZeroBased(t *testing.T) {
	target := launch.Target{
		Files:     []string{"/tmp/a.go"},
		Positions: map[string]launch.Pos{"/tmp/a.go": {Line: 12, Col: 3}},
	}
	pos := editorPositions(target)["/tmp/a.go"]
	if pos.Line != 11 || pos.Col != 2 {
		t.Fatalf("editorPositions = %v, want 0-based {11 2}", pos)
	}
}

var crashNameRE = regexp.MustCompile(`^crash-\d{8}-\d{6}\.log$`)

// writeCrashLog (main's defer-recover helper) creates the dir and
// writes timestamp + panic value + stack; failures return "" so
// main can stay silent instead of crashing twice.
func TestWriteCrashLog(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "crashlogs") // does not exist yet
	path := writeCrashLog(dir, "boom-value-42", []byte("goroutine 1 [running]:\nmain.main()\n"))
	if path == "" {
		t.Fatal("writeCrashLog returned \"\", want a path")
	}
	if !crashNameRE.MatchString(filepath.Base(path)) {
		t.Fatalf("crash file name %q does not match crash-<20060102-150405>.log", filepath.Base(path))
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"panic: boom-value-42", "goroutine 1 [running]:"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("crash log missing %q; content:\n%s", want, data)
		}
	}
	// Errors are silent: no dir is not fatal, empty dir is a no-op.
	if got := writeCrashLog("", "x", nil); got != "" {
		t.Fatalf("writeCrashLog(\"\") = %q, want \"\"", got)
	}
}

// The startup scan picks the newest crash-*.log without a ".seen"
// suffix; once main/App marks it seen, the next launch's scan
// moves on (and eventually returns "").
func TestLatestUnseenCrashLog(t *testing.T) {
	dir := t.TempDir()
	write := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("crash-20260101-000000.log")
	write("crash-20260103-000000.log")
	write("crash-20260104-000000.log.seen")
	write("crash-20260105-000000.seen")
	write("other.log")

	got := latestUnseenCrashLog(dir)
	if want := filepath.Join(dir, "crash-20260103-000000.log"); got != want {
		t.Fatalf("latestUnseen = %q, want %q (newest .log without .seen)", got, want)
	}
	// Second launch after the App renamed it seen: the older one
	// is next; after that, nothing unseen remains.
	if err := os.Rename(got, got+".seen"); err != nil {
		t.Fatal(err)
	}
	if got := latestUnseenCrashLog(dir); got != filepath.Join(dir, "crash-20260101-000000.log") {
		t.Fatalf("second scan = %q, want the older unseen log", got)
	}
	if err := os.Rename(filepath.Join(dir, "crash-20260101-000000.log"), filepath.Join(dir, "crash-20260101-000000.log.seen")); err != nil {
		t.Fatal(err)
	}
	if got := latestUnseenCrashLog(dir); got != "" {
		t.Fatalf("third scan = %q, want \"\" (all seen)", got)
	}
	if got := latestUnseenCrashLog(filepath.Join(dir, "missing")); got != "" {
		t.Fatalf("missing dir scan = %q, want \"\"", got)
	}
	if got := latestUnseenCrashLog(""); got != "" {
		t.Fatalf("empty dir scan = %q, want \"\"", got)
	}
}

// End-to-end at the seam main composes: write a crash log into the
// dir derived from $VSGO_SETTINGS, scan finds it unseen, and a
// fresh scan after marking seen does not offer it again.
func TestCrashLogRoundTripViaSettingsDir(t *testing.T) {
	root := t.TempDir()
	t.Setenv("VSGO_SETTINGS", filepath.Join(root, "settings.json"))
	dir := app.CrashLogDir()
	if dir != filepath.Join(root, "crashlogs") {
		t.Fatalf("CrashLogDir = %q, want %q", dir, filepath.Join(root, "crashlogs"))
	}
	path := writeCrashLog(dir, errors.New("kaboom"), []byte("stack"))
	if path == "" {
		t.Fatal("writeCrashLog returned \"\"")
	}
	if got := latestUnseenCrashLog(dir); got != path {
		t.Fatalf("scan after write = %q, want %q", got, path)
	}
	if err := os.Rename(path, path+".seen"); err != nil {
		t.Fatal(err)
	}
	if got := latestUnseenCrashLog(dir); got != "" {
		t.Fatalf("scan after seen = %q, want \"\"", got)
	}
}

// Fix 8 wiring seam: main registers a bg panic handler that writes
// the same crash log as the main-goroutine recover. The bg package
// test proves the handler fires on panic (in-process, via its
// guarded-call seam); here the registered closure itself is driven
// directly to prove it lands a crash-*.log with the panic value.
func TestBgPanicHandlerWritesCrashLog(t *testing.T) {
	dir := t.TempDir()
	handler := func(r any, stack []byte) {
		_ = writeCrashLog(dir, r, stack)
	}
	bg.SetPanicHandler(handler)
	t.Cleanup(func() { bg.SetPanicHandler(nil) })

	handler("bg kaboom", []byte("fake stack"))
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || !crashNameRE.MatchString(entries[0].Name()) {
		t.Fatalf("crash dir entries = %v, want one crash-*.log", entries)
	}
	content, err := os.ReadFile(filepath.Join(dir, entries[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), "bg kaboom") || !strings.Contains(string(content), "fake stack") {
		t.Fatalf("crash log content = %q, want panic value and stack", content)
	}
	if got := latestUnseenCrashLog(dir); got == "" {
		t.Fatal("written bg crash log not picked up by the startup scan")
	}
}

func TestAppVersionMatchesManifest(t *testing.T) {
	if appVersion == "" || appVersion == "dev" {
		t.Fatalf("appVersion = %q, want concrete version from embedded mygo.json", appVersion)
	}
}

func TestWindowsInstallerSetiIconsCoverAssociations(t *testing.T) {
	raw, err := os.ReadFile("mygo.json")
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		FileAssociations []struct {
			Ext []string `json:"ext"`
		} `json:"fileAssociations"`
		Windows struct {
			InstallerInclude string `json:"installerInclude"`
		} `json:"windows"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Windows.InstallerInclude == "" {
		t.Fatal("mygo.json has no windows.installerInclude")
	}
	hook, err := os.ReadFile(filepath.FromSlash(cfg.Windows.InstallerInclude))
	if err != nil {
		t.Fatalf("read installer hook: %v", err)
	}
	const prefix = `WriteRegStr HKCU "Software\Classes\io.github.wurenrumian.vsgo.`
	const sep = `\DefaultIcon" "" '"$INSTDIR\file-icons-seti\`
	icons := map[string]string{}
	for line := range strings.SplitSeq(string(hook), "\n") {
		line = strings.TrimSpace(line)
		rest, ok := strings.CutPrefix(line, prefix)
		if !ok {
			continue
		}
		ext, tail, ok := strings.Cut(rest, sep)
		if !ok {
			t.Fatalf("malformed installer icon line: %q", line)
		}
		icon, ok := strings.CutSuffix(tail, `",0'`)
		if !ok || ext == "" || icon == "" || strings.ContainsAny(ext+icon, `\/ "`) {
			t.Fatalf("malformed installer icon line: %q", line)
		}
		if prev, dup := icons[ext]; dup {
			t.Fatalf("duplicate installer icon for .%s: %s and %s", ext, prev, icon)
		}
		icons[ext] = icon
	}
	associated := map[string]bool{}
	for _, fa := range cfg.FileAssociations {
		for _, ext := range fa.Ext {
			if associated[ext] {
				continue
			}
			associated[ext] = true
			icon, ok := icons[ext]
			if !ok {
				t.Errorf("association .%s has no installer icon", ext)
				continue
			}
			path := filepath.Join("resources", "windows", "file-icons-seti", icon)
			if info, err := os.Stat(path); err != nil || info.Size() == 0 {
				t.Errorf("association .%s references missing icon %s", ext, path)
			}
		}
	}
	for ext := range icons {
		if !associated[ext] {
			t.Errorf("installer icon hook for .%s is not in fileAssociations", ext)
		}
	}
	for ext, want := range map[string]string{
		"go": "go2.ico", "jsx": "react.ico", "ts": "typescript.ico",
		"ps1": "powershell.ico", "md": "markdown.ico",
	} {
		if icons[ext] != want {
			t.Errorf("installer icon for .%s = %q, want %q", ext, icons[ext], want)
		}
	}
	for _, want := range []string{
		`!macro customUnInstallBefore`,
		`-File "$INSTDIR\set-user-path.ps1" add "$INSTDIR"`,
		`-File "$INSTDIR\set-user-path.ps1" remove "$INSTDIR"`,
	} {
		if !strings.Contains(string(hook), want) {
			t.Errorf("installer hook missing %q", want)
		}
	}
	helper := filepath.Join("resources", "windows", "set-user-path.ps1")
	if raw, err := os.ReadFile(helper); err != nil {
		t.Errorf("read PATH helper %s: %v", helper, err)
	} else {
		for _, want := range []string{"DoNotExpandEnvironmentNames", "ExpandString", "SendMessageTimeout"} {
			if !strings.Contains(string(raw), want) {
				t.Errorf("%s missing %q", helper, want)
			}
		}
	}
}
