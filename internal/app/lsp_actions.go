package app

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"
	"vsgo/internal/bg"
	"vsgo/internal/buffers"
	"vsgo/internal/lsp"

	"github.com/egoist/mygo/ui/editor"
)

// applyEdits applies WorkspaceEdit-style edits (format, rename) to the
// open buffers, one undo step per file. Must run on the UI thread.
func (a *App) applyEdits(edits []lsp.Edit) {
	byURI := map[string][]lsp.Edit{}
	var order []string
	for _, e := range edits {
		if _, seen := byURI[e.URI]; !seen {
			order = append(order, e.URI)
		}
		byURI[e.URI] = append(byURI[e.URI], e)
	}
	for _, uri := range order {
		rel, ok := a.proj.T.URIToRel(uri)
		if !ok {
			continue
		}
		d := a.openRel(rel, nil, false)
		if d == nil {
			continue
		}
		snap := d.Snapshot()
		type ranged struct {
			start, end int
			text       string
		}
		var rs []ranged
		for _, e := range byURI[uri] {
			rs = append(rs, ranged{
				start: lsp.OffsetForPosition(snap, e.StartLine, e.StartChar, e.Encoding),
				end:   lsp.OffsetForPosition(snap, e.EndLine, e.EndChar, e.Encoding),
				text:  e.NewText,
			})
		}
		// Descending order keeps earlier offsets valid while editing.
		sort.Slice(rs, func(i, j int) bool { return rs[i].start > rs[j].start })
		d.Buffer.Transact(func() {
			for _, r := range rs {
				d.Buffer.Edit(editor.Edit{Start: r.start, End: r.end, Text: r.text})
			}
		})
		// T-0071 rule 4: programmatic edits pin a preview too.
		// (applyEdits' openRel above already pinned the target;
		// this keeps the rule explicit if that ever changes.)
		a.pinEditedPreview(d)
		if a.gitState.blameInlayRel == rel {
			a.clearBlameInlays()
			a.gitState.blameDirty.Set(true)
		}
	}
}

// FormatActive formats the active document (Shift+Alt+F in VS Code).
func (a *App) FormatActive() {
	if a.lspBlocked() {
		return
	}
	d := a.activeDoc()
	if d == nil {
		return
	}
	uri := d.URI()
	ctx := a.lspCtx
	lspm := a.lspm
	if lspm == nil {
		return
	}
	wantVer := d.Buffer.Version()
	tabSize := 4
	if d.State.TabSize > 0 {
		tabSize = d.State.TabSize
	}
	bundle := a.activeBundle
	bg.Go(func() {
		edits, err := lspm.Format(ctx, uri, tabSize, true)
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			if d.Buffer.Version() != wantVer {
				a.toastMsg("Document changed while formatting; skipped.")
				return
			}
			if err != nil {
				a.toastError("format: " + err.Error())
				return
			}
			if len(edits) == 0 {
				a.toastMsg("no formatting changes")
				return
			}
			a.applyEdits(edits)
		})
	})
}

// wholeDocRange is the LSP range covering all of d (start of the
// last line as the end), in server encoding units — column 0 is
// encoding-independent, so no conversion is needed.
func wholeDocRange(d *buffers.Doc) lsp.Range {
	last := d.Snapshot().LineCount() - 1
	if last < 0 {
		last = 0
	}
	return lsp.Range{StartLine: 0, StartChar: 0, EndLine: last, EndChar: 0}
}

// docTabSize is the tab width FormatActive has always used: the
// editor state's when set, else 4 (insertSpaces always true there).
func docTabSize(d *buffers.Doc) int {
	if d.State != nil && d.State.TabSize > 0 {
		return d.State.TabSize
	}
	return 4
}

// firstActionEdits returns the edits of the first action that has
// any (actions arrive edit-bearing only; an action whose edits were
// all filtered to other documents carries none).
func firstActionEdits(actions []lsp.CodeAction) []lsp.Edit {
	for _, a := range actions {
		if len(a.Edits) > 0 {
			return a.Edits
		}
	}
	return nil
}

// OrganizeImportsActive runs editor.action.organizeImports on the
// active document.
func (a *App) OrganizeImportsActive() {
	a.codeActionActive("source.organizeImports", "Organize Imports")
}

// FixAllActive runs editor.action.fixAll on the active document.
func (a *App) FixAllActive() {
	a.codeActionActive("source.fixAll", "Fix All")
}

