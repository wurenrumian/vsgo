package app

import (
	"math"
	"slices"

	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
)

// newSecondaryEditorState makes the view of doc mounted in another
// group. It shares doc.Buffer (text, undo, diagnostics) but keeps its
// own carets and scroll, so one file can show twice (D-10).
func (a *App) newSecondaryEditorState(d *buffers.Doc) *editor.State {
	if d == nil || d.State == nil || d.Buffer == nil {
		return nil
	}
	src := d.State
	st := &editor.State{
		Buffer:              d.Buffer,
		Font:                src.Font,
		LineHeight:          src.LineHeight,
		TabSize:             src.TabSize,
		Indent:              src.Indent,
		SoftWrap:            src.SoftWrap,
		WrapColumn:          src.WrapColumn,
		LineNumbers:         src.LineNumbers,
		GutterDigits:        src.GutterDigits,
		ReadOnly:            src.ReadOnly,
		Whitespace:          src.Whitespace,
		WrapGuides:          slices.Clone(src.WrapGuides),
		NoIndentGuides:      src.NoIndentGuides,
		NoScrollPastEnd:     src.NoScrollPastEnd,
		ScrollMargin:        src.ScrollMargin,
		NoAutoClose:         src.NoAutoClose,
		NoFolding:           src.NoFolding,
		NoActiveLine:        src.NoActiveLine,
		CursorShape:         src.CursorShape,
		FitContent:          src.FitContent,
		KeepScrollbars:      src.KeepScrollbars,
		NoScrollbars:        src.NoScrollbars,
		Scrollbar:           src.Scrollbar,
		Placeholder:         src.Placeholder,
		Label:               src.Label,
		Theme:               src.Theme,
		Bindings:            src.Bindings,
		MultiCursorModifier: src.MultiCursorModifier,
		DiffBase:            src.DiffBase,
		HoverDelay:          src.HoverDelay,
		NoPointerHover:      src.NoPointerHover,
		NoDefinitionClick:   src.NoDefinitionClick,
		NoDefinitionLink:    src.NoDefinitionLink,
		OnGutterClick:       src.OnGutterClick,
		GutterMarks:         slices.Clone(src.GutterMarks),
		LineBackgrounds:     slices.Clone(src.LineBackgrounds),
		TextBackgrounds:     slices.Clone(src.TextBackgrounds),
		NoInputMethod:       src.NoInputMethod,
		RenderCompletions:   src.RenderCompletions,
		RenderHover:         src.RenderHover,
	}
	st.GoTo(src.CursorPos())
	if first, _ := src.VisibleLines(); first > 0 {
		st.ScrollTo(first)
	}
	if diags := d.Diagnostics(); len(diags) > 0 {
		st.SetDiagnostics(d.Buffer.Version(), diags)
	}
	if a.gitState != nil && a.gitState.blameInlayRel == d.Rel && a.gitState.blameInlays != nil {
		st.SetInlays(a.gitState.blameInlays)
	}
	st.Refresh()
	a.wireEditorState(d, st)
	return st
}

// primaryGroupFor returns the group showing the doc's own State, or 0
// when that group is gone.
func (a *App) primaryGroupFor(rel string) int {
	if a.primaryGroup == nil || a.layout == nil {
		return 0
	}
	id := a.primaryGroup[rel]
	if id == 0 {
		return 0
	}
	g := findEditorGroup(a.layout, id)
	if g == nil {
		return 0
	}
	if _, ok := g.fileTab(rel); !ok {
		return 0
	}
	return id
}

