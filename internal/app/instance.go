package app

import (
	"path/filepath"
	"runtime"
	"strings"

	"vsgo/internal/transport"
)

// OpenLaunchPaths applies a classified launch (main.go's
// classifyLaunchPaths: an absolute local project dir, "" for none,
func (a *App) OpenLaunchPaths(projectDir string, files []string) {
	if a.proj == nil && !a.restoredLast {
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
