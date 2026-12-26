package app

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"
	"vsgo/internal/bg"
	"vsgo/internal/locales"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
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
		ui.Button(locales.DialogReplace()).Style(s.Height(18), s.Padding(0, 6), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
			s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
			s.FontSize(11), s.TextColor(colChromeMuted), ui.Animate(motionMicro)).
			Tooltip(locales.SearchReplaceFileTooltip()).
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
	for p := range strings.SplitSeq(s, ",") {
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
	dirtyRels, dirtySrcs := a.captureDirtySearch(o)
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
		dirtyHits := scanDirtySearch(ctx, dirtySrcs, m)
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
			hits, capped := buildSearchResults(snapshot, dirtyHits, dirtyRels, m)
			a.postRun(func() {
				a.publishStreamingSearch(gen, bundle, cancelled, start, fd, hits, capped, false)
			})
		}
		rgHits, cappedStream := streamRgHitsAnnotated(ctx, stdout, searchMaxHits+1, searchStreamInterval, m, emit)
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
		hits, capped := buildSearchResults(rgHits, dirtyHits, dirtyRels, m)
		a.postRun(func() {
			a.publishStreamingSearch(gen, bundle, cancelled, start, fd, hits, capped, true)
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

// annotateHits computes highlight ranges for search hits.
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

type dirtySearchSource struct {
	rel  string
	snap editor.Snapshot
}

// dirtySearchData returns the dirty buffers' rels (excluded from rg)
func (a *App) dirtySearchData(o searchOptions, m *searchMatcher) ([]string, []searchHit) {
	rels, srcs := a.captureDirtySearch(o)
	return rels, scanDirtySearch(context.Background(), srcs, m)
}

// captureDirtySearch snapshots dirty buffer text handles on the UI
// thread; matching runs off it via scanDirtySearch.
func (a *App) captureDirtySearch(o searchOptions) ([]string, []dirtySearchSource) {
	if a.bufs == nil {
		return nil, nil
	}
	var rels []string
	var srcs []dirtySearchSource
	for _, d := range a.bufs.Docs() {
		if d.External() || d.Untitled() {
			continue // external and untitled docs stay out of the in-memory search scan
		}
		if !d.Buffer.Modified() {
			continue
		}
		rels = append(rels, d.Rel)
		if !matchFileFilters(d.Rel, o.Includes, o.Excludes) {
			continue
		}
		srcs = append(srcs, dirtySearchSource{rel: d.Rel, snap: d.Buffer.Snapshot()})
	}
	sort.Strings(rels)
	return rels, srcs
}

func scanDirtySearch(ctx context.Context, srcs []dirtySearchSource, m *searchMatcher) []searchHit {
	if m == nil || len(srcs) == 0 {
		return nil
	}
	var hits []searchHit
	for _, src := range srcs {
		if ctx.Err() != nil {
			break
		}
		hits = append(hits, matchBufferContent(src.rel, src.snap.String(), m, searchMaxHits+1)...)
	}
	return hits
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

func parseRgOutput(out string, limit int) []searchHit {
	var hits []searchHit
	if limit <= 0 {
		return hits
	}
	for line := range strings.SplitSeq(out, "\n") {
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