// ensureStateForTab resolves the State mounted for t in g, creating a
// secondary one when another group already owns doc.State.
func (a *App) ensureStateForTab(g *editorGroup, t groupTab) *editor.State {
	if g == nil || t.Kind != tabFile || a.bufs == nil {
		return nil
	}
	d, ok := a.bufs.Get(t.Rel)
	if !ok || d.State == nil || d.Buffer == nil {
		return nil
	}
	if a.primaryGroup == nil {
		a.primaryGroup = map[string]int{}
	}
	if ew := a.editorWindowFor(t.Rel); ew != nil {
		if wt := ew.tabFor(t.Rel); wt != nil && wt.ownsPrimary && wt.state == d.State {
			if st := g.States[t.Rel]; st != nil && st != d.State {
				return st
			}
			st := a.newSecondaryEditorState(d)
			if st != nil {
				g.States[t.Rel] = st
			}
			return st
		}
	}
	pid := a.primaryGroupFor(t.Rel)
	if pid == 0 {
		a.primaryGroup[t.Rel] = g.ID
		delete(g.States, t.Rel)
		return d.State
	}
	if pid == g.ID {
		delete(g.States, t.Rel)
		return d.State
	}
	if st := g.States[t.Rel]; st != nil && st != d.State {
		return st
	}
	st := a.newSecondaryEditorState(d)
	if st != nil {
		g.States[t.Rel] = st
	}
	return st
}

// stateForTab is ensureStateForTab for render and save paths.
func (a *App) stateForTab(g *editorGroup, t groupTab) *editor.State {
	return a.ensureStateForTab(g, t)
}

// stateForGroupRel resolves the view of rel in g, if g shows it.
func (a *App) stateForGroupRel(g *editorGroup, rel string) *editor.State {
	if g == nil {
		return nil
	}
	t, ok := g.fileTab(rel)
	if !ok {
		return nil
	}
	return a.ensureStateForTab(g, t)
}

// releaseEditorState cancels in-flight animations/requests and drops
// per-state map entries for a discarded editor.State.
func (a *App) releaseEditorState(st *editor.State) {
	if a == nil || st == nil {
		return
	}
	delete(a.wiredStates, st)
	a.forgetLSPState(st)
	a.cancelSearchJump(st)
	a.cancelEditorJumpScroll(st)
}

// releaseBuffersDocs drops per-doc save signals, pending-save entries,
// and editor-state hooks for every doc owned by bufs.
func (a *App) releaseBuffersDocs(bufs *buffers.Manager) {
	if a == nil || bufs == nil {
		return
	}
	for _, d := range bufs.Docs() {
		a.deleteDocSaveRev(d)
		a.clearPendingSave(d, false)
		delete(a.saveChainInFlight, d)
		a.releaseEditorState(d.State)
	}
}

// stopGroupMotion stops minimap thumb motion and releases secondary
// editor states belonging to g before g is discarded.
func (a *App) stopGroupMotion(g *editorGroup) {
	if g == nil {
		return
	}
	if g.minimap != nil {
		g.minimap.stopThumbMotion()
	}
	for _, st := range g.States {
		a.releaseEditorState(st)
	}
}

// releaseTabState drops t's group view before the tab leaves g: a
// secondary state is discarded, and a leaving primary promotes the
// first remaining view to doc.State so edits and callbacks survive.
func (a *App) releaseTabState(g *editorGroup, t groupTab) {
	if g == nil || t.Kind != tabFile || a.bufs == nil {
		return
	}
	d, ok := a.bufs.Get(t.Rel)
	if !ok {
		if st := g.States[t.Rel]; st != nil {
			a.releaseEditorState(st)
		}
		delete(g.States, t.Rel)
		if a.primaryGroup[t.Rel] == g.ID {
			delete(a.primaryGroup, t.Rel)
		}
		return
	}
	if a.primaryGroupFor(t.Rel) != g.ID {
		if st := g.States[t.Rel]; st != nil {
			a.releaseEditorState(st)
		}
		delete(g.States, t.Rel)
		return
	}
	var next *editorGroup
	for _, other := range a.leafGroups() {
		if other.ID == g.ID {
			continue
		}
		if _, ok := other.fileTab(t.Rel); ok {
			next = other
			break
		}
	}
	if next == nil {
		if ew := a.editorWindowFor(t.Rel); ew != nil {
			if wt := ew.tabFor(t.Rel); wt != nil && !wt.ownsPrimary && wt.state != nil {
				old := d.State
				d.State = wt.state
				wt.ownsPrimary = true
				a.wireEditorState(d, wt.state)
				if old != nil && old != wt.state {
					a.releaseEditorState(old)
				}
			}
		}
		delete(g.States, t.Rel)
		delete(a.primaryGroup, t.Rel)
		return
	}
	old := d.State
	st := next.States[t.Rel]
	if st == nil {
		st = a.newSecondaryEditorState(d)
	}
	if st != nil && st != old {
		d.State = st
		a.wireEditorState(d, st)
	}
	if old != nil && old != st {
		a.releaseEditorState(old)
	}
	delete(next.States, t.Rel)
	delete(g.States, t.Rel)
	a.primaryGroup[t.Rel] = next.ID
	next.shownRel = ""
	next.bump()
}

