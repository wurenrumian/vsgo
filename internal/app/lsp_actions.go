package app

import (
	"context"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"
	"time"
	"unicode"
	"vsgo/internal/bg"
	"vsgo/internal/buffers"
	"vsgo/internal/locales"
	"vsgo/internal/lsp"
	"vsgo/internal/transport"

	"github.com/egoist/mygo/ui/editor"
)

// applyEdits applies WorkspaceEdit-style edits (format, rename) to the
// open buffers, one undo step per file. Must run on the UI thread.
func (a *App) applyEdits(edits []lsp.Edit) { a.applyEditsThen(edits, nil) }

// applyEditsThen preloads unopened remote targets off the UI thread
// before applying edits and calling after once they landed.
func (a *App) applyEditsThen(edits []lsp.Edit, after func()) {
	a.applyEditsThenGuard(edits, nil, after)
}

func (a *App) applyEditsThenGuard(edits []lsp.Edit, stillValid func() bool, after func()) {
	finish := func() {
		if after != nil {
			after()
		}
	}
	if len(edits) == 0 || a.proj == nil || a.proj.T == nil || a.bufs == nil || !a.saveIsRemote() {
		a.applyEditsNow(edits)
		finish()
		return
	}
	t := a.proj.T
	bufs := a.bufs
	bundle := a.activeBundle
	var missing []string
	seen := map[string]bool{}
	for _, e := range edits {
		rel, ok := t.URIToRel(e.URI)
		if !ok {
			continue
		}
		if _, open := bufs.Get(rel); open || seen[rel] {
			continue
		}
		seen[rel] = true
		missing = append(missing, rel)
	}
	if len(missing) == 0 {
		a.applyEditsNow(edits)
		finish()
		return
	}
	ctx := a.gitCtx()
	bg.Go(func() {
		type fetched struct {
			rel  string
			data []byte
			info transport.Info
			err  error
		}
		got := make([]fetched, len(missing))
		for i, rel := range missing {
			if ctx.Err() != nil {
				break
			}
			data, info, err := fetchRemoteFileWithBase(ctx, bundle, bufs, rel)
			got[i] = fetched{rel: rel, data: data, info: info, err: err}
		}
		a.postRun(func() {
			if ctx.Err() != nil || !a.bundleIsActive(bundle) || a.bufs != bufs || a.proj == nil || a.proj.T != t || (stillValid != nil && !stillValid()) {
				finish()
				return
			}
			for _, f := range got {
				if f.err != nil {
					if !errors.Is(f.err, buffers.ErrTooLarge) {
						a.toastError(f.err.Error())
					}
					continue
				}
				_, _ = bufs.OpenPreloaded(f.rel, f.data, f.info)
			}
			filtered := make([]lsp.Edit, 0, len(edits))
			for _, e := range edits {
				if rel, ok := t.URIToRel(e.URI); ok {
					if _, open := bufs.Get(rel); !open {
						continue
					}
				}
				filtered = append(filtered, e)
			}
			a.applyEditsNow(filtered)
			finish()
		})
	})
}

func (a *App) applyEditsNow(edits []lsp.Edit) {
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
		sort.Slice(rs, func(i, j int) bool { return rs[i].start > rs[j].start })
		d.Buffer.Transact(func() {
			for _, r := range rs {
				d.Buffer.Edit(editor.Edit{Start: r.start, End: r.end, Text: r.text})
			}
		})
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
	if d == nil || d.External() || d.IsImage || d.Untitled() {
		return
	}
	uri := d.URI()
	ctx := a.gitCtx()
	lspm := a.lspm
	if lspm == nil {
		return
	}
	wantVer := d.Buffer.Version()
	tabSize := stateTabSize(d, a.focusedEditorStateFor(d))
	insertSpaces := insertSpacesForDoc(d)
	bundle := a.activeBundle
	bg.Go(func() {
		reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		edits, err := lspm.Format(reqCtx, uri, tabSize, insertSpaces)
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			if d.Buffer.Version() != wantVer {
				a.toastMsg(locales.ToastLspFormatChangedSkipped())
				return
			}
			if err != nil {
				if errors.Is(err, context.Canceled) {
					return
				}
				a.toastError(locales.ToastLspFormatError(err.Error()))
				return
			}
			if len(edits) == 0 {
				a.toastMsg(locales.ToastLspNoFormattingChanges())
				return
			}
			a.applyEdits(edits)
		})
	})
}

// insertSpacesForDoc reports whether LSP formatting should indent with spaces.
func insertSpacesForDoc(d *buffers.Doc) bool {
	if d == nil {
		return true
	}
	switch d.LanguageID() {
	case "go", "makefile":
		return false
	}
	return true
}

