package app

import (
	"context"
	"errors"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/bg"
	"vsgo/internal/buffers"
	"vsgo/internal/lsp"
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

// searchHit is one rg result row.
type searchHit struct {
	ID   string
	Rel  string
	Line int // 1-based
	Text string
	// Col/Len locate the first match in Text (byte offsets), for the
	// row's highlight. Zero Len means no highlight.
	Col, Len int
	// Dirty marks a hit from an open, modified buffer (in-memory text,
	// not what rg read from disk).
	Dirty bool
}

// searchRow is one row of the grouped results: a file header
// (Header, Count matches) or one match line.
type searchRow struct {
	ID     string
	Rel    string
	Line   int // 1-based, matches only
	Text   string
	Col    int // match offset in Text (bytes)
	Len    int // match length in Text (bytes); 0 = no highlight
	Dirty  bool
	Header bool
	Count  int
}

// buildSearchRows groups hits by file, in result order, with a
// collapsible header row per file. A dirty (unsaved buffer) file's
// group carries the Dirty marker through to its header.
func buildSearchRows(hits []searchHit, collapsed map[string]bool) []searchRow {
	var rows []searchRow
	for i := 0; i < len(hits); {
		j := i + 1
		for j < len(hits) && hits[j].Rel == hits[i].Rel {
			j++
		}
		rel := hits[i].Rel
		rows = append(rows, searchRow{ID: "h:" + rel, Rel: rel, Header: true, Count: j - i, Dirty: hits[i].Dirty})
		if !collapsed[rel] {
			for _, h := range hits[i:j] {
				rows = append(rows, searchRow{ID: h.ID, Rel: h.Rel, Line: h.Line, Text: h.Text, Col: h.Col, Len: h.Len, Dirty: h.Dirty})
			}
		}
		i = j
	}
	return rows
}

// showSearch pops the search view up with the keyboard in its query,
// seeded from the editor selection when it is one line (Mayoi/VS Code
// behavior: Ctrl+Shift+F searches what you selected).
func (a *App) showSearch() {
	if d := a.activeDoc(); d != nil {
		if txt := d.State.SelectedText(); txt != "" && !strings.Contains(txt, "\n") && len(txt) < 200 {
			a.search.query.Set(txt)
		}
	}
	a.search.focus = true
}

// openSearchInFolder opens the Search view scoped to dirRel via the
// include glob (Explorer "Find in Folder…"), focuses the query, and
// re-runs when a query is already present.
func (a *App) openSearchInFolder(dirRel string) {
	if a.search == nil {
		return
	}
	dirRel = strings.TrimSuffix(strings.TrimSpace(dirRel), "/")
	if dirRel == "." || dirRel == "" {
		a.search.include.Set("")
	} else {
		a.search.include.Set(dirRel + "/**")
	}
	a.setActivity("search")
	a.search.focus = true
	if strings.TrimSpace(a.search.query.Peek()) != "" {
		a.RunSearch()
	}
}

// searchFileReplaceButton is the per-file Replace affordance on a
// Search results group header (visible once the Replace box has
// text): replaces only that file's matches.
func (a *App) searchFileReplaceButton(rel string) {
	ui.Show(func() bool { return a.search.replace.Get() != "" }, func() {
		ui.Button("Replace").Style(s.Height(18), s.Padding(0, 6), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
			s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
			s.FontSize(11), s.TextColor(colChromeMuted)).
			Tooltip("Replace all matches in this file").
			OnClick(func() { a.ReplaceInFile(rel) })
	})
}

// searchMaxHits is the collection-layer cap: rg still limits each
// file (--max-count 50), but the whole result set is cut here.
const searchMaxHits = 2000

// searchContextRunes is how much of the text before a match a long
// result line keeps, so the highlighted word is visible instead of
// being pushed past the right edge.
const searchContextRunes = 16

// searchOptions is one search request, independent of the UI signals
// (so argument building and matching stay unit-testable).
type searchOptions struct {
	Query     string
	MatchCase bool
	Word      bool
	Regex     bool
	Includes  []string
	Excludes  []string
}

// splitSearchPatterns splits a comma-separated glob list.
func splitSearchPatterns(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// buildSearchArgs assembles the rg command line. excludeFiles are
// open dirty buffers (their in-memory text is searched instead) and
// are negated globs; include/exclude patterns are also globs, with a
// user-typed leading "!" kept as-is for excludes.
func buildSearchArgs(o searchOptions, excludeFiles []string) []string {
	args := []string{"-n", "--no-heading", "--max-count", "50"}
	if !o.Regex {
		args = append(args, "-F")
	}
	if !o.MatchCase {
		args = append(args, "-i")
	}
	if o.Word {
		args = append(args, "-w")
	}
	for _, p := range o.Includes {
		if p != "" {
			args = append(args, "-g", p)
		}
	}
	for _, p := range o.Excludes {
		if p == "" {
			continue
		}
		if !strings.HasPrefix(p, "!") {
			p = "!" + p
		}
		args = append(args, "-g", p)
	}
	for _, rel := range excludeFiles {
		if rel != "" {
			args = append(args, "-g", "!"+globEscape(rel))
		}
	}
	args = append(args, "-e", o.Query, ".")
	return args
}

// globEscape escapes the metacharacters of a literal path used as an
// rg glob.
func globEscape(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '*', '?', '[', ']', '{', '}', '!', '\\':
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// searchOptionsFromUI snapshots the search signals.
func (a *App) searchOptions() searchOptions {
	return searchOptions{
		Query:     strings.TrimSpace(a.search.query.Peek()),
		MatchCase: a.search.matchCase.Peek(),
		Word:      a.search.word.Peek(),
		Regex:     a.search.regex.Peek(),
		Includes:  splitSearchPatterns(a.search.include.Peek()),
		Excludes:  splitSearchPatterns(a.search.exclude.Peek()),
	}
}

// beginSearch starts a new request generation, invalidating results
// still in flight. Returns the new generation.
func (a *App) beginSearch() int {
	a.search.gen++
	return a.search.gen
}

// searchCurrent reports whether gen is still the newest request.
func (a *App) searchCurrent(gen int) bool { return gen == a.search.gen }

// scheduleSearch (re)arms the debounced auto-search: it runs a pause
// after the last query/filter change, like VS Code's live search. It
// bumps the request generation at once, so a slow in-flight result
// cannot win against the query the user is typing.
func (a *App) scheduleSearch() {
	if a.search.timer != nil {
		a.search.timer.Stop()
	}
	gen := a.beginSearch()
	if strings.TrimSpace(a.search.query.Peek()) == "" {
		a.search.results.Set(nil)
		a.search.capped.Set(false)
		a.search.ran.Set(false)
		a.search.running.Set(false)
		return
	}
	a.search.timer = bg.AfterFunc(250*time.Millisecond, func() {
		a.postRun(func() { a.runSearch(gen) })
	})
}

// RunSearch runs the current search now (Enter in the query), also
// invalidating whatever was in flight.
func (a *App) RunSearch() {
	if a.search.timer != nil {
		a.search.timer.Stop()
		a.search.timer = nil
	}
	a.runSearch(a.beginSearch())
}

// runSearch starts rg on the hosting machine and, separately, matches
// the in-memory text of open dirty buffers (they are excluded from rg
// with -g '!rel'). Results are published only if gen is still current.
func (a *App) runSearch(gen int) {
	if !a.searchCurrent(gen) {
		return
	}
	q := strings.TrimSpace(a.search.query.Peek())
	if q == "" || a.proj == nil {
		if q == "" {
			a.search.results.Set(nil)
			a.search.capped.Set(false)
			a.search.ran.Set(false)
			a.search.running.Set(false)
		}
		return
	}
	o := a.searchOptions()
	o.Query = q
	m, _ := newSearchMatcher(o) // a bad regex is reported by rg itself
	dirtyRels, dirtyHits := a.dirtySearchData(o, m)
	args := buildSearchArgs(o, dirtyRels)
	a.search.running.Set(true)
	t := a.proj.T
	bundle := a.activeBundle
	// Cancel any previous in-flight rg so typing never stacks
	// uncancellable subprocesses; the new search runs on a child of
	// the project ctx (also killed at teardown).
	if a.search.cancel != nil {
		a.search.cancel()
	}
	ctx, cancel := context.WithCancel(a.gitCtx())
	a.search.cancel = cancel
	bg.Go(func() {
		defer cancel()
		out, err := t.Run(ctx, ".", "rg", args...)
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			a.deliverSearch(gen, out, err, dirtyHits, dirtyRels, m)
		})
	})
}

// deliverSearch publishes one search result if gen is still the newest
// request; a stale (late) result is dropped without touching the UI.
func (a *App) deliverSearch(gen int, out []byte, err error, dirty []searchHit, dirtyRels []string, m *searchMatcher) bool {
	if !a.searchCurrent(gen) {
		return false
	}
	if errors.Is(err, context.Canceled) {
		a.search.running.Set(false)
		return false // superseded/teardown cancel: never toast it
	}
	a.search.running.Set(false)
	a.search.ran.Set(true)
	detail := searchErrorDetail(err)
	if detail != "" && len(out) == 0 {
		a.toastRateLimited("search: " + detail)
		if len(dirty) == 0 {
			a.search.results.Set(nil)
			a.search.capped.Set(false)
			return true
		}
	}
	// rg exits 1 with no stderr detail when nothing matched: that is an
	// empty result, not a failure (and dirty-only matches still count).
	var hits []searchHit
	if len(out) > 0 {
		hits = parseRgOutput(string(out), searchMaxHits+1)
		annotateHits(hits, m)
	}
	if len(dirtyRels) > 0 {
		// Defense in depth: the -g '!rel' globs already keep dirty
		// buffers out of rg's walk, but drop any on-disk hit for them
		// that still slips through (their in-memory hits replace them).
		skip := make(map[string]bool, len(dirtyRels))
		for _, rel := range dirtyRels {
			skip[rel] = true
		}
		kept := hits[:0]
		for _, h := range hits {
			if !skip[h.Rel] {
				kept = append(kept, h)
			}
		}
		hits = kept
	}
	hits = append(hits, dirty...)
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].Rel != hits[j].Rel {
			return hits[i].Rel < hits[j].Rel
		}
		return hits[i].Line < hits[j].Line
	})
	capped := len(hits) > searchMaxHits
	if capped {
		hits = hits[:searchMaxHits]
	}
	a.search.results.Set(hits)
	a.search.capped.Set(capped)
	return true
}

