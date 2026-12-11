package settings

import "math"

const (
	layoutAxisRow    = "row"
	layoutAxisColumn = "column"

	maxLayoutLeaves = 4
	minLayoutRatio  = 0.05
	maxLayoutRatio  = 0.95
	defaultRatio    = 0.5
)

// LayoutSnapshot is one editor-group tree node: a leaf (Group) or a row/column branch.
type LayoutSnapshot struct {
	Axis   string          `json:"axis,omitempty"`  // "" leaf; "row" | "column" branch
	Ratio  float64         `json:"ratio,omitempty"` // first child share, 0.5 default
	First  *LayoutSnapshot `json:"first,omitempty"`
	Second *LayoutSnapshot `json:"second,omitempty"`
	Group  *GroupSnapshot  `json:"group,omitempty"`
}

// GroupSnapshot is one editor group's tabs and active/focused state.
type GroupSnapshot struct {
	Tabs    []TabSnapshot `json:"tabs,omitempty"`
	Active  string        `json:"active,omitempty"`
	Focused bool          `json:"focused,omitempty"`
}

// TabSnapshot is one persisted tab in a group.
type TabSnapshot struct {
	ID        string      `json:"id,omitempty"`   // stable tab ID; GroupSnapshot.Active refers to it
	Kind      string      `json:"kind,omitempty"` // "file" | "diff" | "commitDiff" | "mdPreview"
	Rel       string      `json:"rel,omitempty"`
	Commit    string      `json:"commit,omitempty"`
	Transient bool        `json:"transient,omitempty"`
	Cursor    *FileCursor `json:"cursor,omitempty"`
	Scroll    int         `json:"scroll,omitempty"`
}

// WindowState is one native window's persisted snapshot (slot "main", "main-2", ...).
type WindowState struct {
	ID                string          `json:"id,omitempty"`
	OpenProjects      []RecentProject `json:"openProjects,omitempty"`
	ActiveProject     string          `json:"activeProject,omitempty"`
	SidebarWidth      float32         `json:"sidebarWidth,omitempty"`
	SidebarHidden     bool            `json:"sidebarHidden,omitempty"`
	BottomPanelHeight float32         `json:"bottomPanelHeight,omitempty"`
	Zoom              float32         `json:"zoom,omitempty"`
}

func clampLayoutRatio(v float64) float64 {
	if v == 0 || math.IsNaN(v) {
		return defaultRatio
	}
	if v < minLayoutRatio {
		return minLayoutRatio
	}
	if v > maxLayoutRatio {
		return maxLayoutRatio
	}
	return v
}

// legacy SplitRatio is a 0..1 share (existing on-disk unit); tolerate percent hand-edits.
func legacyRatioToFraction(v float64) float64 {
	if v == 0 || math.IsNaN(v) || v < 0 {
		return defaultRatio
	}
	if v > 1 {
		return clampLayoutRatio(v / 100)
	}
	return clampLayoutRatio(v)
}

func fileTabsFromLegacy(ses Session, rels []string) []TabSnapshot {
	if len(rels) == 0 {
		return nil
	}
	transient := make(map[string]bool, len(ses.Transient))
	for _, rel := range ses.Transient {
		transient[rel] = true
	}
	tabs := make([]TabSnapshot, 0, len(rels))
	seen := make(map[string]bool, len(rels))
	for _, rel := range rels {
		if rel == "" || seen[rel] {
			continue
		}
		seen[rel] = true
		tab := TabSnapshot{Kind: "file", Rel: rel, Transient: transient[rel]}
		if cur, ok := ses.Cursors[rel]; ok {
			c := cur
			tab.Cursor = &c
		}
		if scroll, ok := ses.Scrolls[rel]; ok {
			tab.Scroll = scroll
		}
		tabs = append(tabs, tab)
	}
	return tabs
}

