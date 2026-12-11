package app

import (
	"context"
	"fmt"
	"net/url"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/bg"
	"vsgo/internal/buffers"
	"vsgo/internal/gitsvc"
	"vsgo/internal/lsp"
)

// pickItem is one picker row: a file, an LSP location, a symbol, a
// line, a command (commands mode), or a recent project (recent
// mode). CmdID/Keybinding/Search serve commands; Search, when set,
// joins Title as fallback fuzzy text.
type pickItem struct {
	ID         string
	Title      string
	Sub        string
	Rel        string // files/symbols/line modes
	File       bool   // files mode: draw the type icon and a two-tone path
	Line       int    // line mode: 1-based target line
	Loc        *lsp.Location
	Recent     *RecentProject // recent mode: entry to open on Enter
	CmdID      string         // commands mode: registry ID to run
	Keybinding string         // commands mode: right-aligned hint, e.g. "Ctrl+Shift+F"
	Search     string         // extra fuzzy text (category, ID)
	LangID     string         // language mode: languageID to apply ("" = auto)
	LangRel    string         // language mode: file the override targets
}

// mruLimit caps the session's most-recently-opened file list.
const mruLimit = 20

// noteRecentFile moves rel to the front of the session MRU.
func (a *App) noteRecentFile(rel string) {
	if rel == "" || buffers.IsExternalKey(rel) || (len(a.mru) > 0 && a.mru[0] == rel) { // external keys never enter the MRU (T-0032③)
		return
	}
	next := make([]string, 0, min(len(a.mru)+1, mruLimit))
	next = append(next, rel)
	for _, r := range a.mru {
		if r != rel && len(next) < mruLimit {
			next = append(next, r)
		}
	}
	a.mru = next
	a.mruVer.Update(func(v int) int { return v + 1 })
}

// linePickItems is the ":" mode row: the typed line number clamped to
// the active document. Empty/invalid input shows no row.
func (a *App) linePickItems(query string) []pickItem {
	d := a.activeDoc()
	if d == nil {
		return nil
	}
	n, err := strconv.Atoi(strings.TrimSpace(query))
	if err != nil {
		return nil
	}
	total := d.Snapshot().LineCount()
	if total < 1 {
		total = 1
	}
	n = max(1, min(n, total))
	return []pickItem{{
		ID:    fmt.Sprintf("line:%d", n),
		Title: fmt.Sprintf("Go to line %d", n),
		Sub:   d.Rel,
		Rel:   d.Rel,
		Line:  n,
	}}
}

// beginPickerLoad marks candidate loading in flight and returns its
// generation, so a stale completion cannot clear a newer load.
func (a *App) beginPickerLoad() int {
	a.cancelPickerFilesLoad()
	a.pickerLoadGen++
	a.pickerLoading.Set(true)
	return a.pickerLoadGen
}

// setPickerFilesCancel stores the in-flight files-picker walk cancel
// on App (superseding any previous load).
func (a *App) setPickerFilesCancel(cancel context.CancelFunc) {
	a.cancelPickerFilesLoad()
	a.pickerFilesCancel = cancel
}

func (a *App) cancelPickerFilesLoad() {
	if a.pickerFilesCancel != nil {
		a.pickerFilesCancel()
		a.pickerFilesCancel = nil
	}
}

func (a *App) endPickerLoad(gen int) {
	if gen == a.pickerLoadGen {
		a.pickerLoading.Set(false)
	}
}

// pickerShowLoading reports the loading empty-state: a load is in
// flight (files or symbols mode) and no candidate has arrived yet.
// A finished load with no matches keeps the "No matching…" texts.
func (a *App) pickerShowLoading() bool {
	if !a.pickerLoading.Get() {
		return false
	}
	switch a.pickerEffectiveMode() {
	case "files", "symbols":
	default:
		return false
	}
	return len(a.pickerItems.Get()) == 0
}

