package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"vsgo/internal/procutil"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/bg"
	"vsgo/internal/buffers"
	"vsgo/internal/locales"
	"vsgo/internal/transport"
	"vsgo/internal/workspace"
)

// fileContextMenu is the explorer tree's right-click menu for a node
func (a *App) fileContextMenu(m *ui.Menu, n workspace.Node) {
	if !n.IsDir {
		m.Item("Open").OnClick(func() { a.openRel(n.Rel, nil, false) })
		m.Item("Open to the Side").OnClick(func() { a.openFileToSide(n.Rel) })
		if a.gitState != nil && a.gitState.status != nil {
			if st := a.gitState.status.Peek(); st != nil && st.Files[n.Rel].Conflict {
				m.Item("Show 3-Way Conflict").OnClick(func() { a.openConflictDiff(n.Rel) })
			}
		}
		m.Item("Reveal in Explorer").OnClick(func() { a.revealRel(n.Rel) })
		m.Item(a.languageMenuLabel(n.Rel)).OnClick(func() { a.openLanguagePicker(n.Rel) })
		m.Separator()
	}
	m.Item("Copy Path").OnClick(func() { a.copyText(a.proj.T.RelToAbs(n.Rel)) })
	m.Item("Copy Relative Path").OnClick(func() { a.copyText(n.Rel) })
	if _, isLocal := a.proj.T.(*transport.Local); isLocal {
		m.Item(osRevealMenuLabel(runtime.GOOS)).OnClick(func() { a.revealInOSFileManager(n.Rel) })
	}
	m.Separator()
	dir := n.Rel
	if !n.IsDir {
		dir = path.Dir(n.Rel)
	}
	m.Item("New File…").OnClick(func() { a.promptNewFile(dir) })
	m.Item("New Folder…").OnClick(func() { a.promptNewFolder(dir) })
	if n.Rel != "." {
		m.Separator()
		m.Item("Copy").OnClick(func() { a.copyTreeNode(n) })
		if len(a.treeClipRels) > 0 {
			m.Item("Paste").OnClick(func() { a.pasteTreeIntoDir(dir) })
		}
		if a.treeMulti == nil || a.treeMulti.PeekLen() <= 1 || n.Rel == a.effectiveTreeAnchor() {
			m.Item("Rename…").OnClick(func() { a.startTreeRename(n) })
		}
		delLabel := "Delete"
		if a.treeMulti != nil && a.treeMulti.PeekLen() > 1 && a.treeMulti.PeekHas(n.Rel) {
			delLabel = fmt.Sprintf("Delete %d Items", a.treeMulti.PeekLen())
		}
		m.Item(delLabel).OnClick(func() { a.deleteNode(n) })
	}
}

func (a *App) copyText(text string) {
	ui.Current().Clipboard().SetText(text)
	a.toastMsg(locales.ToastFileCopied())
}

func osRevealMenuLabel(goos string) string {
	switch goos {
	case "windows":
		return "Reveal in File Explorer"
	case "darwin":
		return "Reveal in Finder"
	default:
		return "Open Containing Folder"
	}
}

func (a *App) revealInOSFileManager(rel string) {
	if a.proj == nil || a.proj.T == nil {
		return
	}
	abs := a.proj.T.RelToAbs(rel)
	name, args := revealCommandFor(runtime.GOOS, abs)
	if err := startRevealCmd(name, args...); err != nil {
		a.toastError(locales.ToastRevealPathError(abs, err.Error()))
	}
}

// copyActiveFilePath copies the active doc's absolute (or, when
// relative, project-relative) path; external/untitled docs have none.
func (a *App) copyActiveFilePath(relative bool) {
	d := a.activeDoc()
	if d == nil || d.External() || d.Untitled() {
		a.toastMsg(locales.ToastNoActiveFileToCopy())
		return
	}
	if relative {
		a.copyText(d.Rel)
		return
	}
	if a.proj == nil || a.proj.T == nil {
		a.toastMsg(locales.ToastNoActiveFileToCopy())
		return
	}
	a.copyText(a.proj.T.RelToAbs(d.Rel))
}

// revealActiveInOSFileManager reveals the active doc in the OS file
// manager; external/untitled/remote docs have no local path to reveal.
func (a *App) revealActiveInOSFileManager() {
	d := a.activeDoc()
	if d == nil || a.proj == nil || a.proj.T == nil || d.External() || d.Untitled() {
		a.toastMsg(locales.ToastCannotRevealInOsFileManager())
		return
	}
	if _, isLocal := a.proj.T.(*transport.Local); !isLocal {
		a.toastMsg(locales.ToastCannotRevealInOsFileManager())
		return
	}
	a.revealInOSFileManager(d.Rel)
}

func (a *App) copyTreeSelection() bool {
	nodes := a.treeSelectedNodes()
	if len(nodes) == 0 {
		return false
	}
	rels := make([]string, 0, len(nodes))
	for _, n := range nodes {
		if n.Rel != "" && n.Rel != "." {
			rels = append(rels, n.Rel)
		}
	}
	if len(rels) == 0 {
		return false
	}
	a.treeClipRels = rels
	a.toastMsg(locales.ToastFileCopied())
	return true
}

func (a *App) copyTreeNode(n workspace.Node) {
	if a.treeMulti != nil && a.treeMulti.PeekLen() > 1 && a.treeMulti.PeekHas(n.Rel) {
		a.copyTreeSelection()
		return
	}
	if n.Rel == "" || n.Rel == "." {
		return
	}
	a.treeClipRels = []string{n.Rel}
	a.toastMsg(locales.ToastFileCopied())
}

func (a *App) pasteTreeSelection() bool {
	if len(a.treeClipRels) == 0 {
		return false
	}
	a.pasteTreeIntoDir(a.treeTargetDir())
	return true
}

