package app

import (
	"sort"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
	"vsgo/internal/lsp"
)

type completionItemKey struct {
	label      string
	detail     string
	insert     string
	filterText string
}

func keyForCompletion(it editor.Completion) completionItemKey {
	return completionItemKey{
		label:      it.Label,
		detail:     it.Detail,
		insert:     it.Insert,
		filterText: it.FilterText,
	}
}

type completionExtraState struct {
	extras map[completionItemKey][]lsp.Edit
	menu   *editor.CompletionMenu
}

func (c *completionExtraState) setResults(results []lsp.CompletionResult) []editor.Completion {
	items := make([]editor.Completion, len(results))
	var extras map[completionItemKey][]lsp.Edit
	for i, r := range results {
		items[i] = r.Item
		if len(r.AdditionalEdits) > 0 {
			if extras == nil {
				extras = make(map[completionItemKey][]lsp.Edit)
			}
			k := keyForCompletion(r.Item)
			if _, exists := extras[k]; !exists {
				extras[k] = r.AdditionalEdits
			}
		}
	}
	c.extras = extras
	return items
}

func (c *completionExtraState) editsFor(it editor.Completion) []lsp.Edit {
	if len(c.extras) == 0 {
		return nil
	}
	return c.extras[keyForCompletion(it)]
}

// applyCompletionAdditionalEdits applies LSP additionalTextEdits (e.g. auto-imports)
// after the editor commits a completion item, adjusting lines after compLine by lineDelta.
func (a *App) applyCompletionAdditionalEdits(d *buffers.Doc, st *editor.State, edits []lsp.Edit, compLine, lineDelta int) {
	if d == nil || len(edits) == 0 {
		return
	}
	snap := d.Snapshot()
	type ranged struct {
		start, end int
		text       string
	}
	rs := make([]ranged, 0, len(edits))
	for _, e := range edits {
		sl, el := e.StartLine, e.EndLine
		if lineDelta != 0 {
			if sl > compLine {
				sl += lineDelta
			}
			if el > compLine {
				el += lineDelta
			}
		}
		rs = append(rs, ranged{
			start: lsp.OffsetForPosition(snap, sl, e.StartChar, e.Encoding),
			end:   lsp.OffsetForPosition(snap, el, e.EndChar, e.Encoding),
			text:  e.NewText,
		})
	}
	sort.Slice(rs, func(i, j int) bool { return rs[i].start > rs[j].start })
	curBefore := -1
	if st != nil {
		curBefore = st.Cursor()
	}
	curDelta := 0
	d.Buffer.Transact(func() {
		for _, r := range rs {
			d.Buffer.Edit(editor.Edit{Start: r.start, End: r.end, Text: r.text})
			if curBefore >= 0 && r.end <= curBefore {
				curDelta += len(r.text) - (r.end - r.start)
			}
		}
	})
	if st != nil && curBefore >= 0 && curDelta != 0 && st.Cursor() == curBefore {
		st.Select(curBefore+curDelta, curBefore+curDelta)
	}
	a.pinEditedPreview(d)
}

func (a *App) renderCompletionsWithExtras(d *buffers.Doc, st *editor.State, comp *completionExtraState, panel ui.Element, m *editor.CompletionMenu) {
	comp.menu = m
	if len(comp.extras) == 0 {
		editor.DefaultCompletions(panel, m)
		return
	}
	const maxCompletionRows = 50
	ct := m.Theme()
	font := m.Font()
	lh := m.LineHeight()
	panel.Style(style.Padding(4), style.MinWidth(240), style.MaxWidth(600))
	items := m.Items()
	row := style.Of(
		style.Direction(style.Horizontal), style.Align(style.Center), style.Gap(8), style.Padding(1, 6), style.Radius(4), style.Height(lh+2),
		style.Checked(style.Background(style.Palette.Selection)),
	)
	sel := m.Selected()
	ui.ScrollView().Style(style.MaxHeight(lh*9 + 18)).Children(func() {
		for i, it := range items {
			if i >= maxCompletionRows {
				break
			}
			idx := i
			chosen := it
			ui.Box().Role(ui.RoleListItem).Label(it.Label).Checked(func() bool { return sel.Get() == idx }).
				OnClick(func() {
					edits := comp.editsFor(chosen)
					beforeSnap := d.Snapshot()
					beforeVer := d.Buffer.Version()
					beforeLines := beforeSnap.LineCount()
					compLine := beforeSnap.Pos(st.Cursor()).Line
					m.Choose(idx)
					comp.extras = nil
					if len(edits) > 0 && d.Buffer.Version() != beforeVer {
						lineDelta := d.Snapshot().LineCount() - beforeLines
						a.applyCompletionAdditionalEdits(d, st, edits, compLine, lineDelta)
					}
				}).Style(row).Children(func() {
				ui.Text(it.Kind.Icon()).Style(style.Font(font.Family), style.FontSize(font.Size-1), style.TextColor(ct.TokenColor(it.Kind.Token())), style.Width(16))
				ui.Text(it.Label).Style(style.Font(font.Family), style.FontSize(font.Size), style.TextColor(ct.Text), style.NoWrap(true))
				if it.Detail != "" {
					ui.Text(it.Detail).Style(style.FontSize(font.Size-1), style.TextColor(style.Palette.TextMuted), style.NoWrap(true), style.Grow(1), style.TextAlign(style.End))
				}
			})
		}
	})
	ui.Dynamic(func() {
		s := sel.Get()
		if s >= 0 && s < len(items) && items[s].Documentation != "" {
			ui.Divider()
			ui.Text(items[s].Documentation).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.MaxWidth(560), style.Padding(2, 6))
		}
	})
}

func (a *App) scheduleCompletionExtrasOnKey(d *buffers.Doc, st *editor.State, comp *completionExtraState, ev editor.InputEvent) {
	if ev.Kind != editor.InputKeyDown || ev.Mods != 0 || (ev.Key != ui.KeyEnter && ev.Key != ui.KeyTab) {
		return
	}
	if comp.menu == nil || len(comp.extras) == 0 {
		return
	}
	items := comp.menu.Items()
	if len(items) == 0 {
		return
	}
	sel := comp.menu.Selected().Peek()
	if sel < 0 || sel >= len(items) {
		return
	}
	edits := comp.editsFor(items[sel])
	if len(edits) == 0 {
		return
	}
	beforeSnap := d.Snapshot()
	beforeVer := d.Buffer.Version()
	beforeLines := beforeSnap.LineCount()
	compLine := beforeSnap.Pos(st.Cursor()).Line
	a.postRun(func() {
		comp.extras = nil
		if d.Buffer.Version() != beforeVer {
			lineDelta := d.Snapshot().LineCount() - beforeLines
			a.applyCompletionAdditionalEdits(d, st, edits, compLine, lineDelta)
		}
	})
}
