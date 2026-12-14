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
	"vsgo/internal/locales"
	"vsgo/internal/lsp"
)

// pickItem is one picker row: a file, an LSP location, a symbol, a
// line, a command (commands mode), or a recent project (recent
type pickItem struct {
	ID          string
	Title       string
	Sub         string
	Rel         string // files/symbols/line modes
	File        bool   // files mode: draw the type icon and a two-tone path
	Line        int    // line mode: 1-based target line
	Col         int    // line mode: optional 1-based target column
	Loc         *lsp.Location
	Recent      *RecentProject // recent mode: entry to open on Enter
	CmdID       string         // commands mode: registry ID to run
	Keybinding  string         // commands mode: right-aligned hint, e.g. "Ctrl+Shift+F"
	Search      string         // extra fuzzy text (category, ID)
	RecentGroup bool           // empty-query recents section: row carries the Recent label
	LangID      string         // language mode: languageID to apply ("" = auto)
	LangRel     string         // language mode: file the override targets
	WinSlot     string         // moveTab mode: target window slot
	ActionIdx   int            // codeactions mode: 1-based index into a.codeActions
}

// mruLimit caps the session's most-recently-opened file list.
const mruLimit = 20

// noteRecentFile moves rel to the front of the session MRU.
func (a *App) noteRecentFile(rel string) {
	if rel == "" || buffers.IsExternalKey(rel) || buffers.IsUntitledKey(rel) || (len(a.mru) > 0 && a.mru[0] == rel) {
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

// linePickItems is the ":" mode row: the typed line (and optional :col)
// clamped to the active document. Empty/invalid input shows no row.
func (a *App) linePickItems(query string) []pickItem {
	d := a.activeDoc()
	if d == nil {
		return nil
	}
	raw := strings.TrimSpace(query)
	if raw == "" {
		return nil
	}
	lineStr, colStr, hasCol := strings.Cut(raw, ":")
	n, err := strconv.Atoi(strings.TrimSpace(lineStr))
	if err != nil {
		return nil
	}
	col := 0
	if hasCol {
		colStr = strings.TrimSpace(colStr)
		if colStr != "" {
			c, err := strconv.Atoi(colStr)
			if err != nil {
				return nil
			}
			col = max(1, c)
		}
	}
	total := d.Snapshot().LineCount()
	if total < 1 {
		total = 1
	}
	n = max(1, min(n, total))
	title := locales.PickerGoToLine(strconv.Itoa(n))
	id := fmt.Sprintf("line:%d", n)
	if col > 0 {
		title += fmt.Sprintf(":%d", col)
		id = fmt.Sprintf("line:%d:%d", n, col)
	}
	return []pickItem{{
		ID:    id,
		Title: title,
		Sub:   d.Rel,
		Rel:   d.Rel,
		Line:  n,
		Col:   col,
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
						Sub:   locales.PickerLn(strconv.Itoa(sy.Line + 1)),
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
	if a.pickerShowsMode("files") {
		a.closePicker()
		return
	}
	a.pickerFromFiles = false
	a.pickerMode.Set("files")
	a.pickerQuery.Set("")
	gen := a.beginPickerLoad()
	a.showPicker()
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
	a.showPicker()
	a.resetPickerSelection()
	a.focusPickerInput()
}

// openStashPicker shows the stash entries ("stash" mode): one row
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
	a.showPicker()
	a.resetPickerSelection()
	a.focusPickerInput()
}

// stashPickItems adapts stash entries to picker rows: the ref is
// the row ID (choosePick matches it back), the title carries ref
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
	if a.pickerShowsMode("commands") {
		a.closePicker()
		return
	}
	a.pickerFromFiles = false
	a.pickerMode.Set("commands")
	a.pickerQuery.Set("")
	a.showPicker()
	a.resetPickerSelection()
	a.focusPickerInput()
}

// persisted recents as pickable rows, most recent first. The
func (a *App) openRecentPicker() {
	if a.pickerShowsMode("recent") {
		a.closePicker()
		return
	}
	a.pickerMode.Set("recent")
	a.pickerQuery.Set("")
	a.showPicker()
	a.resetPickerSelection()
	a.focusPickerInput()
}

// addProjectPickItems is the title-bar [+] picker's fixed two rows
func addProjectPickItems() []pickItem {
	return []pickItem{
		{ID: "addproject-local", Title: locales.PickerAddprojectLocal()},
		{ID: "addproject-ssh", Title: locales.PickerAddprojectSsh()},
	}
}

// openAddProjectPicker shows the [+] two-choice picker.
func (a *App) openAddProjectPicker() {
	if a.pickerShowsMode("addproject") {
		a.closePicker()
		return
	}
	a.pickerMode.Set("addproject")
	a.pickerQuery.Set("")
	a.showPicker()
	a.resetPickerSelection()
	a.focusPickerInput()
}

// pickItemsFromRecents adapts settings.Recent to picker rows in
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
func (a *App) pickerEffectiveMode() string {
	mode, _ := pickerModeAndQuery(a.pickerMode.Get(), a.pickerQuery.Get())
	return mode
}

// resetPickerSelection chooses the first current item (or none). A closed
// picker keeps its last choice: candidate watches firing after a click-open
// (candidates already cleared) must not clear it; reopening resets anyway.
func (a *App) resetPickerSelection() {
	if a.pickerOpen != nil && !a.pickerOpen.Peek() {
		return
	}
	items := a.pickerItems.Peek()
	if len(items) == 0 {
		a.pickerSel.Set("")
		return
	}
	a.pickerSel.Set(items[0].ID)
}

// pickerSelectedIndex is the index of the chosen row: the matching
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

// pickerFocusRingAttr is the chosen row's ring: a 1px Accent border
// that follows pickerSel only, so hover (which never chooses a row)
// can never show or move it.
func pickerFocusRingAttr(selected bool) s.Attr {
	if !selected {
		return s.Of(s.BorderWidth(0), s.BorderColor(s.Transparent))
	}
	return s.Of(s.BorderWidth(1), s.BorderColor(s.Palette.Accent), s.Radius(radiusControl))
}

func (a *App) focusPickerInput() {
	if a.pickerInputEl.Valid() && !a.pickerInputEl.Focused() {
		a.pickerInputEl.Focus()
	}
}

// pickerShowsMode reports whether the picker is open on mode, so a
// command pressed twice opens it and closes it again.
func (a *App) pickerShowsMode(mode string) bool {
	return a.pickerOpen.Peek() && a.pickerMode.Peek() == mode
}

// showPicker claims the picker for the window that currently holds
// native focus (nil owner = host window) and opens it.
func (a *App) showPicker() {
	a.pickerOwner = a.activeEditorWindow
	a.pickerOpen.Set(true)
	a.focusPickerInput()
}

func (a *App) closePicker() {
	a.cancelPickerFilesLoad()
	if a.wsSymTimer != nil {
		a.wsSymTimer.Stop()
	}
	a.wsSymGen++
	a.pickerFromFiles = false
	owner := a.pickerOwner
	a.pickerOwner = nil
	a.pickerOpen.Set(false)
	if owner != nil {
		owner.focusEditor()
	} else {
		a.focusActiveEditor()
	}
}

// choosePick is the keyboard path (Enter in the picker field):
// file/line/location choices land in the floating preview
func (a *App) choosePick(it pickItem) { a.choosePickMode(it, false) }

func (a *App) choosePickMode(it pickItem, pin bool) {
	owner := a.pickerOwner
	if it.Line > 0 && it.Rel != "" {
		a.closePicker()
		line := it.Line
		col := 0
		if it.Col > 0 {
			col = it.Col - 1
		}
		if d, ok := a.bufs.Get(it.Rel); ok {
			snap := d.Snapshot()
			total := snap.LineCount()
			if total < 1 {
				total = 1
			}
			line = max(1, min(line, total))
			if col > 0 {
				lineLen := len(snap.Line(line - 1))
				if col > lineLen {
					col = lineLen
				}
			}
		}
		pos := editor.Pos{Line: line - 1, Col: col}
		if owner != nil {
			if t := a.openInEditorWindow(it.Rel, &pos); t != nil && t.state != nil {
				t.state.GoTo(pos)
			}
			return
		}
		var d *buffers.Doc
		if pin {
			d = a.openRel(it.Rel, &pos, true)
		} else {
			a.pushCurrent()
			d = a.openPreviewRel(it.Rel, &pos)
		}
		if d != nil {
			if st := a.focusedEditorStateFor(d); st != nil {
				st.GoTo(pos)
			}
		}
		return
	}
	if it.ActionIdx > 0 {
		a.closePicker()
		a.applyQuickFixChoice(it.ActionIdx - 1)
		return
	}
	if it.LangRel != "" {
		a.closePicker()
		a.setLanguageOverride(it.LangRel, it.LangID)
		return
	}
	if it.CmdID != "" {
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
		a.closePicker()
		if it.Recent.Kind == "ssh" {
			a.openRecentSSH(*it.Recent)
		} else {
			a.openProjectLocal(it.Recent.Path)
		}
		return
	}
	if it.WinSlot != "" {
		a.closePicker()
		a.chooseMoveTabWindow(it.WinSlot)
		return
	}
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
		if owner != nil && a.jumpToLocationInEditorWindow(owner, *it.Loc) {
			a.closePicker()
			return
		}
		a.closePicker()
		if pin {
			a.jumpToLocationPinned(*it.Loc)
		} else {
			a.jumpToLocation(*it.Loc)
		}
		return
	}
	if it.Rel != "" {
		if owner != nil {
			a.openInEditorWindow(it.Rel, nil)
			a.closePicker()
			return
		}
		a.closePicker()
		if pin {
			a.openRel(it.Rel, nil, false)
		} else {
			a.openPreviewRel(it.Rel, nil)
		}
	}
	a.closePicker()
}

// splitFileQueryLocation extracts an optional trailing :line or :line:col
// suffix from a files-mode query (e.g. "main.go:42:5").
func splitFileQueryLocation(query string) (fileQuery string, line, col int) {
	q := strings.TrimSpace(query)
	idx := strings.IndexByte(q, ':')
	if idx <= 0 {
		return query, 0, 0
	}
	head := strings.TrimSpace(q[:idx])
	tail := strings.TrimSpace(q[idx+1:])
	if head == "" || tail == "" {
		return query, 0, 0
	}
	lineStr, colStr, hasCol := strings.Cut(tail, ":")
	n, err := strconv.Atoi(strings.TrimSpace(lineStr))
	if err != nil || n < 1 {
		return query, 0, 0
	}
	c := 0
	if hasCol && strings.TrimSpace(colStr) != "" {
		cv, err := strconv.Atoi(strings.TrimSpace(colStr))
		if err != nil || cv < 1 {
			return query, 0, 0
		}
		c = cv
	}
	return head, n, c
}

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
func (a *App) pickerPanel() {
	ui.Row().Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Right(0), s.ZIndex(50),
		ui.Animate(motionSlide),
		s.Enter(s.Opacity(0), s.Y(6)),
		s.Exit(s.Opacity(0), s.Y(6)),
		s.Padding(72, 24, 0), s.Justify(s.Center)).Children(func() {
		// pattern): a transparent full-area layer under the
		ui.Column().Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Right(0),
			s.Background(s.Transparent)).OnClick(func() { a.closePicker() })
		ui.Column().Style(
			s.Dynamic(func() s.Attr {
				sz := ui.Current().Size().Get()
				return s.Of(s.Width(cardWidthFor(sz.Width, 620, 32, 300)), s.Height(cardHeightFor(sz.Height, 340, 96, 200)))
			}), s.Padding(10), s.Gap(6), s.Background(colOverlayBG), s.Radius(radiusCard), s.Cursor(s.CursorDefault), s.Shadow(s.BoxShadow{Y: 12, Blur: 32, Color: s.RGBA(0, 0, 0, 0.35)})).
			OverlayShortcut(0, ui.KeyEscape, func() { a.closePicker() }).Children(func() {
			searchField := ui.SearchField(a.pickerQuery)
			searchField.Placeholder(func() string {
				switch a.pickerEffectiveMode() {
				case "commands":
					return locales.PickerPlaceholderCommands()
				case "recent":
					return locales.PickerPlaceholderRecent()
				case "addproject":
					return locales.PickerPlaceholderAddproject()
				case "moveTab":
					return locales.PickerPlaceholderMoveTab()
				case "locations":
					return locales.PickerPlaceholderLocations()
				case "symbols":
					return locales.PickerPlaceholderSymbols()
				case "wsSymbols":
					return locales.PickerPlaceholderWsSymbols()
				case "codeactions":
					return locales.PickerPlaceholderCodeactions()
				case "line":
					return locales.PickerPlaceholderLine()
				default:
					return locales.PickerPlaceholderFiles()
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
				case ui.KeyBackspace:
					if k.Mods == 0 && a.pickerQuery.Peek() == "" && a.pickerFromFiles && a.proj != nil {
						switch a.pickerMode.Peek() {
						case "commands", "symbols", "line":
							a.pickerFromFiles = false
							a.pickerMode.Set("files")
							a.resetPickerSelection()
							return true
						}
					}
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
				return locales.PickerResults(strconv.Itoa(len(a.pickerItems.Get())))
			}).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.Padding(0, 4))
			list := ui.List(a.pickerItems,
				func(it pickItem) string { return it.ID },
				func(it pickItem, r ui.ListRow) {
					r.Element().OnClick(func() { a.choosePick(it) })
					ui.Row().Style(s.Gap(8), s.Padding(0, 8), s.Align(s.Center), s.Height(a.listRowHeight(24)),
						s.Dynamic(func() s.Attr { return pickerFocusRingAttr(r.Selected()) })).Children(func() {
						if it.File {
							a.fileIcon(path.Base(it.Rel))
							base := path.Base(it.Rel)
							if it.Line > 0 {
								if it.Col > 0 {
									base += fmt.Sprintf(":%d:%d", it.Line, it.Col)
								} else {
									base += fmt.Sprintf(":%d", it.Line)
								}
							}
							ui.Text(base).Style(s.FontSize(13), s.SingleLine(true), s.MinWidth(0))
							if dir := path.Dir(it.Rel); dir != "." {
								ui.Text(dir).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
							} else {
								ui.Box().Style(s.Grow(1))
							}
							if it.RecentGroup {
								ui.Text(locales.PickerRecent()).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true))
							}
							return
						}
						if it.Loc != nil {
							// Location/symbol rows in the files
							ui.Text(it.Title).Style(s.FontSize(13), s.SingleLine(true), s.MinWidth(0))
							if it.Sub != "" {
								ui.Text(it.Sub).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
							} else {
								ui.Box().Style(s.Grow(1))
							}
							return
						}
						ui.Text(it.Title).Style(s.FontSize(13), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
						switch {
						case it.Sub != "" && it.Keybinding != "":
							ui.Text(it.Sub+" · "+it.Keybinding).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true))
						case it.Keybinding != "":
							ui.Text(it.Keybinding).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true))
						case it.Sub != "":
							ui.Text(it.Sub).Style(mutedText, s.SingleLine(true))
						}
					})
				})
			list.Style(s.Grow(1), s.Width(s.Fill), s.Cursor(s.CursorPointer)).
				Select(a.pickerSel).
				SelectionColor(colSelection).
				RowHeight(a.listRowHeight(24)).
				RowLabel(func(it pickItem) string { return it.Title }).
				OnActivate(func(it pickItem) { a.choosePickMode(it, true) })
			list.KeepFocus()
			ui.Show(func() bool { return len(a.pickerItems.Get()) == 0 }, func() {
				ui.Text(func() string {
					if a.pickerShowLoading() {
						if a.pickerEffectiveMode() == "symbols" {
							return locales.PickerLoadingSymbols()
						}
						return locales.PickerLoading()
					}
					switch a.pickerEffectiveMode() {
					case "commands":
						return locales.PickerEmptyCommands()
					case "recent":
						return locales.PickerEmptyRecent()
					case "addproject":
						return locales.PickerEmptyAddproject()
					case "moveTab":
						return locales.PickerEmptyMoveTab()
					case "locations":
						return locales.PickerEmptyLocations()
					case "symbols":
						return locales.PickerEmptySymbols()
					case "line":
						return locales.PickerEmptyLine()
					default:
						return locales.PickerEmptyFiles()
					}
				}).Style(mutedText, s.Padding(0, 10, 0, 4))
			})
		})
	})
}