// uniqueCopyRel picks a non-colliding copy target under dstDir ("a copy.go", "a copy 2.go", ...).
func uniqueCopyRel(t transport.Transport, dstDir, base string, isDir bool) (string, error) {
	ext := ""
	stem := base
	if !isDir {
		if i := strings.LastIndex(base, "."); i > 0 {
			stem, ext = base[:i], base[i:]
		}
	}
	cand, err := joinRel(dstDir, base)
	if err != nil {
		return "", err
	}
	if _, serr := t.Stat(cand); serr != nil {
		return cand, nil
	}
	for n := 1; n < 1000; n++ {
		name := stem + " copy" + ext
		if n > 1 {
			name = fmt.Sprintf("%s copy %d%s", stem, n, ext)
		}
		cand, err = joinRel(dstDir, name)
		if err != nil {
			return "", err
		}
		if _, serr := t.Stat(cand); serr != nil {
			return cand, nil
		}
	}
	return "", fmt.Errorf("too many copies of %s", base)
}

func copyRelRecursive(t transport.Transport, srcRel, dstRel string, depth int) error {
	if depth > 32 {
		return fmt.Errorf("copy depth limit exceeded at %s", srcRel)
	}
	info, err := t.Stat(srcRel)
	if err != nil {
		return err
	}
	if !info.IsDir {
		data, err := t.Read(srcRel)
		if err != nil {
			return err
		}
		return t.Write(dstRel, data)
	}
	if dstRel == srcRel || strings.HasPrefix(dstRel, srcRel+"/") {
		return fmt.Errorf("cannot copy folder %s into itself", srcRel)
	}
	if err := t.MkdirAll(dstRel); err != nil {
		return err
	}
	entries, err := t.List(srcRel)
	if err != nil {
		return err
	}
	for _, e := range entries {
		childSrc, err := joinRel(srcRel, e.Name)
		if err != nil {
			return err
		}
		childDst, err := joinRel(dstRel, e.Name)
		if err != nil {
			return err
		}
		if err := copyRelRecursive(t, childSrc, childDst, depth+1); err != nil {
			return err
		}
	}
	return nil
}

func (a *App) pasteTreeIntoDir(dstDir string) {
	if a.proj == nil || a.proj.T == nil || len(a.treeClipRels) == 0 {
		return
	}
	sources := append([]string(nil), a.treeClipRels...)
	t, bundle := a.proj.T, a.activeBundle
	runPaste := func() ([]string, error) {
		var created []string
		for _, src := range sources {
			info, err := t.Stat(src)
			if err != nil {
				return created, err
			}
			dst, err := uniqueCopyRel(t, dstDir, path.Base(src), info.IsDir)
			if err != nil {
				return created, err
			}
			if err := copyRelRecursive(t, src, dst, 0); err != nil {
				return created, err
			}
			created = append(created, dst)
		}
		return created, nil
	}
	finish := func(created []string, err error) {
		if !a.bundleIsActive(bundle) || a.proj == nil || a.proj.T != t {
			return
		}
		if len(created) > 0 {
			a.invalidateTree()
			if dstDir != "" && dstDir != "." {
				a.treeOpen.Add(dstDir)
			}
			last := created[len(created)-1]
			a.revealGuard = true
			a.treeSel.Set(last)
			a.seedTreeMulti(last)
			a.revealGuard = false
			a.saveSessionSoon()
		}
		if err != nil {
			a.toastError(err.Error())
		}
	}
	if _, isLocal := t.(*transport.Local); !isLocal {
		bg.Go(func() {
			created, err := runPaste()
			a.postRun(func() { finish(created, err) })
		})
		return
	}
	created, err := runPaste()
	finish(created, err)
}

// invalidateTree drops cached listings and re-renders the tree.
func (a *App) invalidateTree() {
	a.dirPrefetching = nil
	if a.proj != nil {
		a.proj.Invalidate()
		if a.remoteHost != nil && a.remoteHost.Peek() != "" {
			a.prefetchTree(a.gitCtx(), a.proj)
		}
	}
	a.rootsVersion.Update(func(v int) int { return v + 1 })
	a.pruneTreeMulti()
}

// joinRel joins dir+name as a clean project-relative slash path.
func joinRel(dir, name string) (string, error) {
	joined := strings.Trim(name, "/")
	if dir != "." && dir != "" {
		joined = dir + "/" + joined
	}
	return transport.CleanRel(joined)
}

// treeTargetDir is the directory a toolbar "New File/Folder" lands in:
// the selected tree folder, the folder of the selected file, or the
func (a *App) treeTargetDir() string {
	sel := a.effectiveTreeAnchor()
	if sel == "" || a.proj == nil {
		return "."
	}
	if n, ok := a.proj.Find(sel); ok {
		if n.IsDir {
			return n.Rel
		}
		if d := path.Dir(n.Rel); d != "" && d != "/" {
			return d
		}
	}
	return "."
}

// newInPromptTitle names the target directory for the
// create prompts: "New File in src/" vs plain "New File" at root.
func newInPromptTitle(kind, dir string) string {
	if dir == "" || dir == "." {
		return kind
	}
	return kind + " in " + strings.TrimSuffix(dir, "/") + "/"
}

func (a *App) promptNewFile(dir string) {
	a.openPrompt(newInPromptTitle("New File", dir), "", func(name string) {
		if name == "" || a.proj == nil || a.proj.T == nil {
			return
		}
		rel, err := joinRel(dir, name)
		if err != nil {
			a.toastMsg(err.Error())
			return
		}
		t, bundle := a.proj.T, a.activeBundle
		if _, isLocal := t.(*transport.Local); !isLocal {
			bg.Go(func() {
				msg, ok := "", true
				if _, err := t.Stat(rel); err == nil {
					msg, ok = locales.ToastFileAlreadyExists(rel), false
				} else if p := path.Dir(rel); p != "." {
					if err := t.MkdirAll(p); err != nil {
						msg, ok = err.Error(), false
					}
				}
				if ok {
					if err := t.Write(rel, []byte{}); err != nil {
						msg, ok = err.Error(), false
					}
				}
				a.postRun(func() {
					if !a.bundleIsActive(bundle) || a.proj == nil || a.proj.T != t {
						return
					}
					if !ok {
						a.toastMsg(msg)
						return
					}
					a.invalidateTree()
					if dir != "." {
						a.treeOpen.Add(dir)
					}
					a.openRel(rel, nil, false)
				})
			})
			return
		}
		if _, err := t.Stat(rel); err == nil {
			a.toastMsg(locales.ToastFileAlreadyExists(rel))
			return
		}
		if p := path.Dir(rel); p != "." {
			if err := t.MkdirAll(p); err != nil {
				a.toastMsg(err.Error())
				return
			}
		}
		if err := t.Write(rel, []byte{}); err != nil {
			a.toastMsg(err.Error())
			return
		}
		a.invalidateTree()
		if dir != "." {
			a.treeOpen.Add(dir)
		}
		a.openRel(rel, nil, false)
	})
}

