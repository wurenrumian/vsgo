package app

import (
	"fmt"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
	"vsgo/internal/locales"
)

// problemItem is one diagnostic with its document position resolved.
type problemItem struct {
	Rel  string
	Pos  editor.Pos // 0-based line/byte-column of diag.Start
	Diag editor.Diagnostic
	Code string // LSP diagnostic code, "" when the server sent none
}

// problemGroup is one file's diagnostics, in document order.
type problemGroup struct {
	Rel   string
	Items []problemItem
}

// problemRow is one flattened panel row: a file header or one item.
type problemRow struct {
	ID     string
	Rel    string
	Header bool
	Count  int // header only
	Item   problemItem
}

// problemGroups collects diagnostics from all open documents, sorted by path.
func (a *App) problemGroups() []problemGroup {
	if a.bufs == nil {
		return nil
	}
	docs := slices.Clone(a.bufs.Docs())
	slices.SortFunc(docs, func(x, y *buffers.Doc) int {
		switch {
		case x.Rel < y.Rel:
			return -1
		case x.Rel > y.Rel:
			return 1
		}
		return 0
	})
	var groups []problemGroup
	for _, d := range docs {
		diags := slices.Clone(d.Diagnostics())
		if len(diags) == 0 {
			continue
		}
		codes := d.DiagnosticCodes
		type codedDiag struct {
			diag editor.Diagnostic
			code string
		}
		pairs := make([]codedDiag, len(diags))
		for i, dg := range diags {
			code := ""
			if i < len(codes) {
				code = codes[i]
			}
			pairs[i] = codedDiag{diag: dg, code: code}
		}
		slices.SortStableFunc(pairs, func(x, y codedDiag) int {
			switch {
			case x.diag.Start < y.diag.Start:
				return -1
			case x.diag.Start > y.diag.Start:
				return 1
			}
			return 0
		})
		snap := d.Snapshot()
		g := problemGroup{Rel: d.Rel}
		for _, p := range pairs {
			g.Items = append(g.Items, problemItem{Rel: d.Rel, Pos: snap.Pos(p.diag.Start), Diag: p.diag, Code: p.code})
		}
		groups = append(groups, g)
	}
	return groups
}

// buildProblemRows flattens groups into header + item rows.
func buildProblemRows(groups []problemGroup) []problemRow {
	var rows []problemRow
	for _, g := range groups {
		rows = append(rows, problemRow{ID: "h:" + g.Rel, Rel: g.Rel, Header: true, Count: len(g.Items)})
		for i, it := range g.Items {
			rows = append(rows, problemRow{
				ID:   fmt.Sprintf("p:%s:%d:%d", g.Rel, it.Diag.Start, i),
				Rel:  g.Rel,
				Item: it,
			})
		}
	}
	return rows
}

// problemText is the one-line form:
// "Ln 3, Col 6 message [code] (source)" — code only when present.
func problemText(it problemItem) string {
	text := fmt.Sprintf("Ln %d, Col %d  %s", it.Pos.Line+1, it.Pos.Col+1, it.Diag.Message)
	if it.Code != "" {
		text += fmt.Sprintf(" [%s]", it.Code)
	}
	if it.Diag.Source != "" {
		text += fmt.Sprintf(" (%s)", it.Diag.Source)
	}
	return text
}

// problemRowLabel is the list row's accessible label.
func problemRowLabel(r problemRow) string {
	if r.Header {
		return fmt.Sprintf("%s (%d)", r.Rel, r.Count)
	}
	return problemText(r.Item)
}

func severityColor(sev editor.Severity) s.Color {
	switch sev {
	case editor.SeverityError:
		return colError
	case editor.SeverityWarning:
		return colWarning
	}
	return colChromeMuted
}

func severityGlyph(sev editor.Severity) string {
	switch sev {
	case editor.SeverityError:
		return "✗"
	case editor.SeverityWarning:
		return "⚠"
	}
	return "•"
}

// toggleProblems shows, focuses, or hides the bottom Problems panel.
func (a *App) toggleProblems() {
	if a.showProblems.Peek() && a.activeBottomTabPeek() != "problems" {
		a.setBottomTab("problems")
		return
	}
	next := !a.showProblems.Peek()
	a.showProblems.Set(next)
	if next {
		a.setBottomTab("problems")
	}
}

func (a *App) setBottomTab(tab string) {
	if a.bottomTab != nil {
		a.bottomTab.Set(tab)
	}
}

