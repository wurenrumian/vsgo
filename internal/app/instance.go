package app

import (
	"path/filepath"
	"runtime"
	"strings"

	"vsgo/internal/transport"
)

// OpenLaunchPaths applies a classified launch (main.go's
// classifyLaunchPaths: an absolute local project dir, "" for none,
// plus absolute local files), routed by single-window ownership:
// an owned folder/file focuses its owner window; an unowned file
// with no containing project opens read-only in the active window.
func (a *App) OpenLaunchPaths(projectDir string, files []string) {
	a.openLaunchRouted(projectDir, files, false)
}

// OpenLaunchPathsNewWindow is OpenLaunchPaths forced into a new window.
func (a *App) OpenLaunchPathsNewWindow(projectDir string, files []string) {
	a.openLaunchRouted(projectDir, files, true)
}

func (a *App) openLaunchRouted(projectDir string, files []string, newWindow bool) {
	// -n always mints a second window once this process has a live
	// window; a fresh first launch (no orchestrator entries yet) opens
	// normally because it is already the new window.
	if newWindow && a.orchestrator != nil && a.orchestrator.len() > 0 {
		na := a.Orchestrator().openWindow(a).app
		na.OpenLaunchPaths(projectDir, files)
		return
	}
	fresh := a.proj == nil && !a.restoredLast
	if fresh {
		a.openLaunchPathsLocal(projectDir, files)
		return
	}
	target := a.ActiveOrSelf()
	if projectDir != "" {
		key := localSessionKey(projectDir)
		if owner := target.ownerAppForKey(key); owner != nil && owner != target {
			target.Orchestrator().activateSlot(owner.slotID())
			owner.activateBundleByKey(key)
			owner.openLaunchFiles(files)
			return
		}
	}
	contained := false
	for _, f := range files {
		if owner := target.ownerForAbsFile(f); owner != nil {
			contained = true
			if owner != target {
				target.Orchestrator().activateSlot(owner.slotID())
				owner.activateBundleByKey(owner.bundleKeyForAbsFile(f))
				owner.openLaunchFiles(files)
				return
			}
			break
		}
	}
	if projectDir == "" && len(files) > 0 && !contained && target.proj != nil {
		for _, f := range files {
			target.openExternalAbs(f)
		}
		return
	}
	target.openLaunchPathsLocal(projectDir, files)
}

// ownerForAbsFile finds the window owning a local project that
// contains abs (a local absolute file path).
func (a *App) ownerForAbsFile(abs string) *App {
	for _, app := range a.ensureHub().targets() {
		if app.bundleKeyForAbsFileIn(abs) != "" {
			return app
		}
	}
	return nil
}

func (a *App) bundleKeyForAbsFile(abs string) string {
	return a.bundleKeyForAbsFileIn(abs)
}

func (a *App) bundleKeyForAbsFileIn(abs string) string {
	for _, b := range a.bundles {
		if b == nil || b.destroyed || b.desc.Kind != "local" {
			continue
		}
		root := b.desc.Path
		if b.t != nil && b.t.RootAbs() != "" {
			root = b.t.RootAbs()
		}
		if root != "" && pathContainsAbs(root, abs) {
			return b.key
		}
	}
	return ""
}

func pathContainsAbs(root, abs string) bool {
	r := filepath.Clean(root)
	f := filepath.Clean(abs)
	if runtime.GOOS == "windows" {
		r, f = strings.ToLower(r), strings.ToLower(f)
	}
	return f == r || strings.HasPrefix(f, r+string(filepath.Separator))
}

// openLaunchPathsLocal is the unrouted launch: pending-root on a
// fresh app, else open/activate the project in this window.
func (a *App) openLaunchPathsLocal(projectDir string, files []string) {
	if a.proj == nil && !a.restoredLast {
		if projectDir == "" && len(files) > 0 {
			projectDir = filepath.Dir(files[0])
		}
		if projectDir != "" {
			if lt, err := transport.NewLocal(projectDir); err == nil {
				a.pendingRoot = lt
				a.pendingRootIntent = trustIntentExplicitLocal
			}
		}
		a.pendingFiles = append(a.pendingFiles, files...)
		return
	}
	if projectDir != "" && !a.atLocalRoot(projectDir) {
		if lt, err := transport.NewLocal(projectDir); err == nil {
			a.openProjectIntent(lt, trustIntentExplicitLocal)
		}
	}
	a.openLaunchFiles(files)
}

// sameLocalRootPath reports whether a and b name the same local
func sameLocalRootPath(a, b string) bool {
	ca, cb := filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

// normalizeLocalRootKey is sameLocalRootPath's key form: Clean, and
// lowercased on Windows (EqualFold's twin for map keys).
func normalizeLocalRootKey(p string) string {
	c := filepath.Clean(p)
	if runtime.GOOS == "windows" {
		return strings.ToLower(c)
	}
	return c
}

// atLocalRoot reports whether dir is the root of the currently open
func (a *App) atLocalRoot(dir string) bool {
	if a.proj == nil {
		return false
	}
	lt, ok := a.proj.T.(*transport.Local)
	return ok && sameLocalRootPath(lt.RootAbs(), dir)
}

// openLaunchFiles opens each absolute local file that relativizes
func (a *App) openLaunchFiles(files []string) {
	if a.proj == nil || len(files) == 0 {
		return
	}
	t := a.proj.T
	for _, f := range files {
		rel, ok := t.URIToRel(t.AbsURI(f))
		if !ok || rel == "" || rel == "." {
			continue
		}
		a.openRel(rel, nil, false)
	}
}