func (a *App) promptNewFolder(dir string) {
	a.openPrompt(newInPromptTitle("New Folder", dir), "", func(name string) {
		if name == "" || a.proj == nil || a.proj.T == nil {
			return
		}
		rel, err := joinRel(dir, name)
		if err != nil {
			a.toastMsg(err.Error())
			return
		}
		t, bundle := a.proj.T, a.activeBundle
		if _, isLocal := t.(*transport.Local); !isLocal {
			bg.Go(func() {
				err := t.MkdirAll(rel)
				a.postRun(func() {
					if !a.bundleIsActive(bundle) || a.proj == nil || a.proj.T != t {
						return
					}
					if err != nil {
						a.toastMsg(err.Error())
						return
					}
					a.invalidateTree()
					if dir != "." {
						a.treeOpen.Add(dir)
					}
					a.treeOpen.Add(rel)
					a.saveSessionSoon()
				})
			})
			return
		}
		if err := t.MkdirAll(rel); err != nil {
			a.toastMsg(err.Error())
			return
		}
		a.invalidateTree()
		if dir != "." {
			a.treeOpen.Add(dir)
		}
		a.treeOpen.Add(rel)
		a.saveSessionSoon()
	})
}

func (a *App) ensureTreeRenameSigs() {
	if a.treeRenameRel == nil {
		a.treeRenameRel = ui.NewSignal("")
	}
	if a.treeRenameInput == nil {
		a.treeRenameInput = ui.NewSignal("")
	}
	if a.treeSel == nil {
		a.treeSel = ui.NewSignal("")
	}
}

// startTreeRename begins an inline rename of n in the explorer row:
// the row swaps its label for an input seeded with the base name.
func (a *App) startTreeRename(n workspace.Node) {
	if n.Rel == "" || n.Rel == "." {
		return
	}
	a.ensureTreeRenameSigs()
	a.revealGuard = true
	a.treeSel.Set(n.Rel)
	a.revealGuard = false
	a.treeAnchor = n.Rel
	a.treeRenameInput.Set(path.Base(n.Rel)) // compact rows join the chain in Name
	a.treeRenameRel.Set(n.Rel)
}

func (a *App) cancelTreeRename() {
	if a.treeRenameInput != nil {
		a.treeRenameInput.Set("")
	}
	if a.treeRenameRel != nil {
		a.treeRenameRel.Set("")
	}
	if a.treeEl != nil {
		a.treeEl.Focus()
	}
}

// commitTreeRename applies the inline input to the renaming node.
func (a *App) commitTreeRename() {
	if a.treeRenameRel == nil || a.treeRenameInput == nil {
		return
	}
	rel := a.treeRenameRel.Peek()
	if rel == "" || a.proj == nil {
		a.cancelTreeRename()
		return
	}
	name := a.treeRenameInput.Peek()
	a.cancelTreeRename()
	if n, ok := a.proj.Find(rel); ok {
		a.applyTreeRename(n, name)
	}
}

// treeRenameMap maps a rel at or under oldRoot to its post-rename rel.
func treeRenameMap(oldRoot, newRoot, rel string) string {
	if rel == oldRoot {
		return newRoot
	}
	if strings.HasPrefix(rel, oldRoot+"/") {
		return newRoot + strings.TrimPrefix(rel, oldRoot)
	}
	return rel
}

// applyTreeRename renames n to name in its parent directory: dirty
// open docs refuse it; clean ones are rekeyed in place (same Doc,
// Buffer and State) so cursor, scroll, undo and diagnostics survive.
func (a *App) applyTreeRename(n workspace.Node, name string) {
	name = strings.TrimSpace(name)
	if name == "" || name == n.Name || a.proj == nil || a.proj.T == nil {
		return
	}
	newRel, err := joinRel(path.Dir(n.Rel), name)
	if err != nil {
		a.toastMsg(err.Error())
		return
	}
	a.applyTreeRenameTo(n, newRel)
}

