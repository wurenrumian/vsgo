package app

import (
	"strings"

	"github.com/egoist/mygo/ui"
)

// initKBCaches wires the keybindings page memos so the unified rows,
// filtered results, counts and virtualized display rows compute once per
// changed input instead of per render.
func (a *App) initKBCaches() {
	a.kbAllMemo = ui.NewMemoFunc(func() []kbUnifiedRow {
		_ = a.kbDataVer.Get()
		return kbUnifiedRows(a.buildKbRows(), a.buildEditorKbRows())
	}, func(x, y []kbUnifiedRow) bool { return false })
	a.kbFilteredMemo = ui.NewMemoFunc(func() []kbUnifiedRow {
		all := a.kbUnifiedAll()
		words := matchWords(strings.TrimSpace(a.kbPageQuery.Get()))
		rows := kbFilterUnified(all, words)
		if a.kbOnlyConflictsSig().Get() {
			var out []kbUnifiedRow
			for _, r := range rows {
				if r.conflicted() {
					out = append(out, r)
				}
			}
			rows = out
		}
		return rows
	}, func(x, y []kbUnifiedRow) bool { return false })
	a.kbCountsMemo = ui.NewMemoFunc(func() kbPageCounts {
		return kbCounts(a.kbUnifiedAll())
	}, func(x, y kbPageCounts) bool { return x != y })
	a.kbRowsMemo = ui.NewMemoFunc(func() []kbDisplayRow {
		return buildKBDisplayRows(a.kbFilteredUnified(), a.kbViewSig().Get())
	}, func(x, y []kbDisplayRow) bool { return false })
}

func (a *App) kbUnifiedAll() []kbUnifiedRow {
	if a.kbAllMemo != nil {
		return a.kbAllMemo.Get()
	}
	return kbUnifiedRows(a.buildKbRows(), a.buildEditorKbRows())
}

func (a *App) kbFilteredUnified() []kbUnifiedRow {
	if a.kbFilteredMemo != nil {
		return a.kbFilteredMemo.Get()
	}
	words := matchWords(strings.TrimSpace(a.kbPageQuery.Get()))
	rows := kbFilterUnified(a.kbUnifiedAll(), words)
	if a.kbOnlyConflictsSig().Get() {
		var out []kbUnifiedRow
		for _, r := range rows {
			if r.conflicted() {
				out = append(out, r)
			}
		}
		rows = out
	}
	return rows
}

func (a *App) kbCountsCached() kbPageCounts {
	if a.kbCountsMemo != nil {
		return a.kbCountsMemo.Get()
	}
	return kbCounts(a.kbUnifiedAll())
}
