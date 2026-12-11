package app

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
	"vsgo/internal/settings"
)

// captureLayoutSnapshot serializes the group tree for Session.Layout
// and bundle parking (D-13).
func (a *App) captureLayoutSnapshot() *settings.LayoutSnapshot {
	if a.layout == nil {
		return nil
	}
	focusedID := a.focusedGroupPeek().ID
	var walk func(*splitNode) *settings.LayoutSnapshot
	walk = func(n *splitNode) *settings.LayoutSnapshot {
		if n == nil {
			return nil
		}
		if n.Group != nil {
			gs := groupLayoutSnapshot(n.Group, n.Group.ID == focusedID, a.tabCursor, a.tabScroll, a.tabTransient)
			return &settings.LayoutSnapshot{Group: gs}
		}
		axis := n.Axis
		if axis != splitAxisColumn {
			axis = splitAxisRow
		}
		ratio := float64(50) / 100
		if n.Ratio != nil {
			ratio = float64(n.Ratio.Peek()) / 100
		}
		return &settings.LayoutSnapshot{
			Axis:   axis,
			Ratio:  ratio,
			First:  walk(n.First),
			Second: walk(n.Second),
		}
	}
	return walk(a.layout)
}

func (a *App) tabCursor(rel string) *settings.FileCursor {
	if a.bufs == nil {
		return nil
	}
	d, ok := a.bufs.Get(rel)
	if !ok || d.State == nil {
		return nil
	}
	pos := d.State.CursorPos()
	return &settings.FileCursor{Line: pos.Line, Col: pos.Col}
}

func (a *App) tabTransient(rel string) bool {
	if a.bufs == nil {
		return false
	}
	d, ok := a.bufs.Get(rel)
	return ok && d.Transient
}

func (a *App) tabScroll(rel string) int {
	if a.bufs == nil {
		return 0
	}
	d, ok := a.bufs.Get(rel)
	if !ok || d.State == nil {
		return 0
	}
	first, _ := d.State.VisibleLines()
	return first
}

// sessionLegacySplit mirrors the v3 fields for older readers.
func sessionLegacySplit(layout *settings.LayoutSnapshot) (open bool, second string, ratio float64) {
	if layout == nil || layout.Axis != splitAxisRow {
		return false, "", 0
	}
	if layout.First == nil || layout.Second == nil {
		return false, "", 0
	}
	if layout.First.Group == nil || layout.Second.Group == nil {
		return false, "", 0
	}
	second = snapshotGroupRel(layout.Second.Group)
	if second == "" {
		return false, "", 0
	}
	return true, second, layout.Ratio
}

func snapshotGroupRel(gs *settings.GroupSnapshot) string {
	if gs == nil {
		return ""
	}
	for _, t := range gs.Tabs {
		id := t.ID
		if id == "" {
			id = tabIDFromSnapshot(t)
		}
		if gs.Active == id || gs.Active == t.Rel {
			return t.Rel
		}
	}
	if len(gs.Tabs) > 0 {
		return gs.Tabs[len(gs.Tabs)-1].Rel
	}
	return ""
}

// applySessionLayout rebuilds the group tree from a session, after
// restoreSession has opened OpenFiles. Unknown rels and untitled or
// external keys are skipped (D-13).
func (a *App) applySessionLayout(ses settings.Session) {
	a.applySessionLayoutKnown(ses, nil)
}

