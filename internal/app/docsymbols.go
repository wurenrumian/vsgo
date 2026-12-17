package app

import (
	"slices"

	"vsgo/internal/bg"
	"vsgo/internal/buffers"
	"vsgo/internal/lsp"
)

// fetchDocSymbols loads d's outline into the cache once; repeated
func (a *App) fetchDocSymbols(d *buffers.Doc) {
	if d == nil || d.IsImage || d.IsBinary || d.Untitled() {
		return
	}
	// Capture the symbol source + manager on the UI thread: the
	// background fetch must not read a.lspm/a.symbolSource raced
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
	ver := d.Buffer.Version()
	bufs := a.bufs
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
			// Drop results for a doc that was closed or edited while the
			// request was in flight; re-arm so a later open/save refetches.
			if bufs == nil || d.Buffer.Version() != ver {
				delete(reqMap, rel)
				return
			}
			if cur, ok := bufs.Get(rel); !ok || cur != d {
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
func (a *App) evictDocSymbols(rel string) {
	if a.docSyms != nil {
		delete(a.docSyms, rel)
	}
	if a.docSymsRequested != nil {
		delete(a.docSymsRequested, rel)
	}
}

// symbolChainAt returns the ancestor chain of symbols containing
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

// symbolSiblings lists chain[idx] and its siblings in document order:
// same Depth, and when chain has a parent above idx, starting within
// the parent's [Line, EndLine] range (parent itself excluded).
func symbolSiblings(syms []lsp.Symbol, chain []lsp.Symbol, idx int) []lsp.Symbol {
	if idx < 0 || idx >= len(chain) || len(syms) == 0 {
		return nil
	}
	cur := chain[idx]
	hasParent := idx > 0
	var parent lsp.Symbol
	lo, hi := 0, 0
	if hasParent {
		parent = chain[idx-1]
		lo = parent.Line
		hi = parent.EndLine
		if hi < lo {
			hi = lo
		}
	}
	var out []lsp.Symbol
	for _, sy := range syms {
		if sy.Depth != cur.Depth {
			continue
		}
		if hasParent {
			if sy == parent {
				continue
			}
			if sy.Line < lo || sy.Line > hi {
				continue
			}
		}
		out = append(out, sy)
	}
	return out
}

// breadcrumbSymbolChain resolves the symbol segments for rel's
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
	st := a.focusedEditorStateFor(d)
	if st == nil {
		return nil
	}
	return symbolChainAt(syms, st.CursorPos().Line)
}

// jumpToSymbolSeg lands the caret on a breadcrumb symbol segment's
func (a *App) jumpToSymbolSeg(d *buffers.Doc, sy lsp.Symbol) {
	a.jumpToLocation(lsp.Location{URI: d.URI(), Line: sy.Line, Character: sy.Character, Encoding: sy.Encoding})
}
