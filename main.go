package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/app"
	"vsgo/internal/bg"
)

// appVersion is `-version`'s output; keep in sync with mygo.json "version"
// (no build-time injection exists).
const appVersion = "1.3.0"

const launchUsage = `usage: vsgo [-project dir] [-theme system|dark|light] [-version] [-n] [path...]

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

// launchFlags: flags merged over VSGO_PROJECT/VSGO_THEME (flag wins).
type launchFlags struct {
	Project   string
	Theme     string // "", "system", "dark" or "light"
	NewWindow bool
	Paths     []string
	Version   bool
}

func parseLaunchFlags(args []string, getenv func(string) string) (launchFlags, error) {
	fs := flag.NewFlagSet("vsgo", flag.ContinueOnError)
	fs.SetOutput(io.Discard) // main prints launchUsage itself
	project := fs.String("project", "", "open dir at startup")
	theme := fs.String("theme", "", "system|dark|light")
	version := fs.Bool("version", false, "print version and exit")
	newWindow := fs.Bool("n", false, "open in a new window")
	fs.BoolVar(newWindow, "new-window", false, "open in a new window")
	if err := fs.Parse(args); err != nil {
		return launchFlags{}, err
	}
	if *version {
		return launchFlags{Version: true}, nil
	}
	out := launchFlags{Project: *project, NewWindow: *newWindow}
	if out.Project == "" {
		out.Project = getenv("VSGO_PROJECT")
	}
	out.Theme = validTheme(*theme)
	if out.Theme == "" {
		out.Theme = validTheme(getenv("VSGO_THEME"))
	}
	// flag stops at the first non-flag arg: later flags become paths.
	// Accepted, not worked around.
	if len(fs.Args()) > 0 {
		out.Paths = append([]string(nil), fs.Args()...)
	}
	return out, nil
}

// launchPos is a 1-based file:line[:col] landing parsed by
// splitLineSuffix.
type launchPos struct {
	Line, Col int
}

// launchTarget: project dir + files to open; Ignored = dropped paths verbatim.
// FileOnly is true for a pure file launch (no explicit -project/VSGO_PROJECT
// and no directory path): it opens an editor-only window, never a project.
type launchTarget struct {
	ProjectDir string
	Files      []string
	Ignored    []string
	NewWindow  bool
	FileOnly   bool
	// Positions maps a cleaned absolute file path to its requested
	// :line[:col] landing; nil when no path carried a suffix.
	Positions map[string]launchPos
}

// classifyLaunchPaths (pure apart from statFn): explicit -project/VSGO_PROJECT
// wins verbatim; else first existing dir; files join Files. A pure file-only
// launch sets FileOnly and leaves ProjectDir empty: the parent dir is never
// claimed as a project. Nonexistent paths are Ignored, never created.
func classifyLaunchPaths(lf launchFlags, cwd string, statFn func(path string) (isDir, ok bool)) launchTarget {
	abs := func(p string) string {
		if !filepath.IsAbs(p) {
			p = filepath.Join(cwd, p)
		}
		return filepath.Clean(p)
	}
	out := launchTarget{NewWindow: lf.NewWindow}
	if lf.Project != "" {
		out.ProjectDir = abs(lf.Project)
	}
	for _, p := range lf.Paths {
		a := abs(p)
		if base, pos, ok := splitLineSuffix(a, statFn); ok {
			out.Files = append(out.Files, base)
			if out.Positions == nil {
				out.Positions = map[string]launchPos{}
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

// splitLineSuffix peels a file:line[:col] suffix off an absolute path
// when the peeled base is an existing file. An existing whole path
// (file or dir, e.g. a colon-bearing name) is never split; a dir base
// never splits either. With two numeric groups the rightmost-peel
// interpretations win in order: col on a colon-named file, then
// line:col, then line alone.
func splitLineSuffix(abs string, statFn func(string) (isDir, ok bool)) (string, launchPos, bool) {
	if _, ok := statFn(abs); ok {
		return abs, launchPos{}, false
	}
	b1, last, ok := stripNumSuffix(abs)
	if !ok {
		return abs, launchPos{}, false
	}
	if b2, line, ok2 := stripNumSuffix(b1); ok2 {
		if isFilePath(b1, statFn) {
			return b1, launchPos{Line: 1, Col: last}, true
		}
		if isFilePath(b2, statFn) {
			return b2, launchPos{Line: line, Col: last}, true
		}
		return abs, launchPos{}, false
	}
	if isFilePath(b1, statFn) {
		return b1, launchPos{Line: last, Col: 1}, true
	}
	return abs, launchPos{}, false
}

func statPath(p string) (isDir, ok bool) {
	fi, err := os.Stat(p)
	if err != nil {
		return false, false
	}
	return fi.IsDir(), true
}

func classifySelf(lf launchFlags) launchTarget {
	cwd, err := os.Getwd()
	if err != nil {
		cwd = "."
	}
	return classifyLaunchPaths(lf, cwd, statPath)
}

// editorPositions converts 1-based launch landings to 0-based
// editor.Pos; nil when the target carries no suffix positions.
func editorPositions(t launchTarget) map[string]editor.Pos {
	if len(t.Positions) == 0 {
		return nil
	}
	out := make(map[string]editor.Pos, len(t.Positions))
	for f, p := range t.Positions {
		out[f] = editor.Pos{Line: p.Line - 1, Col: p.Col - 1}
	}
	return out
}

func focusFirstWindow() {
	if ws := mygo.Windows(); len(ws) > 0 {
		ws[0].Show()
		ws[0].Focus()
	}
}

func validTheme(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "system", "dark", "light":
		return strings.ToLower(strings.TrimSpace(s))
	}
	return ""
}

// writeCrashLog writes crash-<ts>.log (dir created); "" on any failure —
// callers stay silent: logging a crash must never crash again.
func writeCrashLog(dir string, recovered any, stack []byte) string {
	if dir == "" {
		return ""
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return ""
	}
	now := time.Now()
	path := filepath.Join(dir, "crash-"+now.Format("20060102-150405")+".log")
	content := fmt.Sprintf("vsgo crash %s\npanic: %v\n\n%s\n", now.Format(time.RFC3339), recovered, stack)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return ""
	}
	return path
}

// latestUnseenCrashLog: newest crash-*.log without ".seen", or "".
func latestUnseenCrashLog(dir string) string {
	if dir == "" {
		return ""
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	var names []string
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasPrefix(name, "crash-") ||
			!strings.HasSuffix(name, ".log") || strings.HasSuffix(name, ".seen") {
			continue
		}
		names = append(names, name)
	}
	if len(names) == 0 {
		return ""
	}
	sort.Strings(names)
	return filepath.Join(dir, names[len(names)-1])
}

func main() {
	// Crash log first (flag/New panics included); failures silent;
	// re-panic with the original value (stack, exit code 2 preserved).
	defer func() {
		if r := recover(); r != nil {
			_ = writeCrashLog(app.CrashLogDir(), r, debug.Stack())
			panic(r)
		}
	}()
	// bg goroutine panics never reach the defer: hook logs before re-panic.
	bg.SetPanicHandler(func(r any, stack []byte) {
		_ = writeCrashLog(app.CrashLogDir(), r, stack)
	})

	launch, err := parseLaunchFlags(os.Args[1:], os.Getenv)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprint(os.Stderr, launchUsage)
		os.Exit(0)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "vsgo: %v\n\n%s", err, launchUsage)
		os.Exit(2)
	}
	if launch.Version {
		fmt.Println("vsgo " + appVersion)
		return
	}

	// Single instance: second launch forwards flags+paths here and exits.
	// Escapes: VSGO_SHOT, VSGO_NEW_INSTANCE=1. In-process multi-window
	// (one App per window) is the normal way to open another window.
	if os.Getenv("VSGO_SHOT") == "" && os.Getenv("VSGO_NEW_INSTANCE") != "1" {
		if !mygo.App.RequestSingleInstanceLock() {
			return // forwarded; the running instance opens/focuses
		}
	}

	hub := app.NewRuntimeHub("")
	a := app.NewWithHub(hub)
	if launch.Theme != "" {
		a.SetThemeMode(launch.Theme)
	}
	if crash := latestUnseenCrashLog(app.CrashLogDir()); crash != "" {
		a.NotifyCrashLogSoon(crash)
	}
	// Deep links in argv go to handleDeepLink, never to the file-path
	// classification below (a URL is not a path to stat).
	deepLinks, plainPaths := partitionDeepLinkPaths(launch.Paths)
	launch.Paths = plainPaths
	for _, raw := range deepLinks {
		handleDeepLinkNW(a, raw, launch.NewWindow)
	}
	// Startup open per classifyLaunchPaths; none => last-session restore.
	target := classifySelf(launch)
	// Claim argv files before Run: the framework re-delivers them to
	// OnOpenFile during launch, and this startup open already did them.
	target = claimLaunchFiles(openClaims, target)
	if len(target.Ignored) > 0 {
		log.Printf("vsgo: ignoring launch paths %q", target.Ignored)
	}
	if target.FileOnly {
		if pos := editorPositions(target); pos != nil {
			a.OpenFileOnlyLaunchAt(target.Files, target.NewWindow, pos)
		} else {
			a.OpenFileOnlyLaunch(target.Files, target.NewWindow)
		}
	} else if target.ProjectDir != "" || len(target.Files) > 0 {
		if pos := editorPositions(target); pos != nil {
			a.OpenLaunchPathsAt(target.ProjectDir, target.Files, pos)
		} else {
			a.OpenLaunchPaths(target.ProjectDir, target.Files)
		}
	}
	mygo.App.WhenReady(func() {
		a.ApplyLocaleNow()
		winTitle, stateKey := "vsgo", "main"
		if target.FileOnly {
			stateKey = "editor-main"
			if len(target.Files) > 0 {
				winTitle = filepath.Base(target.Files[0])
			}
		}
		w := mygo.NewWindow(mygo.WindowOptions{
			Title:     winTitle,
			Width:     1280,
			Height:    800,
			MinWidth:  640,
			MinHeight: 400,
			StateKey:  stateKey,
			// Hidden title bar: view draws its own (+ native controls overlay).
			TitleBarStyle: mygo.TitleBarHidden,
			Content:       ui.View(a.ThemedView),
		})
		// Register main window (quit-confirm/focus funnel; idempotent race).
		a.AttachWindow(w)
		if os.Getenv("VSGO_SHOT") == "" && !target.FileOnly {
			// A file-only launch opens just that file: restoring the
			// previous session's windows on top of it would make a
			// double-clicked file cost a whole workspace.
			a.RestoreAdditionalWindows()
		}
	})
	a.InstallQuitHandlers()
	// Second launches: argv[1:] verbatim + sender cwd; env is ours (not
	// forwarded). Same parse+classify pipeline; empty launch just focuses.
	mygo.App.OnSecondInstance(func(args []string, workingDir string) {
		lf, err := parseLaunchFlags(args, os.Getenv)
		if err == nil && !lf.Version {
			deepLinks, plainPaths := partitionDeepLinkPaths(lf.Paths)
			lf.Paths = plainPaths
			for _, raw := range deepLinks {
				handleDeepLinkNW(a, raw, lf.NewWindow)
			}
			if workingDir == "" {
				workingDir = "."
			}
			t := classifyLaunchPaths(lf, workingDir, statPath)
			// Claim before opening: the framework delivers these same
			// files to OnOpenFile right after this handler returns.
			t = claimLaunchFiles(openClaims, t)
			if len(t.Ignored) > 0 {
				log.Printf("vsgo: ignoring forwarded launch paths %q", t.Ignored)
			}
			if t.FileOnly {
				if pos := editorPositions(t); pos != nil {
					a.OpenFileOnlyLaunchAt(t.Files, t.NewWindow, pos)
				} else {
					a.OpenFileOnlyLaunch(t.Files, t.NewWindow)
				}
			} else if t.ProjectDir != "" || len(t.Files) > 0 || t.NewWindow {
				pos := editorPositions(t)
				if t.NewWindow {
					if pos != nil {
						a.OpenLaunchPathsNewWindowAt(t.ProjectDir, t.Files, pos)
					} else {
						a.OpenLaunchPathsNewWindow(t.ProjectDir, t.Files)
					}
				} else if pos != nil {
					a.OpenLaunchPathsAt(t.ProjectDir, t.Files, pos)
				} else {
					a.OpenLaunchPaths(t.ProjectDir, t.Files)
				}
			}
		}
		if !a.FocusActiveWindow() {
			focusFirstWindow()
		}
	})
	// Files opened with the app (file manager, Dock drop, launch argv)
	// arrive here; ones already claimed via argv or forwarding skip.
	mygo.App.OnOpenFile(func(path string) { openFileFromOS(a, path) })
	// Deep links (installed scheme, portable runtime registration
	// below, macOS open events): same handler and claim set as the
	// argv channels, so a URL delivered twice opens once.
	mygo.App.OnOpenURL(func(raw string) { handleDeepLink(a, raw) })
	if err := mygo.App.RegisterURLScheme("vsgo"); err != nil {
		log.Printf("vsgo: registering vsgo:// scheme: %v", err)
	}
	// Auto-update window (manual by default; dev/keyless builds no-op).
	mygo.Use(updater.New(updater.Options{DisableAutomaticChecks: true}))
	a.SetAppVersion(appVersion)
	a.InitUpdater()
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
