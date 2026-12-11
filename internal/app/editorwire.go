package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/bg"
	"vsgo/internal/buffers"
	"vsgo/internal/lsp"
)

// wireEditor attaches LSP callbacks to a doc's editor state, once.
func (a *App) wireEditor(d *buffers.Doc) {
	if a.wired[d.Rel] {
		return
	}
	if d.State.Theme == nil {
		d.State.Theme = classicEditorTheme
	}
	// Effective editor preferences: folder .vsgo/settings.json (when it
	// set the field) over the user settings; nil/0 keep the framework
	// defaults (State.SoftWrap off, TabSize per language).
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
	// External docs (T-0032③): theme/prefs above apply, but no LSP
	// wiring — no wired flag, no completion/hover/definition
	// callbacks, no didOpen (the caller also skips Track). The
	// editor surface is read-only at the State layer.
	if d.External() {
		d.State.ReadOnly = true
		return
	}
	a.wired[d.Rel] = true
	ctx := a.lspCtx
	mgr := a.lspm
	d.State.OnCompletion = func(r editor.CompletionRequest) {
		uri, offset, explicit := d.URI(), r.Offset, r.Explicit
		prefixLen := len(r.Prefix)
		bg.Go(func() {
			items, err := mgr.Completion(ctx, uri, offset, explicit)
			if err != nil || len(items) == 0 {
				return
			}
			a.postRun(func() { d.State.ShowCompletions(offset-prefixLen, items) })
		})
	}
	d.State.OnHover = func(r editor.HoverRequest) {
		uri, offset := d.URI(), r.Offset
		bg.Go(func() {
			text, start, end, ok := mgr.Hover(ctx, uri, offset)
			if !ok {
				return
			}
			a.postRun(func() { d.State.ShowHover(start, end, text, nil) })
		})
	}
	d.State.OnDefinition = func(offset int) {
		a.gotoDefinition(d, offset)
	}
	d.State.ContextMenu = func(m *ui.Menu) {
		// Find/Replace have no registry entry: they are framework
		// editor commands (editor.Find/FindReplace via State.Run)
		// whose chords live in the editor's DefaultBindings, so
		// their menu accelerators stay literal here (B4 owns the
		// editor command group). The rest take their chords from
		// the command registry — the single source View registers.
		m.Item("Find").Shortcut(ui.Cmd, ui.KeyF).OnClick(func() { d.State.Run(editor.Find) })
		m.Item("Replace").Shortcut(ui.Cmd, ui.KeyH).OnClick(func() { d.State.Run(editor.FindReplace) })
		m.Separator()
		defCmd, _ := a.commandByID("editor.action.revealDefinition")
		m.Item("Go to Definition").Shortcut(defCmd.DefaultMods, defCmd.DefaultKey).OnClick(func() { a.gotoDefinition(d, d.State.Cursor()) })
		refCmd, _ := a.commandByID("editor.action.referenceSearch")
		m.Item("Find All References").Shortcut(refCmd.DefaultMods, refCmd.DefaultKey).OnClick(func() { a.findReferences(d, d.State.Cursor()) })
		m.Separator()
		fmtCmd, _ := a.commandByID("editor.action.formatDocument")
		m.Item("Format Document").Shortcut(fmtCmd.DefaultMods, fmtCmd.DefaultKey).OnClick(func() { a.FormatActive() })
		wrapCmd, _ := a.commandByID("editor.action.toggleWordWrap")
		m.Item("Toggle Word Wrap").Shortcut(wrapCmd.DefaultMods, wrapCmd.DefaultKey).OnClick(func() { a.toggleSoftWrap(d) })
		saveCmd, _ := a.commandByID("workbench.action.files.save")
		m.Item("Save").Shortcut(saveCmd.DefaultMods, saveCmd.DefaultKey).OnClick(func() { a.saveDoc(d) })
	}
	// Editor overlay: built-in reservations (Cmd+P for the file
	// finder; Alt+Z off macOS so the window toggle is the single
	// wrap flip) plus the keybindings.json editor.* translation.
	// A user editor row on a reserved chord makes the reservation
	// yield (translateEditorModel). See commands.go.
	d.State.Bindings = a.editorBindings()
	// Blame trailing inlays are committed-version annotations: any
	// edit to the blamed doc invalidates them. OnInput runs before
	// the editor applies the event, so record the buffer version
	// and clear on the UI queue if it moved (covers typing,
	// backspace, undo, paste — every input path). The panel note
	// flips to its dirty form alongside (blameDirty). The same
	// version-move observation pins an edited preview (T-0071).
	blameBundle := a.activeBundle
	d.State.OnInput = func(ev editor.InputEvent) bool {
		a.notePaneInputFocus(d)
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
					// T-0071 rule 4: editing a preview tab pins it
					// the moment the buffer version moves.
					a.pinEditedPreview(d)
				}
			})
		}
		return false
	}
	// Breadcrumb symbol segments (T-0063): pull the outline once,
	// in the background, at activation.
	a.fetchDocSymbols(d)
}