func (a *App) openBottomPanelCount() int {
	n := 0
	if a.showProblems != nil && a.showProblems.Get() {
		n++
	}
	if a.showErrors != nil && a.showErrors.Get() {
		n++
	}
	if a.gitState != nil && a.gitState.blameOpen != nil && a.gitState.blameOpen.Get() {
		n++
	}
	if a.showRefs != nil && a.showRefs.Get() {
		n++
	}
	return n
}

func (a *App) activeBottomTab() string {
	probs := a.showProblems != nil && a.showProblems.Get()
	errs := a.showErrors != nil && a.showErrors.Get()
	blame := a.gitState != nil && a.gitState.blameOpen != nil && a.gitState.blameOpen.Get()
	refs := a.showRefs != nil && a.showRefs.Get()
	cur := ""
	if a.bottomTab != nil {
		cur = a.bottomTab.Get()
	}
	switch cur {
	case "problems":
		if probs {
			return "problems"
		}
	case "errors":
		if errs {
			return "errors"
		}
	case "blame":
		if blame {
			return "blame"
		}
	case "references":
		if refs {
			return "references"
		}
	}
	switch {
	case probs:
		return "problems"
	case errs:
		return "errors"
	case blame:
		return "blame"
	case refs:
		return "references"
	default:
		return ""
	}
}

func (a *App) activeBottomTabPeek() string {
	probs := a.showProblems != nil && a.showProblems.Peek()
	errs := a.showErrors != nil && a.showErrors.Peek()
	blame := a.gitState != nil && a.gitState.blameOpen != nil && a.gitState.blameOpen.Peek()
	refs := a.showRefs != nil && a.showRefs.Peek()
	cur := ""
	if a.bottomTab != nil {
		cur = a.bottomTab.Peek()
	}
	switch cur {
	case "problems":
		if probs {
			return "problems"
		}
	case "errors":
		if errs {
			return "errors"
		}
	case "blame":
		if blame {
			return "blame"
		}
	case "references":
		if refs {
			return "references"
		}
	}
	switch {
	case probs:
		return "problems"
	case errs:
		return "errors"
	case blame:
		return "blame"
	case refs:
		return "references"
	default:
		return ""
	}
}

func (a *App) bottomPanelTabsBar() {
	tab := func(id, label string, open func() bool) {
		ui.Show(open, func() {
			ui.Row().Style(styleCollapseHorizMotion).Children(func() {
				active := func() bool { return a.activeBottomTab() == id }
				hover := ui.NewSignal(false)
				el := ui.Button("").Style(
					s.Height(22), s.Padding(0, 8), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
					s.Background(func() s.Color {
						if active() {
							return colEditorBG
						}
						if hover.Get() {
							return colChromeHover
						}
						return s.Transparent
					}),
					ui.Animate(motionSelected),
				).FocusRing(false).Role(ui.RoleTab).Label(label).AccessSelected(active).
					OnClick(func() { a.setBottomTab(id) })
				el.OnHover(func(in bool) { hover.Set(in) })
				el.Children(func() {
					ui.ZStack().Style(s.Height(s.Fill), s.Align(s.Center)).Children(func() {
						ui.Text(label).Style(s.FontSize(11), s.SingleLine(true), s.TextColor(func() s.Color {
							if active() {
								return colChromeText
							}
							return colChromeMuted
						}), ui.Animate(motionSelected))
					})
				})
			})
		})
	}
	ui.Row().Style(s.Width(s.Fill), s.Height(26), s.Padding(0, 6), s.Gap(4), s.Align(s.Center),
		s.Background(colSidebarBG), s.Radius(radiusControl), ui.Animate(motionTheme)).Role(ui.RoleTabList).Label("Bottom Panels").Children(func() {
		tab("problems", locales.BottomTabProblems(), func() bool { return a.showProblems.Get() })
		tab("errors", locales.BottomTabErrors(), func() bool { return a.showErrors.Get() })
		tab("blame", locales.BottomTabBlame(), func() bool { return a.gitState.blameOpen.Get() })
		tab("references", locales.BottomTabReferences(), func() bool { return a.showRefs != nil && a.showRefs.Get() })
	})
}

// Problems severity filter values (header toggle in problemsPanel).
const (
	problemFilterAll      = "all"
	problemFilterErrors   = "errors"
	problemFilterWarnings = "warnings"
)

