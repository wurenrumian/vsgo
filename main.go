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
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"vsgo/internal/app"
	"vsgo/internal/bg"
)

// appVersion is `-version`'s output. mygo.json's version is not
// injected into the Go binary (no build-time constant exists), so
// keep this in sync with mygo.json "version" by hand when bumping.
const appVersion = "0.6.0"

const launchUsage = `usage: vsgo [-project dir] [-theme system|dark|light] [-version] [path...]

  -project dir   open dir at startup (overrides VSGO_PROJECT)
  -theme mode    system|dark|light (overrides VSGO_THEME)
  -version       print version and exit
  -h, -help      show this help
  path...        files/dirs to open; a second launch forwards them to
                 the running instance (first dir wins; extra dirs ignored)
`

// launchFlags is the resolved startup configuration: flags merged
// over the VSGO_PROJECT / VSGO_THEME env vars (flag wins). Paths
// are the positional (non-flag) arguments, verbatim (relative paths
// stay relative until classifyLaunchPaths anchors them at cwd).
type launchFlags struct {
	Project string
	Theme   string // "", "system", "dark" or "light"
	Paths   []string
	Version bool
}

// parseLaunchFlags parses args (os.Args[1:] in main) and merges the
// flags over getenv's VSGO_PROJECT/VSGO_THEME. Pure: no os.Exit and
// no globals, so tests drive it with a fake getenv. -h/-help return
// flag.ErrHelp; unknown flags return the parse error; main maps
// those to exit codes. -version short-circuits: only Version is set.
func parseLaunchFlags(args []string, getenv func(string) string) (launchFlags, error) {
	fs := flag.NewFlagSet("vsgo", flag.ContinueOnError)
	fs.SetOutput(io.Discard) // main prints launchUsage itself
	project := fs.String("project", "", "open dir at startup")
	theme := fs.String("theme", "", "system|dark|light")
	version := fs.Bool("version", false, "print version and exit")
	if err := fs.Parse(args); err != nil {
		return launchFlags{}, err
	}
	if *version {
		return launchFlags{Version: true}, nil
	}
	out := launchFlags{Project: *project}
	if out.Project == "" {
		out.Project = getenv("VSGO_PROJECT")
	}
	out.Theme = validTheme(*theme)
	if out.Theme == "" {
		out.Theme = validTheme(getenv("VSGO_THEME"))
	}
	// Go's flag package stops parsing at the first non-flag
	// argument, so flags after a path are treated as paths too
	// (e.g. "vsgo file -version" opens file and a file literally
	// named "-version" if it exists). Accepted, not worked around.
	if len(fs.Args()) > 0 {
		out.Paths = append([]string(nil), fs.Args()...)
	}
	return out, nil
}

// launchTarget is classifyLaunchPaths' verdict: the single project
// directory to open (absolute, "" = none) and the files to open in
// it (absolute). Ignored lists positional paths that were dropped
// (nonexistent, or directories past the first / under an explicit
// -project) verbatim as given, for the startup log.
type launchTarget struct {
	ProjectDir string
	Files      []string
	Ignored    []string
}

// classifyLaunchPaths resolves a launch (first instance: its own
// flags; second: forwarded flags) against cwd. Pure apart from
// statFn (path -> isDir, exists). Rules, in order:
//   - relative paths anchor at cwd; everything is Clean'ed.
//   - an explicit -project/VSGO_PROJECT (already merged into lf)
//     is the project dir, taken verbatim (existence is the
//     transport's call, as before A1); every positional dir is
//     then ignored.
//   - existing positional dirs: the first becomes the project dir
//     when there is no explicit one; the rest are ignored.
//   - existing positional files join Files; nonexistent paths are
//     ignored (never created).
//   - no project dir but files exist: the first file's parent dir
//     becomes the project dir.
func classifyLaunchPaths(lf launchFlags, cwd string, statFn func(path string) (isDir, ok bool)) launchTarget {
	abs := func(p string) string {
		if !filepath.IsAbs(p) {
			p = filepath.Join(cwd, p)
		}
		return filepath.Clean(p)
	}
	var out launchTarget
	if lf.Project != "" {
		out.ProjectDir = abs(lf.Project)
	}
	for _, p := range lf.Paths {
		a := abs(p)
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
	if out.ProjectDir == "" && len(out.Files) > 0 {
		out.ProjectDir = filepath.Dir(out.Files[0])
	}
	return out
}

// statPath is classifyLaunchPaths' real statFn over the local fs.
func statPath(p string) (isDir, ok bool) {
	fi, err := os.Stat(p)
	if err != nil {
		return false, false
	}
	return fi.IsDir(), true
}

// classifySelf classifies lf (this process's own launch) against
// the process cwd.
func classifySelf(lf launchFlags) launchTarget {
	cwd, err := os.Getwd()
	if err != nil {
		cwd = "."
	}
	return classifyLaunchPaths(lf, cwd, statPath)
}

// focusFirstWindow shows+focuses the first window; a no-op when
// none exists yet (a second launch racing startup).
func focusFirstWindow() {
	if ws := mygo.Windows(); len(ws) > 0 {
		ws[0].Show()
		ws[0].Focus()
	}
}

// validTheme normalizes a theme value; "" means unset/invalid, so
// callers fall through to the next source (env, then settings).
func validTheme(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "system", "dark", "light":
		return strings.ToLower(strings.TrimSpace(s))
	}
	return ""
}

