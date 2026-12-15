package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/app"
	"vsgo/internal/bg"
	"vsgo/internal/launch"
)

//go:embed mygo.json
var mygoManifest []byte

// appVersion is read from the embedded mygo.json manifest (single source of truth).
var appVersion = parseManifestVersion(mygoManifest)

func parseManifestVersion(data []byte) string {
	var m struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(data, &m); err == nil {
		if v := strings.TrimSpace(m.Version); v != "" {
			return v
		}
	}
	return "dev"
}

var (
	openClaims     = launch.NewOpenClaimSet()
	deepLinkClaims = launch.NewDeepLinkClaimSet()
)

func classifySelf(lf launch.Flags) launch.Target {
	cwd, err := os.Getwd()
	if err != nil {
		cwd = "."
	}
	return launch.ClassifyPaths(lf, cwd, launch.StatPath)
}

// editorPositions converts 1-based launch landings to 0-based
// editor.Pos; nil when the target carries no suffix positions.
func editorPositions(t launch.Target) map[string]editor.Pos {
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

func openFileFromOS(a *app.App, path string) {
	cwd, err := os.Getwd()
	if err != nil {
		cwd = "."
	}
	t, ok := launch.PrepareOpenFile(path, openClaims, cwd, launch.StatPath)
	if !ok {
		return
	}
	if t.FileOnly {
		a.OpenFileOnlyLaunch(t.Files, false)
	} else if len(t.Files) > 0 {
		a.OpenLaunchPaths(t.ProjectDir, t.Files)
	}
}

func handleDeepLink(a *app.App, raw string) {
	handleDeepLinkNW(a, raw, false)
}

func handleDeepLinkNW(a *app.App, raw string, newWindow bool) {
	if !deepLinkClaims.Claim(raw) {
		log.Printf("vsgo: ignoring duplicate deep link %q", raw)
		return
	}
	dl, ok := launch.ParseDeepLink(raw, launch.StatPath)
	if !ok {
		log.Printf("vsgo: ignoring deep link %q", raw)
		return
	}
	dl.NewWindow = dl.NewWindow || newWindow
	isDir := dl.Kind == "project"
	if dl.Kind == "path" {
		isDir, _ = launch.StatPath(dl.Path)
	}
	if isDir {
		if dl.NewWindow {
			a.OpenLaunchPathsNewWindow(dl.Path, nil)
		} else {
			a.OpenLaunchPaths(dl.Path, nil)
		}
		return
	}
	t := launch.Target{Files: []string{dl.Path}, NewWindow: dl.NewWindow}
	if dl.Line >= 1 {
		t.Positions = map[string]launch.Pos{dl.Path: {Line: dl.Line, Col: dl.Col}}
	}
	// Share the OnOpenFile claim set so framework redelivery of the
	// same file through another channel does not open it twice.
	t = launch.ClaimTarget(openClaims, t)
	if len(t.Files) == 0 {
		return
	}
	if pos := editorPositions(t); pos != nil {
		a.OpenFileOnlyLaunchAt(t.Files, t.NewWindow, pos)
	} else {
		a.OpenFileOnlyLaunch(t.Files, t.NewWindow)
	}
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

	lf, err := launch.ParseFlags(os.Args[1:], os.Getenv)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprint(os.Stderr, launch.Usage)
		os.Exit(0)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "vsgo: %v\n\n%s", err, launch.Usage)
		os.Exit(2)
	}
	if lf.Version {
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
	if lf.Theme != "" {
		a.SetThemeMode(lf.Theme)
	}
	if crash := latestUnseenCrashLog(app.CrashLogDir()); crash != "" {
		a.NotifyCrashLogSoon(crash)
	}
	// Deep links in argv go to handleDeepLink, never to the file-path
	// classification below (a URL is not a path to stat).
	deepLinks, plainPaths := launch.PartitionDeepLinkPaths(lf.Paths)
	lf.Paths = plainPaths
	for _, raw := range deepLinks {
		handleDeepLinkNW(a, raw, lf.NewWindow)
	}
	// Startup open per launch.ClassifyPaths; none => last-session restore.
	target := classifySelf(lf)
	// Claim argv files before Run: the framework re-delivers them to
	// OnOpenFile during launch, and this startup open already did them.
	target = launch.ClaimTarget(openClaims, target)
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
		// Second-instance argv comes from another invocation; never inherit
		// this process's startup VSGO_PROJECT/VSGO_THEME environment.
		lf, err := launch.ParseFlags(args, func(string) string { return "" })
		if err == nil && !lf.Version {
			deepLinks, plainPaths := launch.PartitionDeepLinkPaths(lf.Paths)
			lf.Paths = plainPaths
			for _, raw := range deepLinks {
				handleDeepLinkNW(a, raw, lf.NewWindow)
			}
			if workingDir == "" {
				workingDir = "."
			}
			t := launch.ClassifyPaths(lf, workingDir, launch.StatPath)
			// Claim before opening: the framework delivers these same
			// files to OnOpenFile right after this handler returns.
			t = launch.ClaimTarget(openClaims, t)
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
	mygo.Use(updater.New(updater.Options{
		DisableAutomaticChecks: true,
		ErrorDetail:            a.RecordUpdaterError,
	}))
	a.SetAppVersion(appVersion)
	a.InitUpdater()
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
