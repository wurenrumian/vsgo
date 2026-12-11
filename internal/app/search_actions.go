package app

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
	"vsgo/internal/bg"
	"vsgo/internal/buffers"
	"vsgo/internal/transport"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// searchHit is one rg result row.
type searchHit struct {
	ID       string
	Rel      string
	Line     int // 1-based
	Text     string
	Col, Len int
	Dirty    bool
}

// searchRow is one row of the grouped results: a file header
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

// buildSearchRows groups hits by file, in result order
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

// showSearch pops the search view up with the keyboard in its query
func (a *App) showSearch() {
	if d := a.activeDoc(); d != nil {
		st := a.focusedEditorStateFor(d)
		if st == nil {
			st = d.State
		}
		if st != nil {
			if txt := st.SelectedText(); txt != "" && !strings.Contains(txt, "\n") && len(txt) < 200 {
				a.search.query.Set(txt)
			}
		}
	}
	a.search.focus = true
}

// openSearchInFolder opens the Search view scoped to dirRel via the
// include glob (Explorer "Find in Folder…"), focuses the query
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

// searchFileReplaceButton is the per-file Replace affordance
func (a *App) searchFileReplaceButton(rel string) {
	ui.Show(func() bool { return a.search.replace.Get() != "" }, func() {
		ui.Button("Replace").Style(s.Height(18), s.Padding(0, 6), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
			s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
			s.FontSize(11), s.TextColor(colChromeMuted)).
			Tooltip("Replace all matches in this file").
			OnClick(func() { a.ReplaceInFile(rel) })
	})
}

// searchMaxHits is the collection-layer cap: rg still limits
const searchMaxHits = 2000

// searchContextRunes is how much of the text before a match a long
const searchContextRunes = 16

// searchOptions is one search request, independent of the UI signals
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

// buildSearchArgs assembles the rg command line.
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

// globEscape escapes the metacharacters of a literal path used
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
func (a *App) beginSearch() int {
	a.search.gen++
	return a.search.gen
}

// searchCurrent reports whether gen is still the newest request.
func (a *App) searchCurrent(gen int) bool { return gen == a.search.gen }

// scheduleSearch (re)arms the debounced auto-search: it runs a pause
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
	if a.search.cancel != nil {
		a.search.cancel()
	}
	ctx, cancel := context.WithCancel(a.gitCtx())
	a.search.cancel = cancel
	local, isLocal := t.(*transport.Local)
	bg.Go(func() {
		defer cancel()
		if !isLocal {
			out, err := t.Run(ctx, ".", "rg", args...)
			a.postRun(func() {
				if !a.bundleIsActive(bundle) {
					return
				}
				a.deliverSearch(gen, out, err, dirtyHits, dirtyRels, m)
			})
			return
		}
		procCtx, procCancel := context.WithCancel(ctx)
		defer procCancel()
		stdin, stdout, wait, err := local.Launch(procCtx, ".", "rg", args...)
		if err != nil {
			cancelled := ctx.Err() != nil
			a.postRun(func() {
				a.finishStreamingSearchError(gen, bundle, cancelled, err, dirtyHits, dirtyRels, m)
			})
			return
		}
		if stdin != nil {
			_ = stdin.Close()
		}
		emit := func(snapshot []searchHit) {
			cancelled := ctx.Err() != nil
			a.postRun(func() {
				a.publishStreamingSearch(gen, bundle, cancelled, snapshot, dirtyHits, dirtyRels, m, false)
			})
		}
		rgHits, cappedStream := streamRgHits(ctx, stdout, searchMaxHits+1, searchStreamInterval, emit)
		if cappedStream {
			procCancel()
		}
		_ = wait()
		cancelled := ctx.Err() != nil
		a.postRun(func() {
			a.publishStreamingSearch(gen, bundle, cancelled, rgHits, dirtyHits, dirtyRels, m, true)
		})
	})
}

// deliverSearch publishes one search result if gen is still the newest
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
	// rg exits 1 with no stderr detail when nothing matched
	var rgHits []searchHit
	if len(out) > 0 {
		rgHits = parseRgOutput(string(out), searchMaxHits+1)
	}
	hits, capped := buildSearchResults(rgHits, dirty, dirtyRels, m)
	a.search.results.Set(hits)
	a.search.capped.Set(capped)
	return true
}

// annotateHits fills the highlight range of rg rows (dirty rows already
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

// searchErrorDetail returns the useful tail of an rg failure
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
func (a *App) dirtySearchData(o searchOptions, m *searchMatcher) ([]string, []searchHit) {
	if a.bufs == nil {
		return nil, nil
	}
	var rels []string
	var hits []searchHit
	for _, d := range a.bufs.Docs() {
		if d.External() || d.Untitled() {
			continue // external and untitled docs stay out of the in-memory search scan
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

// ReplaceAllInSearch replaces every match of the current results:
// open documents change as one undo step (and stay dirty to save)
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

// replaceInBuffer replaces all literal matches of re
func replaceInBuffer(d *buffers.Doc, re *regexp.Regexp, with string) int {
	return replaceMatchesInBuffer(d, re, with, false)
}

func parseRgOutput(out string, limit int) []searchHit {
	var hits []searchHit
	if limit <= 0 {
		return hits
	}
	for _, line := range strings.Split(out, "\n") {
		hit, ok := parseRgLine(line)
		if !ok {
			continue
		}
		hits = append(hits, hit)
		if len(hits) >= limit {
			break
		}
	}
	return hits
}

// findLineSep returns the index of the ':' before the line number.
func findLineSep(line string) int {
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