// loadSymbols loads the active document's outline for the "@" mode.
func (a *App) loadSymbols() {
	d := a.activeDoc()
	if d == nil {
		return
	}
	uri, rel := d.URI(), d.Rel
	ctx := a.lspCtx
	lspm, source := a.lspm, a.symbolSource
	gen := a.beginPickerLoad()
	bg.Go(func() {
		var syms []lsp.Symbol
		var err error
		switch {
		case source != nil:
			syms, err = source(ctx, uri)
		case lspm != nil:
			syms, err = lspm.DocumentSymbols(ctx, uri)
		default:
			err = fmt.Errorf("no language server")
		}
		a.postRun(func() {
			if gen != a.pickerLoadGen {
				return // superseded or parked (park bumps the generation)
			}
			a.symItems = nil
			if err != nil {
				a.toastRateLimited("symbols: " + err.Error())
			} else {
				items := make([]pickItem, 0, len(syms))
				for _, sy := range syms {
					loc := lsp.Location{URI: uri, Line: sy.Line, Character: sy.Character, Encoding: sy.Encoding}
					items = append(items, pickItem{
						ID:    fmt.Sprintf("sym-%s-%d-%d", sy.Name, sy.Line, sy.Character),
						Title: strings.Repeat("  ", sy.Depth) + sy.Name,
						Sub:   fmt.Sprintf("Ln %d", sy.Line+1),
						Rel:   rel,
						Loc:   &loc,
					})
				}
				a.symItems = items
			}
			a.endPickerLoad(gen)
			a.symVer.Update(func(v int) int { return v + 1 })
			a.resetPickerSelection()
		})
	})
}

// openFilesPicker loads candidates (git ls-files, else a walk) in the
// background and opens the picker.
func (a *App) openFilesPicker() {
	if a.proj == nil {
		return
	}
	a.pickerMode.Set("files")
	a.pickerQuery.Set("")
	gen := a.beginPickerLoad()
	a.pickerOpen.Set(true)
	a.resetPickerSelection()
	a.focusPickerInput()
	proj, git := a.proj, a.git
	ctx, cancel := context.WithCancel(a.gitCtx())
	a.setPickerFilesCancel(cancel)
	bg.Go(func() {
		files, ok := git.FileList(ctx)
		if !ok {
			files = proj.WalkAllCtx(ctx, 16, 20000)
		}
		a.postRun(func() {
			if gen != a.pickerLoadGen {
				return
			}
			a.cancelPickerFilesLoad()
			a.fileCands = files
			a.endPickerLoad(gen)
			a.fileCandsVer.Update(func(v int) int { return v + 1 })
		})
	})
}

// openLocationsPicker shows definition results.
func (a *App) openLocationsPicker(locs []lsp.Location) {
	a.openLocationPicker(locs, false)
}

// openReferencesPicker shows reference results: every row carries
// its column, so same-line hits stay tellable apart (Mayoi's
// locationsAt shape, T-0032①).
func (a *App) openReferencesPicker(locs []lsp.Location) {
	a.openLocationPicker(locs, true)
}

func (a *App) openLocationPicker(locs []lsp.Location, references bool) {
	var uriToRel func(string) (string, bool)
	if a.proj != nil && a.proj.T != nil {
		uriToRel = a.proj.T.URIToRel
	}
	a.locItems = locationPickItems(locs, references, uriToRel)
	a.pickerMode.Set("locations")
	a.pickerQuery.Set("")
	a.pickerOpen.Set(true)
	a.resetPickerSelection()
	a.focusPickerInput()
}

// openStashPicker shows the stash entries ("stash" mode): one row
// per entry, titled with its ref and message. The chosen entry runs
// act (bundle-guarded: a project switch parks the picker, and a
// stale callback must not fire into the new project).
func (a *App) openStashPicker(entries []gitsvc.StashEntry, act func(gitsvc.StashEntry)) {
	a.gitState.stashEntries = entries
	a.gitState.stashItems = stashPickItems(entries)
	bundle := a.activeBundle
	a.gitState.stashPick = func(e gitsvc.StashEntry) {
		if a.bundleIsActive(bundle) {
			act(e)
		}
	}
	a.pickerMode.Set("stash")
	a.pickerQuery.Set("")
	a.pickerOpen.Set(true)
	a.resetPickerSelection()
	a.focusPickerInput()
}