// annotateHits fills the highlight range of rg rows (dirty rows already
// carry one). A line whose match the local matcher cannot reproduce is
// left unhighlighted.
func annotateHits(hits []searchHit, m *searchMatcher) {
	if m == nil {
		return
	}
	for i := range hits {
		if hits[i].Len > 0 {
			continue
		}
		if s, e, ok := m.find(hits[i].Text); ok {
			hits[i].Col, hits[i].Len = s, e-s
		}
	}
}

// searchErrorDetail returns the useful tail of an rg failure, or ""
// when it is just rg's "no matches" exit status (empty stderr).
func searchErrorDetail(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	if strings.Contains(msg, "executable file not found") || strings.Contains(msg, "command not found") {
		return "ripgrep (rg) not found on this machine; install rg to use Search"
	}
	if i := strings.LastIndex(msg, ":"); i >= 0 {
		if d := strings.TrimSpace(msg[i+1:]); d != "" {
			return msg
		}
		return ""
	}
	return msg
}

// dirtySearchData returns the dirty buffers' rels (excluded from rg)
// and their in-memory hits, honoring include/exclude globs the same
// way rg would for files.
func (a *App) dirtySearchData(o searchOptions, m *searchMatcher) ([]string, []searchHit) {
	if a.bufs == nil {
		return nil, nil
	}
	var rels []string
	var hits []searchHit
	for _, d := range a.bufs.Docs() {
		if d.External() {
			continue // external docs stay out of the in-memory search scan (T-0032③)
		}
		if !d.Buffer.Modified() {
			continue
		}
		rels = append(rels, d.Rel)
		if m == nil || !matchFileFilters(d.Rel, o.Includes, o.Excludes) {
			continue
		}
		hits = append(hits, matchBufferContent(d.Rel, d.Buffer.String(), m, searchMaxHits+1)...)
	}
	sort.Strings(rels)
	return rels, hits
}