// toggleSoftWrap flips word wrap for an open doc (editor context
// menu). The flip is folder-override aware: when the current folder
// sets wrap, the negated effective value is written to the folder
// file (toggleWordWrapSetting), so menu, Alt+Z and the palette all
// land in the same place.
func (a *App) toggleSoftWrap(d *buffers.Doc) {
	a.toggleWordWrap()
}

// toggleWordWrap is the Alt+Z / menu / palette flip with no doc in
// hand. It delegates to toggleWordWrapSetting (settings_ui.go), the
// single folder-aware writer.
func (a *App) toggleWordWrap() {
	a.toggleWordWrapSetting()
}

// toggleMarkdownPreview flips the read-only Markdown preview of the
// active .md/.markdown document (editor.action.markdownPreview).
// Other files say so instead of going blank.
func (a *App) toggleMarkdownPreview() {
	d := a.activeDoc()
	if d == nil {
		a.toastMsg("No active file to preview.")
		return
	}
	if !isMarkdownPath(d.Rel) {
		a.toastMsg("Not a Markdown file: " + d.Rel)
		return
	}
	a.mdPreview.Set(!a.mdPreview.Peek())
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
// best-effort (a file deleted since last session must vanish
// silently, not toast an error per missing tab).
func (a *App) openRelMode(rel string, pos *editor.Pos, pushJump, quiet bool) *buffers.Doc {
	if a.bufs == nil {
		return nil
	}
	d, err := a.bufs.Open(rel)
	if err != nil {
		if !quiet {
			a.toastError(err.Error())
		}
		return nil
	}
	a.applyStoredLanguage(d)
	// Large-file advisory (T-0027): DiskSize came from the Stat
	// buffers.Open already did — no extra Stat here. Warns once
	// per rel per project, then opens normally. There is no
	// progress bar to show instead: Transport.Read is a whole-file
	// read and the framework has no streaming/progress primitive.
	if d.DiskSize > largeFileToastBytes && !a.warnedLarge[d.Rel] {
		if a.warnedLarge == nil {
			a.warnedLarge = map[string]bool{}
		}
		a.warnedLarge[d.Rel] = true
		a.toastMsg(fmt.Sprintf("%s is large (%d MiB) and may open slowly.", rel, d.DiskSize>>20))
	}
	if pushJump {
		a.pushCurrent()
	}
	// Picture previews are not text: no editor wiring, no LSP track,
	// no diff base, no goto landing. The tab/preview semantics are
	// the same as text files.
	if !d.IsImage {
		// Track BEFORE wireEditor: wireEditor's tail fetches
		// breadcrumb symbols, and DocumentSymbols against an
		// untracked doc fails "lsp: no server" — on first open that
		// left breadcrumbs empty until the next save.
		if a.lspm != nil && !d.IsBinary && !d.External() {
			a.lspm.Track(d) // external docs are never LSP-tracked (T-0032③)
		}
		a.wireEditor(d)
	}
	a.noteRecentFile(rel)
	a.tabs.Set(a.bufs.Docs())
	a.setFocusedPaneDoc(rel)
	a.gitState.diffRel.Set("")
	a.mdPreview.Set(false)
	if pos != nil && !d.IsImage {
		a.pendingGoto[rel] = *pos
	}
	// A permanent open pins the tab (preview replacement goes through
	// openPreviewRel, which re-marks it after this).
	d.Transient = false
	if a.previewRel == rel {
		a.previewRel = ""
	}
	if !d.IsImage {
		a.attachBase(d)
	}
	a.saveSessionSoon()
	return d
}

// pinEditedPreview pins a preview tab whose content was just edited
// (T-0071 rule 4): Transient clears, and the preview slot frees so
// the next single-click opens a new preview instead of replacing
// this now-permanent tab. Programmatic edits that bypass editor
// input (applyEdits, search Replace All) call this explicitly;
// applyEdits already lands here via openRel's pin, Replace All does
// not open the doc and needs the call.
func (a *App) pinEditedPreview(d *buffers.Doc) {
	if d == nil || !d.Transient {
		return
	}
	d.Transient = false
	if a.previewRel == d.Rel {
		a.previewRel = ""
	}
	a.notifyTabs()
	a.saveSessionSoon()
}

// openPreviewRel opens rel in the floating preview tab (T-0071
// rule 1): an existing clean preview is closed and its slot reused;
// a dirty preview is pinned and kept instead (rule 6 below). A
// target that is already open pinned stays pinned — a preview entry
// only activates it, never demotes it or duplicates it. Single
// clicks (tree/search), the picker on Enter, and every jump through
// jumpToLocation land here; double-click/Enter tree activation,
// editing, and saveAs pin through openRel/pinEditedPreview.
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
				// T-0071 rule 6: a dirty preview is pinned and
				// kept, never replaced. With edit-pins-it
				// (rule 4) a live dirty preview is normally
				// already pinned; this guard covers restored
				// dirty transients and direct buffer edits.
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
		a.saveSessionSoon()
	}
	return d
}