// stashPickItems adapts stash entries to picker rows: the ref is
// the row ID (choosePick matches it back), the title carries ref
// plus message.
func stashPickItems(entries []gitsvc.StashEntry) []pickItem {
	items := make([]pickItem, 0, len(entries))
	for _, e := range entries {
		items = append(items, pickItem{
			ID:     e.Ref,
			Title:  e.Ref + "  " + e.Message,
			Search: e.Ref + " " + e.Message,
		})
	}
	return items
}

// locationPickItems builds the picker rows for LSP locations
// (T-0032①): deduped by (path, line, column), titled
// "basename:line" — with ":col" appended for every row of a
// references result and for rows sharing a file and line — and
// subtitled with the directory: the project-relative directory
// inside the project, the absolute directory outside it. The full
// file:// URI never reaches the title. Search keeps the whole
// display path, so filtering by directory or file name still
// works after the title shrank to the basename.
func locationPickItems(locs []lsp.Location, references bool, uriToRel func(string) (string, bool)) []pickItem {
	type place struct {
		loc  lsp.Location
		rel  string // "" outside the project
		base string
		dir  string // Sub: relative dir inside, absolute dir outside
		full string // Search text: rel inside, absolute path outside
		key  string // path identity; dedupe/group keys add line/col
	}
	seen := make(map[string]bool, len(locs))
	places := make([]place, 0, len(locs))
	for i := range locs {
		loc := locs[i]
		rel, ok := "", false
		if uriToRel != nil {
			rel, ok = uriToRel(loc.URI)
		}
		p := place{loc: loc}
		switch {
		case ok:
			p.rel = rel
			p.base = path.Base(rel)
			p.dir = path.Dir(rel)
			p.full = rel
			p.key = rel
		default:
			abs := uriAbsSlash(loc.URI)
			p.base = path.Base(abs)
			if p.base == "." || p.base == "/" {
				// Unparseable URI: fall back to the URI's own tail
				// rather than showing "." as a file name.
				p.base = path.Base(loc.URI)
			}
			p.dir = path.Dir(abs)
			p.full = abs
			p.key = abs
		}
		id := fmt.Sprintf("%s\x00%d\x00%d", p.key, loc.Line, loc.Character)
		if seen[id] {
			continue
		}
		seen[id] = true
		places = append(places, p)
	}
	// Places on one line are told apart by their column.
	onLine := make(map[string]int, len(places))
	for _, p := range places {
		onLine[fmt.Sprintf("%s\x00%d", p.key, p.loc.Line)]++
	}
	items := make([]pickItem, 0, len(places))
	for i, p := range places {
		title := fmt.Sprintf("%s:%d", p.base, p.loc.Line+1)
		if references || onLine[fmt.Sprintf("%s\x00%d", p.key, p.loc.Line)] > 1 {
			title += fmt.Sprintf(":%d", p.loc.Character+1)
		}
		loc := p.loc
		items = append(items, pickItem{
			ID:     fmt.Sprintf("loc-%d-%s-%d-%d", i, loc.URI, loc.Line, loc.Character),
			Title:  title,
			Sub:    p.dir,
			Rel:    p.rel,
			Loc:    &loc,
			Search: p.full,
		})
	}
	return items
}

// uriAbsSlash is the absolute slash path a file:// URI names, for
// display only (the Sub of an outside-project location): percent
// escapes decoded by url.Parse, a Windows drive's leading slash
// dropped ("C:/…"), POSIX roots kept ("/usr/…", also for a remote
// POSIX host seen from a Windows window). A non-file or
// unparseable URI is returned as-is; the caller derives its
// base/dir from that string.
func uriAbsSlash(uri string) string {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" {
		return uri
	}
	p := u.Path
	if p == "" && u.Host != "" {
		p = u.Host + p
	}
	if len(p) >= 3 && p[0] == '/' && p[2] == ':' {
		p = p[1:]
	}
	return p
}

