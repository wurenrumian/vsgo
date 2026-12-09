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
	"vsgo/internal/transport"
)

// appVersion is `-version`'s output. mygo.json's version is not
// injected into the Go binary (no build-time constant exists), so
// keep this in sync with mygo.json "version" by hand when bumping.
const appVersion = "0.2.0"

const launchUsage = `usage: vsgo [-project dir] [-theme system|dark|light] [-version]

  -project dir   open dir at startup (overrides VSGO_PROJECT)
  -theme mode    system|dark|light (overrides VSGO_THEME)
  -version       print version and exit
  -h, -help      show this help
`

// launchFlags is the resolved startup configuration: flags merged
// over the VSGO_PROJECT / VSGO_THEME env vars (flag wins).
type launchFlags struct {
	Project string
	Theme   string // "", "system", "dark" or "light"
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
	return out, nil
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

	a := app.New()
	if launch.Theme != "" {
		a.SetThemeMode(launch.Theme)
	}
	if crash := latestUnseenCrashLog(app.CrashLogDir()); crash != "" {
		a.NotifyCrashLogSoon(crash)
	}
	// Smoke-run convenience: -project / VSGO_PROJECT opens at startup.
	if dir := launch.Project; dir != "" {
		if lt, err := transport.NewLocal(dir); err == nil {
			a.OpenProjectSoon(lt)
		}
	}
	mygo.App.WhenReady(func() {
		mygo.NewWindow(mygo.WindowOptions{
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
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