// writeCrashLog writes one crash-<timestamp>.log into dir (created
// when missing): timestamp, recovered panic value and stack. It
// returns the file path, or "" on any failure — callers must stay
// silent on failure: logging a crash must never crash again.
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

// latestUnseenCrashLog returns the newest crash-*.log in dir that
// has not been seen yet (no ".seen" suffix), or "" when there is
// none (including a missing/unreadable dir).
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
	// crash-<20060102-150405>.log sorts chronologically by name.
	sort.Strings(names)
	return filepath.Join(dir, names[len(names)-1])
}

func main() {
	// Crash log first, so even flag parsing / New panics land on
	// disk. Write failures are silent (writeCrashLog returns "");
	// then re-panic with the original value to preserve the scene
	// (runtime prints the stack, exit code 2).
	defer func() {
		if r := recover(); r != nil {
			_ = writeCrashLog(app.CrashLogDir(), r, debug.Stack())
			panic(r)
		}
	}()
	// Background-goroutine panics (bg.Go/AfterFunc) never reach the
	// defer above; the bg hook writes the same crash log before the
	// re-panic crashes the process, so no crash goes unlogged.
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

	// Single instance (T-0057/A1): a second launch forwards its
	// flags+paths to this process (see OnSecondInstance below) and
	// exits here. Escape hatches: VSGO_SHOT (screenshot runs must
	// not be hijacked by a live editor) and VSGO_NEW_INSTANCE=1
	// (user asked for a second editor PROCESS). -version/-help
	// already returned above, so they never reach the lock.
	//
	// A4 定版 (T-0050, window_orchestrator.go): the in-process
	// multi-window path (workbench.action.newWindow, one App per
	// window) is the formal way to open another editor window.
	// VSGO_NEW_INSTANCE=1 keeps its process-level escape semantics
	// (own lock bypass, own watcher set, A2 merge over the files)
	// for the cases a second process is actually wanted; it is no
	// longer the second-window mechanism.
	if os.Getenv("VSGO_SHOT") == "" && os.Getenv("VSGO_NEW_INSTANCE") != "1" {
		if !mygo.App.RequestSingleInstanceLock() {
			return // forwarded; the running instance opens/focuses
		}
	}

	a := app.New()
	if launch.Theme != "" {
		a.SetThemeMode(launch.Theme)
	}
	if crash := latestUnseenCrashLog(app.CrashLogDir()); crash != "" {
		a.NotifyCrashLogSoon(crash)
	}
	// Startup open: -project/VSGO_PROJECT, a positional dir, or
	// positional files (project = first file's parent) — see
	// classifyLaunchPaths. No paths + no -project: last-session
	// restore in the view takes over as before.
	target := classifySelf(launch)
	if len(target.Ignored) > 0 {
		log.Printf("vsgo: ignoring launch paths %q", target.Ignored)
	}
	if target.ProjectDir != "" || len(target.Files) > 0 {
		a.OpenLaunchPaths(target.ProjectDir, target.Files)
	}
	mygo.App.WhenReady(func() {
		w := mygo.NewWindow(mygo.WindowOptions{
			Title:     "vsgo",
			Width:     1280,
			Height:    800,
			MinWidth:  640,
			MinHeight: 400,
			StateKey:  "main",
			// No system title bar (it doubled our own): the view draws
			// the classic VS Code title bar, the native window controls
			// sit over its right end, and it drags the window.
			TitleBarStyle: mygo.TitleBarHidden,
			Content:       ui.View(a.View),
		})
		// Register the main window with the multi-window
		// orchestrator (T-0050 A4 tranche 1): quit-confirm/focus
		// wiring funnels through its wired-window set from here
		// and from View's wireQuitConfirm, whichever runs first.
		a.AttachWindow(w)
	})
	// Second launches land here on the main thread (framework:
	// WhenReady + activation token). The framework forwards
	// os.Args[1:] verbatim — no argv0 — plus the sender's cwd
	// (single_instance.go, RequestSingleInstanceLock), so the
	// same parse+classify pipeline applies, anchored at the
	// sender's cwd, not ours. The sender's environment beyond
	// its flags is not forwarded; os.Getenv here is this
	// process's env. An empty launch just focuses the window.
	mygo.App.OnSecondInstance(func(args []string, workingDir string) {
		// Route to the ACTIVE live window's App, not the captured
		// first-window App: Window 1 may be closed while Window 2
		// is live. ActiveOrSelf falls back to a when no entry is
		// registered yet (launch racing startup).
		target := a.ActiveOrSelf()
		lf, err := parseLaunchFlags(args, os.Getenv)
		if err == nil && !lf.Version {
			if workingDir == "" {
				workingDir = "."
			}
			t := classifyLaunchPaths(lf, workingDir, statPath)
			if len(t.Ignored) > 0 {
				log.Printf("vsgo: ignoring forwarded launch paths %q", t.Ignored)
			}
			if t.ProjectDir != "" || len(t.Files) > 0 {
				target.OpenLaunchPaths(t.ProjectDir, t.Files)
			}
		}
		if !a.FocusActiveWindow() {
			focusFirstWindow()
		}
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
