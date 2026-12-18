package app

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/bg"
	"vsgo/internal/buffers"
	"vsgo/internal/locales"
	"vsgo/internal/lsp"
	"vsgo/internal/transport"
)

// Interactive LSP bounds: hover/completion popups are transient,
// navigation is an explicit command. Vars so tests can shrink them.
var (
	lspHoverTimeout      = 3 * time.Second
	lspCompletionTimeout = 2 * time.Second
	lspNavigationTimeout = 5 * time.Second
)

// lspRequest tracks one in-flight interactive request. App-side
// bookkeeping is UI-thread only; the background goroutine only
// carries the returned ctx into the client call.
type lspRequest struct {
	st          *editor.State
	seq         uint64
	cancel      context.CancelFunc
	doc         *buffers.Doc
	bufs        *buffers.Manager
	rel         string
	version     uint64
	offset      int
	checkCursor bool
}

// beginLSPRequest supersedes st's previous request (cancel + seq
// bump) and derives a bounded ctx from the project ctx.
func (a *App) beginLSPRequest(st *editor.State, d *buffers.Doc, offset int, parent context.Context, timeout time.Duration, checkCursor bool) (lspRequest, context.Context) {
	req := lspRequest{st: st, doc: d, bufs: a.bufs, offset: offset, checkCursor: checkCursor}
	if d != nil {
		req.rel = d.Rel
		if d.Buffer != nil {
			req.version = d.Buffer.Version()
		}
	}
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	req.cancel = cancel
	if st != nil {
		if a.lspSeq == nil {
			a.lspSeq = map[*editor.State]uint64{}
		}
		if a.lspCancels == nil {
			a.lspCancels = map[*editor.State]context.CancelFunc{}
		}
		if prev := a.lspCancels[st]; prev != nil {
			prev()
		}
		a.lspSeq[st]++
		req.seq = a.lspSeq[st]
		a.lspCancels[st] = cancel
	}
	return req, ctx
}

// endLSPRequest releases req's ctx and map entry (UI thread).
func (a *App) endLSPRequest(req lspRequest) {
	if req.st != nil && req.seq != 0 && a.lspSeq[req.st] == req.seq {
		delete(a.lspCancels, req.st)
	}
	if req.cancel != nil {
		req.cancel()
	}
}

// forgetLSPState cancels and drops st's interactive-request state.
func (a *App) forgetLSPState(st *editor.State) {
	if st == nil {
		return
	}
	if cancel := a.lspCancels[st]; cancel != nil {
		cancel()
	}
	delete(a.lspCancels, st)
	delete(a.lspSeq, st)
}

// resetLSPRequests cancels every in-flight interactive request.
func (a *App) resetLSPRequests() {
	for _, cancel := range a.lspCancels {
		if cancel != nil {
			cancel()
		}
	}
	a.lspCancels = nil
	a.lspSeq = nil
}

// lspRequestCurrent reports whether req's result may still land:
// same generation, same doc (no close/rekey), unchanged version,
// and (for caret-driven kinds) an unmoved caret. Closure of a
// seq-tracked doc is already covered because forgetLSPState
// deletes its generation; the manager probe covers untracked
// (st == nil) navigation from a closed doc.
func (a *App) lspRequestCurrent(req lspRequest) bool {
	if req.st != nil && a.lspSeq[req.st] != req.seq {
		return false
	}
	if req.doc != nil {
		if req.doc.Rel != req.rel {
			return false
		}
		if req.doc.Buffer != nil && req.doc.Buffer.Version() != req.version {
			return false
		}
		if req.bufs != nil {
			cur, ok := req.bufs.Get(req.rel)
			if ok {
				if cur != req.doc {
					return false
				}
			} else if req.st == nil {
				return false
			}
		}
	}
	if req.checkCursor && req.st != nil && req.st.Cursor() != req.offset {
		return false
	}
	return true
}

