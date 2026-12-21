package app

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/locales"
	"vsgo/internal/settings"
)

// maxEditorGroups is the soft cap on editor groups (D-09).
const maxEditorGroups = 4

const (
	splitAxisRow    = "row"
	splitAxisColumn = "column"
)

// groupTabKind is the kind of content a group tab shows.
type groupTabKind int

const (
	tabFile groupTabKind = iota
	tabDiff
	tabCommitDiff
	tabMDPreview
	tabConflictDiff
	tabGitGraph
)

func (k groupTabKind) snapshotKind() string {
	switch k {
	case tabDiff:
		return "diff"
	case tabCommitDiff:
		return "commitDiff"
	case tabMDPreview:
		return "mdPreview"
	case tabConflictDiff:
		return "conflictDiff"
	case tabGitGraph:
		return "gitGraph"
	default:
		return "file"
	}
}

func groupTabKindFromSnapshot(kind string) groupTabKind {
	switch kind {
	case "diff":
		return tabDiff
	case "commitDiff":
		return tabCommitDiff
	case "mdPreview":
		return tabMDPreview
	case "conflictDiff":
		return tabConflictDiff
	case "gitGraph":
		return tabGitGraph
	default:
		return tabFile
	}
}

// groupTab is one editor-group tab. IDs are stable and unique within a
// group: file:<rel>, diff:<rel>, commit:<hash>:<rel>, md:<rel>, conflict:<rel>.
type groupTab struct {
	ID     string
	Kind   groupTabKind
	Rel    string
	Commit string
}

func fileGroupTab(rel string) groupTab {
	return groupTab{ID: "file:" + rel, Kind: tabFile, Rel: rel}
}

func diffGroupTab(rel string) groupTab {
	return groupTab{ID: "diff:" + rel, Kind: tabDiff, Rel: rel}
}

func stagedDiffGroupTab(rel string) groupTab {
	return groupTab{ID: "staged:" + rel, Kind: tabDiff, Rel: rel, Commit: "staged"}
}

func commitDiffGroupTab(hash, rel string) groupTab {
	return groupTab{ID: "commit:" + hash + ":" + rel, Kind: tabCommitDiff, Rel: rel, Commit: hash}
}

func markdownPreviewGroupTab(rel string) groupTab {
	return groupTab{ID: "md:" + rel, Kind: tabMDPreview, Rel: rel}
}

func conflictGroupTab(rel string) groupTab {
	return groupTab{ID: "conflict:" + rel, Kind: tabConflictDiff, Rel: rel}
}

func gitGraphGroupTab() groupTab {
	return groupTab{ID: "git-graph", Kind: tabGitGraph, Rel: "Git Graph"}
}

// editorGroup is one leaf of the split tree: its tabs, active tab and
// per-tab DiffStates. Ver bumps on any tab/active change in this group.
type editorGroup struct {
	ID      int
	Tabs    []groupTab
	TabMRU  []string           // tab IDs ordered most-recently-active first
	Active  *ui.Signal[string] // active tab ID
	Preview *ui.Signal[string] // active Markdown preview rel (legacy mirror)
	// States holds this group's secondary editor states, keyed by rel.
	// The group in primaryGroup shows the doc's own State instead.
	States          map[string]*editor.State
	Diffs           map[string]*editor.DiffState
	DiffHunkIdx     map[string]int
	PendingHunkLine map[string]int
	Conflicts       map[string]*conflictViewState
	Loading         map[string]bool
	DiffGen         map[string]int
	// shownRel is the file currently mounted in this group; a re-render
	// for the same doc must not steal focus from a sidebar.
	shownRel string
	// focusPending asks the next editor mount to take keyboard focus.
	focusPending bool
	// enterPending fades/slides a freshly split pane in on its first mount.
	enterPending bool
	enterDX      float32
	enterDY      float32
	// minimap caches aggregated rows + drag state for this group's strip.
	minimap *minimapCache
	Ver     *ui.Signal[int]
	// tabVer drives only the tab strip (tab list, title, tooltip, preview
	// styling) so repainting preview state does not remount the content.
	tabVer *ui.Signal[int]
}

func newEditorGroup(id int, active, preview *ui.Signal[string]) *editorGroup {
	if active == nil {
		active = ui.NewSignal("")
	}
	if preview == nil {
		preview = ui.NewSignal("")
	}
	return &editorGroup{
		ID:              id,
		Active:          active,
		Preview:         preview,
		Diffs:           map[string]*editor.DiffState{},
		DiffHunkIdx:     map[string]int{},
		PendingHunkLine: map[string]int{},
		Conflicts:       map[string]*conflictViewState{},
		States:          map[string]*editor.State{},
		Loading:         map[string]bool{},
		DiffGen:         map[string]int{},
		Ver:             ui.NewSignal(0),
		tabVer:          ui.NewSignal(0),
	}
}

