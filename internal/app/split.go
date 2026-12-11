package app

import (
	"slices"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/buffers"
)

// Split panes + Markdown preview tabs (batch25 W1, T-0022 + T-0070
// revised). Stage-0 gate evidence (framework mygo v1.0.0-beta.9):
//
//   - Two DIFFERENT editor.State values co-mount safely: every State
//     embeds its own retained editor (ui/editor/state.go `ed editor`),
//     and DiffState mounts two retained editors side by side in one
//     frame (ui/editor/diffmount.go DiffView: eds[0]/eds[1] via
//     mount(c, nil, buf, …), placed separately).
//   - ONE State mounted twice is NOT safe: mount() first calls
//     ed.detach() and reuses the same embedded editor struct
//     ("made again while it shows … it is this one's now",
//     ui/editor/mount.go), overwriting root/rows/cursor state. So a
//     doc can never be active in both panes; setPaneDoc swaps instead.
//   - Focus: each editor root receives focus natively (OnFocus in
//     mount) and State.Focused() reports it; the app additionally
//     tracks paneFocus by pointer press on the pane and by editor
//     input (editorwire OnInput), and routes opens/jumps/tabs to the
//     focused pane. Find/Replace bars are per-State (ed.find), so
//     they naturally belong to the pane whose editor is used.
//
// Model: shared tab bar (a.tabs unchanged); left pane keeps the
// pre-split activeRel semantics, right pane is pane2Rel. Markdown
// preview tabs are independent entries keyed by source rel
// (mdPreviewTabs), rendered after their source tab; a pane shows one
// via left/rightPreviewRel (source rel, "" = the pane's doc editor).

// splitNarrowWidth is the window width below which an open split
// shows only the focused pane (state retained, nothing overflows).
const splitNarrowWidth float32 = 900

// paneDocRel returns the doc rel assigned to pane (bound read).
func (a *App) paneDocRel(pane int) string {
	if pane == 1 {
		return a.pane2Rel.Get()
	}
	return a.activeRel.Get()
}

// paneDocRelPeek is paneDocRel for handlers (no binding read).
func (a *App) paneDocRelPeek(pane int) string {
	if pane == 1 {
		return a.pane2Rel.Peek()
	}
	return a.activeRel.Peek()
}

// panePreviewSig returns pane's Markdown-preview-tab signal.
func (a *App) panePreviewSig(pane int) *ui.Signal[string] {
	if pane == 1 {
		return a.rightPreviewRel
	}
	return a.leftPreviewRel
}

// focusedPanePeek returns the focused pane (0 left, 1 right); the
// right pane only counts while the split is open.
func (a *App) focusedPanePeek() int {
	if a.splitOpen.Peek() && a.paneFocus.Peek() == 1 {
		return 1
	}
	return 0
}

// focusedPane is focusedPanePeek for bindings (tracked reads of
// splitOpen/paneFocus), so reactive readers follow pane switches.
func (a *App) focusedPane() int {
	if a.splitOpen.Get() && a.paneFocus.Get() == 1 {
		return 1
	}
	return 0
}

// focusedDocRel is the focused pane's effective doc rel for
// bindings: preview source when shown, else the pane's assigned
// doc. It reads splitOpen, paneFocus, both pane rels and both
// preview rels, so title/status surfaces follow every pane switch
// (batch34 W1, T-0084A).
func (a *App) focusedDocRel() string {
	pane := a.focusedPane()
	if rel := a.panePreviewSig(pane).Get(); rel != "" {
		return rel
	}
	return a.paneDocRel(pane)
}

// focusActiveEditor focuses the focused pane's editor surface:
// the right pane counts only while the split is open and its
// editor is mounted, else the left editor takes focus.
func (a *App) focusActiveEditor() {
	if a.splitOpen.Peek() && a.paneFocus.Peek() == 1 && a.editorEl2.Valid() {
		a.editorEl2.Focus()
		return
	}
	if a.editorEl.Valid() {
		a.editorEl.Focus()
	}
}

// paneEffectiveRelPeek returns pane's effective doc rel (preview
// source when shown, else assigned doc), handler-flavored.
func (a *App) paneEffectiveRelPeek(pane int) string {
	if rel := a.panePreviewSig(pane).Peek(); rel != "" {
		return rel
	}
	return a.paneDocRelPeek(pane)
}

// focusedEffectiveRelPeek is paneEffectiveRelPeek for the focused pane.
func (a *App) focusedEffectiveRelPeek() string {
	return a.paneEffectiveRelPeek(a.focusedPanePeek())
}

// docForPanePeek resolves pane's effective doc, or nil.
func (a *App) docForPanePeek(pane int) *buffers.Doc {
	if a.bufs == nil {
		return nil
	}
	d, _ := a.bufs.Get(a.paneEffectiveRelPeek(pane))
	return d
}

// setPaneDoc assigns rel to pane, preserving the one-State invariant:
// if the other pane already shows rel, the two panes swap docs (the
// other pane takes this pane's previous doc, possibly ""). Showing a
// doc clears that pane's Markdown preview surface.
func (a *App) setPaneDoc(pane int, rel string) {
	if pane == 1 {
		if rel != "" && rel == a.activeRel.Peek() && a.splitOpen.Peek() {
			// Swap: left takes the right pane's old doc.
			a.activeRel.Set(a.pane2Rel.Peek())
			a.leftPreviewRel.Set("")
		}
		a.pane2Rel.Set(rel)
		a.rightPreviewRel.Set("")
		return
	}
	if rel != "" && a.splitOpen.Peek() && rel == a.pane2Rel.Peek() {
		a.pane2Rel.Set(a.activeRel.Peek())
		a.rightPreviewRel.Set("")
	}
	a.activeRel.Set(rel)
	a.leftPreviewRel.Set("")
}