// applyTreeRenameTo is the shared rename core: disk rename first,
// then doc rekey/LSP/watch/tree migration onto newRel.
func (a *App) applyTreeRenameTo(n workspace.Node, newRel string) {
	if a.proj == nil || a.proj.T == nil || n.Rel == "" || n.Rel == "." {
		return
	}
	if newRel == n.Rel {
		return
	}
	// Collect affected docs in open order (stable) and refuse the
	// whole rename before touching disk when any check fails.
	var affected []*buffers.Doc
	if a.bufs != nil {
		for _, d := range a.bufs.Docs() {
			mapped := treeRenameMap(n.Rel, newRel, d.Rel)
			if mapped == d.Rel {
				continue
			}
			if d.Buffer != nil && d.Buffer.Modified() {
				a.toastMsg(locales.ToastFileSaveBeforeRename())
				return
			}
			if buffers.IsImagePath(mapped) != d.IsImage || buffers.IsBinaryPath(mapped) != d.IsBinary {
				a.toastMsg(locales.ToastFileCannotRenameType())
				return
			}
			if _, taken := a.bufs.Get(mapped); taken {
				a.toastMsg(locales.ToastFileAlreadyOpen(mapped))
				return
			}
			affected = append(affected, d)
		}
	}
	lw := a.watcher
	var watchSnap subtreeWatchSnapshot
	if lw != nil {
		watchSnap = lw.snapshotSubtree(n.Rel)
		lw.unwatchSubtree(n.Rel)
	}
	restoreWatches := func() {
		lw.restoreSubtree(watchSnap)
	}
	t, bundle := a.proj.T, a.activeBundle
	applyRename := func() {
		// Rekey each affected doc in place: didClose the old URI,
		// then Track under the new URI (its sync loop didOpens).
		var rekeyed []*buffers.Doc
		for _, d := range affected {
			oldRel := d.Rel
			if a.bufs == nil {
				break
			}
			if cur, ok := a.bufs.Get(oldRel); !ok || cur != d {
				continue // closed during a remote rename
			}
			mapped := treeRenameMap(n.Rel, newRel, oldRel)
			trackable := !d.IsImage && !d.IsBinary && !d.External() && !d.Truncated
			oldURI := d.URI()
			if trackable && a.lspm != nil {
				a.lspm.Untrack(oldURI)
			}
			if _, rerr := a.bufs.Rekey(oldRel, mapped); rerr != nil {
				if trackable && a.lspm != nil {
					a.lspm.Track(d) // restore tracking at the old URI
				}
				a.toastMsg(locales.ToastRenameError(rerr.Error()))
				continue
			}
			if trackable && a.lspm != nil {
				a.lspm.Track(d)
			}
			delete(a.wired, oldRel)
			a.wireEditor(d)
			rekeyed = append(rekeyed, d)
		}
		a.rekeyRelReferences(n.Rel, newRel)
		if a.treeOpen != nil {
			var moved []string
			for _, dir := range a.treeOpen.PeekKeys() {
				if treeRenameMap(n.Rel, newRel, dir) != dir {
					moved = append(moved, dir)
				}
			}
			for _, dir := range moved {
				a.treeOpen.Delete(dir)
				a.treeOpen.Add(treeRenameMap(n.Rel, newRel, dir))
			}
		}
		if a.treeMulti != nil {
			var moved []string
			for _, rel := range a.treeMulti.PeekKeys() {
				if treeRenameMap(n.Rel, newRel, rel) != rel {
					moved = append(moved, rel)
				}
			}
			for _, rel := range moved {
				a.treeMulti.Delete(rel)
				a.treeMulti.Add(treeRenameMap(n.Rel, newRel, rel))
			}
		}
		if a.treeAnchor != "" {
			a.treeAnchor = treeRenameMap(n.Rel, newRel, a.treeAnchor)
		}
		a.invalidateTree()
		if p := path.Dir(newRel); p != "." {
			a.treeOpen.Add(p)
		}
		a.syncWatches()
		a.revealGuard = true
		a.treeSel.Set(newRel)
		a.revealGuard = false
		if a.bufs != nil {
			a.tabs.Set(a.bufs.Docs())
		}
		for _, d := range rekeyed {
			if !d.IsImage && !d.Truncated {
				a.attachBase(d)
			}
		}
		a.syncFocusedTabState()
		a.saveSessionSoon()
	}
	if _, isLocal := t.(*transport.Local); !isLocal {
		bg.Go(func() {
			rerr := t.Rename(n.Rel, newRel)
			a.postRun(func() {
				if !a.bundleIsActive(bundle) || a.proj == nil || a.proj.T != t {
					restoreWatches()
					return
				}
				if rerr != nil {
					restoreWatches()
					a.toastMsg(locales.ToastRenameError(rerr.Error()))
					return
				}
				applyRename()
			})
		})
		return
	}
	if err := t.Rename(n.Rel, newRel); err != nil {
		restoreWatches()
		a.toastMsg(locales.ToastRenameError(err.Error()))
		return
	}
	applyRename()
}

// moveNodeToDir moves n into dirRel under its own basename via the
// rename core. Validation toasts here so drag release and tests share
// one refusal path; a silent (empty-reason) refusal is a no-op.
func (a *App) moveNodeToDir(n workspace.Node, dirRel string) bool {
	if reason, ok := a.validateTreeMove(n, dirRel); !ok {
		if reason != "" {
			a.toastMsg(reason)
		}
		return false
	}
	newRel, err := joinRel(dirRel, path.Base(n.Rel))
	if err != nil {
		a.toastMsg(err.Error())
		return false
	}
	t, bundle := a.proj.T, a.activeBundle
	if _, isLocal := t.(*transport.Local); !isLocal {
		bg.Go(func() {
			_, serr := t.Stat(newRel)
			a.postRun(func() {
				if !a.bundleIsActive(bundle) || a.proj == nil || a.proj.T != t {
					return
				}
				if serr == nil {
					a.toastMsg(locales.ToastFileAlreadyExistsInFolder(path.Base(newRel)))
					return
				}
				a.applyTreeRenameTo(n, newRel)
			})
		})
		return true
	}
	a.applyTreeRenameTo(n, newRel)
	return true
}