func layoutFromLegacy(ses Session) *LayoutSnapshot {
	leftRels := ses.OpenFiles
	if ses.SplitOpen && ses.SplitSecond != "" {
		leftRels = make([]string, 0, len(ses.OpenFiles))
		for _, rel := range ses.OpenFiles {
			if rel != ses.SplitSecond {
				leftRels = append(leftRels, rel)
			}
		}
	}
	left := &LayoutSnapshot{Group: &GroupSnapshot{
		Tabs:    fileTabsFromLegacy(ses, leftRels),
		Active:  ses.Active,
		Focused: true,
	}}
	if ses.SplitOpen && ses.SplitSecond != "" {
		right := &LayoutSnapshot{Group: &GroupSnapshot{
			Tabs:   fileTabsFromLegacy(ses, []string{ses.SplitSecond}),
			Active: ses.SplitSecond,
		}}
		return &LayoutSnapshot{
			Axis:   layoutAxisRow,
			Ratio:  legacyRatioToFraction(ses.SplitRatio),
			First:  left,
			Second: right,
		}
	}
	return left
}

func isLayoutLeaf(n *LayoutSnapshot) bool {
	return n != nil && n.First == nil && n.Second == nil
}

// normalizeLayoutNode repairs one node in place: leaves keep Group only;
// branches need row/column + both children (a lone child collapses upward).
func normalizeLayoutNode(n *LayoutSnapshot) *LayoutSnapshot {
	if n == nil {
		return nil
	}
	if isLayoutLeaf(n) {
		if n.Group == nil {
			return nil
		}
		n.Axis = ""
		n.Ratio = 0
		return n
	}
	first := normalizeLayoutNode(n.First)
	second := normalizeLayoutNode(n.Second)
	if first == nil && second == nil {
		if n.Group == nil {
			return nil
		}
		n.Axis = ""
		n.Ratio = 0
		n.First, n.Second = nil, nil
		return n
	}
	if first == nil {
		return second
	}
	if second == nil {
		return first
	}
	if n.Axis != layoutAxisRow && n.Axis != layoutAxisColumn {
		n.Axis = layoutAxisRow
	}
	n.Ratio = clampLayoutRatio(n.Ratio)
	n.First, n.Second = first, second
	n.Group = nil
	return n
}

func collectLayoutLeaves(n *LayoutSnapshot, out *[]*LayoutSnapshot) {
	if n == nil {
		return
	}
	if isLayoutLeaf(n) {
		*out = append(*out, n)
		return
	}
	collectLayoutLeaves(n.First, out)
	collectLayoutLeaves(n.Second, out)
}

func pruneLayoutLeaves(n *LayoutSnapshot, keep map[*LayoutSnapshot]bool) *LayoutSnapshot {
	if n == nil {
		return nil
	}
	if isLayoutLeaf(n) {
		if keep[n] {
			return n
		}
		return nil
	}
	first := pruneLayoutLeaves(n.First, keep)
	second := pruneLayoutLeaves(n.Second, keep)
	if first == nil {
		return second
	}
	if second == nil {
		return first
	}
	n.First, n.Second = first, second
	return n
}

// finalizeLayout caps leaves at maxLayoutLeaves (first in preorder win) and focuses exactly one group.
func finalizeLayout(root *LayoutSnapshot) *LayoutSnapshot {
	if root == nil {
		return nil
	}
	var leaves []*LayoutSnapshot
	collectLayoutLeaves(root, &leaves)
	if len(leaves) > maxLayoutLeaves {
		keep := make(map[*LayoutSnapshot]bool, maxLayoutLeaves)
		for _, leaf := range leaves[:maxLayoutLeaves] {
			keep[leaf] = true
		}
		root = pruneLayoutLeaves(root, keep)
		leaves = leaves[:0]
		collectLayoutLeaves(root, &leaves)
	}
	if len(leaves) == 0 {
		return nil
	}
	focused := false
	for _, leaf := range leaves {
		if leaf.Group == nil {
			continue
		}
		if leaf.Group.Focused && !focused {
			focused = true
			continue
		}
		leaf.Group.Focused = false
	}
	if !focused && leaves[0].Group != nil {
		leaves[0].Group.Focused = true
	}
	return root
}

