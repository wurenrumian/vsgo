package app

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/bg"
	"vsgo/internal/buffers"
	"vsgo/internal/locales"
)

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

// ReplaceInFile replaces every current-search match in the single file rel.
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
		if d.Truncated || d.IsImage || d.IsBinary || d.External() || (d.State != nil && d.State.ReadOnly) {
			a.toldReplaced(0, 0)
			return
		}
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

// replaceInBuffer replaces all literal matches of re.
func replaceInBuffer(d *buffers.Doc, re *regexp.Regexp, with string) int {
	return replaceMatchesInBuffer(d, re, with, false)
}