// rekeyRelReferences migrates every App-side rel reference at or under
// oldRoot to newRoot: group tabs (file/diff/md preview; commit diffs
// stay historical), secondary states, preview flags, pending jumps,
// per-rel caches and stacks. Doc pointers themselves are rekeyed by
// buffers.Rekey before this runs.
func (a *App) rekeyRelReferences(oldRoot, newRoot string) {
	mapRel := func(rel string) string { return treeRenameMap(oldRoot, newRoot, rel) }
	if a.tabDrag != nil && mapRel(a.tabDrag.Tab.Rel) != a.tabDrag.Tab.Rel && a.tabDrag.Tab.Kind != tabCommitDiff {
		a.cancelTabDrag()
	}
	walkGroups(a.layout, func(g *editorGroup) {
		changed := false
		for i, t := range g.Tabs {
			if t.Kind == tabCommitDiff {
				continue
			}
			nt := mapRel(t.Rel)
			if nt == t.Rel {
				continue
			}
			var ntTab groupTab
			switch t.Kind {
			case tabDiff:
				ntTab = diffGroupTab(nt)
			case tabConflictDiff:
				ntTab = conflictGroupTab(nt)
			case tabMDPreview:
				ntTab = markdownPreviewGroupTab(nt)
			default:
				ntTab = fileGroupTab(nt)
			}
			g.Tabs[i] = ntTab
			changed = true
			if ds, ok := g.Diffs[t.ID]; ok {
				delete(g.Diffs, t.ID)
				g.Diffs[ntTab.ID] = ds
			}
			if cv, ok := g.Conflicts[t.ID]; ok {
				delete(g.Conflicts, t.ID)
				if g.Conflicts == nil {
					g.Conflicts = map[string]*conflictViewState{}
				}
				g.Conflicts[ntTab.ID] = cv
			}
			if v, ok := g.Loading[t.ID]; ok {
				delete(g.Loading, t.ID)
				g.Loading[ntTab.ID] = v
			}
			if v, ok := g.DiffGen[t.ID]; ok {
				delete(g.DiffGen, t.ID)
				g.DiffGen[ntTab.ID] = v
			}
			if a.tabChips != nil {
				delete(a.tabChips[g.ID], t.ID)
			}
			if a.tabTitles != nil {
				delete(a.tabTitles[g.ID], t.ID)
			}
			if g.Active != nil && g.Active.Peek() == t.ID {
				g.Active.Set(ntTab.ID)
			}
			if st := g.States[t.Rel]; st != nil {
				if st.Label == t.Rel {
					st.Label = nt
				}
				delete(g.States, t.Rel)
				g.States[nt] = st
			}
			if g.Preview != nil && g.Preview.Peek() == t.Rel {
				g.Preview.Set(nt)
			}
		}
		if g.Preview != nil {
			if np := mapRel(g.Preview.Peek()); np != g.Preview.Peek() {
				g.Preview.Set(np)
				changed = true
			}
		}
		if ns := mapRel(g.shownRel); ns != g.shownRel {
			g.shownRel = ns
			changed = true
		}
		if changed {
			g.bump()
		}
	})
	for rel, gid := range a.primaryGroup {
		if nr := mapRel(rel); nr != rel {
			delete(a.primaryGroup, rel)
			a.primaryGroup[nr] = gid
		}
	}
	for rel, p := range a.pendingGoto {
		if nr := mapRel(rel); nr != rel {
			delete(a.pendingGoto, rel)
			a.pendingGoto[nr] = p
		}
	}
	a.previewRel = mapRel(a.previewRel)
	a.lastPressRel = mapRel(a.lastPressRel)
	a.langTargetRel = mapRel(a.langTargetRel)
	a.autoSaveRel = mapRel(a.autoSaveRel)
	for rel, ov := range a.langOverrides {
		if nr := mapRel(rel); nr != rel {
			delete(a.langOverrides, rel)
			a.langOverrides[nr] = ov
		}
	}
	for rel, v := range a.warnedLarge {
		if nr := mapRel(rel); nr != rel {
			delete(a.warnedLarge, rel)
			a.warnedLarge[nr] = v
		}
	}
	for rel, syms := range a.docSyms {
		if nr := mapRel(rel); nr != rel {
			delete(a.docSyms, rel)
			a.docSyms[nr] = syms
		}
	}
	if a.docSymsRequested != nil {
		for rel := range a.docSymsRequested {
			if nr := mapRel(rel); nr != rel {
				delete(a.docSymsRequested, rel)
				a.docSymsRequested[nr] = true
			}
		}
	}
	for i, rel := range a.mru {
		a.mru[i] = mapRel(rel)
	}
	for i, rel := range a.closedStack {
		a.closedStack[i] = mapRel(rel)
	}
	for i := range a.backStack {
		a.backStack[i].rel = mapRel(a.backStack[i].rel)
	}
	for i := range a.fwdStack {
		a.fwdStack[i].rel = mapRel(a.fwdStack[i].rel)
	}
	for k, e := range a.imageCache {
		if nr := mapRel(k.rel); nr != k.rel {
			delete(a.imageCache, k)
			k.rel = nr
			a.imageCache[k] = e
		}
	}
	if b := a.activeBundle; b != nil {
		b.baseMu.Lock()
		type baseMove struct {
			from, to string
			e        remoteBaseEntry
		}
		var moves []baseMove
		for rel, e := range b.baseCache {
			if nr := mapRel(rel); nr != rel {
				moves = append(moves, baseMove{rel, nr, e})
			}
		}
		for _, mv := range moves {
			delete(b.baseCache, mv.from)
			if _, taken := b.baseCache[mv.to]; !taken {
				b.baseCache[mv.to] = mv.e
			}
		}
		b.baseMu.Unlock()
	}
	if a.gitState != nil {
		if nr := mapRel(a.gitState.sel.Peek()); nr != a.gitState.sel.Peek() {
			a.gitState.sel.Set(nr)
		}
		if nr := mapRel(a.gitState.blameRel.Peek()); nr != a.gitState.blameRel.Peek() {
			a.gitState.blameRel.Set(nr)
		}
		a.gitState.blameInlayRel = mapRel(a.gitState.blameInlayRel)
	}
	if a.problemSel != nil {
		sel := a.problemSel.Peek()
		for _, pfx := range []string{"h:", "p:"} {
			if !strings.HasPrefix(sel, pfx) {
				continue
			}
			rest := strings.TrimPrefix(sel, pfx)
			if nr := mapRel(rest); nr != rest {
				a.problemSel.Set(pfx + nr)
			} else if strings.HasPrefix(rest, oldRoot+":") {
				// p:<rel>:<start>:<i> with rel == oldRoot.
				a.problemSel.Set(pfx + newRoot + strings.TrimPrefix(rest, oldRoot))
			}
			break
		}
	}
}

func supportsRecycleBinOn(isLocal bool, goos string) bool {
	return isLocal && goos == "windows"
}

func supportsRecycleBin(isLocal bool) bool {
	return supportsRecycleBinOn(isLocal, runtime.GOOS)
}

func deleteConfirmMessage(rel string, canRecycle bool) string {
	if canRecycle {
		return locales.DialogMoveToRecycleBin(rel)
	}
	return locales.DialogDeletePermanentlyConfirm(rel)
}

func deleteConfirmMessageRemote(rel string) string {
	return locales.DialogMoveToTrash(rel)
}

// confirmPermanentDelete is asked only after a recycle failure; the
// file stays put until the user confirms here.
var confirmPermanentDelete = func(a *App, message string) bool {
	return confirmAction(a, message, locales.DialogDeletePermanently())
}

func (a *App) deleteLifecycleCtx(bundle *projectBundle, fallback context.Context) context.Context {
	if bundle != nil && bundle.ctx != nil {
		return bundle.ctx
	}
	if fallback != nil {
		return fallback
	}
	return a.rootContext()
}

func (a *App) deleteNode(n workspace.Node) {
	if a.treeMulti != nil && a.treeMulti.PeekLen() > 1 && a.treeMulti.PeekHas(n.Rel) {
		a.deleteSelected()
		return
	}
	a.deleteNodeSingle(n)
}

