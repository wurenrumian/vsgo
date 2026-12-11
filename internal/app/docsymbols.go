package app

import (
	"slices"

	"vsgo/internal/bg"
	"vsgo/internal/buffers"
	"vsgo/internal/lsp"
)

// Document-symbol cache for the breadcrumb symbol segments
// (T-0063): fetched once per doc activation (wireEditor tail) off
// the UI thread, then read purely by the breadcrumb strip. No
// per-keystroke refresh; a save (or a language-override change)
// refetches. Failures are silent and leave the cache empty, which
// the breadcrumbs render as today's path-only strip.

// fetchDocSymbols loads d's outline into the cache once; repeated
// calls are no-ops until the rel is evicted (save, language change,
// fetch failure). Unknown/external rels simply miss the cache,
// which callers treat as "no symbol segment".
func (a *App) fetchDocSymbols(d *buffers.Doc) {
	if d == nil || d.IsImage || d.IsBinary {
		return
	}
	// Capture the symbol source + manager on the UI thread: the
	// background fetch must not read a.lspm/a.symbolSource raced
	// against a bundle switch or teardown.
	symSrc := a.symbolSource
	lspm := a.lspm
	if symSrc == nil && lspm == nil {
		return
	}
	if a.docSymsRequested == nil {
		a.docSymsRequested = map[string]bool{}
	}
	if a.docSymsRequested[d.Rel] {
		return
	}
	a.docSymsRequested[d.Rel] = true
	if a.docSyms == nil {
		a.docSyms = map[string][]lsp.Symbol{}
	}
	symsMap, reqMap := a.docSyms, a.docSymsRequested
	uri, rel := d.URI(), d.Rel
	ctx := a.lspCtx
	bundle := a.activeBundle
	active := a.bundleIsActive(bundle)
	bg.Go(func() {
		var syms []lsp.Symbol
		var err error
		if symSrc != nil {
			syms, err = symSrc(ctx, uri)
		} else {
			syms, err = lspm.DocumentSymbols(ctx, uri)
		}
		a.postRun(func() {
			if err != nil {
				delete(reqMap, rel)
				return
			}
			symsMap[rel] = syms
			if active && a.bundleIsActive(bundle) && a.docSymsVer != nil {
				a.docSymsVer.Update(func(v int) int { return v + 1 })
			}
		})
	})
}

// evictDocSymbols drops d's cached outline and re-arms the fetch
// (save completion, language-override change).
func (a *App) evictDocSymbols(rel string) {
	if a.docSyms != nil {
		delete(a.docSyms, rel)
	}
	if a.docSymsRequested != nil {
		delete(a.docSymsRequested, rel)
	}
}

// symbolChainAt returns the ancestor chain of symbols containing
// line (0-based), outermost first, over the flattened DFS outline:
// the deepest containing symbol wins, its stack at that moment is
// the chain. A symbol whose EndLine fell behind its Line (point
// ranges from flat servers) contains only its own line. Pure.
func symbolChainAt(syms []lsp.Symbol, line int) []lsp.Symbol {
	var stack, best []lsp.Symbol
	for _, sy := range syms {
		for len(stack) > 0 && stack[len(stack)-1].Depth >= sy.Depth {
			stack = stack[:len(stack)-1]
		}
		stack = append(stack, sy)
		end := sy.EndLine
		if end < sy.Line {
			end = sy.Line
		}
		if line >= sy.Line && line <= end && len(stack) > len(best) {
			best = slices.Clone(stack)
		}
	}
	return best
}

// breadcrumbSymbolChain resolves the symbol segments for rel's
// breadcrumb strip: the cached chain at the doc's current caret
// line. Reads the caret through the editor, so a binding calling
// this re-runs on caret moves. Unknown rels (external-doc keys,
// unopened files) and missing caches degrade to no segments.
func (a *App) breadcrumbSymbolChain(rel string) []lsp.Symbol {
	if a.bufs == nil {
		return nil
	}
	d, ok := a.bufs.Get(rel)
	if !ok || d.State == nil || d.IsImage || d.IsBinary {
		return nil
	}
	syms := a.docSyms[rel]
	if len(syms) == 0 {
		return nil
	}
	return symbolChainAt(syms, d.State.CursorPos().Line)
}

// jumpToSymbolSeg lands the caret on a breadcrumb symbol segment's
// start, through the same location jump definitions use.
func (a *App) jumpToSymbolSeg(d *buffers.Doc, sy lsp.Symbol) {
	a.jumpToLocation(lsp.Location{URI: d.URI(), Line: sy.Line, Character: sy.Character, Encoding: sy.Encoding})
}
