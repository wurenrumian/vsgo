package main

import (
	"errors"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/app"
	"vsgo/internal/bg"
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

func TestParseLaunchFlags(t *testing.T) {
	env := func(m map[string]string) func(string) string {
		return func(k string) string { return m[k] }
	}
	tests := []struct {
		name    string
		args    []string
		env     map[string]string
		want    launchFlags
		wantErr error // nil = no error expected
	}{
		{
			name: "flag project wins over env",
			args: []string{"-project", "/flag/dir"},
			env:  map[string]string{"VSGO_PROJECT": "/env/dir"},
			want: launchFlags{Project: "/flag/dir"},
		},
		{
			name: "env project when flag empty",
			args: nil,
			env:  map[string]string{"VSGO_PROJECT": "/env/dir"},
			want: launchFlags{Project: "/env/dir"},
		},
		{
			name: "no project anywhere",
			args: nil,
			env:  nil,
			want: launchFlags{},
		},
		{
			name: "flag theme wins over env",
			args: []string{"-theme", "light"},
			env:  map[string]string{"VSGO_THEME": "dark"},
			want: launchFlags{Theme: "light"},
		},
		{
			name: "env theme when flag empty",
			args: nil,
			env:  map[string]string{"VSGO_THEME": "dark"},
			want: launchFlags{Theme: "dark"},
		},
		{
			name: "invalid flag theme falls back to env",
			args: []string{"-theme", "bogus"},
			env:  map[string]string{"VSGO_THEME": "light"},
			want: launchFlags{Theme: "light"},
		},
		{
			name: "invalid theme everywhere stays empty",
			args: []string{"-theme", "bogus"},
			env:  map[string]string{"VSGO_THEME": "bogus"},
			want: launchFlags{},
		},
		{
			name: "theme is case-insensitive and trimmed",
			args: []string{"-theme", " Dark "},
			env:  nil,
			want: launchFlags{Theme: "dark"},
		},
		{
			name: "both flags together",
			args: []string{"-project", "/p", "-theme", "system"},
			env:  map[string]string{"VSGO_PROJECT": "/e", "VSGO_THEME": "dark"},
			want: launchFlags{Project: "/p", Theme: "system"},
		},
		{
			name: "version short-circuits env and flags",
			args: []string{"-version", "-project", "/p", "-theme", "dark"},
			env:  map[string]string{"VSGO_PROJECT": "/e", "VSGO_THEME": "light"},
			want: launchFlags{Version: true},
		},
		{
			name: "positional paths captured after flags",
			args: []string{"-project", "/p", "-theme", "dark", "a.go", "sub/b.go"},
			env:  nil,
			want: launchFlags{Project: "/p", Theme: "dark", Paths: []string{"a.go", "sub/b.go"}},
		},
		{
			name: "positional paths only, no flags",
			args: []string{"Some Dir/file.txt"},
			env:  nil,
			want: launchFlags{Paths: []string{"Some Dir/file.txt"}},
		},
		{
			name: "flags after first path are paths (flag stops parsing)",
			args: []string{"a.go", "-version"},
			env:  nil,
			want: launchFlags{Paths: []string{"a.go", "-version"}},
		},
		{
			name: "version with paths still short-circuits paths",
			args: []string{"-version", "a.go"},
			env:  map[string]string{"VSGO_PROJECT": "/e"},
			want: launchFlags{Version: true},
		},
		{
			name:    "help returns ErrHelp",
			args:    []string{"-help"},
			env:     nil,
			wantErr: flag.ErrHelp,
		},
		{
			name:    "unknown flag errors (main decides exit code)",
			args:    []string{"-nope"},
			env:     nil,
			wantErr: errAny,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseLaunchFlags(tc.args, env(tc.env))
			if tc.wantErr != nil {
				if tc.wantErr == errAny {
					if err == nil {
						t.Fatalf("parseLaunchFlags(%v) err = nil, want error", tc.args)
					}
				} else if !errors.Is(err, tc.wantErr) {
					t.Fatalf("parseLaunchFlags(%v) err = %v, want %v", tc.args, err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseLaunchFlags(%v) err = %v, want nil", tc.args, err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("parseLaunchFlags(%v) = %+v, want %+v", tc.args, got, tc.want)
			}
		})
	}
}

func TestClassifyLaunchPaths(t *testing.T) {
	// Fake fs rooted at the test cwd (portable abs paths on
	// Windows and POSIX alike). Paths missing from the maps do
	// not exist.
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	j := func(parts ...string) string {
		return filepath.Join(append([]string{cwd}, parts...)...)
	}
	proj, sub, other, flagDir := j("proj"), j("proj", "sub"), j("other"), j("flag")
	fileA, fileB := j("proj", "a.go"), j("proj", "sub", "b.go")
	dirs := map[string]bool{cwd: true, proj: true, sub: true, other: true, flagDir: true}
	files := map[string]bool{fileA: true, fileB: true, j("other", "c.txt"): true}
	statFn := func(p string) (bool, bool) {
		if dirs[p] {
			return true, true
		}
		return false, files[p]
	}
	tests := []struct {
		name string
		lf   launchFlags
		want launchTarget
	}{
		{
			name: "relative dir becomes project",
			lf:   launchFlags{Paths: []string{"proj"}},
			want: launchTarget{ProjectDir: proj},
		},
		{
			name: "relative file only: no project, FileOnly",
			lf:   launchFlags{Paths: []string{"proj/a.go"}},
			want: launchTarget{Files: []string{fileA}, FileOnly: true},
		},
		{
			name: "nested file only: no project, FileOnly",
			lf:   launchFlags{Paths: []string{"proj/sub/b.go"}},
			want: launchTarget{Files: []string{fileB}, FileOnly: true},
		},
		{
			name: "-n file only keeps NewWindow and FileOnly",
			lf:   launchFlags{NewWindow: true, Paths: []string{"proj/a.go"}},
			want: launchTarget{Files: []string{fileA}, NewWindow: true, FileOnly: true},
		},
		{
			name: "absolute dir + file in it",
			lf:   launchFlags{Paths: []string{proj, fileA}},
			want: launchTarget{ProjectDir: proj, Files: []string{fileA}},
		},
		{
			name: "multiple dirs: first wins, rest ignored",
			lf:   launchFlags{Paths: []string{"proj", other}},
			want: launchTarget{ProjectDir: proj, Ignored: []string{other}},
		},
		{
			name: "explicit -project beats positional dir (dir ignored)",
			lf:   launchFlags{Project: flagDir, Paths: []string{proj, fileA}},
			want: launchTarget{ProjectDir: flagDir, Files: []string{fileA}, Ignored: []string{proj}},
		},
		{
			name: "relative -project anchored at cwd",
			lf:   launchFlags{Project: "proj"},
			want: launchTarget{ProjectDir: proj},
		},
		{
			name: "nonexistent paths ignored, never files",
			lf:   launchFlags{Paths: []string{"nope.go", fileA, "missing-dir"}},
			want: launchTarget{Files: []string{fileA}, Ignored: []string{"nope.go", "missing-dir"}, FileOnly: true},
		},
		{
			name: "nothing anywhere",
			lf:   launchFlags{},
			want: launchTarget{},
		},
		{
			name: "only nonexistent: no project invented",
			lf:   launchFlags{Paths: []string{"ghost.txt"}},
			want: launchTarget{Ignored: []string{"ghost.txt"}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := classifyLaunchPaths(tc.lf, cwd, statFn)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("classifyLaunchPaths(%+v) = %+v, want %+v", tc.lf, got, tc.want)
			}
		})
	}
}

func TestClassifyLaunchPathsLineSuffix(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	j := func(parts ...string) string {
		return filepath.Join(append([]string{cwd}, parts...)...)
	}
	proj := j("proj")
	fileA := j("proj", "a.go")
	colonFile := j("proj", "a:1")
	dirs := map[string]bool{cwd: true, proj: true}
	files := map[string]bool{fileA: true, colonFile: true}
	statFn := func(p string) (bool, bool) {
		if dirs[p] {
			return true, true
		}
		return false, files[p]
	}
	tests := []struct {
		name string
		lf   launchFlags
		want launchTarget
	}{
		{
			name: "line only",
			lf:   launchFlags{Paths: []string{"proj/a.go:42"}},
			want: launchTarget{Files: []string{fileA}, FileOnly: true, Positions: map[string]launchPos{fileA: {Line: 42, Col: 1}}},
		},
		{
			name: "line and col",
			lf:   launchFlags{Paths: []string{"proj/a.go:42:7"}},
			want: launchTarget{Files: []string{fileA}, FileOnly: true, Positions: map[string]launchPos{fileA: {Line: 42, Col: 7}}},
		},
		{
			name: "line 1 col 1",
			lf:   launchFlags{Paths: []string{"proj/a.go:1:1"}},
			want: launchTarget{Files: []string{fileA}, FileOnly: true, Positions: map[string]launchPos{fileA: {Line: 1, Col: 1}}},
		},
		{
			name: "project dir plus suffixed file stays project launch",
			lf:   launchFlags{Paths: []string{"proj", "proj/a.go:3"}},
			want: launchTarget{ProjectDir: proj, Files: []string{fileA}, Positions: map[string]launchPos{fileA: {Line: 3, Col: 1}}},
		},
		{
			name: "zero line not split",
			lf:   launchFlags{Paths: []string{"proj/a.go:0"}},
			want: launchTarget{Ignored: []string{"proj/a.go:0"}},
		},
		{
			name: "zero col not split",
			lf:   launchFlags{Paths: []string{"proj/a.go:42:0"}},
			want: launchTarget{Ignored: []string{"proj/a.go:42:0"}},
		},
		{
			name: "dir suffix not split",
			lf:   launchFlags{Paths: []string{"proj:12"}},
			want: launchTarget{Ignored: []string{"proj:12"}},
		},
		{
			name: "existing colon file wins verbatim",
			lf:   launchFlags{Paths: []string{"proj/a:1"}},
			want: launchTarget{Files: []string{colonFile}, FileOnly: true},
		},
		{
			name: "col on existing colon file",
			lf:   launchFlags{Paths: []string{"proj/a:1:5"}},
			want: launchTarget{Files: []string{colonFile}, FileOnly: true, Positions: map[string]launchPos{colonFile: {Line: 1, Col: 5}}},
		},
		{
			name: "non-numeric suffix ignored",
			lf:   launchFlags{Paths: []string{"proj/a.go:abc"}},
			want: launchTarget{Ignored: []string{"proj/a.go:abc"}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := classifyLaunchPaths(tc.lf, cwd, statFn)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("classifyLaunchPaths(%+v) = %+v, want %+v", tc.lf, got, tc.want)
			}
		})
	}
}