// setFocusedPaneDoc assigns rel to the focused pane.
func (a *App) setFocusedPaneDoc(rel string) {
	a.setPaneDoc(a.focusedPanePeek(), rel)
}

// focusPane makes pane the focused pane and, when it holds an editor
// surface, focuses its editor element.
func (a *App) focusPane(pane int) {
	if pane == 1 && !a.splitOpen.Peek() {
		pane = 0
	}
	a.paneFocus.Set(pane)
	if a.splitOpen.Peek() {
		el := a.editorEl
		if pane == 1 {
			el = a.editorEl2
		}
		if el.Valid() {
			el.Focus()
		}
	}
}

// notePaneInputFocus records which pane an editor input event came
// from (wired in editorwire's OnInput): the doc's pane wins.
func (a *App) notePaneInputFocus(d *buffers.Doc) {
	if d == nil || !a.splitOpen.Peek() {
		return
	}
	switch d.Rel {
	case a.pane2Rel.Peek():
		a.paneFocus.Set(1)
	case a.activeRel.Peek():
		a.paneFocus.Set(0)
	}
}

// splitEditorRight (workbench.action.splitEditorRight) opens the
// right pane. Right-pane initial doc (stage-0 verdict — same State
// cannot double-mount): the most recently opened other doc, else an
// empty placeholder pane. Re-running while open focuses the right
// pane (idempotent open).
func (a *App) splitEditorRight() {
	if a.splitOpen.Peek() {
		a.focusPane(1)
		return
	}
	a.splitOpen.Set(true)
	if a.pane2Rel.Peek() == "" || a.pane2Rel.Peek() == a.activeRel.Peek() {
		a.pane2Rel.Set(a.otherDocRelForSplit())
	}
	a.rightPreviewRel.Set("")
	a.paneFocus.Set(1)
	a.saveSessionSoon()
}

// otherDocRelForSplit picks the split's initial right doc: the last
// open doc that is not the left pane's, else "" (placeholder).
func (a *App) otherDocRelForSplit() string {
	if a.bufs == nil {
		return ""
	}
	left := a.activeRel.Peek()
	docs := a.bufs.Docs()
	for i := len(docs) - 1; i >= 0; i-- {
		if docs[i].Rel != left {
			return docs[i].Rel
		}
	}
	return ""
}

// closeSplitEditor (workbench.action.closeSplitEditor) closes the
// right pane, keeping pane2Rel for a later re-open.
func (a *App) closeSplitEditor() {
	if !a.splitOpen.Peek() {
		return
	}
	a.splitOpen.Set(false)
	a.paneFocus.Set(0)
	a.saveSessionSoon()
}

// --- Markdown preview tabs (T-0070 revised) ---

// openMarkdownPreviewTab (editor.action.markdownPreviewTab) opens or
// activates the preview tab of the focused pane's effective doc. One
// preview tab per source rel; a doc that is not Markdown refuses with
// a status toast and creates nothing. External (read-only) Markdown
// docs may preview.
func (a *App) openMarkdownPreviewTab() {
	rel := a.focusedEffectiveRelPeek()
	if rel == "" || !isMarkdownPath(displayRelForMarkdown(rel, a.docForPanePeek(a.focusedPanePeek()))) {
		a.toastMsg("Markdown preview is only available for Markdown files.")
		return
	}
	if !slices.Contains(a.mdPreviewTabs.Peek(), rel) {
		tabs := append(slices.Clone(a.mdPreviewTabs.Peek()), rel)
		a.mdPreviewTabs.Set(tabs)
	}
	a.panePreviewSig(a.focusedPanePeek()).Set(rel)
	a.saveSessionSoon()
}

// displayRelForMarkdown resolves the path used for the Markdown
// check: external docs key by opaque Manager key, so judge by Abs.
func displayRelForMarkdown(rel string, d *buffers.Doc) string {
	if d != nil && d.External() {
		return d.Abs
	}
	return rel
}

// closeMarkdownPreviewTab closes rel's preview tab only: the source
// doc stays open, and any pane showing the preview falls back to its
// assigned doc's editor surface. No reopen-stack entry (the source
// was never closed).
func (a *App) closeMarkdownPreviewTab(rel string) {
	tabs := a.mdPreviewTabs.Peek()
	if i := slices.Index(tabs, rel); i >= 0 {
		a.mdPreviewTabs.Set(slices.Delete(slices.Clone(tabs), i, i+1))
	}
	if a.leftPreviewRel.Peek() == rel {
		a.leftPreviewRel.Set("")
	}
	if a.rightPreviewRel.Peek() == rel {
		a.rightPreviewRel.Set("")
	}
}

// activateMarkdownPreviewTab shows rel's preview tab in the focused
// pane (the other pane's surface is untouched).
func (a *App) activateMarkdownPreviewTab(rel string) {
	a.panePreviewSig(a.focusedPanePeek()).Set(rel)
}