func (a *App) deleteNodeSingle(n workspace.Node) {
	if a.proj == nil {
		return
	}
	if a.bufs != nil {
		for _, d := range a.bufs.Docs() {
			if (d.Rel == n.Rel || strings.HasPrefix(d.Rel, n.Rel+"/")) && d.Buffer.Modified() {
				a.toastMsg(locales.ToastFileSaveOrCloseFirst())
				return
			}
		}
	}
	t := a.proj.T
	bundle := a.activeBundle
	_, isLocal := t.(*transport.Local)
	canRecycle := supportsRecycleBin(isLocal)
	confirmMsg := deleteConfirmMessage(n.Rel, canRecycle)
	if !canRecycle && !isLocal {
		confirmMsg = deleteConfirmMessageRemote(n.Rel)
	}
	if !confirmAction(a, confirmMsg, locales.DialogDelete()) {
		return
	}
	if a.bufs != nil {
		for _, d := range a.bufs.Docs() {
			if d.Rel == n.Rel || strings.HasPrefix(d.Rel, n.Rel+"/") {
				a.closeDocNow(d.Rel)
			}
		}
	}
	lw := a.watcher
	if bundle != nil && bundle.watcher != nil {
		lw = bundle.watcher
	}
	var watchSnap subtreeWatchSnapshot
	if lw != nil {
		watchSnap = lw.snapshotSubtree(n.Rel)
		lw.unwatchSubtree(n.Rel)
	}
	restoreWatches := func() { lw.restoreSubtree(watchSnap) }
	ctx := a.deleteLifecycleCtx(bundle, a.gitCtx())
	bg.Go(func() { a.performDeleteCaptured(ctx, t, bundle, n.Rel, n.IsDir, isLocal, canRecycle, restoreWatches) })
}

// deleteSelected deletes the current tree selection: one row keeps
// single-delete semantics, several rows go through deleteNodes.
func (a *App) deleteSelected() {
	nodes := a.treeSelectedNodes()
	switch {
	case len(nodes) == 0:
	case len(nodes) == 1:
		a.deleteNodeSingle(nodes[0])
	default:
		a.deleteNodes(nodes)
	}
}

func relAtOrUnder(rel, root string) bool {
	return rel == root || strings.HasPrefix(rel, root+"/")
}

// uncoveredTreeNodes sorts parents first and drops nodes a selected
// ancestor already covers.
func uncoveredTreeNodes(nodes []workspace.Node) []workspace.Node {
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].Rel < nodes[j].Rel })
	out := nodes[:0]
	for _, n := range nodes {
		covered := false
		for _, m := range out {
			if relAtOrUnder(n.Rel, m.Rel) {
				covered = true
				break
			}
		}
		if !covered {
			out = append(out, n)
		}
	}
	return out
}

// removeForDelete is the batch counterpart of performDeleteCaptured's
// core: recycle when supported, else permanent remove. There is no
// per-item fallback prompt; batch failures surface in one summary.
// A remote transport tries its trash first and falls back to a
// permanent remove only when no trash tool exists there.
func removeForDelete(ctx context.Context, t transport.Transport, rel string, isDir, canRecycle bool) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if t == nil {
		return fmt.Errorf("no project transport")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !canRecycle {
		if _, isLocal := t.(*transport.Local); isLocal {
			return t.Remove(rel)
		}
		rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		err := remoteTrash(rctx, t, rel, isDir)
		cancel()
		if errors.Is(err, errRemoteTrashUnavailable) {
			return t.Remove(rel)
		}
		return err
	}
	rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	err := recycleBin(rctx, t.RelToAbs(rel), isDir)
	cancel()
	return err
}

// deleteNodes removes every node under one confirmation. A failed
// item stays put with its watches restored; the rest still go and
// the failures are reported in a single summary toast.
func (a *App) deleteNodes(nodes []workspace.Node) {
	if a.proj == nil || len(nodes) == 0 {
		return
	}
	nodes = uncoveredTreeNodes(nodes)
	if len(nodes) == 0 {
		return
	}
	if len(nodes) == 1 {
		a.deleteNodeSingle(nodes[0])
		return
	}
	if a.bufs != nil {
		for _, d := range a.bufs.Docs() {
			if !d.Buffer.Modified() {
				continue
			}
			for _, n := range nodes {
				if relAtOrUnder(d.Rel, n.Rel) {
					a.toastMsg(locales.ToastFileSaveOrCloseFirst())
					return
				}
			}
		}
	}
	t := a.proj.T
	bundle := a.activeBundle
	_, isLocal := t.(*transport.Local)
	canRecycle := supportsRecycleBin(isLocal)
	msg := locales.DialogDeleteSelectedItems(strconv.Itoa(len(nodes)))
	for _, n := range nodes {
		if n.IsDir {
			msg += locales.DialogDeleteFoldersContents()
			break
		}
	}
	if !confirmAction(a, msg, locales.DialogDelete()) {
		return
	}
	if a.bufs != nil {
		for _, d := range a.bufs.Docs() {
			for _, n := range nodes {
				if relAtOrUnder(d.Rel, n.Rel) {
					a.closeDocNow(d.Rel)
					break
				}
			}
		}
	}
	lw := a.watcher
	if bundle != nil && bundle.watcher != nil {
		lw = bundle.watcher
	}
	type watchItem struct {
		rel  string
		snap subtreeWatchSnapshot
	}
	var snaps []watchItem
	if lw != nil {
		for _, n := range nodes {
			snaps = append(snaps, watchItem{n.Rel, lw.snapshotSubtree(n.Rel)})
			lw.unwatchSubtree(n.Rel)
		}
	}
	ctx := a.deleteLifecycleCtx(bundle, a.gitCtx())
	bg.Go(func() {
		var failed []string
		restore := func(rel string) {
			if lw == nil {
				return
			}
			for _, s := range snaps {
				if s.rel == rel {
					lw.restoreSubtree(s.snap)
					return
				}
			}
		}
		for i, n := range nodes {
			if err := removeForDelete(ctx, t, n.Rel, n.IsDir, canRecycle); err != nil {
				failed = append(failed, n.Rel)
				restore(n.Rel)
				if ctx.Err() != nil {
					for _, rest := range nodes[i+1:] {
						failed = append(failed, rest.Rel)
						restore(rest.Rel)
					}
					break
				}
			}
		}
		failedSet := map[string]bool{}
		for _, rel := range failed {
			failedSet[rel] = true
		}
		var gone []string
		for _, n := range nodes {
			if !failedSet[n.Rel] {
				gone = append(gone, n.Rel)
			}
		}
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			for _, rel := range gone {
				if a.treeMulti != nil {
					a.treeMulti.Delete(rel)
				}
				if a.treeAnchor == rel {
					a.treeAnchor = ""
				}
			}
			a.invalidateTree()
			a.refreshGitSoon()
			if len(failed) > 0 {
				a.toastMsg(locales.ToastDeletedItemsResult(strconv.Itoa(len(gone)), strconv.Itoa(len(nodes)), strings.Join(failed, ", ")))
			}
		})
	})
}