// filterProblemGroups keeps only diagnostics matching filter (all keeps
// everything; errors/warnings keep only that severity). Groups left
func filterProblemGroups(groups []problemGroup, filter string) []problemGroup {
	if filter == problemFilterAll || filter == "" {
		return groups
	}
	var want editor.Severity
	switch filter {
	case problemFilterErrors:
		want = editor.SeverityError
	case problemFilterWarnings:
		want = editor.SeverityWarning
	default:
		return groups
	}
	var out []problemGroup
	for _, g := range groups {
		var items []problemItem
		for _, it := range g.Items {
			if it.Diag.Severity == want {
				items = append(items, it)
			}
		}
		if len(items) > 0 {
			out = append(out, problemGroup{Rel: g.Rel, Items: items})
		}
	}
	return out
}

// problemFilterState is a view over the App-owned filter signal and
// filtered-rows memo (App.problemFilter/App.problemFilterMemo).
type problemFilterState struct {
	sig  *ui.Signal[string]
	memo *ui.Memo[[]problemRow]
}

func (a *App) problemFilterState() *problemFilterState {
	if a.problemFilter == nil {
		a.problemFilter = ui.NewSignal(problemFilterAll)
	}
	if a.problemFilterMemo == nil {
		a.problemFilterMemo = ui.NewMemoFunc(func() []problemRow {
			filter := a.problemFilter.Get()
			_ = a.problemsVer.Get()
			_ = a.diagCount.Get()
			return buildProblemRows(filterProblemGroups(a.problemGroups(), filter))
		}, func(x, y []problemRow) bool { return slices.Equal(x, y) })
	}
	return &problemFilterState{sig: a.problemFilter, memo: a.problemFilterMemo}
}

func (a *App) problemFilterButton(st *problemFilterState, label, value string) {
	ui.Button(label).Style(s.Height(20), s.Padding(0, 6), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
		s.Background(func() s.Color {
			if st.sig.Get() == value {
				return s.Palette.Accent
			}
			return s.Transparent
		}),
		s.TextColor(func() s.Color {
			if st.sig.Get() == value {
				return s.Palette.AccentText
			}
			return colChromeMuted
		}),
		s.Hover(s.Background(colChromeHover)),
		s.FontSize(11), ui.Animate(motionMicro)).
		Checked(func() bool { return st.sig.Get() == value }).
		Tooltip(locales.ProblemsFilterTooltip(label)).
		OnClick(func() { st.sig.Set(value) })
}

// jumpToProblem opens the diagnostic's file and moves the caret to it.
func (a *App) jumpToProblem(it problemItem) {
	pos := it.Pos
	a.openRelAsync(it.Rel, &pos, false, true)
}

// gotoDiagnostic jumps to the next/previous diagnostic after/before
// the caret in the flattened problemGroups order, wrapping at the
// ends; with no diagnostics it toasts instead.
func (a *App) gotoDiagnostic(delta int) {
	var flat []problemItem
	for _, g := range a.problemGroups() {
		flat = append(flat, g.Items...)
	}
	if len(flat) == 0 {
		a.toastMsg(locales.ToastNoDiagnostics())
		return
	}
	idx := -1
	if d := a.activeDoc(); d != nil {
		off := a.activeEditorOffset(d)
		firstInFile, lastInFile := -1, -1
		for i, it := range flat {
			if it.Rel == d.Rel {
				if firstInFile < 0 {
					firstInFile = i
				}
				lastInFile = i
			}
		}
		if delta > 0 {
			for i, it := range flat {
				if it.Rel == d.Rel && it.Diag.Start > off {
					idx = i
					break
				}
			}
			if idx < 0 {
				if lastInFile >= 0 {
					idx = (lastInFile + 1) % len(flat)
				} else {
					idx = 0
					for i, it := range flat {
						if it.Rel > d.Rel {
							idx = i
							break
						}
					}
				}
			}
		} else {
			for i := len(flat) - 1; i >= 0; i-- {
				if flat[i].Rel == d.Rel && flat[i].Diag.Start < off {
					idx = i
					break
				}
			}
			if idx < 0 {
				if firstInFile >= 0 {
					idx = (firstInFile - 1 + len(flat)) % len(flat)
				} else {
					idx = len(flat) - 1
					for i := len(flat) - 1; i >= 0; i-- {
						if flat[i].Rel < d.Rel {
							idx = i
							break
						}
					}
				}
			}
		}
	} else if delta > 0 {
		idx = 0
	} else {
		idx = len(flat) - 1
	}
	a.jumpToProblem(flat[idx])
}