// codeActionActive requests the given code-action kind for the
// active doc and applies the first matching action's edits. The
// request runs in the background behind a forced sync (so the
// server's copy is current); the apply is guarded like
// FormatActive's (bundle still active) plus a buffer-version check
// so a slow answer never lands on text the user has since edited.
// No matching action toasts (FormatActive's "no formatting
// changes" precedent); external and image docs are a no-op.
func (a *App) codeActionActive(kind, title string) {
	if a.lspBlocked() {
		return
	}
	d := a.activeDoc()
	if d == nil || d.External() || d.IsImage {
		return
	}
	uri := d.URI()
	rng := wholeDocRange(d)
	ver := d.Snapshot().Version()
	bundle := a.activeBundle
	mgr := a.lspm
	ctx := a.gitCtx()
	bg.Go(func() {
		stepCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		mgr.RequestSync(uri)
		if !mgr.WaitSynced(stepCtx, uri, ver) {
			err := stepCtx.Err()
			a.postRun(func() {
				if a.bundleIsActive(bundle) && err != nil {
					a.toastError(title + ": " + err.Error())
				}
			})
			return
		}
		actions, err := mgr.CodeActions(stepCtx, uri, rng, []string{kind})
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			if err != nil {
				a.toastError(title + ": " + err.Error())
				return
			}
			if d.Buffer.Version() != ver {
				return
			}
			edits := firstActionEdits(actions)
			if len(edits) == 0 {
				a.toastMsg(title + ": no action available")
				return
			}
			a.applyEdits(edits)
		})
	})
}

// wordAtCursor returns the identifier-ish word at the active caret.
func wordAtCursor(d *buffers.Doc) string {
	snap := d.Snapshot()
	text := snap.String()
	off := d.State.Cursor()
	if off > len(text) {
		off = len(text)
	}
	isWord := func(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }
	start := off
	for start > 0 {
		r, size := lastRuneOf(text[:start])
		if !isWord(r) {
			break
		}
		start -= size
	}
	end := off
	for end < len(text) {
		r, size := firstRuneOf(text[end:])
		if !isWord(r) {
			break
		}
		end += size
	}
	return text[start:end]
}

func firstRuneOf(s string) (rune, int) {
	for _, r := range s {
		return r, len(string(r))
	}
	return 0, 0
}

func lastRuneOf(s string) (rune, int) {
	if s == "" {
		return 0, 0
	}
	start := len(s) - 4
	if start < 0 {
		start = 0
	}
	last := start
	for i := range s[start:] {
		last = start + i
	}
	r := []rune(s[last:])[0]
	return r, len(s) - last
}

// BeginRename opens the F2 rename panel for the word at the caret.
func (a *App) BeginRename() {
	if a.lspBlocked() {
		return
	}
	d := a.activeDoc()
	if d == nil {
		return
	}
	a.renameDoc = d
	a.renameOff = d.State.Cursor()
	a.renameInput.Set(wordAtCursor(d))
	a.renameOpen.Set(true)
}

// ApplyRenamePanel runs the rename with the panel's input.
func (a *App) ApplyRenamePanel() {
	name := strings.TrimSpace(a.renameInput.Peek())
	doc := a.renameDoc
	a.renameOpen.Set(false)
	if name == "" || doc == nil {
		return
	}
	ctx := a.lspCtx
	lspm := a.lspm
	if lspm == nil {
		return
	}
	uri, off := doc.URI(), a.renameOff
	wantVer := doc.Buffer.Version()
	bundle := a.activeBundle
	bg.Go(func() {
		edits, err := lspm.Rename(ctx, uri, off, name)
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			if doc.Buffer.Version() != wantVer {
				a.toastMsg("Document changed while renaming; skipped.")
				return
			}
			if err != nil {
				a.toastError("rename: " + err.Error())
				return
			}
			a.applyEdits(edits)
		})
	})
}

// OpenOutline shows document symbols in the locations picker (Ctrl+Shift+O).
func (a *App) OpenOutline() {
	d := a.activeDoc()
	if d == nil {
		return
	}
	ctx := a.lspCtx
	uri := d.URI()
	bundle := a.activeBundle
	bg.Go(func() {
		syms, err := a.documentSymbols(ctx, uri)
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			if err != nil {
				a.toastError("outline: " + err.Error())
				return
			}
			if len(syms) == 0 {
				a.toastMsg("no symbols in this file")
				return
			}
			items := make([]pickItem, 0, len(syms))
			for _, sy := range syms {
				loc := lsp.Location{URI: uri, Line: sy.Line, Character: sy.Character, Encoding: sy.Encoding}
				indent := strings.Repeat("  ", sy.Depth)
				items = append(items, pickItem{
					ID:    fmt.Sprintf("sym-%s-%d-%d", sy.Name, sy.Line, sy.Character),
					Title: indent + sy.Name,
					Sub:   fmt.Sprintf("Ln %d", sy.Line+1),
					Rel:   d.Rel,
					Loc:   &loc,
				})
			}
			a.locItems = items
			a.pickerMode.Set("locations")
			a.pickerQuery.Set("")
			a.pickerOpen.Set(true)
			a.focusPickerInput()
		})
	})
}

// documentSymbols returns the outline of uri: through the LSP manager,
// or through the test seam symbolSource when set.
func (a *App) documentSymbols(ctx context.Context, uri string) ([]lsp.Symbol, error) {
	if a.symbolSource != nil {
		return a.symbolSource(ctx, uri)
	}
	if a.lspm == nil {
		return nil, fmt.Errorf("no language server")
	}
	return a.lspm.DocumentSymbols(ctx, uri)
}