// performDelete is the direct-call seam (tests drive the
// recycle/fallback paths without a dialog): it captures the current
// transport, bundle and lifecycle ctx.
func (a *App) performDelete(rel string, isDir, isLocal bool) {
	var t transport.Transport
	if a.proj != nil {
		t = a.proj.T
	}
	var lw *localWatcher
	var watchSnap subtreeWatchSnapshot
	if isDir && a.watcher != nil {
		lw = a.watcher
		watchSnap = lw.snapshotSubtree(rel)
		lw.unwatchSubtree(rel)
	}
	var restoreWatches func()
	if lw != nil {
		restoreWatches = func() { lw.restoreSubtree(watchSnap) }
	}
	ctx := a.deleteLifecycleCtx(a.activeBundle, a.gitCtx())
	a.performDeleteCaptured(ctx, t, a.activeBundle, rel, isDir, isLocal, isLocal, restoreWatches)
}

// performDeleteCaptured runs against the captured project; a project
// switch must not let its tree/git refresh touch the new project.
// restore brings back the watches removed for the attempt when the
// delete is abandoned or fails; a successful delete leaves them off.
func (a *App) performDeleteCaptured(ctx context.Context, t transport.Transport, bundle *projectBundle, rel string, isDir, isLocal, canRecycle bool, restore func()) {
	if ctx == nil {
		ctx = a.deleteLifecycleCtx(bundle, a.gitCtx())
	}
	abandon := func() {
		if restore != nil {
			restore()
		}
	}
	done := func(err error) {
		if err != nil {
			abandon()
		}
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			if err != nil {
				a.toastMsg(locales.ToastDeleteError(err.Error()))
				return
			}
			a.invalidateTree()
			a.refreshGitSoon()
		})
	}
	if t == nil {
		done(fmt.Errorf("no project transport"))
		return
	}
	// askPermanentDelete toasts (when toast != "") on the UI thread,
	// then asks; the file stays put until the user confirms a
	// permanent remove.
	askPermanentDelete := func(message, toast string) {
		a.postRun(func() {
			if !a.bundleIsActive(bundle) || (bundle != nil && bundle.destroyed) || ctx.Err() != nil {
				abandon()
				return
			}
			if toast != "" {
				a.toastMsg(toast)
			}
			if !confirmPermanentDelete(a, message) {
				abandon()
				return
			}
			if !a.bundleIsActive(bundle) || (bundle != nil && bundle.destroyed) || ctx.Err() != nil {
				abandon()
				return
			}
			bg.Go(func() {
				if ctx.Err() != nil {
					abandon()
					return
				}
				rmCtx, rmCancel := context.WithTimeout(ctx, 30*time.Second)
				defer rmCancel()
				if rmCtx.Err() != nil {
					abandon()
					return
				}
				done(t.Remove(rel))
			})
		})
	}
	if !canRecycle {
		if err := ctx.Err(); err != nil {
			done(err)
			return
		}
		// Remote projects trash first; a *Local transport is never
		// remote, whatever isLocal claims.
		if _, isLocalT := t.(*transport.Local); !isLocal && !isLocalT {
			rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			terr := remoteTrash(rctx, t, rel, isDir)
			cancel()
			if terr == nil {
				done(nil)
				return
			}
			if ctx.Err() != nil {
				abandon()
				return
			}
			if errors.Is(terr, errRemoteTrashUnavailable) {
				askPermanentDelete(locales.DialogRemoteTrashUnavailable(rel), "")
				return
			}
			askPermanentDelete(
				locales.DialogCouldNotMoveToTrashConfirm(rel),
				locales.ToastCouldNotMoveToTrash(rel, terr.Error()))
			return
		}
		done(t.Remove(rel))
		return
	}
	if err := ctx.Err(); err != nil {
		done(err)
		return
	}
	rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	rerr := recycleBin(rctx, t.RelToAbs(rel), isDir)
	cancel()
	if rerr == nil {
		done(nil)
		return
	}
	if ctx.Err() != nil {
		abandon()
		return
	}
	askPermanentDelete(
		locales.DialogCouldNotMoveToRecycleBinConfirm(rel),
		locales.ToastCouldNotMoveToRecycleBin(rel, rerr.Error()))
}

