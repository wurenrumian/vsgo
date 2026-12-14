package launch

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Single-file launch regressions (b72): parse/classify path forms that
// TestParseLaunchFlags/TestClassifyLaunchPaths do not pin yet.

// "-g" is NOT a launch flag (VS Code's goto flag): landing is only the
// file:line[:col] suffix. "--" must let a dash-leading filename through.
func TestParseLaunchFlagsSingleFileForms(t *testing.T) {
	noEnv := func(string) string { return "" }
	tests := []struct {
		name    string
		args    []string
		want    Flags
		wantErr bool
	}{
		{
			name: "dash file after -- separator",
			args: []string{"--", "-dash.txt"},
			want: Flags{Paths: []string{"-dash.txt"}},
		},
		{
			name: "-n then -- separator",
			args: []string{"-n", "--", "-dash.txt"},
			want: Flags{Paths: []string{"-dash.txt"}, NewWindow: true},
		},
		{
			name:    "dash file without -- is an unknown flag",
			args:    []string{"-dash.txt"},
			wantErr: true,
		},
		{
			name:    "-g line:col is not a flag (suffix syntax only)",
			args:    []string{"-g", "12:5", "a.go"},
			wantErr: true,
		},
		{
			name:    "unknown long flag errors",
			args:    []string{"--bogus", "a.go"},
			wantErr: true,
		},
		{
			name:    "-project without a value errors",
			args:    []string{"-project"},
			wantErr: true,
		},
		{
			name: "-project=value form",
			args: []string{"-project=/p"},
			want: Flags{Project: "/p"},
		},
		{
			name: "double-dash long forms",
			args: []string{"--new-window", "--project", "/p", "a.go"},
			want: Flags{Project: "/p", NewWindow: true, Paths: []string{"a.go"}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseFlags(tc.args, noEnv)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("ParseFlags(%v) err = nil, want error (got %+v)", tc.args, got)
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

// Path spellings through classify: dot segments clean against cwd,
// spaces/Chinese pass through, "~" is a literal relative segment
// (never home-expanded), and a spelling that stats nowhere is Ignored
// verbatim.
func TestClassifyLaunchPathsSingleFileForms(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	j := func(parts ...string) string {
		return filepath.Join(append([]string{cwd}, parts...)...)
	}
	proj := j("proj")
	spaceFile := j("my dir", "my file.go")
	chineseFile := j("目录", "文件.go")
	tildeFile := j("~", "a.go")
	dirs := map[string]bool{cwd: true, proj: true}
	files := map[string]bool{
		j("proj", "a.go"): true,
		spaceFile:         true,
		chineseFile:       true,
		tildeFile:         true,
	}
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
			name: "dot segment cleaned",
			lf:   Flags{Paths: []string{"./proj/a.go"}},
			want: Target{Files: []string{j("proj", "a.go")}, FileOnly: true},
		},
		{
			name: "dotdot segment cleaned",
			lf:   Flags{Paths: []string{"proj/sub/../a.go"}},
			want: Target{Files: []string{j("proj", "a.go")}, FileOnly: true},
		},
		{
			name: "leading dotdot escapes cwd literally",
			lf:   Flags{Paths: []string{"../outside.go"}},
			want: Target{Ignored: []string{"../outside.go"}},
		},
		{
			name: "spaces in dir and file",
			lf:   Flags{Paths: []string{"my dir/my file.go"}},
			want: Target{Files: []string{spaceFile}, FileOnly: true},
		},
		{
			name: "chinese in dir and file",
			lf:   Flags{Paths: []string{"目录/文件.go"}},
			want: Target{Files: []string{chineseFile}, FileOnly: true},
		},
		{
			name: "tilde is a literal cwd segment, not expanded",
			lf:   Flags{Paths: []string{"~/a.go"}},
			want: Target{Files: []string{tildeFile}, FileOnly: true},
		},
		{
			name: "absolute path with forward slashes (windows separators clean)",
			lf:   Flags{Paths: []string{filepath.ToSlash(spaceFile)}},
			want: Target{Files: []string{spaceFile}, FileOnly: true},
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

// Malformed :line[:col] suffixes never split and land in Ignored
// verbatim (the file itself must not be opened at a guessed position).
func TestClassifyLaunchPathsLineSuffixMalformed(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	proj := filepath.Join(cwd, "proj")
	fileA := filepath.Join(proj, "a.go")
	dirs := map[string]bool{cwd: true, proj: true}
	files := map[string]bool{fileA: true}
	statFn := func(p string) (bool, bool) {
		if dirs[p] {
			return true, true
		}
		return false, files[p]
	}
	for _, p := range []string{
		"proj/a.go:",
		"proj/a.go:-1",
		"proj/a.go:1x",
		"proj/a.go:12:",
		"proj/a.go:99999999999999999999999",
		"proj/a.go: 12",
	} {
		got := ClassifyPaths(Flags{Paths: []string{p}}, cwd, statFn)
		if len(got.Files) != 0 || len(got.Positions) != 0 || len(got.Ignored) != 1 || got.Ignored[0] != p {
			t.Errorf("classify(%q) = %+v, want verbatim Ignored, no file/position", p, got)
		}
	}
}

// A duplicate claim inside the TTL must not extend the claim: the
// original expiry still governs, and at expiry the file claims again.
func TestClaimOpenPathDuplicateDoesNotExtendTTL(t *testing.T) {
	c := NewOpenClaimSet()
	now := time.Unix(1_700_000_000, 0)
	c.now = func() time.Time { return now }
	p := filepath.Join(t.TempDir(), "a.go")
	if !c.ClaimPath(p) {
		t.Fatal("first claim = false, want true")
	}
	now = now.Add(OpenClaimTTL - time.Second)
	if c.ClaimPath(p) {
		t.Fatal("duplicate inside TTL = true, want false")
	}
	now = now.Add(time.Second) // exactly at the original expiry
	if !c.ClaimPath(p) {
		t.Fatal("claim at original expiry = false, want true (duplicate must not extend)")
	}
	if c.ClaimPath(p) {
		t.Fatal("re-claim inside renewed TTL = true, want false")
	}
}

// The same file spelled with forward slashes must dedup against the
// backslash spelling through Clean (Windows); ClaimTarget then
// keeps exactly one copy of the file.
func TestClaimLaunchFilesSlashVariantDedup(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("slash/backslash spellings only differ on Windows")
	}
	c := NewOpenClaimSet()
	dir := t.TempDir()
	bs := filepath.Join(dir, "a.go")
	slash := strings.ReplaceAll(bs, "\\", "/")
	if slash == bs {
		t.Fatalf("precondition: slash variant %q equals backslash %q", slash, bs)
	}
	if !c.ClaimPath(bs) {
		t.Fatal("first claim = false, want true")
	}
	if c.ClaimPath(slash) {
		t.Fatal("slash-variant claim inside TTL = true, want false (same file)")
	}
	c2 := NewOpenClaimSet()
	out := ClaimTarget(c2, Target{Files: []string{bs, slash}})
	if len(out.Files) != 1 || out.Files[0] != bs {
		t.Fatalf("ClaimTarget slash variants = %v, want [%s]", out.Files, bs)
	}
}