// dropRelState forgets every view of rel without promoting: used when
// the doc itself is closing.
func (a *App) dropRelState(g *editorGroup, rel string) {
	if g == nil {
		return
	}
	if st := g.States[rel]; st != nil {
		a.releaseEditorState(st)
	}
	delete(g.States, rel)
	if a.primaryGroup[rel] == g.ID {
		delete(a.primaryGroup, rel)
	}
}

// pendingJumpPos is a landing requested by one group.
type pendingJumpPos struct {
	Pos       editor.Pos
	SelectLen int // optional byte length to select from Pos (search hits)
	Group     int // 0 = any group (legacy callers)
}

func (a *App) markPendingGoto(rel string, pos editor.Pos, g *editorGroup) {
	a.markPendingGotoSelect(rel, pos, 0, g)
}

func (a *App) markPendingGotoSelect(rel string, pos editor.Pos, selectLen int, g *editorGroup) {
	if a.pendingGoto == nil {
		a.pendingGoto = map[string]pendingJumpPos{}
	}
	id := 0
	if g != nil {
		id = g.ID
	}
	a.pendingGoto[rel] = pendingJumpPos{Pos: pos, SelectLen: selectLen, Group: id}
}

// takePendingGotoSelect consumes a landing only in the group it was meant
// for; another same-file view keeps its own caret.
func (a *App) takePendingGotoSelect(g *editorGroup, rel string) (editor.Pos, int, bool) {
	e, ok := a.pendingGoto[rel]
	if !ok {
		return editor.Pos{}, 0, false
	}
	if e.Group != 0 && (g == nil || g.ID != e.Group) {
		return editor.Pos{}, 0, false
	}
	delete(a.pendingGoto, rel)
	return e.Pos, e.SelectLen, true
}

// forEachEditorState calls fn for every mounted view of d, deduped by
// pointer. A doc from an inactive bundle (same rel as an active one)
// only gets its own State: the active layout's views belong to another
// project and must not receive its DiffBase or diagnostics.
func (a *App) forEachEditorState(d *buffers.Doc, fn func(*editor.State)) {
	if fn == nil || d == nil || d.State == nil {
		return
	}
	seen := map[*editor.State]bool{}
	visit := func(st *editor.State) {
		if st == nil || seen[st] {
			return
		}
		seen[st] = true
		fn(st)
	}
	visit(d.State)
	if a.bufs == nil {
		return
	}
	if cur, ok := a.bufs.Get(d.Rel); !ok || cur != d {
		return
	}
	walkGroups(a.layout, func(g *editorGroup) {
		if _, ok := g.fileTab(d.Rel); ok {
			visit(g.States[d.Rel])
		}
	})
	if a.orchestrator != nil {
		for _, ew := range a.orchestrator.editorWindows {
			if ew.owner != a {
				continue
			}
			for _, t := range ew.tabs {
				if t.doc == d {
					visit(t.state)
				}
			}
		}
	}
}