// searchMatcher applies one search's literal/case/word/regex semantics
// to a line, returning the first match's byte range.
type searchMatcher struct {
	query   string
	ci      bool
	word    bool
	literal bool
	re      *regexp.Regexp
}

// newSearchMatcher compiles the line matcher. A bad regex returns the
// error; callers let rg report it.
func newSearchMatcher(o searchOptions) (*searchMatcher, error) {
	m := &searchMatcher{query: o.Query, ci: !o.MatchCase, word: o.Word, literal: !o.Regex}
	if o.Regex {
		pat := o.Query
		if m.ci {
			pat = "(?i)" + pat
		}
		re, err := regexp.Compile(pat)
		if err != nil {
			return nil, err
		}
		m.re = re
	}
	return m, nil
}

// find returns the first match in line as [start, end) bytes.
func (m *searchMatcher) find(line string) (int, int, bool) {
	if m.query == "" {
		return 0, 0, false
	}
	if m.literal {
		return m.findLiteral(line)
	}
	if m.re == nil {
		return 0, 0, false
	}
	for at := 0; at <= len(line); {
		loc := m.re.FindStringIndex(line[at:])
		if loc == nil {
			return 0, 0, false
		}
		s, e := at+loc[0], at+loc[1]
		if !m.word || byteWordBounds(line, s, e) {
			return s, e, true
		}
		next := e
		if next <= s {
			next = s + 1
		}
		if next > len(line) {
			return 0, 0, false
		}
		at = next
	}
	return 0, 0, false
}

