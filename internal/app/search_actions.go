package app

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"vsgo/internal/bg"
	"vsgo/internal/buffers"
	"vsgo/internal/locales"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// searchHit is one rg result row.
type searchHit struct {
	ID       string
	Rel      string
	Line     int // 1-based
	Text     string
	Lead     int // leading whitespace bytes trimmed from the source line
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
	RawCol int // match byte offset in the untrimmed source line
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
				rawCol := 0
				if h.Len > 0 {
					rawCol = h.Lead + h.Col
				}
				rows = append(rows, searchRow{ID: h.ID, Rel: h.Rel, Line: h.Line, Text: h.Text, Col: h.Col, Len: h.Len, RawCol: rawCol, Dirty: h.Dirty})
			}
		}
		i = j
	}
	return rows
}

// showSearch pops the search view up with the keyboard in its query
// box, revealing the sidebar first when it is hidden.
func (a *App) showSearch() {
	if a.sidebarVisible != nil && !a.sidebarVisible.Peek() {
		a.setSidebarVisible(true)
	}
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
	if !a.focusSearchQuerySelect() {
		a.search.focus = true
	}
}

// showReplaceInFiles opens Search, prefills any single-line selection into
// the query box, and focuses the Replace input (Ctrl+Shift+H).
func (a *App) showReplaceInFiles() {
	a.revealActivity("search")
	a.search.focus = false
	if !a.focusSearchReplaceSelect() {
		a.search.focusReplace = true
	}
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
	if !a.focusSearchQuerySelect() {
		a.search.focus = true
	}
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
		a.setSearchError(nil)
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
	q := strings.TrimSpace(a.search.query.Peek())
	if q != "" && validateSearchRegex(a.searchOptions()) == nil {
		a.recordSearchHistory(q)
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
		if a.search.cancel != nil {
			a.search.cancel()
			a.search.cancel = nil
		}
		if q == "" {
			a.search.results.Set(nil)
			a.search.capped.Set(false)
			a.search.ran.Set(false)
			a.search.running.Set(false)
			a.setSearchError(nil)
		}
		return
	}
	o := a.searchOptions()
	o.Query = q
	if err := validateSearchRegex(o); err != nil {
		a.setSearchError(err)
		a.search.results.Set(nil)
		a.search.capped.Set(false)
		a.search.running.Set(false)
		a.search.ran.Set(false)
		return
	}
	a.setSearchError(nil)
	m, _ := newSearchMatcher(o)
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
	start := time.Now()
	bg.Go(func() {
		defer cancel()
		var firstAt time.Time
		firstDur := func() time.Duration {
			if firstAt.IsZero() {
				return 0
			}
			return firstAt.Sub(start)
		}
		// Launch streams on both transports: local exec and SSH
		// session stdout. The one-shot Run path waited for rg to exit
		// before showing anything on a remote project.
		procCtx, procCancel := context.WithCancel(ctx)
		defer procCancel()
		stdin, stdout, wait, err := t.Launch(procCtx, ".", "rg", args...)
		if err != nil {
			cancelled := ctx.Err() != nil
			a.postRun(func() {
				a.finishStreamingSearchError(gen, bundle, cancelled, start, err, dirtyHits, dirtyRels, m)
			})
			return
		}
		if stdin != nil {
			_ = stdin.Close()
		}
		emit := func(snapshot []searchHit) {
			if firstAt.IsZero() && len(snapshot) > 0 {
				firstAt = time.Now()
			}
			cancelled := ctx.Err() != nil
			fd := firstDur()
			a.postRun(func() {
				a.publishStreamingSearch(gen, bundle, cancelled, start, fd, snapshot, dirtyHits, dirtyRels, m, false)
			})
		}
		rgHits, cappedStream := streamRgHits(ctx, stdout, searchMaxHits+1, searchStreamInterval, emit)
		if cappedStream {
			procCancel()
		}
		waitErr := wait()
		cancelled := ctx.Err() != nil
		if !cancelled && !cappedStream && len(rgHits) == 0 && waitErr != nil {
			if code, ok := processExitCode(waitErr); ok {
				switch code {
				case 1:
					// rg exits 1 when no matches are found.
					waitErr = nil
				case 127:
					waitErr = errors.New("rg: command not found")
				}
			}
			if waitErr != nil {
				a.postRun(func() {
					a.finishStreamingSearchError(gen, bundle, cancelled, start, waitErr, dirtyHits, dirtyRels, m)
				})
				return
			}
		}
		fd := firstDur()
		a.postRun(func() {
			a.publishStreamingSearch(gen, bundle, cancelled, start, fd, rgHits, dirtyHits, dirtyRels, m, true)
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
		a.toastRateLimited(locales.ToastSearchError(detail))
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
		return locales.ToastSearchRgNotFound()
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

// replaceFileResult is one file's outcome in Replace All.
type replaceFileResult struct {
	Rel      string
	Replaced int
	Status   string // replaced, skipped, or failed
	Reason   string
}

// replaceAllSummary aggregates per-file Replace All results.
type replaceAllSummary struct {
	Results   []replaceFileResult
	Total     int
	Files     int
	Skipped   int
	Failed    int
	Cancelled bool
}

func (s *replaceAllSummary) add(r replaceFileResult) {
	s.Results = append(s.Results, r)
	switch r.Status {
	case "replaced":
		s.Total += r.Replaced
		s.Files++
	case "skipped":
		s.Skipped++
	case "failed":
		s.Failed++
	}
}

func (s replaceAllSummary) toastText() string {
	var base string
	if s.Total > 0 {
		base = locales.ToastSearchReplaced(strconv.Itoa(s.Total), s.Files)
	} else {
		base = locales.ToastSearchNoMatchesReplaced()
	}
	var parts []string
	if s.Skipped > 0 {
		parts = append(parts, locales.ToastSearchSkipped(strconv.Itoa(s.Skipped)))
	}
	if s.Failed > 0 {
		parts = append(parts, locales.ToastSearchFailed(strconv.Itoa(s.Failed)))
	}
	if s.Cancelled {
		parts = append(parts, locales.ToastSearchCancelledAfterFiles(strconv.Itoa(len(s.Results))))
	}
	if len(parts) > 0 {
		base += "; " + strings.Join(parts, ", ")
	}
	return base
}

// detailText is the multi-line per-file report for the error center.
func (s replaceAllSummary) detailText() string {
	head := fmt.Sprintf("Replace All: %d replaced in %d files, skipped %d, failed %d", s.Total, s.Files, s.Skipped, s.Failed)
	if s.Cancelled {
		head += fmt.Sprintf(", cancelled after %d files", len(s.Results))
	}
	lines := []string{head}
	for _, r := range s.Results {
		if r.Status == "replaced" {
			lines = append(lines, fmt.Sprintf("%s: replaced %d", r.Rel, r.Replaced))
		} else {
			lines = append(lines, fmt.Sprintf("%s: %s: %s", r.Rel, r.Status, r.Reason))
		}
	}
	return strings.Join(lines, "\n")
}

func (a *App) reportReplaceAllSummary(s replaceAllSummary) {
	if s.Skipped > 0 || s.Failed > 0 || s.Cancelled {
		a.recordError(s.detailText())
	}
	if s.Skipped == 0 && s.Failed == 0 && !s.Cancelled {
		a.toldReplaced(s.Total, s.Files)
		return
	}
	a.toastMsg(s.toastText())
}

func (a *App) searchReplaceRunning() *ui.Signal[bool] {
	if a.search.replaceRunning == nil {
		a.search.replaceRunning = ui.NewSignal(false)
	}
	return a.search.replaceRunning
}

func (a *App) searchReplaceProgress() *ui.Signal[int] {
	if a.search.replaceProgress == nil {
		a.search.replaceProgress = ui.NewSignal(0)
	}
	return a.search.replaceProgress
}

func (a *App) setReplaceAllRunning(running bool, processed int) {
	a.searchReplaceRunning().Set(running)
	a.searchReplaceProgress().Set(processed)
}

// CancelReplaceAll cancels the in-flight Replace All, keeping files
// already replaced; remaining files are left untouched.
func (a *App) CancelReplaceAll() {
	if a.search != nil && a.search.replaceCancel != nil {
		a.search.replaceCancel()
	}
}

func (a *App) replaceAllOpenDoc(d *buffers.Doc, re *regexp.Regexp, with string, expand bool) replaceFileResult {
	rel := d.Rel
	switch {
	case d.Truncated:
		return replaceFileResult{Rel: rel, Status: "skipped", Reason: "truncated preview (read-only)"}
	case d.IsImage || d.IsBinary:
		return replaceFileResult{Rel: rel, Status: "skipped", Reason: "binary file (read-only)"}
	case d.External():
		return replaceFileResult{Rel: rel, Status: "skipped", Reason: "external file (read-only)"}
	case d.State != nil && d.State.ReadOnly:
		return replaceFileResult{Rel: rel, Status: "skipped", Reason: "read-only"}
	}
	n := 0
	if expand {
		n = replaceRegexInBuffer(d, re, with)
	} else {
		n = replaceInBuffer(d, re, with)
	}
	if n == 0 {
		return replaceFileResult{Rel: rel, Status: "skipped", Reason: "no matches"}
	}
	a.pinEditedPreview(d)
	return replaceFileResult{Rel: rel, Replaced: n, Status: "replaced"}
}

type closedReplaceTransport interface {
	Read(context.Context, string) ([]byte, error)
	Write(context.Context, string, []byte) error
}

// runReplaceAllClosed replaces in each closed rel in order, stopping
// at cancellation. onFile, when set, fires after each finished file
// with the count of finished closed files.
func runReplaceAllClosed(ctx context.Context, t closedReplaceTransport, rels []string, q, with string, re *regexp.Regexp, expand bool, onFile func(int)) replaceAllSummary {
	var sum replaceAllSummary
	for _, rel := range rels {
		if ctx.Err() != nil {
			sum.Cancelled = true
			break
		}
		r, cancelled := replaceClosedForAll(ctx, t, rel, q, with, re, expand)
		if cancelled {
			sum.Cancelled = true
			break
		}
		sum.add(r)
		if onFile != nil {
			onFile(len(sum.Results))
		}
	}
	return sum
}

func replaceClosedForAll(ctx context.Context, t closedReplaceTransport, rel, q, with string, re *regexp.Regexp, expand bool) (replaceFileResult, bool) {
	if ctx.Err() != nil {
		return replaceFileResult{}, true
	}
	data, err := t.Read(ctx, rel)
	if err != nil {
		return replaceFileResult{Rel: rel, Status: "failed", Reason: "read failed: " + err.Error()}, false
	}
	if ctx.Err() != nil {
		return replaceFileResult{}, true
	}
	if int64(len(data)) > buffers.MaxOpenSize {
		return replaceFileResult{Rel: rel, Status: "skipped", Reason: "file too large"}, false
	}
	text, meta, okDec := buffers.DecodeText(data)
	if !okDec {
		return replaceFileResult{Rel: rel, Status: "skipped", Reason: "cannot decode file encoding"}, false
	}
	newText, n := replaceClosedTextMode(text, q, with, re, expand)
	if n == 0 {
		return replaceFileResult{Rel: rel, Status: "skipped", Reason: "no matches"}, false
	}
	if ctx.Err() != nil {
		return replaceFileResult{}, true
	}
	if err := t.Write(ctx, rel, buffers.EncodeText(newText, meta)); err != nil {
		return replaceFileResult{Rel: rel, Status: "failed", Reason: "write failed: " + err.Error()}, false
	}
	return replaceFileResult{Rel: rel, Replaced: n, Status: "replaced"}, false
}

// ReplaceAllInSearch replaces every match of the current results:
// open documents change as one undo step per file (and stay dirty to
// save); closed files are written to disk and cannot be undone.
func (a *App) ReplaceAllInSearch() {
	q := strings.TrimSpace(a.search.query.Peek())
	with := a.search.replace.Peek()
	hits := a.search.results.Peek()
	if q == "" || a.proj == nil || len(hits) == 0 {
		return
	}
	opts := a.searchOptions()
	opts.Query = q
	var re *regexp.Regexp
	expand := opts.Regex
	if opts.Regex {
		compiled, err := compileReplaceRegex(opts)
		if err != nil {
			a.toastError(locales.ToastReplaceInvalidRegex(err.Error()))
			return
		}
		re = compiled
	} else {
		compiled, err := compileLiteralReplaceRegex(opts)
		if err != nil {
			a.toastError(locales.ToastReplaceInvalidRegex(err.Error()))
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
	msg := locales.DialogReplaceAllConfirm(strconv.Itoa(len(hits)), strconv.Itoa(len(rels)), fmt.Sprintf("%q", with))
	if opts.Regex {
		msg += "\n" + locales.DialogReplaceRegexHint("${name}")
	}
	if closed := countClosed(a, rels); closed > 0 {
		msg += "\n" + locales.DialogReplaceClosedFiles(closed)
	}
	if !confirmAction(a, msg, locales.DialogReplaceAll()) {
		return
	}
	if a.search.replaceCancel != nil {
		a.search.replaceCancel()
	}
	a.search.replaceGen++
	gen := a.search.replaceGen
	ctx, cancel := context.WithCancel(a.gitCtx())
	a.search.replaceCancel = cancel
	a.setReplaceAllRunning(true, 0)
	var summary replaceAllSummary
	var closed []string
	for _, rel := range rels {
		if ctx.Err() != nil {
			summary.Cancelled = true
			break
		}
		if d, ok := a.bufs.Get(rel); ok {
			summary.add(a.replaceAllOpenDoc(d, re, with, expand))
			a.searchReplaceProgress().Set(len(summary.Results))
			continue
		}
		closed = append(closed, rel)
	}
	if ctx.Err() != nil {
		summary.Cancelled = true
	}
	finish := func() {
		cancel()
		if a.search.replaceGen == gen {
			a.search.replaceCancel = nil
			a.setReplaceAllRunning(false, len(summary.Results))
			a.reportReplaceAllSummary(summary)
		}
		a.refreshGitSoon()
		a.scheduleSearch()
	}
	if len(closed) == 0 || summary.Cancelled {
		finish()
		return
	}
	t := a.proj.T
	bundle := a.activeBundle
	openCount := len(summary.Results)
	bg.Go(func() {
		defer cancel()
		closedSum := runReplaceAllClosed(ctx, t, closed, q, with, re, expand, func(n int) {
			a.postRun(func() {
				if a.search.replaceGen == gen {
					a.searchReplaceProgress().Set(openCount + n)
				}
			})
		})
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				if a.search.replaceGen == gen {
					a.search.replaceCancel = nil
					a.setReplaceAllRunning(false, len(summary.Results)+len(closedSum.Results))
				}
				return
			}
			for _, r := range closedSum.Results {
				summary.add(r)
			}
			if closedSum.Cancelled {
				summary.Cancelled = true
			}
			finish()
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
		a.toastError(locales.ToastReplaceInvalidRegex(err.Error()))
		return
	}
	msg := locales.DialogReplaceOneConfirm(strconv.Itoa(hits), fmt.Sprintf("%q", rel), fmt.Sprintf("%q", with))
	if expand {
		msg += "\n" + locales.DialogReplaceRegexHint("${name}")
	}
	_, isOpen := a.bufs.Get(rel)
	if !isOpen {
		msg += "\n" + locales.DialogReplaceClosedThisFile()
	}
	if !confirmAction(a, msg, locales.DialogReplace()) {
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
	ctx := a.gitCtx()
	bg.Go(func() {
		n, rerr := replaceInClosedFile(ctx, t, rel, q, with, re, expand)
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

// replaceInClosedFile applies the scoped replace to one closed file.
func replaceInClosedFile(ctx context.Context, t interface {
	Read(context.Context, string) ([]byte, error)
	Write(context.Context, string, []byte) error
}, rel, q, with string, re *regexp.Regexp, expand bool) (int, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	data, err := t.Read(ctx, rel)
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
	if err := t.Write(ctx, rel, buffers.EncodeText(newText, meta)); err != nil {
		return 0, fmt.Errorf("replace: %s: %w", rel, err)
	}
	return n, nil
}

// processExitCode extracts the numeric exit status from exec.ExitError or ssh.ExitError.
func processExitCode(err error) (int, bool) {
	var ec interface{ ExitCode() int }
	if errors.As(err, &ec) {
		return ec.ExitCode(), true
	}
	var es interface{ ExitStatus() int }
	if errors.As(err, &es) {
		return es.ExitStatus(), true
	}
	return 0, false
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
		a.toastMsg(locales.ToastSearchNothingToReplace())
		return
	}
	a.toastMsg(locales.ToastSearchReplaced(strconv.Itoa(n), files))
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