// wholeDocRange returns the LSP range spanning the entire document.
func wholeDocRange(d *buffers.Doc) lsp.Range {
	last := max(d.Snapshot().LineCount()-1, 0)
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
	a.codeActionActive("source.organizeImports", locales.CommandEditorActionOrganizeImports())
}

// FixAllActive runs editor.action.fixAll on the active document.
func (a *App) FixAllActive() {
	a.codeActionActive("source.fixAll", locales.CommandEditorActionFixAll())
}

// codeActionActive requests and applies the first matching code action for the active doc.
func (a *App) codeActionActive(kind, title string) {
	if a.lspBlocked() {
		return
	}
	d := a.activeDoc()
	if d == nil || d.External() || d.IsImage || d.Untitled() {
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
					a.toastError(locales.ToastLspActionError(title, err.Error()))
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
				a.toastError(locales.ToastLspActionError(title, err.Error()))
				return
			}
			if d.Buffer.Version() != ver {
				return
			}
			edits := firstActionEdits(actions)
			if len(edits) == 0 {
				a.toastMsg(locales.ToastLspNoAction(title))
				return
			}
			a.applyEdits(edits)
		})
	})
}

// wordAtCursor returns the identifier-ish word at the active caret.
func wordAtCursor(d *buffers.Doc, st *editor.State) string {
	if d == nil {
		return ""
	}
	if st == nil {
		st = d.State
	}
	if st == nil {
		return ""
	}
	snap := d.Snapshot()
	text := snap.String()
	off := min(st.Cursor(), len(text))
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
	start := max(len(s)-4, 0)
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
	if d == nil || d.External() || d.IsImage || d.Untitled() {
		return
	}
	a.renameDoc = d
	st := a.focusedEditorStateFor(d)
	if st == nil {
		return
	}
	a.renameOff = st.Cursor()
	a.renameInput.Set(wordAtCursor(d, st))
	a.renameOwner = a.activeEditorWindow
	a.renameOpen.Set(true)
}

// ApplyRenamePanel runs the rename with the panel's input.
func (a *App) ApplyRenamePanel() {
	name := strings.TrimSpace(a.renameInput.Peek())
	doc := a.renameDoc
	owner := a.renameOwner
	a.renameOwner = nil
	a.renameOpen.Set(false)
	if owner != nil {
		owner.focusEditor()
	} else {
		a.focusActiveEditor()
	}
	if name == "" || doc == nil || doc.External() || doc.IsImage || doc.Untitled() {
		return
	}
	ctx := a.gitCtx()
	lspm := a.lspm
	if lspm == nil {
		return
	}
	uri, off := doc.URI(), a.renameOff
	wantVer := doc.Buffer.Version()
	bundle := a.activeBundle
	bg.Go(func() {
		reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		edits, err := lspm.Rename(reqCtx, uri, off, name)
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			if doc.Buffer.Version() != wantVer {
				a.toastMsg(locales.ToastLspRenameChangedSkipped())
				return
			}
			if err != nil {
				if errors.Is(err, context.Canceled) {
					return
				}
				a.toastError(locales.ToastRenameError(err.Error()))
				return
			}
			a.applyEdits(edits)
		})
	})
}

