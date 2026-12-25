package app

import (
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
	"vsgo/internal/launch"
	"vsgo/internal/transport"
)

// OpenLaunchPaths applies a classified launch (main.go's
// classifyLaunchPaths: an absolute local project dir, "" for none,
// plus absolute local files), routed by single-window ownership:
// an owned folder/file focuses its owner window; an unowned file
// with no containing project opens read-only in the active window.
func (a *App) OpenLaunchPaths(projectDir string, files []string) {
	a.OpenLaunchPathsAt(projectDir, files, nil)
}

// OpenLaunchPathsAt is OpenLaunchPaths plus 0-based landings keyed
// by absolute file path (from file:line[:col] launches).
func (a *App) OpenLaunchPathsAt(projectDir string, files []string, pos map[string]editor.Pos) {
	a.openLaunchRouted(projectDir, files, false, pos)
}

// OpenLaunchPathsNewWindow is OpenLaunchPaths forced into a new window.
func (a *App) OpenLaunchPathsNewWindow(projectDir string, files []string) {
	a.OpenLaunchPathsNewWindowAt(projectDir, files, nil)
}

// OpenLaunchPathsNewWindowAt is OpenLaunchPathsNewWindow plus
// landings keyed by absolute file path.
func (a *App) OpenLaunchPathsNewWindowAt(projectDir string, files []string, pos map[string]editor.Pos) {
	a.openLaunchRouted(projectDir, files, true, pos)
}

// seedPendingFilePos merges launch landings into the pending queue
// openLaunchFiles consumes.
func (a *App) seedPendingFilePos(pos map[string]editor.Pos) {
	if len(pos) == 0 {
		return
	}
	if a.pendingFilePos == nil {
		a.pendingFilePos = map[string]editor.Pos{}
	}
	for f, p := range pos {
		a.pendingFilePos[f] = p
	}
}

// takePendingFilePos consumes the landing for abs; the zero landing
// (1:1) needs no goto and yields nil.
func (a *App) takePendingFilePos(abs string) *editor.Pos {
	p, ok := a.pendingFilePos[abs]
	if !ok {
		return nil
	}
	delete(a.pendingFilePos, abs)
	if p.Line == 0 && p.Col == 0 {
		return nil
	}
	return &p
}

func (a *App) openLaunchRouted(projectDir string, files []string, newWindow bool, pos map[string]editor.Pos) {
	// -n always mints a second window once this process has a live
	// window; a fresh first launch (no orchestrator entries yet) opens
	// normally because it is already the new window.
	if newWindow && a.orchestrator != nil && a.orchestrator.len() > 0 {
		na := a.Orchestrator().openWindow(a).app
		na.OpenLaunchPathsAt(projectDir, files, pos)
		return
	}
	fresh := a.proj == nil && !a.restoredLast
	if fresh {
		a.seedPendingFilePos(pos)
		a.openLaunchPathsLocal(projectDir, files)
		return
	}
	target := a.ActiveOrSelf()
	if projectDir != "" {
		key := localSessionKey(projectDir)
		if owner := target.ownerAppForKey(key); owner != nil && owner != target {
			target.Orchestrator().activateSlot(owner.slotID())
			owner.activateBundleByKey(key)
			owner.seedPendingFilePos(pos)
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
				owner.seedPendingFilePos(pos)
				owner.openLaunchFiles(files)
				return
			}
			break
		}
	}
	if projectDir == "" && len(files) > 0 && !contained && target.proj != nil {
		target.seedPendingFilePos(pos)
		for _, f := range files {
			d := target.openExternalAbs(f)
			if d != nil {
				if p := target.takePendingFilePos(f); p != nil {
					target.markPendingGoto(d.Rel, *p, target.focusedGroupPeek())
					if st := target.focusedEditorStateFor(d); st != nil {
						st.GoTo(*p)
					}
				}
			}
		}
		return
	}
	target.seedPendingFilePos(pos)
	target.openLaunchPathsLocal(projectDir, files)
}

// openDroppedPaths routes files and folders dropped from the OS onto
// a window: a dropped directory opens or focuses its project; dropped
// files open in their owning project, as read-only externals in this
// window when no project owns them, or through the editor-only path
// from the welcome screen.
func (a *App) openDroppedPaths(paths []string) {
	var clean []string
	seen := map[string]bool{}
	for _, p := range paths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			continue
		}
		abs = filepath.Clean(abs)
		key := abs
		if caseInsensitiveLocalFS() {
			key = strings.ToLower(abs)
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		clean = append(clean, abs)
	}
	if len(clean) == 0 {
		return
	}
	t := launch.ClassifyPaths(launch.Flags{Paths: clean}, ".", launch.StatPath)
	if t.ProjectDir != "" {
		key := localSessionKey(t.ProjectDir)
		if owner := a.ownerAppForKey(key); owner != nil && owner != a {
			a.Orchestrator().activateSlot(owner.slotID())
			owner.activateBundleByKey(key)
			owner.openLaunchFiles(t.Files)
			return
		}
		if a.isEditorOnly() && a.proj != nil {
			a.openProjectLocal(t.ProjectDir)
			a.openLaunchFiles(t.Files)
			return
		}
		a.openLaunchPathsLocal(t.ProjectDir, t.Files)
		return
	}
	if len(t.Files) == 0 {
		return
	}
	if a.proj == nil {
		a.OpenFileOnlyLaunch(t.Files, false)
		return
	}
	var local, external []string
	routedByOwner := map[*App][]string{}
	var ownerOrder []*App
	for _, f := range t.Files {
		if a.bundleKeyForAbsFileIn(f) != "" {
			local = append(local, f)
			continue
		}
		if owner := a.ownerForAbsFile(f); owner != nil && owner != a {
			if _, ok := routedByOwner[owner]; !ok {
				ownerOrder = append(ownerOrder, owner)
			}
			routedByOwner[owner] = append(routedByOwner[owner], f)
			continue
		}
		external = append(external, f)
	}
	if len(local) > 0 {
		a.openLaunchFiles(local)
	}
	for _, owner := range ownerOrder {
		files := routedByOwner[owner]
		a.Orchestrator().activateSlot(owner.slotID())
		owner.activateBundleByKey(owner.bundleKeyForAbsFile(files[0]))
		owner.openLaunchFiles(files)
	}
	for _, f := range external {
		a.openExternalAbs(f)
	}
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

func caseInsensitiveLocalFS() bool {
	return transport.CaseInsensitiveLocalFS()
}

func pathContainsAbs(root, abs string) bool {
	r := filepath.Clean(root)
	f := filepath.Clean(abs)
	if caseInsensitiveLocalFS() {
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
	if caseInsensitiveLocalFS() {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

// normalizeLocalRootKey is sameLocalRootPath's key form: Clean, and
// lowercased on Windows/macOS (EqualFold's twin for map keys).
func normalizeLocalRootKey(p string) string {
	c := filepath.Clean(p)
	if caseInsensitiveLocalFS() {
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
		a.openRel(existingFoldRel(a.bufs, rel), a.takePendingFilePos(f), false)
	}
}

// existingFoldRel returns an open doc's rel when rel spells the same
// local path in another case on Windows: buffers key docs by rel, so a
// launch that spells a name differently must land on the open doc
// instead of opening a twin with its own undo history and saves.
func existingFoldRel(bufs *buffers.Manager, rel string) string {
	if !caseInsensitiveLocalFS() || bufs == nil {
		return rel
	}
	for _, d := range bufs.Docs() {
		if d.Rel != rel && strings.EqualFold(d.Rel, rel) {
			return d.Rel
		}
	}
	return rel
}
