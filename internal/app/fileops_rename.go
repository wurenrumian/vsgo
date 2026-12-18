package app

import (
	"path"
	"strings"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/bg"
	"vsgo/internal/buffers"
	"vsgo/internal/locales"
	"vsgo/internal/transport"
	"vsgo/internal/workspace"
)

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
				if !a.bundleTransportActive(bundle, t) {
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
	ctx := a.gitCtx()
	if _, isLocal := t.(*transport.Local); !isLocal {
		bg.Go(func() {
			_, serr := t.Stat(ctx, newRel)
			a.postRun(func() {
				if !a.bundleTransportActive(bundle, t) {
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
			if a.previewDiffID == t.ID {
				a.previewDiffID = ntTab.ID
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