// openCommandsPicker shows the command palette (Ctrl+Shift+P, or
// ">" typed in the files picker): the registry as pickable rows.
func (a *App) openCommandsPicker() {
	a.pickerMode.Set("commands")
	a.pickerQuery.Set("")
	a.pickerOpen.Set(true)
	a.resetPickerSelection()
	a.focusPickerInput()
}

// openRecentPicker shows the recent-projects picker (T-0060): the
// persisted recents as pickable rows, most recent first. The
// title-bar capsule (T-0061) reuses this mode and data source.
func (a *App) openRecentPicker() {
	a.pickerMode.Set("recent")
	a.pickerQuery.Set("")
	a.pickerOpen.Set(true)
	a.resetPickerSelection()
	a.focusPickerInput()
}

// addProjectPickItems is the title-bar [+] picker's fixed two rows
// (T-0061): a local folder through the local dialog (never
// openFolder, which dispatches to the remote browser in a remote
// session) or the SSH connect panel.
func addProjectPickItems() []pickItem {
	return []pickItem{
		{ID: "addproject-local", Title: "Open Local Folder…"},
		{ID: "addproject-ssh", Title: "Connect SSH…"},
	}
}

// openAddProjectPicker shows the [+] two-choice picker.
func (a *App) openAddProjectPicker() {
	a.pickerMode.Set("addproject")
	a.pickerQuery.Set("")
	a.pickerOpen.Set(true)
	a.resetPickerSelection()
	a.focusPickerInput()
}

// pickItemsFromRecents adapts settings.Recent to picker rows in
// storage order (most recent first): a local entry titles its
// directory base with the full path as Sub; an SSH entry titles
// the remote root's base with sshRecentLabel (user@host[:port] +
// root, the panel/welcome row shape) as Sub. Search covers
// path/host/user/port/root so any of them filters.
func pickItemsFromRecents(recents []RecentProject) []pickItem {
	items := make([]pickItem, 0, len(recents))
	for i := range recents {
		r := recents[i]
		var title, sub, search string
		if r.Kind == "ssh" {
			sub = sshRecentLabel(r)
			title = sub
			if r.Root != "" {
				if base := path.Base(r.Root); base != "." && base != "/" {
					title = base
				}
			}
			search = fmt.Sprintf("ssh %s %s %d %s %s", r.Host, r.User, r.Port, r.Root, r.Key)
		} else {
			sub = r.Path
			title = filepath.Base(filepath.Clean(r.Path))
			if title == "." || title == string(filepath.Separator) {
				title = r.Path
			}
			search = "local " + r.Path
		}
		items = append(items, pickItem{
			ID:     fmt.Sprintf("recent-%d-%s", i, r.IdentityKey()),
			Title:  title,
			Sub:    sub,
			Recent: &r,
			Search: search,
		})
	}
	return items
}

// pickerModeAndQuery resolves the effective mode: in files mode a
// leading ">" means commands, "@" the active document's symbols and
// ":" a line number (the prefix is stripped for filtering; the View
// watch also switches the mode and strips the signal itself, this
// covers the interim).
func pickerModeAndQuery(mode, query string) (string, string) {
	if mode != "files" || query == "" {
		return mode, query
	}
	switch query[0] {
	case '>':
		return "commands", query[1:]
	case '@':
		return "symbols", query[1:]
	case ':':
		return "line", query[1:]
	}
	return mode, query
}

// pickerEffectiveMode is pickerModeAndQuery's mode for bindings that
// read the picker signals.
func (a *App) pickerEffectiveMode() string {
	mode, _ := pickerModeAndQuery(a.pickerMode.Get(), a.pickerQuery.Get())
	return mode
}