// groupForState resolves the group mounting st.
func (a *App) groupForState(d *buffers.Doc, st *editor.State) *editorGroup {
	if d == nil || st == nil || a.bufs == nil {
		return nil
	}
	var found *editorGroup
	walkGroups(a.layout, func(g *editorGroup) {
		if found != nil {
			return
		}
		if _, ok := g.fileTab(d.Rel); !ok {
			return
		}
		if a.primaryGroup[d.Rel] == g.ID && d.State == st {
			found = g
			return
		}
		if g.States[d.Rel] == st {
			found = g
		}
	})
	return found
}

// activeEditorState is the focused editor window's active tab view
// when it has native focus, else the focused group's file view.
func (a *App) activeEditorState() *editor.State {
	if ew := a.activeEditorWindow; ew != nil {
		if t := ew.activeTab(); t != nil && t.state != nil {
			return t.state
		}
	}
	g := a.focusedGroupPeek()
	if g == nil {
		return nil
	}
	t, ok := g.activeTab()
	if !ok || t.Kind != tabFile {
		return nil
	}
	return a.stateForTab(g, t)
}

// focusedEditorStateFor is the view d is shown in inside the focused
// editor window (when it holds native focus and shows d), else inside
// the focused group, falling back to doc.State.
func (a *App) focusedEditorStateFor(d *buffers.Doc) *editor.State {
	if d == nil {
		return nil
	}
	if ew := a.activeEditorWindow; ew != nil {
		if t := ew.tabFor(d.Rel); t != nil && t.doc == d && t.state != nil {
			return t.state
		}
	}
	if g := a.focusedGroupPeek(); g != nil {
		if st := a.stateForGroupRel(g, d.Rel); st != nil {
			return st
		}
	}
	return d.State
}

// activeEditorCursor is the focused view's caret, or the doc's own.
func (a *App) activeEditorCursor(d *buffers.Doc) editor.Pos {
	if st := a.focusedEditorStateFor(d); st != nil {
		return st.CursorPos()
	}
	return editor.Pos{}
}

// activeEditorOffset is the focused view's byte caret offset.
func (a *App) activeEditorOffset(d *buffers.Doc) int {
	if st := a.focusedEditorStateFor(d); st != nil {
		return st.Cursor()
	}
	return 0
}

// moveTabBetweenGroups moves a tab and its view state across groups.
func (a *App) moveTabBetweenGroups(from, to *editorGroup, id string) bool {
	if from == nil || to == nil || from == to {
		return false
	}
	t, ok := from.findTab(id)
	if !ok {
		return false
	}
	if t.Kind == tabFile && a.bufs != nil {
		rel := t.Rel
		fromPrimary := a.primaryGroupFor(rel) == from.ID
		_, toHas := to.fileTab(rel)
		dropState := func(g *editorGroup) {
			if st := g.States[rel]; st != nil {
				a.releaseEditorState(st)
			}
			delete(g.States, rel)
		}
		switch {
		case fromPrimary:
			dropState(to)
			a.primaryGroup[rel] = to.ID
		case toHas:
			dropState(from)
		default:
			if st := from.States[rel]; st != nil {
				to.States[rel] = st
				delete(from.States, rel)
			}
		}
	}
	if (t.Kind == tabDiff || t.Kind == tabCommitDiff) && from.Diffs[id] != nil && to.Diffs[id] == nil {
		if to.Diffs == nil {
			to.Diffs = map[string]*editor.DiffState{}
		}
		to.Diffs[id] = from.Diffs[id]
	}
	if t.Kind == tabConflictDiff && from.Conflicts[id] != nil && to.Conflicts[id] == nil {
		if to.Conflicts == nil {
			to.Conflicts = map[string]*conflictViewState{}
		}
		to.Conflicts[id] = from.Conflicts[id]
	}
	if !moveTab(from, to, id) {
		return false
	}
	if len(from.Tabs) == 0 {
		a.pruneEmptyGroups()
	}
	if t.Kind == tabFile {
		to.shownRel = ""
		to.focusPending = false
		if fg := a.focusedGroupPeek(); fg != nil {
			to.focusPending = fg.ID == to.ID
		}
	}
	return true
}