// problemsPanel is the VS Code-style bottom panel: header with a close
func (a *App) problemsPanel() {
	st := a.problemFilterState()
	ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.Background(colSidebarBG),
		s.Radius(radiusCard), s.Overflow(s.Clip), stylePanelFadeMotion).Role(ui.RoleRegion).Label(locales.BottomTabProblems()).Children(func() {
		ui.Row().Style(s.Height(28), s.Padding(0, 4, 0, 12), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text(locales.PanelProblems()).Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(colChromeText))
			ui.Text(func() string {
				if n := a.diagCount.Get(); n > 0 {
					return fmt.Sprintf("(%d)", n)
				}
				return ""
			}).Style(s.FontSize(11), s.TextColor(colChromeMuted)).ContentTransition(motionContentNumeric)
			a.problemFilterButton(st, locales.ProblemsFilterAll(), problemFilterAll)
			a.problemFilterButton(st, locales.BottomTabErrors(), problemFilterErrors)
			a.problemFilterButton(st, locales.ProblemsFilterWarnings(), problemFilterWarnings)
			ui.Box().Style(s.Grow(1))
			ui.Button("×").Style(s.Width(22), s.Height(22), s.Padding(0), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
				s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
				s.FontSize(13), s.TextColor(colChromeMuted), ui.Animate(motionMicro)).FocusRing(false).Label(locales.ProblemsClose()).
				Tooltip(locales.ProblemsCloseTooltip(a.commandKeyText("workbench.action.toggleProblemsPanel"))).
				OnClick(func() { a.showProblems.Set(false) })
		})
		ui.Show(func() bool {
			return len(st.memo.Get()) == 0
		}, func() {
			ui.Text(locales.PanelNoProblems()).Style(mutedText, s.Padding(6, 12))
		})
		list := ui.List(st.memo,
			func(row problemRow) string { return row.ID },
			func(row problemRow, r ui.ListRow) {
				a.armRowReclick(r.Element(), func() string {
					if row.Header {
						return ""
					}
					return row.Item.Rel
				}, func() bool { return a.problemSel.Peek() == row.ID }, func() {
					if !row.Header {
						a.jumpToProblem(row.Item)
					}
				})
				if row.Header {
					ui.Row().Style(s.Gap(6), s.Padding(0, 8), s.Align(s.Center)).Children(func() {
						ui.Text(row.Rel).Style(s.FontWeight(s.Bold), s.FontSize(13), s.TextColor(colChromeText), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
						ui.Text(fmt.Sprint(row.Count)).Style(s.FontSize(11), s.TextColor(colChromeMuted))
					})
					return
				}
				it := row.Item
				ink := severityColor(it.Diag.Severity)
				ui.Row().Style(s.Gap(8), s.Padding(0, 8, 0, 28), s.Align(s.Center)).Children(func() {
					ui.Text(severityGlyph(it.Diag.Severity)).Style(s.FontSize(12), s.TextColor(ink), s.SingleLine(true))
					ui.Text(fmt.Sprintf("Ln %d, Col %d", it.Pos.Line+1, it.Pos.Col+1)).Style(s.FontSize(12), s.TextColor(ink), s.SingleLine(true))
					ui.Text(it.Diag.Message).Style(s.FontSize(13), s.TextColor(colChromeText), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
					if it.Diag.Source != "" {
						ui.Text("("+it.Diag.Source+")").Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true))
					}
				})
			})
		list.Style(s.Grow(1), s.Width(s.Fill), s.Cursor(s.CursorPointer)).
			Select(a.problemSel).
			SelectionColor(colSelection).
			RowHeight(a.listRowHeight(22)).
			MoveAnimation(motionListMove).
			RowLabel(func(row problemRow) string { return problemRowLabel(row) }).
			OnActivate(func(row problemRow) {
				if !row.Header {
					a.jumpToProblem(row.Item)
				}
			})
		list.OnKey(func(k ui.KeyEvent) bool {
			if k.Key == ui.KeyEscape && k.Mods == 0 {
				a.focusActiveEditor()
				return true
			}
			return false
		})
	})
}
func (a *App) recountDiagnostics() {
	n := 0
	for _, d := range a.bufs.Docs() {
		n += len(d.Diagnostics())
	}
	a.diagCount.Set(n)
	a.problemsVer.Update(func(v int) int { return v + 1 })
}