// findLiteral locates the query as a plain string, optionally folding
// case and requiring whole-word bounds.
func (m *searchMatcher) findLiteral(line string) (int, int, bool) {
	if !m.ci {
		for at := 0; at <= len(line); {
			i := strings.Index(line[at:], m.query)
			if i < 0 {
				return 0, 0, false
			}
			s, e := at+i, at+i+len(m.query)
			if !m.word || byteWordBounds(line, s, e) {
				return s, e, true
			}
			next := s + 1
			if next > len(line) {
				return 0, 0, false
			}
			at = next
		}
		return 0, 0, false
	}
	// Case-insensitive: compare rune by rune, but report byte offsets.
	lr, qr := []rune(line), []rune(m.query)
	offsets := make([]int, len(lr)+1)
	at := 0
	for i, r := range lr {
		offsets[i] = at
		at += len(string(r))
	}
	offsets[len(lr)] = at
	for i := 0; i+len(qr) <= len(lr); i++ {
		match := true
		for k := range qr {
			if unicode.ToLower(lr[i+k]) != unicode.ToLower(qr[k]) {
				match = false
				break
			}
		}
		if !match {
			continue
		}
		if m.word && !runeWordBounds(lr, i, i+len(qr)) {
			continue
		}
		return offsets[i], offsets[i+len(qr)], true
	}
	return 0, 0, false
}

func isSearchWordRune(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

// byteWordBounds reports whether [start, end) sits on word boundaries.
func byteWordBounds(s string, start, end int) bool {
	if start > 0 {
		if r, _ := lastRuneOf(s[:start]); isSearchWordRune(r) {
			return false
		}
	}
	if end < len(s) {
		if r, _ := firstRuneOf(s[end:]); isSearchWordRune(r) {
			return false
		}
	}
	return true
}

// runeWordBounds is byteWordBounds over runes.
func runeWordBounds(rs []rune, start, end int) bool {
	if start > 0 && isSearchWordRune(rs[start-1]) {
		return false
	}
	if end < len(rs) && isSearchWordRune(rs[end]) {
		return false
	}
	return true
}

// matchBufferContent finds the query in an in-memory buffer text,
// returning one hit per matching line with 1-based line numbers and
// the match's byte offset in the (space-trimmed) row text.
func matchBufferContent(rel, text string, m *searchMatcher, limit int) []searchHit {
	if m == nil || m.query == "" || limit <= 0 {
		return nil
	}
	var hits []searchHit
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimSuffix(line, "\r")
		s, e, ok := m.find(line)
		if !ok {
			continue
		}
		row, col, n := trimSearchLine(line, s, e)
		hits = append(hits, searchHit{
			ID:    fmt.Sprintf("%s:%d:%s", rel, i+1, row),
			Rel:   rel,
			Line:  i + 1,
			Text:  row,
			Col:   col,
			Len:   n,
			Dirty: true,
		})
		if len(hits) >= limit {
			break
		}
	}
	return hits
}

// trimSearchLine trims a result line like the rg rows do, moving the
// match range along with the kept text. A match wholly in the trimmed
// space is dropped (Len 0).
func trimSearchLine(line string, start, end int) (text string, col, n int) {
	lead := 0
	for lead < len(line) && (line[lead] == ' ' || line[lead] == '\t') {
		lead++
	}
	text = strings.TrimSpace(line)
	col, n = start-lead, end-start
	if col < 0 || col >= len(text) || col+n > len(text) {
		return text, 0, 0
	}
	return text, col, n
}

