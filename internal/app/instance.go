package app

import (
	"path/filepath"

	"vsgo/internal/transport"
)

// OpenLaunchPaths applies a classified launch (main.go's
// classifyLaunchPaths: an absolute local project dir, "" for none,
// plus absolute local files) to the running app. It is the entry
// point for both own-startup paths and single-instance forwarded
// paths (T-0057/A1).
//
// Before the first View it only queues: the project goes to
// pendingRoot and the files to pendingFiles, both consumed by the
// first View run (openProject needs the view's ui.Current wiring).
// Once running, it opens immediately through the existing channels:
// the project via openProject (a different local root replaces the
// current project, remote session included, exactly like opening a
// folder from the UI — settleBeforeProjectSwitch runs first, so a
// refused discard confirm aborts the switch and the handed-off files
// are not opened into the old project either), then each file
// that lands inside the resulting project root via openRel.
// A same-root launch never reaches openProject (atLocalRoot): it keeps
// the current tabs/dirty buffers and only opens the handed-off files.
//
// Files outside the project root are skipped: the editor is
// single-root, so a launch file can only open in-project (this
// also covers a local file handed to a remote session).
func (a *App) OpenLaunchPaths(projectDir string, files []string) {
	if a.proj == nil && !a.restoredLast {
		if projectDir != "" {
			if lt, err := transport.NewLocal(projectDir); err == nil {
				a.pendingRoot = lt
			}
		}
		a.pendingFiles = append(a.pendingFiles, files...)
		return
	}
	if projectDir != "" && !a.atLocalRoot(projectDir) {
		if lt, err := transport.NewLocal(projectDir); err == nil {
			if !a.settleBeforeProjectSwitch() {
				return
			}
			a.openProject(lt)
		}
	}
	a.openLaunchFiles(files)
}

// atLocalRoot reports whether dir is the root of the currently open
// local project (so a same-project launch keeps its tabs/dirty
// buffers instead of reopening the project underneath them).
func (a *App) atLocalRoot(dir string) bool {
	if a.proj == nil {
		return false
	}
	lt, ok := a.proj.T.(*transport.Local)
	return ok && filepath.Clean(lt.RootAbs()) == filepath.Clean(dir)
}

// openLaunchFiles opens each absolute local file that relativizes
// into the current project root. Relative paths never leave this
// layer: they go through the transport's own URI round-trip, the
// same channel as LSP locations.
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