func (a *App) pushCurrent() {
	cur := a.activeDoc()
	if cur == nil {
		return
	}
	a.backStack = append(a.backStack, jumpEntry{rel: cur.Rel, pos: cur.State.CursorPos()})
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
	ctx := a.lspCtx
	uri := d.URI()
	bundle := a.activeBundle
	bg.Go(func() {
		locs, err := a.lspm.Definition(ctx, uri, offset)
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			if err != nil {
				a.toastError("definition: " + err.Error())
				return
			}
			if len(locs) == 0 {
				a.toastMsg("no definition")
				return
			}
			if len(locs) > 1 {
				a.openLocationsPicker(locs)
				return
			}
			a.jumpToLocation(locs[0])
		})
	})
}

// navigationKind selects one of the T-0036 navigation requests;
// dispatch, guards and result handling are shared with
// gotoDefinition's shape (bg.Go + postRun, locations picker).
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
// at offset and jumps to it, exactly like gotoDefinition. Guards
// (codeActionActive's pattern): bundle still active and the buffer
// version unchanged when the answer lands. A doc no server can
// serve (no Spec for its language, e.g. .md) is a silent no-op;
// an unadvertised provider (ErrUnsupportedNavigation) or a server
// method-not-found reply toasts the matching "does not support".
func (a *App) gotoNavigation(d *buffers.Doc, offset int, kind navigationKind) {
	if a.lspBlocked() {
		return
	}
	mgr := a.lspm
	if d == nil || mgr == nil || d.External() || d.IsImage {
		return
	}
	if len(lsp.SpecsForLanguage(d.LanguageID())) == 0 {
		return
	}
	var emptyMsg, unsupportedMsg, errPrefix string
	switch kind {
	case navTypeDefinition:
		emptyMsg, unsupportedMsg, errPrefix = "no type definition", "This server does not support type definitions", "type definition: "
	case navImplementation:
		emptyMsg, unsupportedMsg, errPrefix = "no implementation", "This server does not support implementations", "implementation: "
	case navSourceDefinition:
		emptyMsg, unsupportedMsg, errPrefix = "no source definition", "This server does not support source definitions", "source definition: "
	}
	ctx := a.lspCtx
	uri := d.URI()
	bundle := a.activeBundle
	ver := d.Snapshot().Version()
	bg.Go(func() {
		var locs []lsp.Location
		var err error
		switch kind {
		case navTypeDefinition:
			locs, err = mgr.TypeDefinition(ctx, uri, offset)
		case navImplementation:
			locs, err = mgr.Implementation(ctx, uri, offset)
		case navSourceDefinition:
			locs, err = mgr.SourceDefinition(ctx, uri, offset)
		}
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			if err != nil {
				lower := strings.ToLower(err.Error())
				if errors.Is(err, lsp.ErrUnsupportedNavigation) ||
					strings.Contains(lower, "method not found") ||
					strings.Contains(lower, "-32601") {
					a.toastRateLimited(unsupportedMsg)
					return
				}
				a.toastError(errPrefix + err.Error())
				return
			}
			if d.Buffer.Version() != ver {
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
			a.jumpToLocation(locs[0])
		})
	})
}