// splitHighlight splits a result line for rendering into the text
// before the match (context-cropped so the hit stays visible), the
// match itself, and the rest.
func splitHighlight(text string, col, n int) (pre, hit, post string) {
	if col < 0 || n <= 0 || col >= len(text) || col+n > len(text) {
		return text, "", ""
	}
	pre, hit, post = text[:col], text[col:col+n], text[col+n:]
	if rs := []rune(pre); len(rs) > searchContextRunes {
		pre = "…" + string(rs[len(rs)-searchContextRunes:])
	}
	return pre, hit, post
}

// matchFileFilters applies include/exclude globs to a project-relative
// path, mirroring rg -g's basename rule for slashless patterns.
func matchFileFilters(rel string, includes, excludes []string) bool {
	if len(includes) > 0 {
		ok := false
		for _, p := range includes {
			if globMatchPath(p, rel) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	for _, p := range excludes {
		if globMatchPath(strings.TrimPrefix(p, "!"), rel) {
			return false
		}
	}
	return true
}

func globMatchPath(pattern, rel string) bool {
	pattern = strings.TrimPrefix(strings.TrimSpace(pattern), "./")
	if pattern == "" {
		return false
	}
	target := rel
	if !strings.Contains(pattern, "/") {
		target = path.Base(rel)
	}
	re, err := globRegexp(pattern)
	if err != nil {
		return false
	}
	return re.MatchString(target)
}

// globRegexp translates an rg-style glob (** crossing directories,
// * and ? within one) into a regexp.
func globRegexp(pat string) (*regexp.Regexp, error) {
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(pat); i++ {
		switch pat[i] {
		case '*':
			if i+1 < len(pat) && pat[i+1] == '*' {
				i++
				if i+1 < len(pat) && pat[i+1] == '/' {
					i++
					b.WriteString("(?:.*/)?")
				} else {
					b.WriteString(".*")
				}
			} else {
				b.WriteString("[^/]*")
			}
		case '?':
			b.WriteString("[^/]")
		case '[':
			j := i + 1
			if j < len(pat) && (pat[j] == '!' || pat[j] == '^') {
				j++
			}
			if j < len(pat) && pat[j] == ']' {
				j++
			}
			for j < len(pat) && pat[j] != ']' {
				j++
			}
			if j >= len(pat) {
				b.WriteString(`\[`)
				continue
			}
			cls := pat[i+1 : j]
			if strings.HasPrefix(cls, "!") {
				cls = "^" + cls[1:]
			}
			b.WriteByte('[')
			b.WriteString(cls)
			b.WriteByte(']')
			i = j
		default:
			b.WriteString(regexp.QuoteMeta(string(pat[i])))
		}
	}
	b.WriteString("$")
	return regexp.Compile(b.String())
}

// compileReplaceRegex compiles one regex replace-all pattern.
//
// Replace uses Go's regexp (RE2 syntax), while search runs rg (PCRE
// by default): lookaround and backreferences that rg accepts will
// not compile here, and vice versa. The replacement still expands
// $1/${name} via regexp.ExpandString. Mapping: match-case off adds
// a (?i) prefix; whole-word wraps the pattern in \b(?:…)\b — RE2's
// \b is an ASCII word boundary, so a pattern/line boundary next to a
// non-ASCII word rune behaves differently from rg -w there.
func compileReplaceRegex(o searchOptions) (*regexp.Regexp, error) {
	pat := o.Query
	if o.Word {
		pat = `\b(?:` + pat + `)\b`
	}
	if !o.MatchCase {
		pat = "(?i)" + pat
	}
	return regexp.Compile(pat)
}

// compileLiteralReplaceRegex compiles a literal (non-regex) query
// with exactly compileReplaceRegex's MatchCase/Word mapping: the
// query is QuoteMeta'd, whole-word wraps it in \b(?:…)\b, and
// match-case off adds (?i). The compiled pattern is matched
// literally; callers must replace with expand=false so $ sequences
// in the replacement stay verbatim.
func compileLiteralReplaceRegex(o searchOptions) (*regexp.Regexp, error) {
	pat := regexp.QuoteMeta(o.Query)
	if o.Word {
		pat = `\b(?:` + pat + `)\b`
	}
	if !o.MatchCase {
		pat = "(?i)" + pat
	}
	return regexp.Compile(pat)
}

// regexReplaceTextLFMode replaces re per line in LF-normalized text
// (multiline mode is off, so a match never spans lines — the same
// line-by-line shape rg search reports), expanding $ in with when
// expand is true (regex mode) and inserting it verbatim when false
// (literal search mode). Returns the new text and match count.
func regexReplaceTextLFMode(text string, re *regexp.Regexp, with string, expand bool) (string, int) {
	lines := strings.Split(text, "\n")
	total := 0
	for i, line := range lines {
		total += len(re.FindAllStringIndex(line, -1))
		if expand {
			lines[i] = re.ReplaceAllString(line, with)
		} else {
			lines[i] = re.ReplaceAllLiteralString(line, with)
		}
	}
	return strings.Join(lines, "\n"), total
}

// replaceRegexInBuffer replaces all (per-line) regex matches in d as
// one undo step, expanding $ in with. Must run on the UI thread.
func replaceRegexInBuffer(d *buffers.Doc, re *regexp.Regexp, with string) int {
	return replaceMatchesInBuffer(d, re, with, true)
}

// replaceMatchesInBuffer is the shared per-line replace engine:
// expand=true expands $ groups (regex mode); expand=false inserts
// with verbatim (literal mode, whose re came from
// compileLiteralReplaceRegex).
func replaceMatchesInBuffer(d *buffers.Doc, re *regexp.Regexp, with string, expand bool) int {
	text := d.Buffer.String()
	type repl struct {
		start, end int
		text       string
	}
	var edits []repl
	for start := 0; start <= len(text); {
		lineEnd := len(text)
		if i := strings.IndexByte(text[start:], '\n'); i >= 0 {
			lineEnd = start + i
		}
		coreEnd := lineEnd
		if coreEnd > start && text[coreEnd-1] == '\r' {
			coreEnd--
		}
		line := text[start:coreEnd]
		for _, loc := range re.FindAllStringSubmatchIndex(line, -1) {
			replText := with
			if expand {
				replText = string(re.ExpandString(nil, with, line, loc))
			}
			edits = append(edits, repl{start + loc[0], start + loc[1], replText})
		}
		if lineEnd == len(text) {
			break
		}
		start = lineEnd + 1
	}
	if len(edits) == 0 {
		return 0
	}
	d.Buffer.Transact(func() {
		for i := len(edits) - 1; i >= 0; i-- {
			e := edits[i]
			d.Buffer.Edit(editor.Edit{Start: e.start, End: e.end, Text: e.text})
		}
	})
	return len(edits)
}

// replaceClosedText applies literal (re == nil) or regex replacement
// to a closed file's text, preserving its dominant CRLF line ending
// the way the original literal path did: normalize to LF, replace,
// restore CRLF when the file used it.
func replaceClosedText(text, q, with string, re *regexp.Regexp) (string, int) {
	return replaceClosedTextMode(text, q, with, re, true)
}

// replaceClosedTextMode is replaceClosedText with literal
// ($-verbatim) replacement when expand is false.
func replaceClosedTextMode(text, q, with string, re *regexp.Regexp, expand bool) (string, int) {
	crlf := strings.Contains(text, "\r\n")
	if crlf {
		text = strings.ReplaceAll(text, "\r\n", "\n")
	}
	var n int
	if re != nil {
		text, n = regexReplaceTextLFMode(text, re, with, expand)
	} else {
		n = strings.Count(text, q)
		if n > 0 {
			text = strings.ReplaceAll(text, q, with)
		}
	}
	if crlf {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	return text, n
}

// ReplaceAllInSearch replaces every match of the current results:
// open documents change as one undo step (and stay dirty to save),
// closed files are written directly. Asks first, like VS Code.
// Regex mode compiles with RE2 before asking (an invalid pattern
// toasts and writes nothing) and expands $1/${name} in the
// replacement; literal mode keeps its original paths.
func (a *App) ReplaceAllInSearch() {
	q := strings.TrimSpace(a.search.query.Peek())
	with := a.search.replace.Peek()
	hits := a.search.results.Peek()
	if q == "" || a.proj == nil || len(hits) == 0 {
		return
	}
	opts := a.searchOptions()
	opts.Query = q
	// Compile the matcher up front in both modes: regex mode expands
	// $ in the replacement; literal mode goes through
	// compileLiteralReplaceRegex so MatchCase/Word are honored
	// identically for open buffers and closed files, and replaces
	// $-verbatim.
	var re *regexp.Regexp
	expand := opts.Regex
	if opts.Regex {
		compiled, err := compileReplaceRegex(opts)
		if err != nil {
			a.toastError("replace: invalid regex: " + err.Error())
			return
		}
		re = compiled
	} else {
		compiled, err := compileLiteralReplaceRegex(opts)
		if err != nil {
			a.toastError("replace: invalid regex: " + err.Error())
			return
		}
		re = compiled
	}
	rels, seen := []string{}, map[string]bool{}
	for _, h := range hits {
		if !seen[h.Rel] {
			seen[h.Rel] = true
			rels = append(rels, h.Rel)
		}
	}
	msg := fmt.Sprintf("Replace %d matches in %d files with %q?", len(hits), len(rels), with)
	if opts.Regex {
		msg += "\nRegex mode: RE2 syntax (search uses rg's PCRE); $1/${name} expand in the replacement. Matching is per line."
	}
	if closed := countClosed(a, rels); closed > 0 {
		if closed == 1 {
			msg += "\n1 closed file will be written to disk directly."
		} else {
			msg += fmt.Sprintf("\n%d closed files will be written to disk directly.", closed)
		}
	}
	if !confirmAction(a, msg, "Replace All") {
		return
	}
	total, files := 0, 0
	var closed []string
	for _, rel := range rels {
		if d, ok := a.bufs.Get(rel); ok {
			n := 0
			if expand {
				n = replaceRegexInBuffer(d, re, with)
			} else {
				n = replaceInBuffer(d, re, with)
			}
			if n > 0 {
				// T-0071 rule 4: Replace All bypasses editor
				// input, so pin an edited preview explicitly.
				a.pinEditedPreview(d)
				total += n
				files++
			}
			continue
		}
		closed = append(closed, rel)
	}
	if len(closed) == 0 {
		a.toldReplaced(total, files)
		a.refreshGitSoon()
		a.scheduleSearch()
		return
	}
	t := a.proj.T
	bundle := a.activeBundle
	bg.Go(func() {
		firstErr := ""
		for _, rel := range closed {
			data, err := t.Read(rel)
			if err != nil {
				if firstErr == "" {
					firstErr = "replace: " + rel + ": " + err.Error()
				}
				continue
			}
			if int64(len(data)) > buffers.MaxOpenSize {
				if firstErr == "" {
					firstErr = "replace: " + rel + ": file too large"
				}
				continue
			}
			text, meta, okDec := buffers.DecodeText(data)
			if !okDec {
				if firstErr == "" {
					firstErr = "replace: " + rel + ": cannot decode file encoding"
				}
				continue
			}
			newText, n := replaceClosedTextMode(text, q, with, re, expand)
			if n == 0 {
				continue
			}
			if err := t.Write(rel, buffers.EncodeText(newText, meta)); err == nil {
				total += n
				files++
			} else if firstErr == "" {
				firstErr = "replace: " + rel + ": " + err.Error()
			}
		}
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			if firstErr != "" {
				a.toastError(firstErr)
			}
			a.toldReplaced(total, files)
			a.refreshGitSoon()
			a.scheduleSearch()
		})
	})
}

// ReplaceInFile replaces every current-search match in the single
// file rel: an open document changes as one undo step (and stays
// dirty to save), a closed file is written directly. Asks first,
// like ReplaceAllInSearch, with the same compile/encoding rules.
func (a *App) ReplaceInFile(rel string) {
	q := strings.TrimSpace(a.search.query.Peek())
	with := a.search.replace.Peek()
	if q == "" || a.proj == nil || rel == "" {
		return
	}
	hits := 0
	for _, h := range a.search.results.Peek() {
		if h.Rel == rel {
			hits++
		}
	}
	if hits == 0 {
		return
	}
	opts := a.searchOptions()
	opts.Query = q
	var re *regexp.Regexp
	expand := opts.Regex
	var err error
	if expand {
		re, err = compileReplaceRegex(opts)
	} else {
		re, err = compileLiteralReplaceRegex(opts)
	}
	if err != nil {
		a.toastError("replace: invalid regex: " + err.Error())
		return
	}
	msg := fmt.Sprintf("Replace %d matches in %q with %q?", hits, rel, with)
	if expand {
		msg += "\nRegex mode: RE2 syntax (search uses rg's PCRE); $1/${name} expand in the replacement. Matching is per line."
	}
	_, isOpen := a.bufs.Get(rel)
	if !isOpen {
		msg += "\nThis closed file will be written to disk directly."
	}
	if !confirmAction(a, msg, "Replace") {
		return
	}
	if d, ok := a.bufs.Get(rel); ok {
		n := 0
		if expand {
			n = replaceRegexInBuffer(d, re, with)
		} else {
			n = replaceInBuffer(d, re, with)
		}
		if n > 0 {
			a.pinEditedPreview(d)
		}
		a.toldReplaced(n, 1)
		a.refreshGitSoon()
		a.scheduleSearch()
		return
	}
	t, bundle := a.proj.T, a.activeBundle
	bg.Go(func() {
		n, rerr := replaceInClosedFile(t, rel, q, with, re, expand)
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			if rerr != nil {
				a.toastError(rerr.Error())
				return
			}
			a.toldReplaced(n, 1)
			a.refreshGitSoon()
			a.scheduleSearch()
		})
	})
}