// lspCancelErr reports a superseded/timed-out request: silent,
// never a toast.
func lspCancelErr(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// wireEditor attaches LSP callbacks to a doc's editor state, once.
func (a *App) wireEditor(d *buffers.Doc) {
	if d == nil || d.State == nil {
		return
	}
	if a.wired[d.Rel] {
		return
	}
	if d.State.Theme == nil {
		d.State.Theme = classicEditorTheme
	}
	if p := a.effectiveSoftWrapPtr(); p != nil {
		d.State.SoftWrap = *p
	}
	if ts := a.effectiveTabSize(); ts > 0 {
		d.State.TabSize = ts
	}
	if fs := a.settings.EditorFontSize; fs > 0 {
		d.State.Font.Size = float32(fs)
	}
	a.applyFontPrefsToState(d.State)
	if d.External() || d.Truncated {
		d.State.ReadOnly = true
		d.State.Bindings = a.editorBindings()
		a.bindStickyTopBarGuards(d.State)
		if d.State.OnInput == nil {
			st := d.State
			st.OnInput = func(ev editor.InputEvent) bool {
				return ev.Kind == editor.InputKeyDown && a.handleOpenFindToggle(st, ev.Mods, ev.Key, ev.Repeat)
			}
		}
		return
	}
	a.wired[d.Rel] = true
	a.bindStickyTopBarGuards(d.State)
	a.wireEditorState(d, d.State)
	a.fetchDocSymbols(d)
}

// wireEditorState gives one mounted view (the doc's own or a group's
// secondary) its LSP/menu/input callbacks. Idempotent per State.
func (a *App) wireEditorState(d *buffers.Doc, st *editor.State) {
	if d == nil || st == nil {
		return
	}
	if st.Theme == nil {
		st.Theme = classicEditorTheme
	}
	if a.wiredStates == nil {
		a.wiredStates = map[*editor.State]bool{}
	}
	if a.wiredStates[st] {
		return
	}
	a.bindStickyTopBarGuards(st)
	if d.External() || d.Truncated {
		st.ReadOnly = true
		st.Bindings = a.editorBindings()
		if st.OnInput == nil {
			st.OnInput = func(ev editor.InputEvent) bool {
				return ev.Kind == editor.InputKeyDown && a.handleOpenFindToggle(st, ev.Mods, ev.Key, ev.Repeat)
			}
		}
		return
	}
	a.wiredStates[st] = true
	wireBundle := a.activeBundle
	wireMgr, wireCtx := a.lspm, a.lspCtx
	lspNow := func() (*lsp.Manager, context.Context) {
		if a.bundleIsActive(wireBundle) {
			return a.lspm, a.lspCtx
		}
		return wireMgr, wireCtx
	}
	compExtra := &completionExtraState{}
	st.RenderCompletions = func(panel ui.Element, m *editor.CompletionMenu) {
		a.renderCompletionsWithExtras(d, st, compExtra, panel, m)
	}
	st.OnCompletion = func(r editor.CompletionRequest) {
		mgr, ctx := lspNow()
		if mgr == nil || d.Untitled() {
			return
		}
		uri, offset, explicit := d.URI(), r.Offset, r.Explicit
		prefixLen := len(r.Prefix)
		req, reqCtx := a.beginLSPRequest(st, d, offset, ctx, lspCompletionTimeout, true)
		diagStart := time.Now()
		bg.Go(func() {
			results, err := mgr.CompletionWithExtras(reqCtx, uri, offset, explicit)
			a.postRun(func() {
				defer a.endLSPRequest(req)
				if err != nil {
					if a.lspRequestCurrent(req) {
						a.recordLSPError("completion", diagStart, err)
					}
					return
				}
				if len(results) == 0 || !a.lspRequestCurrent(req) {
					return
				}
				items := compExtra.setResults(results)
				st.ShowCompletions(offset-prefixLen, items)
			})
		})
	}
	st.OnHover = func(r editor.HoverRequest) {
		mgr, ctx := lspNow()
		if mgr == nil || d.Untitled() {
			return
		}
		uri, offset := d.URI(), r.Offset
		// No caret check: a pointer hover's offset is under the
		// pointer, not at the caret. Version+seq guard it instead.
		req, reqCtx := a.beginLSPRequest(st, d, offset, ctx, lspHoverTimeout, false)
		diagStart := time.Now()
		bg.Go(func() {
			text, start, end, ok := mgr.Hover(reqCtx, uri, offset)
			a.postRun(func() {
				defer a.endLSPRequest(req)
				if !ok {
					if a.lspRequestCurrent(req) {
						if ctxErr := reqCtx.Err(); ctxErr != nil {
							a.recordLSPError("hover", diagStart, ctxErr)
						}
					}
					return
				}
				if !a.lspRequestCurrent(req) {
					return
				}
				st.ShowHover(start, end, text, nil)
			})
		})
	}
	st.OnDefinition = func(offset int) {
		a.gotoDefinition(d, offset)
	}
	st.ContextMenu = func(m *ui.Menu) {
		m.Item(locales.MenuFind()).Shortcut(ui.Cmd, ui.KeyF).OnClick(func() { st.Run(editor.Find) })
		m.Item(locales.MenuReplace()).Shortcut(ui.Cmd, ui.KeyH).OnClick(func() { st.Run(editor.FindReplace) })
		m.Separator()
		defCmd, _ := a.commandByID("editor.action.revealDefinition")
		m.Item(locales.MenuGoToDefinition()).Shortcut(defCmd.DefaultMods, defCmd.DefaultKey).OnClick(func() { a.gotoDefinition(d, st.Cursor()) })
		refCmd, _ := a.commandByID("editor.action.referenceSearch")
		m.Item(locales.MenuFindAllReferences()).Shortcut(refCmd.DefaultMods, refCmd.DefaultKey).OnClick(func() { a.findReferences(d, st.Cursor()) })
		m.Separator()
		fmtCmd, _ := a.commandByID("editor.action.formatDocument")
		m.Item(locales.MenuFormatDocument()).Shortcut(fmtCmd.DefaultMods, fmtCmd.DefaultKey).OnClick(func() { a.FormatActive() })
		wrapCmd, _ := a.commandByID("editor.action.toggleWordWrap")
		m.Item(locales.MenuToggleWordWrap()).Shortcut(wrapCmd.DefaultMods, wrapCmd.DefaultKey).OnClick(func() { a.toggleSoftWrap(d) })
		saveCmd, _ := a.commandByID("workbench.action.files.save")
		m.Item(locales.MenuSave()).Shortcut(saveCmd.DefaultMods, saveCmd.DefaultKey).OnClick(func() { a.saveDoc(d) })
	}
	st.Bindings = a.editorBindings()
	blameBundle := a.activeBundle
	st.OnInput = func(ev editor.InputEvent) bool {
		if ev.Kind == editor.InputKeyDown && a.handleOpenFindToggle(st, ev.Mods, ev.Key, ev.Repeat) {
			return true
		}
		a.scheduleCompletionExtrasOnKey(d, st, compExtra, ev)
		// Engagement focuses the group; pointer travel does not. Moving
		// the mouse over another pane must not restyle it (or move the
		// caret) before the user clicks or types there.
		switch ev.Kind {
		case editor.InputPointerDown, editor.InputKeyDown, editor.InputText, editor.InputCommand:
			a.noteEditorInputFocus(d, st)
			// Keyboard/pointer input may scroll the editor after this
			// hook runs; repaint the minimap strip so its viewport
			// box follows in the same frame.
			a.repaintMinimapForState(st)
			if ev.Kind == editor.InputText || ev.Kind == editor.InputCommand {
				if len(st.TextBackgrounds) > 0 {
					st.TextBackgrounds = nil
				}
			}
			a.scheduleDocHighlights(d, st)
		}
		switch ev.Kind {
		case editor.InputKeyDown, editor.InputText, editor.InputCommand:
			a.noteAutoSaveInput(d)
		}
		if (a.gitState.blameInlayRel == d.Rel && a.gitState.blameInlays != nil) || d.Transient {
			v := d.Buffer.Version()
			a.postRun(func() {
				if a.bundleIsActive(blameBundle) && d.Buffer.Version() != v {
					if a.gitState.blameInlayRel == d.Rel && a.gitState.blameInlays != nil {
						a.clearBlameInlays()
						if a.gitState.blameRel.Peek() == d.Rel {
							a.gitState.blameDirty.Set(true)
						}
					}
					a.pinEditedPreview(d)
				}
			})
		}
		return false
	}
}

// toggleSoftWrap flips word wrap for an open doc (editor context
// menu). The flip is folder-override aware: when the current folder
func (a *App) toggleSoftWrap(d *buffers.Doc) {
	a.toggleWordWrap()
}

// toggleWordWrap is the Alt+Z / menu / palette flip with no doc in
func (a *App) toggleWordWrap() {
	a.toggleWordWrapSetting()
}

// toggleMarkdownPreview flips the read-only Markdown preview of the
// active.md/.markdown document (editor.action.markdownPreview).
func (a *App) toggleMarkdownPreview() {
	d := a.activeDoc()
	if d == nil {
		a.toastMsg(locales.ToastNoActiveFileToPreview())
		return
	}
	if !isMarkdownPath(d.Rel) {
		a.toastMsg(locales.ToastNotMarkdownFile(d.Rel))
		return
	}
	a.setMarkdownPreview(!a.mdPreview.Peek())
}

// setWordWrapSetting writes the user-level wrap preference (not a
// folder file) and applies the effective value to all open docs.
func (a *App) setWordWrapSetting(on bool) {
	v := on
	a.settings.EditorSoftWrap = &v
	a.applyEditorPrefs()
	a.saveSettingsSoon()
}

// openRel opens (or focuses) a file, optionally landing at pos.
func (a *App) openRel(rel string, pos *editor.Pos, pushJump bool) *buffers.Doc {
	return a.openRelMode(rel, pos, pushJump, false)
}

// openRelMode is openRel with a quiet flag: session restore opens
func (a *App) openRelMode(rel string, pos *editor.Pos, pushJump, quiet bool) *buffers.Doc {
	if a.bufs == nil {
		return nil
	}
	d, err := a.bufs.Open(rel)
	if err != nil {
		if errors.Is(err, buffers.ErrTooLarge) {
			pd, perr := a.bufs.OpenPreview(rel)
			if perr == nil {
				d = pd
				if pd.Truncated {
					a.toastMsg(locales.ToastLargeFileReadonlyPreview(rel))
				}
			} else if perr != nil {
				if !quiet {
					a.toastError(perr.Error())
				}
				return nil
			}
		}
		if d == nil {
			if !quiet {
				a.toastError(err.Error())
			}
			return nil
		}
	}
	a.applyStoredLanguage(d)
	// buffers.Open already did — no extra Stat here. Warns once
	if d.DiskSize > largeFileToastBytes && !d.Truncated && !a.warnedLarge[d.Rel] {
		if a.warnedLarge == nil {
			a.warnedLarge = map[string]bool{}
		}
		a.warnedLarge[d.Rel] = true
		a.toastMsg(locales.ToastLargeFileSlowOpen(rel, strconv.Itoa(int(d.DiskSize>>20))))
	}
	if pushJump {
		a.pushCurrent()
	}
	if !d.IsImage {
		if a.lspm != nil && !d.IsBinary && !d.External() && !d.Truncated {
			a.lspm.Track(d)
		}
		a.wireEditor(d)
	}
	a.syncWatches()
	a.noteRecentFile(rel)
	a.tabs.Set(a.bufs.Docs())
	if pos != nil && !d.IsImage {
		a.markPendingGoto(rel, *pos, a.focusedGroupPeek())
	}
	a.setFocusedPaneDoc(rel)
	a.autoRevealRel(rel)
	a.gitState.diffRel.Set("")
	a.clearMarkdownPreviewInGroup(a.focusedGroupPeek().ID)
	if pos != nil && !d.IsImage {
		if st := a.focusedEditorStateFor(d); st != nil {
			st.GoTo(*pos)
		}
	}
	d.Transient = false
	if a.previewRel == rel {
		a.previewRel = ""
	}
	if !d.IsImage && !d.Truncated {
		a.attachBase(d)
	}
	a.saveSessionSoon()
	return d
}

// newUntitledFile creates a pinned draft tab (Ctrl+N). No LSP track, no MRU/session entry until Save As lands a real rel.
func (a *App) newUntitledFile() {
	if a.bufs == nil {
		return
	}
	d := a.bufs.NewUntitled()
	d.Transient = false
	a.wireEditor(d)
	a.tabs.Set(a.bufs.Docs())
	a.setFocusedPaneDoc(d.Rel)
	a.gitState.diffRel.Set("")
	a.clearMarkdownPreviewInGroup(a.focusedGroupPeek().ID)
	a.saveSessionSoon()
}

// refreshTabStateFor repaints the tab strip(s) showing rel after its
// floating-preview state changes in place.
func (a *App) refreshTabStateFor(rel string) {
	if a.layout != nil && rel != "" {
		id := fileGroupTab(rel).ID
		walkGroups(a.layout, func(g *editorGroup) {
			if g != nil && g.hasTab(id) {
				g.bumpTabs()
			}
		})
	}
	a.notifyTabs()
}

// pinEditedPreview pins a preview tab whose content was just edited
func (a *App) pinEditedPreview(d *buffers.Doc) {
	if d == nil || !d.Transient {
		return
	}
	d.Transient = false
	if a.previewRel == d.Rel {
		a.previewRel = ""
	}
	a.pinPreviewDiffForRel(d.Rel)
	a.refreshTabStateFor(d.Rel)
	a.saveSessionSoon()
}

// toggleTabPreview flips a tab between pinned and floating preview on a
// tab double-press: a floating tab pins, a pinned clean tab floats. A
// modified tab stays pinned (the edit already pinned it; floating it
// would risk replacing unsaved text).
func (a *App) toggleTabPreview(rel string) {
	d, ok := a.bufs.Get(rel)
	if !ok {
		return
	}
	if d.Transient {
		a.pinEditedPreview(d)
		return
	}
	if d.Buffer.Modified() {
		a.toastMsg(locales.ToastSaveChangesBeforePreview())
		return
	}
	if a.previewRel != "" && a.previewRel != rel {
		if pd, ok := a.bufs.Get(a.previewRel); ok {
			if pd.Buffer.Modified() {
				pd.Transient = false
			} else {
				a.closeDocNow(pd.Rel)
			}
		}
		a.previewRel = ""
	}
	d.Transient = true
	a.previewRel = rel
	a.refreshTabStateFor(rel)
	a.saveSessionSoon()
}

// rule 1): an existing clean preview is closed and its slot reused;
// a dirty preview is pinned and kept instead (rule 6 below). A
func (a *App) openPreviewRel(rel string, pos *editor.Pos) *buffers.Doc {
	if a.bufs == nil {
		return nil
	}
	if d, ok := a.bufs.Get(rel); ok && !d.Transient {
		return a.openRel(rel, pos, false)
	}
	if a.previewRel != "" && a.previewRel != rel {
		if pd, ok := a.bufs.Get(a.previewRel); ok {
			if pd.Buffer.Modified() {
				// A dirty preview is pinned and kept instead of replaced.
				pd.Transient = false
			} else {
				a.closeDocNow(pd.Rel)
			}
		}
		a.previewRel = ""
	}
	d := a.openRel(rel, pos, false)
	if d != nil {
		d.Transient = true
		a.previewRel = rel
		a.refreshTabStateFor(rel)
		a.saveSessionSoon()
	}
	return d
}

func (a *App) pushCurrent() {
	if a.inJumpHistory {
		return
	}
	cur := a.activeDoc()
	if cur == nil {
		return
	}
	entry := jumpEntry{rel: cur.Rel, pos: a.activeEditorCursor(cur)}
	if n := len(a.backStack); n > 0 {
		prev := a.backStack[n-1]
		if prev.rel == entry.rel && prev.pos.Line == entry.pos.Line {
			return
		}
	}
	a.backStack = append(a.backStack, entry)
	if len(a.backStack) > 50 {
		a.backStack = a.backStack[1:]
	}
	a.fwdStack = nil
}

// gotoDefinition resolves the definition at offset and jumps to it.
func (a *App) gotoDefinition(d *buffers.Doc, offset int) {
	if a.lspBlocked() {
		return
	}
	if d == nil || d.External() || d.IsImage || d.Untitled() {
		return
	}
	mgr := a.lspm
	if mgr == nil {
		return
	}
	uri := d.URI()
	bundle := a.activeBundle
	bufs := a.bufs
	var projT transport.Transport
	if a.proj != nil {
		projT = a.proj.T
	}
	req, reqCtx := a.beginLSPRequest(a.focusedEditorStateFor(d), d, offset, a.lspCtx, lspNavigationTimeout, false)
	diagStart := time.Now()
	bg.Go(func() {
		locs, err := mgr.Definition(reqCtx, uri, offset)
		var preloaded preloadedFile
		if err == nil && len(locs) == 1 {
			preloaded = preloadLocationTarget(reqCtx, projT, bufs, locs[0])
			if preloaded.ok && !preloaded.external && bundle != nil {
				prefetchBaseRel(reqCtx, bundle, bundle.git, preloaded.rel)
			}
		}
		a.postRun(func() {
			defer a.endLSPRequest(req)
			if !a.bundleIsActive(bundle) || !a.lspRequestCurrent(req) {
				return
			}
			if err != nil {
				a.recordLSPError("definition", diagStart, err)
				if !lspCancelErr(err) {
					a.toastMsg(locales.ToastDefinitionError(err.Error()))
				}
				return
			}
			if len(locs) == 0 {
				a.toastMsg(locales.ToastNoDefinition())
				return
			}
			if len(locs) > 1 {
				a.openLocationsPicker(locs)
				return
			}
			a.installPreloaded(preloaded)
			a.jumpToLocation(locs[0])
		})
	})
}

// navigationKind selects one of the LSP symbol navigation requests;
// dispatch, guards and result handling are shared with
type navigationKind int

const (
	navTypeDefinition navigationKind = iota
	navImplementation
	navSourceDefinition
)

func (a *App) gotoTypeDefinition(d *buffers.Doc, offset int) {
	a.gotoNavigation(d, offset, navTypeDefinition)
}

func (a *App) gotoImplementation(d *buffers.Doc, offset int) {
	a.gotoNavigation(d, offset, navImplementation)
}

func (a *App) gotoSourceDefinition(d *buffers.Doc, offset int) {
	a.gotoNavigation(d, offset, navSourceDefinition)
}

// gotoNavigation resolves a type/implementation/source definition
func (a *App) gotoNavigation(d *buffers.Doc, offset int, kind navigationKind) {
	if a.lspBlocked() {
		return
	}
	mgr := a.lspm
	if d == nil || mgr == nil || d.External() || d.IsImage || d.Untitled() {
		return
	}
	if len(lsp.SpecsForLanguage(d.LanguageID())) == 0 {
		return
	}
	var emptyMsg, unsupportedMsg, diagKind string
	var errFmt func(string) string
	switch kind {
	case navTypeDefinition:
		emptyMsg, unsupportedMsg, diagKind, errFmt = locales.ToastNoTypeDefinition(), locales.ToastTypeDefinitionsUnsupported(), "type-definition", locales.ToastTypeDefinitionError
	case navImplementation:
		emptyMsg, unsupportedMsg, diagKind, errFmt = locales.ToastNoImplementation(), locales.ToastImplementationsUnsupported(), "implementation", locales.ToastImplementationError
	case navSourceDefinition:
		emptyMsg, unsupportedMsg, diagKind, errFmt = locales.ToastNoSourceDefinition(), locales.ToastSourceDefinitionsUnsupported(), "source-definition", locales.ToastSourceDefinitionError
	}
	uri := d.URI()
	bundle := a.activeBundle
	bufs := a.bufs
	var projT transport.Transport
	if a.proj != nil {
		projT = a.proj.T
	}
	req, reqCtx := a.beginLSPRequest(a.focusedEditorStateFor(d), d, offset, a.lspCtx, lspNavigationTimeout, false)
	diagStart := time.Now()
	bg.Go(func() {
		var locs []lsp.Location
		var err error
		switch kind {
		case navTypeDefinition:
			locs, err = mgr.TypeDefinition(reqCtx, uri, offset)
		case navImplementation:
			locs, err = mgr.Implementation(reqCtx, uri, offset)
		case navSourceDefinition:
			locs, err = mgr.SourceDefinition(reqCtx, uri, offset)
		}
		var preloaded preloadedFile
		if err == nil && len(locs) == 1 {
			preloaded = preloadLocationTarget(reqCtx, projT, bufs, locs[0])
			if preloaded.ok && !preloaded.external && bundle != nil {
				prefetchBaseRel(reqCtx, bundle, bundle.git, preloaded.rel)
			}
		}
		a.postRun(func() {
			defer a.endLSPRequest(req)
			if !a.bundleIsActive(bundle) || !a.lspRequestCurrent(req) {
				return
			}
			if err != nil {
				a.recordLSPError(diagKind, diagStart, err)
				if lspCancelErr(err) {
					return
				}
				lower := strings.ToLower(err.Error())
				if errors.Is(err, lsp.ErrUnsupportedNavigation) ||
					strings.Contains(lower, "method not found") ||
					strings.Contains(lower, "-32601") {
					a.toastRateLimitedMsg(unsupportedMsg)
					return
				}
				a.toastMsg(errFmt(err.Error()))
				return
			}
			if len(locs) == 0 {
				a.toastMsg(emptyMsg)
				return
			}
			if len(locs) > 1 {
				a.openLocationsPicker(locs)
				return
			}
			a.installPreloaded(preloaded)
			a.jumpToLocation(locs[0])
		})
	})
}

// jumpToLocation is the single landing for every LSP jump family
func (a *App) jumpToLocation(loc lsp.Location) { a.jumpToLocationMode(loc, false) }

func (a *App) jumpToLocationPinned(loc lsp.Location) { a.jumpToLocationMode(loc, true) }

// jumpToLocationInEditorWindow lands loc inside ew's tab set. Only
// project files qualify; external targets keep the host landing.
func (a *App) jumpToLocationInEditorWindow(ew *editorWindow, loc lsp.Location) bool {
	if ew == nil || a.proj == nil || a.proj.T == nil {
		return false
	}
	rel, ok := a.proj.T.URIToRel(loc.URI)
	if !ok {
		return false
	}
	t := a.openInEditorWindow(rel, nil)
	if t == nil || t.doc == nil {
		return false
	}
	a.activeEditorWindow = ew
	a.gotoLocation(t.doc, loc)
	return true
}

// gotoLocation lands d's caret on loc, converting its UTF-16 column
func (a *App) gotoLocation(d *buffers.Doc, loc lsp.Location) {
	snap := d.Snapshot()
	byteCol := 0
	if loc.Line >= 0 && loc.Line < snap.LineCount() {
		line := lsp.TrimLineEnding(snap.Line(loc.Line))
		if loc.Encoding == "utf-8" {
			byteCol = loc.Character
			if byteCol > len(line) {
				byteCol = len(line)
			}
		} else {
			byteCol = lsp.UTF16ColToByteCol(line, loc.Character)
		}
	}
	pos := editor.Pos{Line: loc.Line, Col: byteCol}
	g := a.focusedGroupPeek()
	a.markPendingGoto(d.Rel, pos, g)
	if st := a.focusedEditorStateFor(d); st != nil {
		st.GoTo(pos)
	}
}

// openExternalAbs opens (or focuses) the read-only external doc at
func (a *App) openExternalAbs(abs string) *buffers.Doc {
	if a.bufs == nil || a.proj == nil || a.proj.T == nil {
		return nil
	}
	key := buffers.KeyForExternal(abs)
	d, ok := a.bufs.Get(key)
	if !ok {
		data, err := a.proj.T.ReadAbs(abs)
		if err != nil {
			a.toastError(err.Error())
			return nil
		}
		d, err = a.bufs.OpenExternal(abs, data, int64(len(data)), time.Time{})
		if err != nil {
			a.toastError(err.Error())
			return nil
		}
	}
	a.pushCurrent()
	a.wireEditor(d) // external guard: ReadOnly + theme/prefs, no LSP wiring
	a.tabs.Set(a.bufs.Docs())
	a.setFocusedPaneDoc(key)
	a.gitState.diffRel.Set("")
	a.clearMarkdownPreviewInGroup(a.focusedGroupPeek().ID)
	d.Transient = false
	if a.previewRel == key {
		a.previewRel = ""
	}
	a.saveSessionSoon()
	return d
}

// findReferences resolves references at offset and shows the picker.
func (a *App) findReferences(d *buffers.Doc, offset int) {
	if a.lspBlocked() {
		return
	}
	if d == nil || d.External() || d.IsImage || d.Untitled() {
		return
	}
	mgr := a.lspm
	if mgr == nil {
		return
	}
	uri := d.URI()
	bundle := a.activeBundle
	req, reqCtx := a.beginLSPRequest(a.focusedEditorStateFor(d), d, offset, a.lspCtx, lspNavigationTimeout, false)
	diagStart := time.Now()
	bg.Go(func() {
		locs, err := mgr.References(reqCtx, uri, offset)
		a.postRun(func() {
			defer a.endLSPRequest(req)
			if !a.bundleIsActive(bundle) || !a.lspRequestCurrent(req) {
				return
			}
			if err != nil {
				a.recordLSPError("references", diagStart, err)
				if !lspCancelErr(err) {
					a.toastMsg(locales.ToastReferencesError(err.Error()))
				}
				return
			}
			if len(locs) == 0 {
				a.toastMsg(locales.ToastNoReferences())
				return
			}
			if len(locs) == 1 {
				a.jumpToLocation(locs[0])
				return
			}
			a.openReferencesPanel(locs, "References")
		})
	})
}

// jumpBy moves through the jump stack (delta -1 back, +1 forward).
func (a *App) jumpBy(delta int) {
	var from, to *[]jumpEntry
	if delta < 0 {
		from, to = &a.backStack, &a.fwdStack
	} else {
		from, to = &a.fwdStack, &a.backStack
	}
	if len(*from) == 0 {
		return
	}
	next := (*from)[len(*from)-1]
	*from = (*from)[:len(*from)-1]
	if cur := a.activeDoc(); cur != nil {
		*to = append(*to, jumpEntry{rel: cur.Rel, pos: a.activeEditorCursor(cur)})
	}
	a.inJumpHistory = true
	defer func() { a.inJumpHistory = false }()
	a.openRelAsync(next.rel, &next.pos, false, false)
}