// Real-fs absolute paths (Windows drive included): a suffixed file
// resolves through statPath exactly like a plain file.
func TestClassifyLaunchPathsLineSuffixAbs(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.go")
	if err := os.WriteFile(file, []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := classifyLaunchPaths(launchFlags{Paths: []string{file + ":12:3"}}, dir, statPath)
	want := launchTarget{Files: []string{file}, FileOnly: true, Positions: map[string]launchPos{file: {Line: 12, Col: 3}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if pos := editorPositions(got)[file]; pos.Line != 11 || pos.Col != 2 {
		t.Fatalf("editorPositions = %v, want 0-based {11 2}", pos)
	}
}

var errAny = errors.New("any error")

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

func TestParseLaunchFlagsNewWindow(t *testing.T) {
	noEnv := func(string) string { return "" }
	for _, args := range [][]string{
		{"-n", "/p"},
		{"--new-window", "/p"},
		{"-new-window", "/p"},
	} {
		lf, err := parseLaunchFlags(args, noEnv)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if !lf.NewWindow {
			t.Errorf("%v: NewWindow = false, want true", args)
		}
		if len(lf.Paths) != 1 || lf.Paths[0] != "/p" {
			t.Errorf("%v: Paths = %v, want [/p]", args, lf.Paths)
		}
	}
	lf, err := parseLaunchFlags([]string{"/p", "-n"}, noEnv)
	if err != nil {
		t.Fatal(err)
	}
	if lf.NewWindow || len(lf.Paths) != 2 {
		t.Fatalf("positional-first parse = %+v, want NewWindow=false Paths=2", lf)
	}
	statDir := func(string) (bool, bool) { return true, true }
	lf2, _ := parseLaunchFlags([]string{"-n", "/p"}, noEnv)
	if got := classifyLaunchPaths(lf2, "/", statDir); !got.NewWindow {
		t.Fatalf("classified target = %+v, want NewWindow=true", got)
	}
}