// replaceInClosedFile applies the scoped replace to one closed
// file through its transport, encoding-safe like ReplaceAllInSearch.
func replaceInClosedFile(t interface {
	Read(string) ([]byte, error)
	Write(string, []byte) error
}, rel, q, with string, re *regexp.Regexp, expand bool) (int, error) {
	data, err := t.Read(rel)
	if err != nil {
		return 0, fmt.Errorf("replace: %s: %w", rel, err)
	}
	if int64(len(data)) > buffers.MaxOpenSize {
		return 0, fmt.Errorf("replace: %s: file too large", rel)
	}
	text, meta, okDec := buffers.DecodeText(data)
	if !okDec {
		return 0, fmt.Errorf("replace: %s: cannot decode file encoding", rel)
	}
	newText, n := replaceClosedTextMode(text, q, with, re, expand)
	if n == 0 {
		return 0, nil
	}
	if err := t.Write(rel, buffers.EncodeText(newText, meta)); err != nil {
		return 0, fmt.Errorf("replace: %s: %w", rel, err)
	}
	return n, nil
}

func countClosed(a *App, rels []string) int {
	n := 0
	for _, rel := range rels {
		if _, ok := a.bufs.Get(rel); !ok {
			n++
		}
	}
	return n
}

func (a *App) toldReplaced(n, files int) {
	if n == 0 {
		a.toastMsg("nothing to replace (matches changed?)")
		return
	}
	if files == 1 {
		a.toastMsg(fmt.Sprintf("Replaced %d match in 1 file", n))
	} else {
		a.toastMsg(fmt.Sprintf("Replaced %d matches in %d files", n, files))
	}
}