func (g *editorGroup) bump() {
	if g == nil {
		return
	}
	if g.Ver != nil {
		g.Ver.Update(func(v int) int { return v + 1 })
	}
	g.bumpTabs()
}

func (g *editorGroup) bumpTabs() {
	if g != nil && g.tabVer != nil {
		g.tabVer.Update(func(v int) int { return v + 1 })
	}
}

func (g *editorGroup) tabIndex(id string) int {
	for i, t := range g.Tabs {
		if t.ID == id {
			return i
		}
	}
	return -1
}

func (g *editorGroup) findTab(id string) (groupTab, bool) {
	if i := g.tabIndex(id); i >= 0 {
		return g.Tabs[i], true
	}
	return groupTab{}, false
}

func (g *editorGroup) hasTab(id string) bool { return g.tabIndex(id) >= 0 }

func (g *editorGroup) fileTab(rel string) (groupTab, bool) {
	return g.findTab(fileGroupTab(rel).ID)
}

func (g *editorGroup) activeTab() (groupTab, bool) {
	if g == nil || g.Active == nil {
		return groupTab{}, false
	}
	return g.findTab(g.Active.Peek())
}

func (g *editorGroup) activeRel() string {
	if t, ok := g.activeTab(); ok {
		return t.Rel
	}
	return ""
}

func (g *editorGroup) touchMRU(id string) {
	if g == nil || id == "" {
		return
	}
	next := make([]string, 0, len(g.TabMRU)+1)
	next = append(next, id)
	for _, x := range g.TabMRU {
		if x != id {
			next = append(next, x)
		}
	}
	g.TabMRU = next
}

func (g *editorGroup) pruneMRU(id string) {
	if g == nil || len(g.TabMRU) == 0 {
		return
	}
	next := g.TabMRU[:0]
	for _, x := range g.TabMRU {
		if x != id {
			next = append(next, x)
		}
	}
	g.TabMRU = next
}

func (g *editorGroup) addTab(t groupTab) {
	if g.tabIndex(t.ID) >= 0 {
		g.Active.Set(t.ID)
		g.touchMRU(t.ID)
		if t.Kind == tabMDPreview {
			g.Preview.Set(t.Rel)
		} else {
			g.Preview.Set("")
		}
		g.bump()
		return
	}
	g.Tabs = append(g.Tabs, t)
	g.Active.Set(t.ID)
	g.touchMRU(t.ID)
	if t.Kind == tabMDPreview {
		g.Preview.Set(t.Rel)
	} else {
		g.Preview.Set("")
	}
	g.bump()
}

// removeTab drops a tab and activates its right neighbour, else its
// left one. The group itself is kept even when it becomes empty.
func (g *editorGroup) removeTab(id string) bool {
	i := g.tabIndex(id)
	if i < 0 {
		return false
	}
	t := g.Tabs[i]
	g.Tabs = append(g.Tabs[:i:i], g.Tabs[i+1:]...)
	g.pruneMRU(id)
	delete(g.Diffs, t.ID)
	delete(g.Conflicts, t.ID)
	delete(g.Loading, t.ID)
	if t.Kind == tabMDPreview && g.Preview.Peek() == t.Rel {
		g.Preview.Set("")
	}
	if g.Active.Peek() == id {
		switch {
		case i < len(g.Tabs):
			g.Active.Set(g.Tabs[i].ID)
		case len(g.Tabs) > 0:
			g.Active.Set(g.Tabs[len(g.Tabs)-1].ID)
		default:
			g.Active.Set("")
		}
	}
	if at, ok := g.findTab(g.Active.Peek()); ok && at.Kind == tabMDPreview {
		g.Preview.Set(at.Rel)
	} else {
		g.Preview.Set("")
	}
	if cur := g.Active.Peek(); cur != "" {
		g.touchMRU(cur)
	}
	g.bump()
	return true
}

// splitNode is one node of the editor-group binary tree: a leaf when
// Group is set, a row/column branch otherwise.
type splitNode struct {
	Axis   string
	Ratio  *ui.Signal[float32]
	First  *splitNode
	Second *splitNode
	Group  *editorGroup
	// entering marks a branch born from a split action: its ratio opens
	// from enterFrom (0 when fresh is First, 100 when fresh is Second).
	entering  bool
	enterFrom float32
	// retract marks an emptied side pane closing with a width collapse
	// before its leaf is pruned.
	retract *splitRetract
}

type splitRetract struct {
	groupID int
	second  bool // the closing leaf is Second (else First)
	extent  float32
	anim    *ui.Animated
	started bool
	done    func()
}

func newSplitBranch(axis string, ratio *ui.Signal[float32], first, second *splitNode) *splitNode {
	if ratio == nil {
		ratio = ui.NewSignal[float32](50)
	}
	return &splitNode{Axis: axis, Ratio: ratio, First: first, Second: second}
}