// applySessionLayoutKnown also installs parked DiffStates before any
// async refetch, so a bundle activation never drops a valid diff tab.
func (a *App) applySessionLayoutKnown(ses settings.Session, known []groupDiffState) {
	layout := ses.Layout
	if layout == nil {
		layout = legacySessionLayout(ses)
	}
	if layout == nil {
		a.resetLayout()
		return
	}
	oldFocus := a.focusedGroupID.Peek()
	a.layout = nil
	a.groupSeq = 0
	a.primaryGroup = map[string]int{}
	a.editorEls = map[int]ui.Element{}
	focusID := 0
	seenFiles := map[string]bool{}
	var build func(*settings.LayoutSnapshot) *splitNode
	build = func(n *settings.LayoutSnapshot) *splitNode {
		if n == nil {
			return nil
		}
		if n.Group != nil {
			g := a.newGroup()
			for _, ts := range n.Group.Tabs {
				t := tabFromSnapshot(ts)
				if t.Rel == "" || buffers.IsUntitledKey(t.Rel) || buffers.IsExternalKey(t.Rel) {
					continue
				}
				if t.Kind != tabCommitDiff {
					if a.bufs == nil {
						continue
					}
					if _, ok := a.bufs.Get(t.Rel); !ok {
						continue
					}
				}
				if t.Kind == tabFile {
					if seenFiles[t.Rel] {
						continue // P1: one view per rel across groups
					}
					seenFiles[t.Rel] = true
				}
				if _, ok := g.findTab(t.ID); ok {
					continue
				}
				g.Tabs = append(g.Tabs, t)
				if t.Kind == tabFile {
					a.primaryGroup[t.Rel] = g.ID
					if ts.Transient {
						if d, ok := a.bufs.Get(t.Rel); ok {
							d.Transient = true
							a.previewRel = t.Rel
						}
					}
				}
				if ts.Cursor != nil || ts.Scroll > 0 {
					if t.Kind == tabFile && a.pendingGoto != nil {
						if ts.Cursor != nil {
							a.pendingGoto[t.Rel] = editor.Pos{Line: ts.Cursor.Line, Col: ts.Cursor.Col}
						}
						if ts.Scroll > 0 && a.pendingScroll != nil {
							a.pendingScroll[t.Rel] = ts.Scroll
						}
					}
				}
			}
			if g.tabIndex(n.Group.Active) < 0 {
				for _, t := range g.Tabs {
					if t.Rel == n.Group.Active {
						g.Active.Set(t.ID)
						break
					}
				}
			} else {
				g.Active.Set(n.Group.Active)
			}
			if g.Active.Peek() == "" && len(g.Tabs) > 0 {
				g.Active.Set(g.Tabs[len(g.Tabs)-1].ID)
			}
			if t, ok := g.activeTab(); ok && t.Kind == tabMDPreview {
				g.Preview.Set(t.Rel)
			}
			if n.Group.Focused || focusID == 0 {
				focusID = g.ID
			}
			return freshNode(g)
		}
		axis := n.Axis
		if axis != splitAxisColumn {
			axis = splitAxisRow
		}
		first := build(n.First)
		second := build(n.Second)
		switch {
		case first == nil:
			return second
		case second == nil:
			return first
		}
		ratio := float32(n.Ratio * 100)
		if ratio <= 0 {
			ratio = 50
		}
		return newSplitBranch(axis, ui.NewSignal[float32](ratio), first, second)
	}
	a.layout = build(layout)
	if a.layout == nil {
		a.resetLayout()
		return
	}
	if a.focusedGroupID == nil {
		a.focusedGroupID = ui.NewSignal(oldFocus)
	}
	a.focusedGroupID.Set(focusID)
	a.bumpLayoutVersion()
	a.syncLayoutSignals()
	if known != nil {
		a.applyGroupDiffs(known)
	}
	a.restoreGroupDiffs()
}

// restoreGroupDiffs starts async loads for persisted diff tabs.
func (a *App) restoreGroupDiffs() {
	walkGroups(a.layout, func(g *editorGroup) {
		for _, t := range g.Tabs {
			if t.Kind != tabDiff && t.Kind != tabCommitDiff {
				continue
			}
			if g.Diffs[t.ID] != nil {
				continue
			}
			a.ensureGroupDiff(g, t)
		}
	})
}