// replaceInBuffer replaces all literal matches of re (from
// compileLiteralReplaceRegex, so MatchCase/Word are honored) in d
// as one undo step; with is inserted verbatim. UI thread.
func replaceInBuffer(d *buffers.Doc, re *regexp.Regexp, with string) int {
	return replaceMatchesInBuffer(d, re, with, false)
}

func parseRgOutput(out string, limit int) []searchHit {
	var hits []searchHit
	if limit <= 0 {
		return hits
	}
	for _, line := range strings.Split(out, "\n") {
		// path:line:text — path may itself contain ':' on Windows when
		// rg is run with absolute paths; we pass "." so paths are
		// relative and the first ':' separates reliably. Drive-letter
		// paths (C:...) are handled by finding ":<digits>:".
		idx := findLineSep(line)
		if idx < 0 {
			continue
		}
		parts := strings.SplitN(line, ":", 3)
		_ = parts
		rest := line[idx+1:]
		colon := strings.Index(rest, ":")
		if colon < 0 {
			continue
		}
		n, err := strconv.Atoi(rest[:colon])
		if err != nil {
			continue
		}
		// rg on Windows prefixes paths with ".\" (and elsewhere
		// "./"); normalize both to project-relative slashes.
		rel := strings.ReplaceAll(line[:idx], "\\", "/")
		rel = strings.TrimPrefix(rel, "./")
		text := rest[colon+1:]
		hits = append(hits, searchHit{
			ID:   fmt.Sprintf("%s:%d:%s", rel, n, text),
			Rel:  rel,
			Line: n,
			Text: strings.TrimSpace(text),
		})
		if len(hits) >= limit {
			break
		}
	}
	return hits
}

// findLineSep returns the index of the ':' before the line number.
func findLineSep(line string) int {
	// Scan for ":<digits>:" — the separator before the line number.
	for i := 0; i < len(line); i++ {
		if line[i] != ':' {
			continue
		}
		j := i + 1
		for j < len(line) && line[j] >= '0' && line[j] <= '9' {
			j++
		}
		if j > i+1 && j < len(line) && line[j] == ':' {
			return i
		}
	}
	return -1
}