// jumpToLocation is the single landing for every LSP jump family
// (definition/type/implementation/source, references, document and
// breadcrumb symbols, picker location rows): T-0071 rule 5 sends
// them all through the floating preview reuse instead of pinning.
// jumpToLocationPinned is the picker's double-click variant.
func (a *App) jumpToLocation(loc lsp.Location) { a.jumpToLocationMode(loc, false) }

func (a *App) jumpToLocationPinned(loc lsp.Location) { a.jumpToLocationMode(loc, true) }

// jumpToLocationMode opens the target of an LSP location, converting
// its UTF-16 character column through the target file's line text.
// Three-way (T-0032③): inside the project → preview reuse (pin only
// on the picker's double-click path); outside but on this
// machine/connection → read-only external doc (unchanged either
// mode: external docs carry no Transient semantics — see
// openExternalAbs); neither → the historical refusal toast (kept
// verbatim).
func (a *App) jumpToLocationMode(loc lsp.Location, pin bool) {
	if rel, ok := a.proj.T.URIToRel(loc.URI); ok {
		var d *buffers.Doc
		if pin {
			d = a.openRel(rel, nil, true)
		} else {
			// pushCurrent is openRel(pushJump=true)'s half;
			// openPreviewRel has no pushJump parameter.
			a.pushCurrent()
			d = a.openPreviewRel(rel, nil)
		}
		if d == nil {
			return
		}
		a.gotoLocation(d, loc)
		return
	}
	if abs, ok := a.proj.T.AbsFromURI(loc.URI); ok {
		if d := a.openExternalAbs(abs); d != nil {
			a.gotoLocation(d, loc)
		}
		return
	}
	a.toastMsg("definition is outside the project: " + loc.URI)
}

// gotoLocation lands d's caret on loc, converting its UTF-16 column
// through the target line's text and recording the pending goto
// under d.Rel (the Manager key — the view consumes it by doc.Rel,
// which is also the external key).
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
	if a.pendingGoto == nil {
		a.pendingGoto = map[string]editor.Pos{}
	}
	a.pendingGoto[d.Rel] = pos
	d.State.GoTo(pos)
}

// openExternalAbs opens (or focuses) the read-only external doc at
// abs — the outside-project landing for LSP locations (T-0032③).
// The picker rows and single-result jumps both reach it through
// jumpToLocation, so this is the only external entry. Mirrors
// openRel's tab/activation bookkeeping minus everything project-
// bound: no LSP track, no git base, no MRU (noteRecentFile and
// saveSessionSoon skip external keys themselves).
// External docs have no Transient semantics (T-0071 audit): they
// are read-only, never edited (so rule 4 can never fire) and never
// preview-replaced, so Transient stays false in both jump modes.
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
	a.mdPreview.Set(false)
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
	ctx := a.lspCtx
	uri := d.URI()
	bundle := a.activeBundle
	bg.Go(func() {
		locs, err := a.lspm.References(ctx, uri, offset)
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			if err != nil {
				a.toastError("references: " + err.Error())
				return
			}
			if len(locs) == 0 {
				a.toastMsg("no references")
				return
			}
			if len(locs) == 1 {
				a.jumpToLocation(locs[0])
				return
			}
			a.openReferencesPicker(locs)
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
		*to = append(*to, jumpEntry{rel: cur.Rel, pos: cur.State.CursorPos()})
	}
	a.openRel(next.rel, &next.pos, false)
}

// SaveActive writes the active doc.
func (a *App) SaveActive() {
	d := a.activeDoc()
	if d == nil {
		return
	}
	a.saveDoc(d)
}

// saveStepTimeout bounds one save-chain step (forced sync +
// request + apply handoff). A var so tests can shrink the
// apply-handoff timeout instead of waiting real seconds.
var saveStepTimeout = 5 * time.Second

// saveChainStep is one save-chain action: a display name for
// failure toasts and the code-action kind ("" means format).
type saveChainStep struct {
	name string
	kind string
}

// saveDoc saves d through the guarded entry: a dirty doc whose
// on-disk file changed (or vanished) since its snapshot is
// intercepted at the head of the save chain — before any
// format/organize/fix step runs — with the Overwrite/Reload/
// Save As confirm (A3/T-0080). It reports whether the save
// proceeded (saveAll stops its batch on false).
func (a *App) saveDoc(d *buffers.Doc) bool {
	return a.saveDocMode(d, false)
}