// recycleBin moves abs (a local absolute path) to the Windows Recycle Bin.
var recycleBin = func(ctx context.Context, abs string, isDir bool) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if runtime.GOOS != "windows" {
		return fmt.Errorf("recycle bin is Windows-only")
	}
	const script = `Add-Type -AssemblyName Microsoft.VisualBasic; ` +
		`if ($env:VSGO_DELETE_ISDIR -eq '1') { [Microsoft.VisualBasic.FileIO.FileSystem]::DeleteDirectory($env:VSGO_DELETE_PATH, [Microsoft.VisualBasic.FileIO.UIOption]::OnlyErrorDialogs, [Microsoft.VisualBasic.FileIO.RecycleOption]::SendToRecycleBin) } ` +
		`else { [Microsoft.VisualBasic.FileIO.FileSystem]::DeleteFile($env:VSGO_DELETE_PATH, [Microsoft.VisualBasic.FileIO.UIOption]::OnlyErrorDialogs, [Microsoft.VisualBasic.FileIO.RecycleOption]::SendToRecycleBin) }`
	dirFlag := "0"
	if isDir {
		dirFlag = "1"
	}
	cmd := procutil.NoWindow(exec.CommandContext(ctx, "powershell",
		"-NoProfile", "-NonInteractive", "-Command", script))
	cmd.Env = append(os.Environ(),
		"VSGO_DELETE_PATH="+abs,
		"VSGO_DELETE_ISDIR="+dirFlag,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (a *App) openPrompt(title, initial string, done func(string)) {
	a.promptTitle.Set(title)
	a.promptInput.Set(initial)
	a.promptDone = done
	a.promptOpen.Set(true)
}

func (a *App) submitPrompt() {
	done := a.promptDone
	a.promptDone = nil
	a.promptOpen.Set(false)
	if done != nil {
		done(strings.TrimSpace(a.promptInput.Peek()))
	}
}

func (a *App) cancelPrompt() {
	a.promptDone = nil
	a.promptOpen.Set(false)
	a.focusActiveEditor()
}

// promptPanel is the inline input row under the tab bar (the rename
// panel's sibling, for file operations).
func (a *App) promptPanel() {
	ui.Row().Style(s.Padding(6, 10), s.Gap(8), s.Align(s.Center), s.Background(colOverlayBG), s.Radius(radiusControl), s.Overflow(s.Clip), s.Cursor(s.CursorDefault)).Children(func() {
		ui.Text(func() string { return a.promptTitle.Get() + ":" }).Style(s.FontSize(13), s.TextColor(colChromeText))
		input := ui.TextInput(a.promptInput)
		input.Style(s.Width(320), s.Height(26), s.Radius(radiusControl), s.BorderWidth(0), s.Background(colInputBG))
		input.Focus()
		input.OnSubmit(func() { a.submitPrompt() })
		input.OnKey(func(k ui.KeyEvent) bool {
			if k.Key == ui.KeyEscape {
				a.cancelPrompt()
				return true
			}
			return false
		})
		ui.Button("OK").Style(styleBoxButton).OnClick(func() { a.submitPrompt() })
		ui.Button("Cancel").Style(styleBoxButton).OnClick(func() { a.cancelPrompt() })
	})
}

// saveAs picks a target and
// redirects the active doc to it via saveAsTo. Local projects use
func (a *App) saveAs() {
	d := a.activeDoc()
	if d == nil {
		return
	}
	a.saveAsFor(d)
}

// saveAsFor is saveAs for an explicit doc (the save-conflict
// dialog's Save As branch names its doc, which during Save All
func (a *App) saveAsFor(d *buffers.Doc) {
	if d == nil || d.External() || d.IsImage || d.IsBinary || a.proj == nil || a.proj.T == nil {
		return
	}
	initialRel := d.Rel
	if d.Untitled() {
		initialRel = "untitled.txt"
	}
	if _, isLocal := a.proj.T.(*transport.Local); isLocal {
		chosen, ok := a.pickSaveAs(a.proj.T.RelToAbs(initialRel))
		if !ok || chosen == "" {
			return
		}
		rel, inside := a.proj.T.URIToRel(a.proj.T.AbsURI(chosen))
		if !inside {
			a.toastMsg(locales.ToastFileSaveAsInsideProject())
			return
		}
		a.saveAsToDoc(d, rel)
		return
	}
	a.openPrompt(locales.DialogSaveAs(), initialRel, func(s string) {
		if s != "" {
			a.saveAsToDoc(d, s)
		}
	})
}

// pickSaveAs shows the native save dialog (or the test seam),
// seeded with the current file's absolute path.
func (a *App) pickSaveAs(initialAbs string) (string, bool) {
	if a.saveAsDialog != nil {
		return a.saveAsDialog(initialAbs)
	}
	p, err := mygo.Dialog.Save(mygo.SaveDialogOptions{Title: "Save As", DefaultPath: initialAbs})
	if err != nil {
		return "", false
	}
	return p, p != ""
}

// saveAsToDoc writes the doc's buffer to the project-relative
func (a *App) saveAsTo(target string) {
	a.saveAsToDoc(a.activeDoc(), target)
}

// saveAsToDoc is saveAsTo for an explicit doc.
func (a *App) saveAsToDoc(d *buffers.Doc, target string) {
	if d == nil || d.External() || d.IsImage || d.IsBinary || d.Truncated || a.bufs == nil || a.proj == nil || a.proj.T == nil {
		return
	}
	target, err := transport.CleanRel(strings.ReplaceAll(strings.TrimSpace(target), "\\", "/"))
	if err != nil || target == "." {
		a.toastMsg(locales.ToastFileSaveAsInsideProject())
		return
	}
	if target == d.Rel {
		a.pinEditedPreview(d)
		a.saveDocMode(d, true)
		return
	}
	if _, err := a.proj.T.Stat(target); err == nil {
		if !a.confirmCloseRemote(locales.DialogOverwriteConfirm(target), locales.DialogOverwrite()) {
			return
		}
	}
	if p := path.Dir(target); p != "." {
		if err := a.proj.T.MkdirAll(p); err != nil {
			a.toastMsg(err.Error())
			return
		}
	}
	oldRel := d.Rel
	oldURI := d.URI()
	if a.lspm != nil {
		a.lspm.Untrack(oldURI)
	}
	if err := a.bufs.SaveAs(d, target); err != nil {
		if a.lspm != nil {
			a.lspm.Track(d)
		}
		a.toastMsg(err.Error())
		return
	}
	delete(a.langOverrides, oldRel)
	d.SetLangOverride("")
	d.Buffer.SetLanguage(editor.LanguageFor(target))
	if a.lspm != nil {
		a.lspm.Track(d)
	}
	delete(a.wired, oldRel)
	a.wireEditor(d)
	a.evictDocSymbols(oldRel)
	d.Transient = false
	if a.previewRel == oldRel {
		a.previewRel = ""
	}
	a.closeMarkdownPreviewTab(oldRel)
	a.rekeyGroupTabs(oldRel, target)
	if a.gitState.blameInlayRel == oldRel {
		a.clearBlameInlays()
	}
	if a.gitState.blameRel.Peek() == oldRel {
		a.gitState.blameRel.Set("")
	}
	a.tabs.Set(a.bufs.Docs())
	a.activateTab(target)
	a.attachBase(d)
	a.noteRecentFile(target)
	a.invalidateTree()
	a.refreshGitSoon()
	a.saveSessionSoon()
}