// openLinePicker opens the picker in ":" line mode (the same mode a
// leading ":" in the files picker switches to): typing a number and
func (a *App) openLinePicker() {
	if a.activeDoc() == nil {
		return
	}
	if a.pickerShowsMode("line") {
		a.closePicker()
		return
	}
	a.pickerFromFiles = false
	a.pickerMode.Set("line")
	a.pickerQuery.Set("")
	a.showPicker()
	a.resetPickerSelection()
	a.focusPickerInput()
}

// openFilesPickerAt opens the files picker prefilled with a directory
func (a *App) openFilesPickerAt(prefix string) {
	a.openFilesPicker()
	if prefix == "" || strings.ContainsRune(">@:", rune(prefix[0])) {
		return
	}
	a.pickerQuery.Set(prefix)
	a.resetPickerSelection()
}

// openSymbolsPicker opens the picker's "@" symbols mode for the active
func (a *App) openSymbolsPicker() {
	d := a.activeDoc()
	if d == nil {
		return
	}
	if d.IsImage {
		a.toastMsg("binary file, read-only preview")
		return
	}
	if a.pickerShowsMode("symbols") {
		a.closePicker()
		return
	}
	a.pickerFromFiles = false
	a.pickerMode.Set("symbols")
	a.pickerQuery.Set("")
	a.showPicker()
	a.loadSymbols()
	a.resetPickerSelection()
	a.focusPickerInput()
}