// saveDocMode is saveDoc with the guard optionally forced off:
// the Overwrite resolution and the Save-As-to-same-name landing
// re-enter with force=true (the user already decided to write
// this path; re-checking would re-dialog forever, since the disk
// only matches the snapshot after the write lands).
func (a *App) saveDocMode(d *buffers.Doc, force bool) bool {
	if d.External() {
		a.toastMsg("This file is outside the project and read-only")
		return false
	}
	if d.IsImage || d.IsBinary {
		a.toastMsg("binary file, read-only preview")
		return false
	}
	if !force && a.bufs != nil && d.Buffer.Modified() {
		if kind := a.bufs.CheckSaveConflict(d); kind != buffers.SaveOK {
			msg := d.DisplayPath() + " changed on disk since it was opened."
			if kind == buffers.SaveGone {
				msg = d.DisplayPath() + " no longer exists on disk."
			}
			switch a.askSaveConflict(msg) {
			case saveConflictOverwrite:
				// Fall through with force: the chain head is
				// passed exactly once, format steps then run
				// in their original order.
				return a.saveDocMode(d, true)
			case saveConflictReload:
				if kind == buffers.SaveGone {
					// Nothing to reload: close the tab
					// through the ordinary close chain
					// (pane fallback incl. split panes,
					// LSP untrack, tabs/session refresh).
					a.closeDocNow(d.Rel)
					a.pushClosed(d.Rel)
					return true
				}
				if err := a.bufs.Reload(d); err != nil {
					a.toastError("save: " + err.Error())
					return false
				}
				a.rootsVersion.Update(func(v int) int { return v + 1 })
				a.refreshGitSoon()
				return true
			case saveConflictSaveAs:
				a.saveAsFor(d)
				return false // resolved elsewhere; a batch stops here
			default: // Cancel / Esc / dismissed: abort, stay dirty
				return false
			}
		}
	}
	var steps []saveChainStep
	if a.effectiveOrganizeImportsOnSave() {
		steps = append(steps, saveChainStep{"Organize Imports", "source.organizeImports"})
	}
	if a.effectiveFixAllOnSave() {
		steps = append(steps, saveChainStep{"Fix All", "source.fixAll"})
	}
	if a.effectiveFormatOnSave() {
		steps = append(steps, saveChainStep{"Format Document", ""})
	}
	// All switches off, no manager, untrusted project, or no
	// language server serves this language: the historical
	// synchronous path, verbatim. The trust gate matters: a
	// restricted project has no running servers, so entering the
	// LSP chain would stall on WaitSynced until the step timeout
	// (5s) and toast a failure for every save.
	if len(steps) == 0 || a.lspm == nil || !a.activeTrusted() || len(lsp.SpecsForLanguage(d.LanguageID())) == 0 {
		return a.saveDocPlain(d)
	}
	// A chain is already running for this doc: merge this save
	// into it. The chain's final plain save snapshots the buffer
	// as it then stands, so edits made since are still written.
	if a.saveChainInFlight[d] {
		return true
	}
	if a.saveChainInFlight == nil {
		a.saveChainInFlight = map[*buffers.Doc]bool{}
	}
	a.saveChainInFlight[d] = true
	bundle := a.activeBundle
	mgr := a.lspm
	ctx := a.gitCtx()
	uri := d.URI()
	tabSize := docTabSize(d)
	bg.Go(func() {
		// finish lands the save exactly once on every exit path:
		// a rate-limited toast naming the failed step (if any),
		// then the plain save of the current buffer — against the
		// active bundle normally, or against the captured bundle
		// when the user has since switched projects (the active
		// bundle's UI state must not be touched for a doc that no
		// longer belongs to it).
		// aborted stops a late applyEdits handoff: once a step
		// times out, the queued postRun must never apply edits
		// after finish() has already plain-saved the doc.
		var aborted atomic.Bool
		finish := func(stepName string, stepErr error) {
			a.postRun(func() {
				delete(a.saveChainInFlight, d)
				if stepErr != nil {
					a.toastRateLimited("Save: " + stepName + " failed, saved without it: " + stepErr.Error())
				}
				owner := a.bufs
				if bundle != nil && !a.bundleIsActive(bundle) {
					owner = bundle.bufs
				}
				if owner == nil {
					return
				}
				// Closed mid-chain: never write a doc that is no
				// longer open in its owning manager.
				if cur, open := owner.Get(d.Rel); !open || cur != d {
					return
				}
				// The chain ran async (seconds): disk may have
				// moved since the head check — re-check before
				// writing instead of blindly overwriting.
				if !force && a.bundleIsActive(bundle) && d.Buffer.Modified() {
					if kind := owner.CheckSaveConflict(d); kind != buffers.SaveOK {
						msg := d.DisplayPath() + " changed on disk since it was opened."
						if kind == buffers.SaveGone {
							msg = d.DisplayPath() + " no longer exists on disk."
						}
						switch a.askSaveConflict(msg) {
						case saveConflictOverwrite:
							// fall through to the plain save
						case saveConflictReload:
							if kind == buffers.SaveGone {
								a.closeDocNow(d.Rel)
								a.pushClosed(d.Rel)
								return
							}
							if err := owner.Reload(d); err != nil {
								a.toastError("save: " + err.Error())
								return
							}
							a.rootsVersion.Update(func(v int) int { return v + 1 })
							a.refreshGitSoon()
							return
						case saveConflictSaveAs:
							a.saveAsFor(d)
							return
						default: // Cancel: stay dirty, write nothing
							return
						}
					}
				}
				if a.bundleIsActive(bundle) {
					a.saveDocPlain(d)
				} else {
					a.saveDocBundlePlain(bundle, d)
				}
			})
		}
		for _, step := range steps {
			if err := ctx.Err(); err != nil {
				finish(step.name, err)
				return
			}
			snap := d.Snapshot()
			ver := snap.Version()
			rng := wholeDocRange(d)
			stepCtx, cancel := context.WithTimeout(ctx, saveStepTimeout)
			mgr.RequestSync(uri)
			if !mgr.WaitSynced(stepCtx, uri, ver) {
				err := stepCtx.Err()
				cancel()
				if err == nil {
					err = context.DeadlineExceeded
				}
				finish(step.name, err)
				return
			}
			var edits []lsp.Edit
			var err error
			if step.kind == "" {
				edits, err = mgr.Format(stepCtx, uri, tabSize, true)
			} else {
				var actions []lsp.CodeAction
				actions, err = mgr.CodeActions(stepCtx, uri, rng, []string{step.kind})
				edits = firstActionEdits(actions)
			}
			cancel()
			if err != nil {
				finish(step.name, err)
				return
			}
			if len(edits) == 0 {
				continue
			}
			// Apply on the UI thread and wait for it before the
			// next step (done-channel form of the postRun chain):
			// the next step force-syncs, so it must see the
			// applied text. Rejection paths (project switched,
			// buffer edited meanwhile) abort to the plain save,
			// which still writes the current buffer.
			done := make(chan bool, 1)
			a.postRun(func() {
				if aborted.Load() || !a.bundleIsActive(bundle) || d.Buffer.Version() != ver {
					done <- false
					return
				}
				a.applyEdits(edits)
				done <- true
			})
			select {
			case ok := <-done:
				if !ok {
					finish("", nil)
					return
				}
			case <-time.After(saveStepTimeout):
				aborted.Store(true)
				finish(step.name, context.DeadlineExceeded)
				return
			}
		}
		finish("", nil)
	})
	return true
}

