package launch

import (
	"errors"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestParseLaunchFlags(t *testing.T) {
	env := func(m map[string]string) func(string) string {
		return func(k string) string { return m[k] }
	}
	tests := []struct {
		name    string
		args    []string
		env     map[string]string
		want    Flags
		wantErr error // nil = no error expected
	}{
		{
			name: "flag project wins over env",
			args: []string{"-project", "/flag/dir"},
			env:  map[string]string{"VSGO_PROJECT": "/env/dir"},
			want: Flags{Project: "/flag/dir"},
		},
		{
			name: "env project when flag empty",
			args: nil,
			env:  map[string]string{"VSGO_PROJECT": "/env/dir"},
			want: Flags{Project: "/env/dir"},
		},
		{
			name: "no project anywhere",
			args: nil,
			env:  nil,
			want: Flags{},
		},
		{
			name: "flag theme wins over env",
			args: []string{"-theme", "light"},
			env:  map[string]string{"VSGO_THEME": "dark"},
			want: Flags{Theme: "light"},
		},
		{
			name: "env theme when flag empty",
			args: nil,
			env:  map[string]string{"VSGO_THEME": "dark"},
			want: Flags{Theme: "dark"},
		},
		{
			name: "invalid flag theme falls back to env",
			args: []string{"-theme", "bogus"},
			env:  map[string]string{"VSGO_THEME": "light"},
			want: Flags{Theme: "light"},
		},
		{
			name: "invalid theme everywhere stays empty",
			args: []string{"-theme", "bogus"},
			env:  map[string]string{"VSGO_THEME": "bogus"},
			want: Flags{},
		},
		{
			name: "theme is case-insensitive and trimmed",
			args: []string{"-theme", " Dark "},
			env:  nil,
			want: Flags{Theme: "dark"},
		},
		{
			name: "both flags together",
			args: []string{"-project", "/p", "-theme", "system"},
			env:  map[string]string{"VSGO_PROJECT": "/e", "VSGO_THEME": "dark"},
			want: Flags{Project: "/p", Theme: "system"},
		},
		{
			name: "version short-circuits env and flags",
			args: []string{"-version", "-project", "/p", "-theme", "dark"},
			env:  map[string]string{"VSGO_PROJECT": "/e", "VSGO_THEME": "light"},
			want: Flags{Version: true},
		},
		{
			name: "positional paths captured after flags",
			args: []string{"-project", "/p", "-theme", "dark", "a.go", "sub/b.go"},
			env:  nil,
			want: Flags{Project: "/p", Theme: "dark", Paths: []string{"a.go", "sub/b.go"}},
		},
		{
			name: "positional paths only, no flags",
			args: []string{"Some Dir/file.txt"},
			env:  nil,
			want: Flags{Paths: []string{"Some Dir/file.txt"}},
		},
		{
			name: "flags after first path are paths (flag stops parsing)",
			args: []string{"a.go", "-version"},
			env:  nil,
			want: Flags{Paths: []string{"a.go", "-version"}},
		},
		{
			name: "version with paths still short-circuits paths",
			args: []string{"-version", "a.go"},
			env:  map[string]string{"VSGO_PROJECT": "/e"},
			want: Flags{Version: true},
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
			got, err := ParseFlags(tc.args, env(tc.env))
			if tc.wantErr != nil {
				if tc.wantErr == errAny {
					if err == nil {
						t.Fatalf("ParseFlags(%v) err = nil, want error", tc.args)
					}
				} else if !errors.Is(err, tc.wantErr) {
					t.Fatalf("ParseFlags(%v) err = %v, want %v", tc.args, err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseFlags(%v) err = %v, want nil", tc.args, err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("ParseFlags(%v) = %+v, want %+v", tc.args, got, tc.want)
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
		lf   Flags
		want Target
	}{
		{
			name: "relative dir becomes project",
			lf:   Flags{Paths: []string{"proj"}},
			want: Target{ProjectDir: proj},
		},
		{
			name: "relative file only: no project, FileOnly",
			lf:   Flags{Paths: []string{"proj/a.go"}},
			want: Target{Files: []string{fileA}, FileOnly: true},
		},
		{
			name: "nested file only: no project, FileOnly",
			lf:   Flags{Paths: []string{"proj/sub/b.go"}},
			want: Target{Files: []string{fileB}, FileOnly: true},
		},
		{
			name: "-n file only keeps NewWindow and FileOnly",
			lf:   Flags{NewWindow: true, Paths: []string{"proj/a.go"}},
			want: Target{Files: []string{fileA}, NewWindow: true, FileOnly: true},
		},
		{
			name: "absolute dir + file in it",
			lf:   Flags{Paths: []string{proj, fileA}},
			want: Target{ProjectDir: proj, Files: []string{fileA}},
		},
		{
			name: "multiple dirs: first wins, rest ignored",
			lf:   Flags{Paths: []string{"proj", other}},
			want: Target{ProjectDir: proj, Ignored: []string{other}},
		},
		{
			name: "explicit -project beats positional dir (dir ignored)",
			lf:   Flags{Project: flagDir, Paths: []string{proj, fileA}},
			want: Target{ProjectDir: flagDir, Files: []string{fileA}, Ignored: []string{proj}},
		},
		{
			name: "relative -project anchored at cwd",
			lf:   Flags{Project: "proj"},
			want: Target{ProjectDir: proj},
		},
		{
			name: "nonexistent paths ignored, never files",
			lf:   Flags{Paths: []string{"nope.go", fileA, "missing-dir"}},
			want: Target{Files: []string{fileA}, Ignored: []string{"nope.go", "missing-dir"}, FileOnly: true},
		},
		{
			name: "nothing anywhere",
			lf:   Flags{},
			want: Target{},
		},
		{
			name: "only nonexistent: no project invented",
			lf:   Flags{Paths: []string{"ghost.txt"}},
			want: Target{Ignored: []string{"ghost.txt"}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ClassifyPaths(tc.lf, cwd, statFn)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("ClassifyPaths(%+v) = %+v, want %+v", tc.lf, got, tc.want)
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
		lf   Flags
		want Target
	}{
		{
			name: "line only",
			lf:   Flags{Paths: []string{"proj/a.go:42"}},
			want: Target{Files: []string{fileA}, FileOnly: true, Positions: map[string]Pos{fileA: {Line: 42, Col: 1}}},
		},
		{
			name: "line and col",
			lf:   Flags{Paths: []string{"proj/a.go:42:7"}},
			want: Target{Files: []string{fileA}, FileOnly: true, Positions: map[string]Pos{fileA: {Line: 42, Col: 7}}},
		},
		{
			name: "line 1 col 1",
			lf:   Flags{Paths: []string{"proj/a.go:1:1"}},
			want: Target{Files: []string{fileA}, FileOnly: true, Positions: map[string]Pos{fileA: {Line: 1, Col: 1}}},
		},
		{
			name: "project dir plus suffixed file stays project launch",
			lf:   Flags{Paths: []string{"proj", "proj/a.go:3"}},
			want: Target{ProjectDir: proj, Files: []string{fileA}, Positions: map[string]Pos{fileA: {Line: 3, Col: 1}}},
		},
		{
			name: "zero line not split",
			lf:   Flags{Paths: []string{"proj/a.go:0"}},
			want: Target{Ignored: []string{"proj/a.go:0"}},
		},
		{
			name: "zero col not split",
			lf:   Flags{Paths: []string{"proj/a.go:42:0"}},
			want: Target{Ignored: []string{"proj/a.go:42:0"}},
		},
		{
			name: "dir suffix not split",
			lf:   Flags{Paths: []string{"proj:12"}},
			want: Target{Ignored: []string{"proj:12"}},
		},
		{
			name: "existing colon file wins verbatim",
			lf:   Flags{Paths: []string{"proj/a:1"}},
			want: Target{Files: []string{colonFile}, FileOnly: true},
		},
		{
			name: "col on existing colon file",
			lf:   Flags{Paths: []string{"proj/a:1:5"}},
			want: Target{Files: []string{colonFile}, FileOnly: true, Positions: map[string]Pos{colonFile: {Line: 1, Col: 5}}},
		},
		{
			name: "non-numeric suffix ignored",
			lf:   Flags{Paths: []string{"proj/a.go:abc"}},
			want: Target{Ignored: []string{"proj/a.go:abc"}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ClassifyPaths(tc.lf, cwd, statFn)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("ClassifyPaths(%+v) = %+v, want %+v", tc.lf, got, tc.want)
			}
		})
	}
}

// Real-fs absolute paths (Windows drive included): a suffixed file
// resolves through StatPath exactly like a plain file.
func TestClassifyLaunchPathsLineSuffixAbs(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.go")
	if err := os.WriteFile(file, []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := ClassifyPaths(Flags{Paths: []string{file + ":12:3"}}, dir, StatPath)
	want := Target{Files: []string{file}, FileOnly: true, Positions: map[string]Pos{file: {Line: 12, Col: 3}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

var errAny = errors.New("any error")

func TestParseLaunchFlagsNewWindow(t *testing.T) {
	noEnv := func(string) string { return "" }
	for _, args := range [][]string{
		{"-n", "/p"},
		{"--new-window", "/p"},
		{"-new-window", "/p"},
	} {
		lf, err := ParseFlags(args, noEnv)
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
	lf, err := ParseFlags([]string{"/p", "-n"}, noEnv)
	if err != nil {
		t.Fatal(err)
	}
	if lf.NewWindow || len(lf.Paths) != 2 {
		t.Fatalf("positional-first parse = %+v, want NewWindow=false Paths=2", lf)
	}
	statDir := func(string) (bool, bool) { return true, true }
	lf2, _ := ParseFlags([]string{"-n", "/p"}, noEnv)
	if got := ClassifyPaths(lf2, "/", statDir); !got.NewWindow {
		t.Fatalf("classified target = %+v, want NewWindow=true", got)
	}
}
