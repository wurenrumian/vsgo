package app

import (
	"regexp"
	"slices"
	"strings"
	"time"

	"vsgo/internal/bg"
	"vsgo/internal/locales"
	isettings "vsgo/internal/settings"
)

// cycleSearchHistory steps through history; idx is -1 when not cycling.
// Up (older) moves toward older entries, Down (newer) toward draft.
func cycleSearchHistory(hist []string, idx int, draft string, older bool) (string, int, bool) {
	if len(hist) == 0 {
		return "", idx, false
	}
	if older {
		ni := idx + 1
		if ni < 0 {
			ni = 0
		}
		if ni >= len(hist) {
			ni = len(hist) - 1
		}
		return hist[ni], ni, true
	}
	if idx < 0 {
		return "", idx, false
	}
	if idx == 0 {
		return draft, -1, true
	}
	return hist[idx-1], idx - 1, true
}

// validateSearchRegex compiles the query with the replace path's RE2
// transforms (word wrap, case folding) so search and replace agree.
func validateSearchRegex(o searchOptions) error {
	if !o.Regex {
		return nil
	}
	_, err := compileReplaceRegex(o)
	return err
}

func (a *App) setSearchError(err error) {
	if a.search == nil || a.search.errSig == nil {
		return
	}
	if err == nil {
		a.search.errSig.Set("")
		return
	}
	a.search.errSig.Set(locales.SearchInvalidRegex(err.Error()))
}

func (a *App) recordSearchHistory(q string) {
	q = strings.TrimSpace(q)
	if q == "" {
		return
	}
	next := isettings.PushSearchHistory(a.settings.SearchHistory, q)
	a.search.histIdx = -1
	a.search.histDraft = ""
	if slices.Equal(next, a.settings.SearchHistory) {
		return
	}
	a.settings.SearchHistory = next
	a.saveSettingsSoon()
}

func (a *App) clearSearchHistory() {
	a.settings.SearchHistory = nil
	if a.search != nil {
		a.search.histIdx = -1
		a.search.histDraft = ""
	}
	a.saveSettingsSoon()
}

// cycleHistory applies one Up/Down step; false means keep default handling.
func (a *App) cycleHistory(older bool) bool {
	if a.search == nil {
		return false
	}
	if older && a.search.histIdx < 0 {
		a.search.histDraft = a.search.query.Peek()
	}
	val, ni, ok := cycleSearchHistory(a.settings.SearchHistory, a.search.histIdx, a.search.histDraft, older)
	if !ok {
		return false
	}
	a.search.histIdx = ni
	a.search.histNav = true
	a.search.query.Set(val)
	return true
}

// replacePreviewPlan is the debounced, compiled preview for visible rows.
type replacePreviewPlan struct {
	with   string
	re     *regexp.Regexp
	expand bool
}

func (p replacePreviewPlan) active() bool { return p.with != "" && p.re != nil }

// line replaces every match in line, matching replaceMatchesInBuffer.
func (p replacePreviewPlan) line(line string) (string, bool) {
	if !p.active() || !p.re.MatchString(line) {
		return "", false
	}
	if p.expand {
		return p.re.ReplaceAllString(line, p.with), true
	}
	return p.re.ReplaceAllLiteralString(line, p.with), true
}

// replacementPreviewAllLine previews the all-matches replace of one line.
func replacementPreviewAllLine(line, with string, opts searchOptions) (string, bool) {
	re, expand, err := compileReplaceForOptions(opts)
	if err != nil {
		return "", false
	}
	return replacePreviewPlan{with: with, re: re, expand: expand}.line(line)
}

func (a *App) buildReplacePreviewPlan() replacePreviewPlan {
	with := a.search.replace.Peek()
	q := strings.TrimSpace(a.search.query.Peek())
	if with == "" || q == "" {
		return replacePreviewPlan{}
	}
	opts := a.searchOptions()
	opts.Query = q
	re, expand, err := compileReplaceForOptions(opts)
	if err != nil {
		return replacePreviewPlan{}
	}
	return replacePreviewPlan{with: with, re: re, expand: expand}
}

// scheduleReplacePreview debounces preview recomputation (~150ms); the
// plan compiles once and visible rows only string-replace their own text.
func (a *App) scheduleReplacePreview() {
	if a.search == nil {
		return
	}
	a.search.previewGen++
	gen := a.search.previewGen
	if a.search.previewTimer != nil {
		a.search.previewTimer.Stop()
		a.search.previewTimer = nil
	}
	if a.search.replace.Peek() == "" {
		if a.search.preview != nil {
			a.search.preview.Set(replacePreviewPlan{})
		}
		return
	}
	a.search.previewTimer = bg.AfterFunc(150*time.Millisecond, func() {
		a.postRun(func() {
			if a.search == nil || gen != a.search.previewGen || a.search.preview == nil {
				return
			}
			a.search.preview.Set(a.buildReplacePreviewPlan())
		})
	})
}
