// Package launch parses VSGO CLI flags, classifies startup paths (with
// :line[:col] landings), parses vsgo:// deep links, and deduplicates
// paths/URLs across launch channels.
package launch

import (
	"flag"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Usage is the CLI help message printed for -h/-help or invalid flags.
const Usage = `usage: vsgo [-project dir] [-theme system|dark|light] [-version] [-n] [path...]

  -project dir   open dir at startup (overrides VSGO_PROJECT)
  -theme mode    system|dark|light (overrides VSGO_THEME)
  -version       print version and exit
  -h, -help      show this help
  -n, -new-window
                 open in a new window (second launch; first launch
                 just opens normally)
  path...        files/dirs to open; a file may add :line[:col]
                 (1-based) to land the cursor there; a second launch
                 forwards them to the running instance (first dir wins;
                 extra dirs ignored; an owned project focuses its window)
`

// Flags holds CLI flags merged over VSGO_PROJECT/VSGO_THEME (flag wins).
type Flags struct {
	Project   string
	Theme     string // "", "system", "dark" or "light"
	NewWindow bool
	Paths     []string
	Version   bool
}

// ParseFlags parses CLI arguments and falls back to getenv for project/theme.
func ParseFlags(args []string, getenv func(string) string) (Flags, error) {
	fs := flag.NewFlagSet("vsgo", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	project := fs.String("project", "", "open dir at startup")
	theme := fs.String("theme", "", "system|dark|light")
	version := fs.Bool("version", false, "print version and exit")
	newWindow := fs.Bool("n", false, "open in a new window")
	fs.BoolVar(newWindow, "new-window", false, "open in a new window")
	if err := fs.Parse(args); err != nil {
		return Flags{}, err
	}
	if *version {
		return Flags{Version: true}, nil
	}
	out := Flags{Project: *project, NewWindow: *newWindow}
	if out.Project == "" {
		out.Project = getenv("VSGO_PROJECT")
	}
	out.Theme = ValidTheme(*theme)
	if out.Theme == "" {
		out.Theme = ValidTheme(getenv("VSGO_THEME"))
	}
	// flag stops at the first non-flag arg: later flags become paths.
	if len(fs.Args()) > 0 {
		out.Paths = append([]string(nil), fs.Args()...)
	}
	return out, nil
}

// Pos is a 1-based file:line[:col] landing parsed by SplitLineSuffix.
type Pos struct {
	Line, Col int
}

// Target describes classified launch targets: project dir + files to open.
// FileOnly is true for a pure file launch (no explicit -project/VSGO_PROJECT
// and no directory path): it opens an editor-only window, never a project.
type Target struct {
	ProjectDir string
	Files      []string
	Ignored    []string
	NewWindow  bool
	FileOnly   bool
	// Positions maps a cleaned absolute file path to its requested
	// :line[:col] landing; nil when no path carried a suffix.
	Positions map[string]Pos
}

// ClassifyPaths classifies flags and positional paths relative to cwd using statFn.
// Explicit -project/VSGO_PROJECT wins verbatim; else first existing dir; files join Files.
// A pure file-only launch sets FileOnly and leaves ProjectDir empty.
func ClassifyPaths(lf Flags, cwd string, statFn func(path string) (isDir, ok bool)) Target {
	abs := func(p string) string {
		if !filepath.IsAbs(p) {
			p = filepath.Join(cwd, p)
		}
		return filepath.Clean(p)
	}
	out := Target{NewWindow: lf.NewWindow}
	if lf.Project != "" {
		out.ProjectDir = abs(lf.Project)
	}
	for _, p := range lf.Paths {
		a := abs(p)
		if base, pos, ok := SplitLineSuffix(a, statFn); ok {
			out.Files = append(out.Files, base)
			if out.Positions == nil {
				out.Positions = map[string]Pos{}
			}
			out.Positions[base] = pos
			continue
		}
		isDir, ok := statFn(a)
		if !ok {
			out.Ignored = append(out.Ignored, p)
			continue
		}
		if isDir {
			if out.ProjectDir == "" {
				out.ProjectDir = a
			} else {
				out.Ignored = append(out.Ignored, p)
			}
			continue
		}
		out.Files = append(out.Files, a)
	}
	out.FileOnly = out.ProjectDir == "" && len(out.Files) > 0
	return out
}

// stripNumSuffix removes one trailing ":<digits>" group (value >= 1)
// from s; the volume (drive) colon never counts.
func stripNumSuffix(s string) (base string, num int, ok bool) {
	i := strings.LastIndex(s, ":")
	if i <= len(filepath.VolumeName(s)) {
		return "", 0, false
	}
	for _, r := range s[i+1:] {
		if r < '0' || r > '9' {
			return "", 0, false
		}
	}
	n, err := strconv.Atoi(s[i+1:])
	if err != nil || n < 1 {
		return "", 0, false
	}
	return s[:i], n, true
}

func isFilePath(p string, statFn func(string) (bool, bool)) bool {
	isDir, ok := statFn(p)
	return ok && !isDir
}

// SplitLineSuffix peels a file:line[:col] suffix off an absolute path
// when the peeled base is an existing file. An existing whole path
// (file or dir) is never split; a dir base never splits either.
func SplitLineSuffix(abs string, statFn func(string) (isDir, ok bool)) (string, Pos, bool) {
	if _, ok := statFn(abs); ok {
		return abs, Pos{}, false
	}
	b1, last, ok := stripNumSuffix(abs)
	if !ok {
		return abs, Pos{}, false
	}
	if b2, line, ok2 := stripNumSuffix(b1); ok2 {
		if isFilePath(b1, statFn) {
			return b1, Pos{Line: 1, Col: last}, true
		}
		if isFilePath(b2, statFn) {
			return b2, Pos{Line: line, Col: last}, true
		}
		return abs, Pos{}, false
	}
	if isFilePath(b1, statFn) {
		return b1, Pos{Line: last, Col: 1}, true
	}
	return abs, Pos{}, false
}

// StatPath reports whether p exists on disk and whether it is a directory.
func StatPath(p string) (isDir, ok bool) {
	fi, err := os.Stat(p)
	if err != nil {
		return false, false
	}
	return fi.IsDir(), true
}

// ValidTheme normalizes s to "system", "dark", "light", or "" if invalid.
func ValidTheme(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "system", "dark", "light":
		return strings.ToLower(strings.TrimSpace(s))
	}
	return ""
}