// saveDocPlain is the historical synchronous save: write the
// buffer, tell the server, refresh symbols/git/search. Must run
// on the UI thread against the active bundle.
func (a *App) saveDocPlain(d *buffers.Doc) bool {
	if err := a.bufs.Save(d); err != nil {
		a.toastError("save: " + err.Error())
		return false
	}
	if a.lspm != nil {
		a.lspm.DidSave(d.URI())
	}
	a.evictDocSymbols(d.Rel)
	a.fetchDocSymbols(d)
	a.refreshGitSoon()
	if a.search.ran.Peek() {
		a.scheduleSearch()
	}
	return true
}

// saveDocBundlePlain is the inactive-bundle fallback: write the
// doc through its own bundle's buffers/transport and notify its
// own bundle's language server. The active bundle's symbol/git/
// search state is deliberately untouched (it belongs to another
// project now). A destroyed bundle has no live transport left —
// its dirty docs were settled (confirmed or discarded) before
// destruction, so there is nothing to write.
func (a *App) saveDocBundlePlain(b *projectBundle, d *buffers.Doc) {
	if b == nil || b.destroyed || b.bufs == nil || d == nil {
		return
	}
	if cur, open := b.bufs.Get(d.Rel); !open || cur != d {
		return // closed mid-chain: never write
	}
	if err := b.bufs.Save(d); err != nil {
		name := b.desc.Label()
		if name == "" {
			name = b.key
		}
		a.toastError("save (" + name + "): " + err.Error())
		return
	}
	if b.lspm != nil {
		b.lspm.DidSave(d.URI())
	}
}