// sessionLayoutRels lists docs the tree needs open (file, diff and
// Markdown preview tabs; commit diffs have no doc).
func sessionLayoutRels(root *settings.LayoutSnapshot) []string {
	var rels []string
	seen := map[string]bool{}
	var walk func(*settings.LayoutSnapshot)
	walk = func(n *settings.LayoutSnapshot) {
		if n == nil {
			return
		}
		if n.Group != nil {
			for _, ts := range n.Group.Tabs {
				if ts.Rel == "" || seen[ts.Rel] {
					continue
				}
				if groupTabKindFromSnapshot(ts.Kind) == tabCommitDiff {
					continue
				}
				seen[ts.Rel] = true
				rels = append(rels, ts.Rel)
			}
			return
		}
		walk(n.First)
		walk(n.Second)
	}
	walk(root)
	return rels
}

// legacySessionLayout builds a tree from v3 fields when Layout is nil.
func legacySessionLayout(ses settings.Session) *settings.LayoutSnapshot {
	leftRels := ses.OpenFiles
	if ses.SplitOpen && ses.SplitSecond != "" {
		leftRels = make([]string, 0, len(ses.OpenFiles))
		for _, rel := range ses.OpenFiles {
			if rel != ses.SplitSecond {
				leftRels = append(leftRels, rel)
			}
		}
	}
	left := &settings.LayoutSnapshot{Group: &settings.GroupSnapshot{
		Tabs:    legacyFileTabs(ses, leftRels),
		Active:  ses.Active,
		Focused: true,
	}}
	if !ses.SplitOpen || ses.SplitSecond == "" {
		return left
	}
	right := &settings.LayoutSnapshot{Group: &settings.GroupSnapshot{
		Tabs:   legacyFileTabs(ses, []string{ses.SplitSecond}),
		Active: ses.SplitSecond,
	}}
	ratio := ses.SplitRatio
	if ratio <= 0 || ratio >= 1 {
		ratio = 0.5
	}
	return &settings.LayoutSnapshot{Axis: splitAxisRow, Ratio: ratio, First: left, Second: right}
}

func legacyFileTabs(ses settings.Session, rels []string) []settings.TabSnapshot {
	transient := map[string]bool{}
	for _, rel := range ses.Transient {
		transient[rel] = true
	}
	var tabs []settings.TabSnapshot
	seen := map[string]bool{}
	for _, rel := range rels {
		if rel == "" || seen[rel] {
			continue
		}
		seen[rel] = true
		ts := settings.TabSnapshot{Kind: "file", Rel: rel, Transient: transient[rel]}
		if cur, ok := ses.Cursors[rel]; ok {
			c := cur
			ts.Cursor = &c
		}
		if scroll, ok := ses.Scrolls[rel]; ok {
			ts.Scroll = scroll
		}
		tabs = append(tabs, ts)
	}
	return tabs
}

// groupDiffState is one parked DiffState, keyed by preorder group index
// so two groups showing the same diff tab never share a pointer.
type groupDiffState struct {
	Group int
	TabID string
	State *editor.DiffState
}

// captureGroupDiffs snapshots diff tabs for bundle parking.
func (a *App) captureGroupDiffs() []groupDiffState {
	var out []groupDiffState
	idx := 0
	walkGroups(a.layout, func(g *editorGroup) {
		for _, t := range g.Tabs {
			if ds := g.Diffs[t.ID]; ds != nil {
				out = append(out, groupDiffState{Group: idx, TabID: t.ID, State: ds})
			}
		}
		idx++
	})
	return out
}

// applyGroupDiffs restores parked DiffStates by group index and tab ID.
func (a *App) applyGroupDiffs(diffs []groupDiffState) {
	if len(diffs) == 0 {
		return
	}
	groups := a.leafGroups()
	for _, d := range diffs {
		if d.Group < 0 || d.Group >= len(groups) || d.State == nil {
			continue
		}
		g := groups[d.Group]
		g.Diffs[d.TabID] = d.State
		g.DiffGen[d.TabID]++
		delete(g.Loading, d.TabID)
	}
	a.syncLayoutSignals()
}