// normalizeSessionLayout migrates a layout-less session from legacy fields, else normalizes its layout.
func normalizeSessionLayout(ses Session) Session {
	if ses.Layout == nil {
		ses.Layout = layoutFromLegacy(ses)
		return ses
	}
	if n := finalizeLayout(normalizeLayoutNode(ses.Layout)); n != nil {
		ses.Layout = n
	} else {
		ses.Layout = layoutFromLegacy(ses)
	}
	return ses
}

// tabSnapshotID rebuilds the stable ID of a persisted tab.
func tabSnapshotID(ts TabSnapshot) string {
	switch ts.Kind {
	case "diff":
		return "diff:" + ts.Rel
	case "commitDiff":
		return "commit:" + ts.Commit + ":" + ts.Rel
	case "mdPreview":
		return "md:" + ts.Rel
	default:
		return "file:" + ts.Rel
	}
}

// groupSnapshotActiveRel resolves a group's active tab to its rel,
// accepting both stable IDs and older rel-valued Active fields.
func groupSnapshotActiveRel(gs *GroupSnapshot) string {
	if gs == nil {
		return ""
	}
	for _, t := range gs.Tabs {
		id := t.ID
		if id == "" {
			id = tabSnapshotID(t)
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

func layoutLeafRel(n *LayoutSnapshot) string {
	if n == nil || n.Group == nil {
		return ""
	}
	return groupSnapshotActiveRel(n.Group)
}

// mirrorSessionLegacy derives legacy split fields from Layout on the save path (nil Layout = untouched).
func mirrorSessionLegacy(ses *Session) {
	if ses == nil || ses.Layout == nil {
		return
	}
	l := ses.Layout
	if l.Axis == layoutAxisRow && isLayoutLeaf(l.First) && isLayoutLeaf(l.Second) &&
		l.First.Group != nil && l.Second.Group != nil {
		if rel := layoutLeafRel(l.Second); rel != "" {
			ses.SplitOpen = true
			ses.SplitSecond = rel
			ses.SplitRatio = clampLayoutRatio(l.Ratio)
			return
		}
	}
	ses.SplitOpen = false
	ses.SplitSecond = ""
	ses.SplitRatio = 0
}

// mainWindowStateFrom snapshots top-level window fields as the "main" v4 window.
func mainWindowStateFrom(s Settings) WindowState {
	return WindowState{
		ID:                "main",
		OpenProjects:      s.OpenProjects,
		ActiveProject:     s.ActiveProject,
		SidebarWidth:      s.SidebarWidth,
		SidebarHidden:     s.SidebarHidden,
		BottomPanelHeight: s.BottomPanelHeight,
		Zoom:              s.Zoom,
	}
}

// NormalizeWindows clamps window fields, fills a missing ID on the
// first entry with "main", and drops later duplicate IDs.
func NormalizeWindows(in []WindowState) []WindowState {
	if len(in) == 0 {
		return nil
	}
	out := make([]WindowState, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, w := range in {
		if w.ID == "" {
			w.ID = "main"
		}
		if seen[w.ID] {
			continue
		}
		seen[w.ID] = true
		w.SidebarWidth = clampSidebarWidth(w.SidebarWidth)
		w.BottomPanelHeight = clampBottomPanelHeight(w.BottomPanelHeight)
		if w.Zoom < 0.25 || w.Zoom > 5 {
			w.Zoom = 0
		}
		out = append(out, w)
	}
	return out
}

// WindowStateByID returns the persisted snapshot for slot id.
func (s Settings) WindowStateByID(id string) (WindowState, bool) {
	for _, w := range s.Windows {
		if w.ID == id {
			return w, true
		}
	}
	return WindowState{}, false
}

func (s Settings) MainWindow() (WindowState, bool) { return s.WindowStateByID("main") }

// ApplyMainWindowMirror copies the "main" snapshot onto the top-level
// window fields (Windows is authoritative; top level is its mirror).
func (s *Settings) ApplyMainWindowMirror() {
	m, ok := s.MainWindow()
	if !ok {
		return
	}
	s.OpenProjects = m.OpenProjects
	s.ActiveProject = m.ActiveProject
	s.SidebarWidth = m.SidebarWidth
	s.SidebarHidden = m.SidebarHidden
	s.BottomPanelHeight = m.BottomPanelHeight
	s.Zoom = m.Zoom
}