func (n *splitNode) leaf() bool {
	return n != nil && n.Group != nil
}

func walkGroups(n *splitNode, fn func(*editorGroup)) {
	if n == nil {
		return
	}
	if n.Group != nil {
		fn(n.Group)
		return
	}
	walkGroups(n.First, fn)
	walkGroups(n.Second, fn)
}

func countGroups(n *splitNode) int {
	count := 0
	walkGroups(n, func(*editorGroup) { count++ })
	return count
}

func firstGroup(n *splitNode) *editorGroup {
	var first *editorGroup
	walkGroups(n, func(g *editorGroup) {
		if first == nil {
			first = g
		}
	})
	return first
}

func lastGroup(n *splitNode) *editorGroup {
	var last *editorGroup
	walkGroups(n, func(g *editorGroup) { last = g })
	return last
}

func findGroupNode(n *splitNode, id int) *splitNode {
	if n == nil {
		return nil
	}
	if n.Group != nil {
		if n.Group.ID == id {
			return n
		}
		return nil
	}
	if found := findGroupNode(n.First, id); found != nil {
		return found
	}
	return findGroupNode(n.Second, id)
}

func findEditorGroup(n *splitNode, id int) *editorGroup {
	if node := findGroupNode(n, id); node != nil {
		return node.Group
	}
	return nil
}

func groupIndex(n *splitNode, id int) int {
	idx, found := -1, 0
	walkGroups(n, func(g *editorGroup) {
		if g.ID == id && idx < 0 {
			idx = found
		}
		found++
	})
	return idx
}

func groupAt(n *splitNode, want int) *editorGroup {
	var got *editorGroup
	idx := 0
	walkGroups(n, func(g *editorGroup) {
		if idx == want {
			got = g
		}
		idx++
	})
	return got
}

// insertGroup splits target's leaf into a branch with the new group on
// the requested side. It reports false when target is not in the tree.
func insertGroup(root *splitNode, targetID int, fresh *editorGroup, axis string, before bool) (*splitNode, bool) {
	node := findGroupNode(root, targetID)
	if node == nil || fresh == nil {
		return root, false
	}
	branch := newSplitBranch(axis, nil, node, freshNode(fresh))
	branch.entering = true
	branch.enterFrom = 100
	if before {
		branch.First, branch.Second = freshNode(fresh), node
		branch.enterFrom = 0
	}
	fresh.enterPending = true
	if axis == splitAxisColumn {
		fresh.enterDY = 10
		if before {
			fresh.enterDY = -10
		}
	} else {
		fresh.enterDX = 14
		if before {
			fresh.enterDX = -14
		}
	}
	if root == node {
		return branch, true
	}
	replaceGroupNode(root, targetID, branch)
	return root, true
}

// replaceGroupNode rewrites the child pointer that currently holds id.
func replaceGroupNode(n *splitNode, id int, replacement *splitNode) bool {
	if n == nil || n.Group != nil {
		return false
	}
	if n.First != nil && n.First.Group != nil && n.First.Group.ID == id {
		n.First = replacement
		return true
	}
	if n.Second != nil && n.Second.Group != nil && n.Second.Group.ID == id {
		n.Second = replacement
		return true
	}
	if replaceGroupNode(n.First, id, replacement) {
		return true
	}
	return replaceGroupNode(n.Second, id, replacement)
}

func freshNode(g *editorGroup) *splitNode { return &splitNode{Group: g} }

// findParentBranch returns the branch directly holding leaf id.
func findParentBranch(n *splitNode, id int) *splitNode {
	if n == nil || n.Group != nil {
		return nil
	}
	if n.First != nil && n.First.Group != nil && n.First.Group.ID == id {
		return n
	}
	if n.Second != nil && n.Second.Group != nil && n.Second.Group.ID == id {
		return n
	}
	if p := findParentBranch(n.First, id); p != nil {
		return p
	}
	return findParentBranch(n.Second, id)
}

// removeGroupNode removes a leaf and collapses its parent branch to the
// surviving child.
func removeGroupNode(n *splitNode, id int) *splitNode {
	if n == nil {
		return nil
	}
	if n.Group != nil {
		if n.Group.ID == id {
			return nil
		}
		return n
	}
	n.First = removeGroupNode(n.First, id)
	n.Second = removeGroupNode(n.Second, id)
	switch {
	case n.First == nil:
		return n.Second
	case n.Second == nil:
		return n.First
	}
	return n
}

// moveTab moves tab from one group to another without duplicating the
// underlying buffer; when from == to it only re-orders/activates.
func moveTab(from, to *editorGroup, tabID string) bool {
	if from == nil || to == nil {
		return false
	}
	t, ok := from.findTab(tabID)
	if !ok {
		return false
	}
	if from == to {
		from.Active.Set(tabID)
		from.bump()
		return true
	}
	from.removeTab(tabID)
	to.addTab(t)
	return true
}