// OpenOutline shows document symbols in the locations picker (Ctrl+Shift+O).
func (a *App) OpenOutline() {
	if a.lspBlocked() {
		return
	}
	d := a.activeDoc()
	if d == nil {
		return
	}
	ctx := a.gitCtx()
	uri := d.URI()
	bundle := a.activeBundle
	lspm := a.lspm
	src := a.symbolSource
	ticket := a.outlineGen.Next()
	bg.Go(func() {
		reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		var (
			syms []lsp.Symbol
			err  error
		)
		if src != nil {
			syms, err = src(reqCtx, uri)
		} else if lspm != nil {
			syms, err = lspm.DocumentSymbols(reqCtx, uri)
		} else {
			err = fmt.Errorf("no language server")
		}
		a.postRun(func() {
			if !ticket.Current() || !a.bundleIsActive(bundle) {
				return
			}
			if err != nil {
				if errors.Is(err, context.Canceled) {
					return
				}
				a.toastError(locales.ToastLspOutlineError(err.Error()))
				return
			}
			if len(syms) == 0 {
				a.toastMsg(locales.ToastLspNoSymbols())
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
			a.showPicker()
			a.focusPickerInput()
		})
	})
}

// activeSelectionByteRange returns the primary selection's [start, end]
// byte offsets in d; when empty and expandLine is true, it expands to
// the full line under the caret (matching VS Code Format Selection).
func activeSelectionByteRange(d *buffers.Doc, st *editor.State, expandLine bool) (int, int) {
	if d == nil {
		return 0, 0
	}
	if st == nil {
		st = d.State
	}
	if st == nil {
		return 0, 0
	}
	start, end := st.Cursor(), st.Cursor()
	if sels := st.Selections(); len(sels) > 0 {
		start, end = sels[0].Start(), sels[0].End()
	}
	if start == end && expandLine {
		snap := d.Snapshot()
		p := snap.Pos(start)
		lineText := snap.Line(p.Line)
		start = snap.Offset(editor.Pos{Line: p.Line, Col: 0})
		end = start + len(lineText)
	}
	return start, end
}

// QuickFixActive queries all edit-bearing code actions at the active
// selection/caret and presents them in the picker. Command-only actions
// stay filtered out by lsp.Manager.CodeActions (no workspace/executeCommand).
func (a *App) QuickFixActive() {
	if a.lspBlocked() {
		return
	}
	d := a.activeDoc()
	if d == nil || d.External() || d.IsImage || d.Untitled() {
		return
	}
	st := a.focusedEditorStateFor(d)
	startOff, endOff := activeSelectionByteRange(d, st, false)
	uri := d.URI()
	ver := d.Snapshot().Version()
	bundle := a.activeBundle
	mgr := a.lspm
	src := a.codeActionSource
	if src == nil && mgr == nil {
		return
	}
	ctx := a.gitCtx()
	title := locales.CommandEditorActionQuickFix()
	diags := d.Diagnostics()
	codes := append([]string(nil), d.DiagnosticCodes...)
	ticket := a.quickFixGen.Next()
	bg.Go(func() {
		stepCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		var (
			actions []lsp.CodeAction
			err     error
		)
		if src != nil {
			actions, err = src(stepCtx, uri, startOff, endOff)
		} else {
			mgr.RequestSync(uri)
			if !mgr.WaitSynced(stepCtx, uri, ver) {
				err = stepCtx.Err()
			} else {
				actions, err = mgr.CodeActionsAtOffsetsWithDiagnostics(stepCtx, uri, startOff, endOff, nil, diags, codes...)
			}
		}
		a.postRun(func() {
			if !ticket.Current() || !a.bundleIsActive(bundle) {
				return
			}
			if err != nil {
				a.toastError(locales.ToastLspActionError(title, err.Error()))
				return
			}
			if d.Buffer.Version() != ver {
				return
			}
			usable := make([]lsp.CodeAction, 0, len(actions))
			items := make([]pickItem, 0, len(actions))
			for _, act := range actions {
				if len(act.Edits) == 0 {
					continue
				}
				usable = append(usable, act)
				items = append(items, pickItem{
					ID:        fmt.Sprintf("ca-%d-%s", len(usable), act.Title),
					Title:     act.Title,
					Sub:       act.Kind,
					ActionIdx: len(usable),
				})
			}
			if len(items) == 0 {
				a.toastMsg(locales.ToastLspNoAction(title))
				return
			}
			a.codeActions = usable
			a.codeActionItems = items
			a.codeActionDoc = d
			a.codeActionVer = ver
			a.pickerMode.Set("codeactions")
			a.pickerQuery.Set("")
			a.symVer.Update(func(v int) int { return v + 1 })
			a.showPicker()
			a.resetPickerSelection()
			a.focusPickerInput()
		})
	})
}

func (a *App) applyQuickFixChoice(idx int) {
	if idx < 0 || idx >= len(a.codeActions) || a.codeActionDoc == nil {
		return
	}
	d := a.codeActionDoc
	ver := a.codeActionVer
	act := a.codeActions[idx]
	if d.Buffer == nil || d.Buffer.Version() != ver {
		a.toastMsg(locales.ToastLspFormatChangedSkipped())
		return
	}
	a.applyEdits(act.Edits)
}

// FormatSelectionActive formats the active selection (or the caret's
// line when empty) via textDocument/rangeFormatting.
func (a *App) FormatSelectionActive() {
	if a.lspBlocked() {
		return
	}
	d := a.activeDoc()
	if d == nil || d.External() || d.IsImage || d.Untitled() {
		return
	}
	st := a.focusedEditorStateFor(d)
	startOff, endOff := activeSelectionByteRange(d, st, true)
	uri := d.URI()
	ctx := a.gitCtx()
	mgr := a.lspm
	src := a.rangeFormatSource
	if src == nil && mgr == nil {
		return
	}
	wantVer := d.Buffer.Version()
	tabSize := stateTabSize(d, st)
	insertSpaces := insertSpacesForDoc(d)
	bundle := a.activeBundle
	bg.Go(func() {
		reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		var (
			edits []lsp.Edit
			err   error
		)
		if src != nil {
			edits, err = src(reqCtx, uri, startOff, endOff, tabSize, insertSpaces)
		} else {
			edits, err = mgr.RangeFormat(reqCtx, uri, startOff, endOff, tabSize, insertSpaces)
		}
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			if d.Buffer.Version() != wantVer {
				a.toastMsg(locales.ToastLspFormatChangedSkipped())
				return
			}
			if err != nil {
				if errors.Is(err, context.Canceled) {
					return
				}
				if errors.Is(err, lsp.ErrUnsupportedRangeFormat) {
					a.toastMsg(locales.ToastLspRangeFormatUnsupported())
					return
				}
				a.toastError(locales.ToastLspFormatError(err.Error()))
				return
			}
			if len(edits) == 0 {
				a.toastMsg(locales.ToastLspNoFormattingChanges())
				return
			}
			a.applyEdits(edits)
		})
	})
}

