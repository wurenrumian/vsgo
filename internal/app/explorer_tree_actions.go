package app

import (
	"path"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/workspace"
)

// treeCollapseDur holds a collapsing folder's rows briefly while their
// height and opacity animate out, then drops them from the view.
const treeCollapseDur = motionBase + 16*time.Millisecond

// collapseTree clears every expanded folder (Explorer "Collapse").
func (a *App) collapseTree() {
	rels := a.treeOpen.PeekKeys()
	if len(rels) > 0 {
		for _, rel := range rels {
			a.markTreeCollapse(rel)
		}
	}
	a.treeOpen.Clear()
	a.pruneTreeMulti()
	a.saveSessionSoon()
}

// treeRowCollapsing reports whether rel sits inside a folder whose
// collapse animation is still folding it away.
func (a *App) treeRowCollapsing(rel string) bool {
	for dir := range a.treeCollapsing {
		if strings.HasPrefix(rel, dir+"/") {
			return true
		}
	}
	return false
}

func (a *App) bumpTreeCollapse() {
	if a.treeCollapseVer != nil {
		a.treeCollapseVer.Set(a.treeCollapseVer.Peek() + 1)
	}
}

// markTreeCollapse keeps rel's rows in treeViewOpen for one transition
// while they collapse from their current height to zero.
func (a *App) markTreeCollapse(rel string) {
	if rel == "" || a.treeCollapsing == nil || motionSnapsNow() {
		return
	}
	if _, ok := a.treeCollapsing[rel]; ok {
		return
	}
	a.treeCollapsing[rel] = time.Time{}
	a.bumpTreeCollapse()
	if a.treeCollapseLoop == nil {
		a.treeCollapseLoop = ui.OnFrame(func(f ui.Frame) bool {
			return a.stepTreeCollapse(f.Now)
		})
	}
}

// cancelTreeCollapse stops a pending collapse for a folder being
// re-expanded so its rows animate back open.
func (a *App) cancelTreeCollapse(rel string) {
	if _, ok := a.treeCollapsing[rel]; ok {
		delete(a.treeCollapsing, rel)
		a.bumpTreeCollapse()
	}
	if len(a.treeCollapsing) == 0 && a.treeCollapseLoop != nil {
		a.treeCollapseLoop.Stop()
		a.treeCollapseLoop = nil
	}
}

func (a *App) stepTreeCollapse(now time.Time) bool {
	changed := false
	for rel, deadline := range a.treeCollapsing {
		if deadline.IsZero() {
			a.treeCollapsing[rel] = now.Add(treeCollapseDur)
			continue
		}
		if now.Before(deadline) {
			continue
		}
		delete(a.treeCollapsing, rel)
		changed = true
		if a.treeViewOpen != nil && !a.treeOpen.PeekHas(rel) {
			a.treeViewOpen.Delete(rel)
		}
	}
	if changed {
		a.bumpTreeCollapse()
	}
	if len(a.treeCollapsing) == 0 {
		a.treeCollapseLoop = nil
		return false
	}
	return true
}

// syncTreeViewOpen mirrors the logical expanded set into the tree's
// view set, holding folders that are still playing their collapse.
func (a *App) syncTreeViewOpen(keys []string) {
	if a.treeViewOpen == nil {
		return
	}
	canceled := false
	want := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		want[key] = struct{}{}
		if _, holding := a.treeCollapsing[key]; holding {
			delete(a.treeCollapsing, key)
			canceled = true
		}
		if !a.treeViewOpen.PeekHas(key) {
			a.treeViewOpen.Add(key)
		}
	}
	if canceled {
		a.bumpTreeCollapse()
	}
	for _, key := range a.treeViewOpen.PeekKeys() {
		if _, ok := want[key]; ok {
			continue
		}
		if _, holding := a.treeCollapsing[key]; holding {
			continue
		}
		a.treeViewOpen.Delete(key)
	}
}

// treeArrowKey handles tree Left/Right expansion through treeOpen so the
// view set stays in step with the collapse animation.
func (a *App) treeArrowKey(k ui.KeyEvent) bool {
	allMod := ui.Modifiers(ui.Shift)
	if runtime.GOOS == "darwin" {
		allMod = ui.Alt
	}
	if k.Mods != 0 && k.Mods != allMod {
		return false
	}
	if a.treeSel == nil {
		return false
	}
	sel := a.treeSel.Peek()
	if sel == "" {
		return false
	}
	nodes := a.visibleTreeNodes()
	idx := -1
	for i, n := range nodes {
		if n.Rel == sel {
			idx = i
			break
		}
	}
	if idx < 0 {
		return false
	}
	n := nodes[idx]
	open := a.treeOpen.PeekHas(sel)
	all := k.Mods == allMod
	if k.Key == ui.KeyRight {
		switch {
		case n.IsDir && (!open || all):
			a.openTreeFolder(sel, all)
		case n.IsDir && idx+1 < len(nodes) && strings.HasPrefix(nodes[idx+1].Rel, sel+"/"):
			a.selectTreeRowKey(nodes[idx+1].Rel)
		}
		return true
	}
	switch {
	case n.IsDir && (open || all):
		a.closeTreeFolder(sel, all)
	case idx > 0:
		if p := path.Dir(sel); p != "." && p != "/" {
			a.selectTreeRowKey(p)
		}
	}
	return true
}

func (a *App) openTreeFolder(rel string, all bool) {
	a.cancelTreeCollapse(rel)
	a.treeOpen.Add(rel)
	if all {
		var add func(nodes []workspace.Node)
		add = func(nodes []workspace.Node) {
			for _, n := range compactTreeNodes(nodes, a.cachedTreeChildren) {
				if !n.IsDir {
					continue
				}
				a.treeOpen.Add(n.Rel)
				add(a.cachedTreeChildren(n.Rel))
			}
		}
		add(a.cachedTreeChildren(rel))
	}
	a.syncWatches()
	a.saveSessionSoon()
}

func (a *App) closeTreeFolder(rel string, all bool) {
	a.markTreeCollapse(rel)
	if all {
		for _, key := range a.treeOpen.PeekKeys() {
			if strings.HasPrefix(key, rel+"/") {
				a.markTreeCollapse(key)
				a.treeOpen.Delete(key)
			}
		}
	}
	a.treeOpen.Delete(rel)
	a.pruneTreeMulti()
	a.syncWatches()
	a.saveSessionSoon()
}

func (a *App) selectTreeRowKey(rel string) {
	a.treeSel.Set(rel)
	a.seedTreeMulti(rel)
}

// toggleTreeFolder flips a folder's expansion with every side effect the
// tree needs: selection pruning, watchers for newly shown dirs, session.
func (a *App) toggleTreeFolder(rel string) {
	if a.treeOpen.PeekHas(rel) {
		a.markTreeCollapse(rel)
	} else {
		a.cancelTreeCollapse(rel)
	}
	a.treeOpen.Toggle(rel)
	a.pruneTreeMulti()
	a.syncWatches()
	a.saveSessionSoon()
}