// groupLayoutSnapshot serializes one group's tabs for sessions and
// project bundles. Cursors/scrolls are filled by the caller.
func groupLayoutSnapshot(g *editorGroup, focused bool, cursor func(*editorGroup, string) *settings.FileCursor, scroll func(*editorGroup, string) int, transient func(string) bool, previewDiffID string) *settings.GroupSnapshot {
	if g == nil {
		return nil
	}
	gs := &settings.GroupSnapshot{Active: g.Active.Peek(), Focused: focused}
	for _, t := range g.Tabs {
		ts := settings.TabSnapshot{ID: t.ID, Kind: t.Kind.snapshotKind(), Rel: t.Rel, Commit: t.Commit}
		if t.Kind == tabFile {
			ts.Cursor = cursor(g, t.Rel)
			ts.Scroll = scroll(g, t.Rel)
			if transient != nil {
				ts.Transient = transient(t.Rel)
			}
		} else if (t.Kind == tabDiff || t.Kind == tabCommitDiff) && t.ID == previewDiffID {
			ts.Transient = true
		}
		gs.Tabs = append(gs.Tabs, ts)
	}
	return gs
}

// tabIDFromSnapshot makes the stable tab ID of a persisted tab.
func tabIDFromSnapshot(ts settings.TabSnapshot) string {
	if ts.ID != "" {
		return ts.ID
	}
	kind := groupTabKindFromSnapshot(ts.Kind)
	switch kind {
	case tabDiff:
		if ts.Commit == "staged" {
			return stagedDiffGroupTab(ts.Rel).ID
		}
		return diffGroupTab(ts.Rel).ID
	case tabCommitDiff:
		return commitDiffGroupTab(ts.Commit, ts.Rel).ID
	case tabMDPreview:
		return markdownPreviewGroupTab(ts.Rel).ID
	case tabConflictDiff:
		return conflictGroupTab(ts.Rel).ID
	case tabGitGraph:
		return gitGraphGroupTab().ID
	default:
		return fileGroupTab(ts.Rel).ID
	}
}

func tabFromSnapshot(ts settings.TabSnapshot) groupTab {
	switch groupTabKindFromSnapshot(ts.Kind) {
	case tabDiff:
		if ts.Commit == "staged" {
			return stagedDiffGroupTab(ts.Rel)
		}
		return diffGroupTab(ts.Rel)
	case tabCommitDiff:
		return commitDiffGroupTab(ts.Commit, ts.Rel)
	case tabMDPreview:
		return markdownPreviewGroupTab(ts.Rel)
	case tabConflictDiff:
		return conflictGroupTab(ts.Rel)
	case tabGitGraph:
		return gitGraphGroupTab()
	default:
		return fileGroupTab(ts.Rel)
	}
}

// tabDisplayName is the short tab label; doc names win when available.
func tabDisplayName(t groupTab, name func(string) string) string {
	if t.Kind == tabGitGraph {
		return locales.GitGraphTitle()
	}
	n := name(t.Rel)
	if n == "" {
		n = t.Rel
	}
	switch t.Kind {
	case tabDiff:
		if t.Commit == "staged" {
			return n + " (staged)"
		}
		return n + " (diff)"
	case tabCommitDiff:
		if t.Commit != "" {
			return n + " (" + shortHash(t.Commit) + ")"
		}
		return n + " (commit)"
	case tabMDPreview:
		return n + " (Preview)"
	case tabConflictDiff:
		return n + " (conflict)"
	default:
		return n
	}
}

func shortHash(hash string) string {
	if len(hash) > 7 {
		return hash[:7]
	}
	return hash
}

// parseGroupTabID splits a stable ID back into its kind/rel/commit.
func parseGroupTabID(id string) (groupTab, bool) {
	switch {
	case strings.HasPrefix(id, "file:"):
		return fileGroupTab(strings.TrimPrefix(id, "file:")), true
	case strings.HasPrefix(id, "diff:"):
		return diffGroupTab(strings.TrimPrefix(id, "diff:")), true
	case strings.HasPrefix(id, "md:"):
		return markdownPreviewGroupTab(strings.TrimPrefix(id, "md:")), true
	case strings.HasPrefix(id, "conflict:"):
		return conflictGroupTab(strings.TrimPrefix(id, "conflict:")), true
	case strings.HasPrefix(id, "commit:"):
		rest := strings.TrimPrefix(id, "commit:")
		if i := strings.Index(rest, ":"); i > 0 {
			return commitDiffGroupTab(rest[:i], rest[i+1:]), true
		}
	}
	return groupTab{}, false
}