// resetPickerSelection chooses the first current item (or none).
// Called on open and whenever the query/mode/candidates change, so
// the first row is the default selection, VS Code style.
func (a *App) resetPickerSelection() {
	items := a.pickerItems.Peek()
	if len(items) == 0 {
		a.pickerSel.Set("")
		return
	}
	a.pickerSel.Set(items[0].ID)
}

// pickerSelectedIndex is the index of the chosen row: the matching
// pickerSel ID, else 0 (first row) when there is none.
func (a *App) pickerSelectedIndex(items []pickItem) int {
	if len(items) == 0 {
		return -1
	}
	id := a.pickerSel.Peek()
	for i, it := range items {
		if it.ID == id {
			return i
		}
	}
	return 0
}

// stepPicker moves the choice by delta rows (arrows ±1, pages ±10),
// clamped to the list, and records the chosen row's ID.
func (a *App) stepPicker(delta int) {
	items := a.pickerItems.Peek()
	if len(items) == 0 {
		return
	}
	i := a.pickerSelectedIndex(items) + delta
	if i < 0 {
		i = 0
	}
	if i > len(items)-1 {
		i = len(items) - 1
	}
	a.pickerSel.Set(items[i].ID)
}

func (a *App) focusPickerInput() {
	if a.pickerInputEl.Valid() {
		a.pickerInputEl.Focus()
	}
}

func (a *App) closePicker() {
	a.cancelPickerFilesLoad()
	a.pickerOpen.Set(false)
	a.focusActiveEditor()
}

// choosePick is the keyboard path (Enter in the picker field):
// file/line/location choices land in the floating preview
// (T-0071 rules 1+5). choosePickMode with pin=true is the mouse
// double-click path (the list's OnActivate — framework double-click,
// or Enter if the list itself is focused): those choices pin.
func (a *App) choosePick(it pickItem) { a.choosePickMode(it, false) }

func (a *App) choosePickMode(it pickItem, pin bool) {
	if it.Line > 0 && it.Rel != "" {
		a.pickerOpen.Set(false)
		line := it.Line
		if d, ok := a.bufs.Get(it.Rel); ok {
			total := d.Snapshot().LineCount()
			if total < 1 {
				total = 1
			}
			line = max(1, min(line, total))
		}
		pos := editor.Pos{Line: line - 1, Col: 0}
		var d *buffers.Doc
		if pin {
			d = a.openRel(it.Rel, &pos, true)
		} else {
			a.pushCurrent()
			d = a.openPreviewRel(it.Rel, &pos)
		}
		if d != nil {
			// The document may already be active (no rebuild to apply
			// pendingGoto): move its caret directly too.
			d.State.GoTo(pos)
		}
		return
	}
	if it.LangRel != "" {
		a.closePicker()
		a.setLanguageOverride(it.LangRel, it.LangID)
		return
	}
	if it.CmdID != "" {
		// Close (refocusing the editor) before running: the command
		// may itself open a picker, e.g. Quick Open.
		a.closePicker()
		a.runCommandByID(it.CmdID)
		return
	}
	if it.ID == "addproject-local" {
		a.closePicker()
		a.openLocalFolder()
		return
	}
	if it.ID == "addproject-ssh" {
		a.closePicker()
		a.sshOpen.Set(true)
		return
	}
	if it.Recent != nil {
		// Close before switching, like the command branch: the
		// switch tears down the row's project (and, over SSH,
		// settles inside openRecentSSH/dialPanelSSH).
		a.closePicker()
		if it.Recent.Kind == "ssh" {
			a.openRecentSSH(*it.Recent)
		} else {
			a.openProjectLocal(it.Recent.Path)
		}
		return
	}
	a.pickerOpen.Set(false)
	if a.pickerMode.Peek() == "stash" {
		a.closePicker()
		act := a.gitState.stashPick
		a.gitState.stashPick = nil
		if act != nil {
			for _, e := range a.gitState.stashEntries {
				if e.Ref == it.ID {
					act(e)
					break
				}
			}
		}
		return
	}
	if it.Loc != nil {
		if pin {
			a.jumpToLocationPinned(*it.Loc)
		} else {
			a.jumpToLocation(*it.Loc)
		}
		return
	}
	if it.Rel != "" {
		if pin {
			a.openRel(it.Rel, nil, false)
		} else {
			a.openPreviewRel(it.Rel, nil)
		}
	}
}