// groupRect is a leaf's rectangle in the split tree, normalized 0..1.
type groupRect struct {
	X, Y, W, H float64
}

func (r groupRect) centerX() float64 { return r.X + r.W/2 }
func (r groupRect) centerY() float64 { return r.Y + r.H/2 }

// groupRects lays the tree out in unit space for spatial commands.
func groupRects(n *splitNode, x, y, w, h float64, out map[int]groupRect) {
	if n == nil || w <= 0 || h <= 0 {
		return
	}
	if n.Group != nil {
		out[n.Group.ID] = groupRect{X: x, Y: y, W: w, H: h}
		return
	}
	ratio := 0.5
	if n.Ratio != nil {
		ratio = float64(n.Ratio.Peek()) / 100
	}
	if ratio <= 0 || ratio >= 1 {
		ratio = 0.5
	}
	if n.Axis == splitAxisColumn {
		top := h * ratio
		groupRects(n.First, x, y, w, top, out)
		groupRects(n.Second, x, y+top, w, h-top, out)
		return
	}
	left := w * ratio
	groupRects(n.First, x, y, left, h, out)
	groupRects(n.Second, x+left, y, w-left, h, out)
}

// spatialGroup finds the nearest group to the left (direction -1) or
// right (+1) of from, so "Move to Left/Right Group" matches the screen
// even in nested row/column layouts.
func (a *App) spatialGroup(from *editorGroup, direction int) *editorGroup {
	if from == nil {
		return nil
	}
	rects := map[int]groupRect{}
	groupRects(a.layout, 0, 0, 1, 1, rects)
	cur, ok := rects[from.ID]
	if !ok {
		return nil
	}
	var best *editorGroup
	bestDx, bestDy := 0.0, 0.0
	for _, g := range a.leafGroups() {
		if g.ID == from.ID {
			continue
		}
		r, ok := rects[g.ID]
		if !ok {
			continue
		}
		dx := r.centerX() - cur.centerX()
		if direction < 0 && dx >= 0 || direction > 0 && dx <= 0 {
			continue
		}
		if math.Min(r.Y+r.H, cur.Y+cur.H)-math.Max(r.Y, cur.Y) <= 1e-6 {
			continue // no shared rows: not a left/right neighbour
		}
		dy := r.centerY() - cur.centerY()
		adx, ady := math.Abs(dx), math.Abs(dy)
		if best == nil || adx < bestDx-1e-6 || (math.Abs(adx-bestDx) <= 1e-6 && ady < bestDy) {
			best, bestDx, bestDy = g, adx, ady
		}
	}
	return best
}

// moveActiveTabByGroup moves the focused tab by delta groups in
// preorder (next group = +1), wrapping at the ends.
func (a *App) moveActiveTabByGroup(delta int) bool {
	return a.moveActiveTabByGroupMode(delta, true)
}

// moveActiveTabDirection moves to the spatially left/right group.
func (a *App) moveActiveTabDirection(delta int) bool {
	return a.moveActiveTabByGroupMode(delta, false)
}

func (a *App) moveActiveTabByGroupMode(delta int, wrap bool) bool {
	from := a.focusedGroupPeek()
	if from == nil {
		return false
	}
	t, ok := from.activeTab()
	if !ok {
		return false
	}
	groups := a.leafGroups()
	if len(groups) < 2 {
		return false
	}
	var to *editorGroup
	if wrap {
		idx := 0
		for i, g := range groups {
			if g.ID == from.ID {
				idx = i
				break
			}
		}
		next := ((idx+delta)%len(groups) + len(groups)) % len(groups)
		to = groups[next]
	} else {
		to = a.spatialGroup(from, delta)
	}
	if to == nil || to.ID == from.ID {
		return false
	}
	if !a.moveTabBetweenGroups(from, to, t.ID) {
		return false
	}
	a.focusGroup(to)
	a.groupTabsChanged()
	return true
}