// openWorkspaceSymbolsPicker opens the workspace/symbol picker (Cmd+T)
// or toggles it closed when already showing.
func (a *App) openWorkspaceSymbolsPicker() {
	if a.pickerShowsMode("wsSymbols") {
		a.closePicker()
		return
	}
	if a.lspBlocked() {
		return
	}
	a.pickerFromFiles = false
	a.wsSymItems = nil
	a.pickerMode.Set("wsSymbols")
	a.pickerQuery.Set("")
	a.symVer.Update(func(v int) int { return v + 1 })
	a.showPicker()
	a.resetPickerSelection()
	a.focusPickerInput()
	a.loadWorkspaceSymbols("")
}

func (a *App) scheduleWorkspaceSymbols(query string) {
	if a.wsSymTimer != nil {
		a.wsSymTimer.Stop()
	}
	a.wsSymTimer = bg.AfterFunc(120*time.Millisecond, func() {
		a.postRun(func() {
			if !a.pickerOpen.Peek() || a.pickerMode.Peek() != "wsSymbols" {
				return
			}
			a.loadWorkspaceSymbols(query)
		})
	})
}

func (a *App) loadWorkspaceSymbols(query string) {
	src := a.wsSymbolSource
	mgr := a.lspm
	if src == nil && mgr == nil {
		a.closePicker()
		a.toastMsg(locales.ToastLspWsSymbolsUnsupported())
		return
	}
	ticket := a.wsSymGen.Next()
	bundle := a.activeBundle
	hintURI := ""
	if d := a.activeDoc(); d != nil && !d.External() && !d.Untitled() && !d.IsImage {
		hintURI = d.URI()
	}
	ctx := a.gitCtx()
	bg.Go(func() {
		reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		var (
			syms []lsp.WorkspaceSymbol
			err  error
		)
		if src != nil {
			syms, err = src(reqCtx, query)
		} else {
			syms, err = mgr.WorkspaceSymbols(reqCtx, hintURI, query)
		}
		a.postRun(func() {
			if !a.bundleIsActive(bundle) || !ticket.Current() || !a.pickerOpen.Peek() || a.pickerMode.Peek() != "wsSymbols" {
				return
			}
			if err != nil {
				if errors.Is(err, context.Canceled) {
					return
				}
				if errors.Is(err, lsp.ErrUnsupportedWorkspaceSymbol) {
					a.closePicker()
					a.toastMsg(locales.ToastLspWsSymbolsUnsupported())
					return
				}
				a.toastError(locales.ToastLspWsSymbolsError(err.Error()))
				return
			}
			items := make([]pickItem, 0, len(syms))
			for i, sy := range syms {
				loc := sy.Location
				rel := ""
				if a.proj != nil && a.proj.T != nil {
					if r, ok := a.proj.T.URIToRel(loc.URI); ok {
						rel = r
					}
				}
				where := rel
				if where == "" {
					where = path.Base(uriAbsSlash(loc.URI))
				}
				sub := fmt.Sprintf("%s:%d", where, loc.Line+1)
				if sy.Container != "" {
					sub = sy.Container + " · " + sub
				}
				items = append(items, pickItem{
					ID:     fmt.Sprintf("wsym-%d-%s-%d-%d", i, sy.Name, loc.Line, loc.Character),
					Title:  sy.Name,
					Sub:    sub,
					Rel:    rel,
					Loc:    &loc,
					Search: sy.Name + " " + sy.Container + " " + where,
				})
			}
			a.wsSymItems = items
			a.symVer.Update(func(v int) int { return v + 1 })
			a.resetPickerSelection()
		})
	})
}

// ShowHoverActive triggers the editor's keyboard hover request at the
// active caret through the existing OnHover -> mgr.Hover chain.
func (a *App) ShowHoverActive() {
	if a.lspBlocked() {
		return
	}
	d := a.activeDoc()
	if d == nil || d.External() || d.IsImage || d.Untitled() {
		return
	}
	st := a.focusedEditorStateFor(d)
	if st == nil {
		return
	}
	st.Run(editor.ShowHover)
}