// (Picker rows are derived by the pickerItems memo in New.)

func filterPickItems(all []pickItem, query string) []pickItem {
	if strings.TrimSpace(query) == "" {
		out := make([]pickItem, len(all))
		copy(out, all)
		return out
	}
	type scored struct {
		it    pickItem
		score int
	}
	var hits []scored
	for _, it := range all {
		if sc, ok := fuzzyScore(it.Title, query); ok {
			hits = append(hits, scored{it, sc})
		} else if it.Search != "" {
			if sc, ok := fuzzyScore(it.Search, query); ok {
				hits = append(hits, scored{it, sc})
			}
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	out := make([]pickItem, len(hits))
	for i, h := range hits {
		out[i] = h.it
	}
	return out
}

// fuzzyScore scores query as a case-insensitive subsequence of text:
// matches at the start, after separators/camel bumps, and consecutive
// matches score higher. Mirrors the editor's completion ranking spirit.
func fuzzyScore(text, query string) (int, bool) {
	tr := []rune(text)
	qr := []rune(query)
	if len(qr) == 0 {
		return 0, true
	}
	score := 0
	ti := 0
	prev := -2
	for _, q := range qr {
		ql := unicode.ToLower(q)
		found := false
		for ti < len(tr) {
			c := tr[ti]
			if unicode.ToLower(c) == ql {
				pts := 1
				switch {
				case ti == 0:
					pts += 8
				case ti == prev+1:
					pts += 5
				case isBoundary(tr[ti-1], c):
					pts += 4
				}
				if c == q {
					pts++
				}
				score += pts*16 - ti
				prev = ti
				ti++
				found = true
				break
			}
			ti++
		}
		if !found {
			return 0, false
		}
	}
	score -= len(tr) - len(qr)
	return score, true
}

func isBoundary(prev, c rune) bool {
	if prev == '/' || prev == '\\' || prev == '_' || prev == '-' || prev == '.' || prev == ' ' {
		return true
	}
	return unicode.IsUpper(c) && unicode.IsLower(prev)
}

// pickerPanel renders the quick-pick as a centered floating card
// under the tab bar (VS Code's quick input), not a full-width strip.
// It is absolutely positioned (see mainArea, where it renders last):
// an overlay in the framework's absolute layer, so opening it does
// not take layout space or squeeze the editor down (user complaint).
// The wrapper spans the whole mainArea (Top/Bottom 0) so its
// scrim can take outside clicks; the wrapper's top padding
// (72 = 36 tab + 4 pane margin + 22 breadcrumb + 10 clear of
// the path row — user request 2026-12-10) places the card.
func (a *App) pickerPanel() {
	ui.Row().Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Right(0), s.ZIndex(50),
		s.Padding(72, 24, 0), s.Justify(s.Center)).Children(func() {
		// Click-outside scrim (T-0055, the settings panel's
		// pattern): a transparent full-area layer under the
		// card. The wrapper spans mainArea (the picker's
		// absolute parent), so editor/tab-bar/bottom-panel
		// clicks land here and close the picker; the card
		// paints and hit-tests above it, so clicks inside
		// (search field, list scroll/selection) are unchanged.
		// Transparent, not dimmed: VS Code's quick input just
		// closes on an outside click without darkening.
		ui.Column().Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Right(0),
			s.Background(s.Transparent)).OnClick(func() { a.closePicker() })
		// Global Esc (T-0032②): the framework's overlay shortcut
		// takes Esc wherever the focus is, after the focused
		// Filter's own OnKey (arrows/Enter/Esc there are unchanged)
		// and before the window shortcuts, so Esc closes the card
		// even when focus has left the input. closePicker returns
		// focus to the editor. Signed per ui/inputmore.go:
		// OverlayShortcut(mods, key, fn).
		ui.Column().Style(
			s.Dynamic(func() s.Attr {
				return s.Of(s.Width(a.cardWidth(620, 32, 300)), s.Height(a.cardHeight(340, 96, 200)))
			}), s.Padding(10), s.Gap(6), s.Background(colOverlayBG), s.Radius(radiusCard), s.Cursor(s.CursorDefault), s.Shadow(s.BoxShadow{Y: 12, Blur: 32, Color: s.RGBA(0, 0, 0, 0.35)})).
			OverlayShortcut(0, ui.KeyEscape, func() { a.closePicker() }).Children(func() {
			searchField := ui.SearchField(a.pickerQuery)
			searchField.Placeholder(func() string {
				switch a.pickerEffectiveMode() {
				case "commands":
					return "> Type a command"
				case "recent":
					return "Type a project path or host"
				case "addproject":
					return "Open a local folder or connect SSH"
				case "locations":
					return "Filter results"
				case "symbols":
					return "@ Type a symbol name"
				case "line":
					return ": Type a line number"
				default:
					return "Search files by name"
				}
			})
			search := searchField.Style(s.Width(s.Fill), s.Height(28), s.Radius(radiusControl), s.BorderWidth(0), s.Background(colInputBG))
			search.Ref(&a.pickerInputEl)
			search.Focus()
			search.OnKey(func(k ui.KeyEvent) bool {
				switch k.Key {
				case ui.KeyEscape:
					a.closePicker()
					return true
				case ui.KeyEnter:
					if items := a.pickerItems.Peek(); len(items) > 0 {
						a.choosePick(items[a.pickerSelectedIndex(items)])
						return true
					}
				case ui.KeyDown:
					if k.Mods == 0 {
						a.stepPicker(1)
						return true
					}
				case ui.KeyUp:
					if k.Mods == 0 {
						a.stepPicker(-1)
						return true
					}
				case ui.KeyPageDown:
					if k.Mods == 0 {
						a.stepPicker(10)
						return true
					}
				case ui.KeyPageUp:
					if k.Mods == 0 {
						a.stepPicker(-10)
						return true
					}
				}
				return false
			})
			ui.Text(func() string {
				return fmt.Sprintf("%d results", len(a.pickerItems.Get()))
			}).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.Padding(0, 4))
			list := ui.List(a.pickerItems,
				func(it pickItem) string { return it.ID },
				func(it pickItem, r ui.ListRow) {
					// Single click enters (T-0073): the press chooses
					// the row; this release runs the field's Enter
					// path (choosePick — floating for files) IMMEDIATELY.
					// Batch30 W1 (b) tradeoff, deliberate: that
					// immediacy (no 250ms double-click confirmation
					// delay — the user already reports double-click
					// lag) means a physical double-click on the row
					// cannot pin here: release1 executes and closes
					// the picker, so press2 lands on the editor, not
					// the row. The deterministic pin path after
					// landing is the tab double-press (a), wired in
					// tabChip/view.go and hinted by the transient
					// tab's tooltip. The list's OnActivate below
					// still pins on list-focused Enter (and any
					// framework double-click that reaches it before
					// release1 closes the picker).
					r.Element().OnClick(func() { a.choosePick(it) })
					ui.Row().Style(s.Gap(8), s.Padding(0, 8), s.Align(s.Center)).Children(func() {
						if it.File {
							// Icon, then the file name and its directory in
							// two tones (VS Code's quick open); the full
							// path stays the row label/tooltip.
							a.fileIcon(path.Base(it.Rel))
							ui.Text(path.Base(it.Rel)).Style(s.FontSize(13), s.SingleLine(true), s.NoShrink(true))
							if dir := path.Dir(it.Rel); dir != "." {
								ui.Text(dir).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
							} else {
								ui.Box().Style(s.Grow(1))
							}
							return
						}
						if it.Loc != nil {
							// Location/symbol rows in the files
							// mode's two-tone shape (T-0032①):
							// the basename:line[:col] title in
							// the main ink, the directory (Sub)
							// muted behind it. The title never
							// shrinks; the directory truncates.
							ui.Text(it.Title).Style(s.FontSize(13), s.SingleLine(true), s.NoShrink(true))
							if it.Sub != "" {
								ui.Text(it.Sub).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
							} else {
								ui.Box().Style(s.Grow(1))
							}
							return
						}
						ui.Text(it.Title).Style(s.FontSize(13), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
						if it.Keybinding != "" {
							ui.Text(it.Keybinding).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true))
						} else if it.Sub != "" {
							ui.Text(it.Sub).Style(mutedText, s.SingleLine(true))
						}
					})
				})
			// Select+KeepFocus: the field keeps keyboard focus and
			// moves the choice with its own keys (above); the list
			// only paints the chosen row (SelectionColor) and takes
			// mouse clicks. This is the framework's palette shape.
			list.Style(s.Grow(1), s.Width(s.Fill), s.Cursor(s.CursorPointer)).
				Select(a.pickerSel).
				SelectionColor(colSelection).
				RowHeight(24).
				RowLabel(func(it pickItem) string { return it.Title }).
				// ^ Double-click pins (T-0071 rule 2 via the
				// framework's OnActivate); the field's Enter
				// above floats.
				OnActivate(func(it pickItem) { a.choosePickMode(it, true) })
			list.KeepFocus()
			ui.Show(func() bool { return len(a.pickerItems.Get()) == 0 }, func() {
				ui.Text(func() string {
					if a.pickerShowLoading() {
						if a.pickerEffectiveMode() == "symbols" {
							return "Loading symbols…"
						}
						return "Loading…"
					}
					switch a.pickerEffectiveMode() {
					case "commands":
						return "No matching commands"
					case "recent":
						return "No recent projects"
					case "addproject":
						return "No matching choices"
					case "locations":
						return "No matching results"
					case "symbols":
						return "No symbols in the active file"
					case "line":
						return "Type a line number"
					default:
						return "No matching files"
					}
				}).Style(mutedText, s.Padding(0, 10, 0, 4))
			})
		})
	})
}

// openLinePicker opens the picker in ":" line mode (the same mode a
// leading ":" in the files picker switches to): typing a number and
// Enter on the row lands the caret there via choosePick. No active
// document, no picker.
func (a *App) openLinePicker() {
	if a.activeDoc() == nil {
		return
	}
	a.pickerMode.Set("line")
	a.pickerQuery.Set("")
	a.pickerOpen.Set(true)
	a.resetPickerSelection()
	a.focusPickerInput()
}

// openFilesPickerAt opens the files picker prefilled with a directory
// prefix (a breadcrumb segment click, T-0022). A prefix starting with
// a picker mode sigil (>, @, :) cannot be prefilled — the picker's own
// query watch would switch modes — so it opens unprefilled instead.
func (a *App) openFilesPickerAt(prefix string) {
	a.openFilesPicker()
	if prefix == "" || strings.ContainsRune(">@:", rune(prefix[0])) {
		return
	}
	a.pickerQuery.Set(prefix)
	a.resetPickerSelection()
}

// openSymbolsPicker opens the picker's "@" symbols mode for the active
// document (a breadcrumb file-segment click, T-0022), reusing the
// batch-2 mode entry: mode + loadSymbols, same as typing "@".
func (a *App) openSymbolsPicker() {
	d := a.activeDoc()
	if d == nil {
		return
	}
	if d.IsImage {
		a.toastMsg("binary file, read-only preview")
		return
	}
	a.pickerMode.Set("symbols")
	a.pickerQuery.Set("")
	a.pickerOpen.Set(true)
	a.loadSymbols()
	a.resetPickerSelection()
	a.focusPickerInput()
}
