package app

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"vsgo/internal/bg"
	"vsgo/internal/locales"
)

// searchStreamInterval throttles partial local-search publishes to
// roughly 12 per second; a final publish always follows at EOF.
const searchStreamInterval = 80 * time.Millisecond

// parseRgLine parses one "rel:line:text" rg output line.
func parseRgLine(line string) (searchHit, bool) {
	idx := findLineSep(line)
	if idx < 0 {
		return searchHit{}, false
	}
	rest := line[idx+1:]
	colon := strings.Index(rest, ":")
	if colon < 0 {
		return searchHit{}, false
	}
	n, err := strconv.Atoi(rest[:colon])
	if err != nil {
		return searchHit{}, false
	}
	rel := strings.ReplaceAll(line[:idx], "\\", "/")
	rel = strings.TrimPrefix(rel, "./")
	text := rest[colon+1:]
	lead := 0
	for lead < len(text) && (text[lead] == ' ' || text[lead] == '\t') {
		lead++
	}
	return searchHit{
		ID:   fmt.Sprintf("%s:%d:%s", rel, n, text),
		Rel:  rel,
		Line: n,
		Text: strings.TrimSpace(text),
		Lead: lead,
	}, true
}

// streamRgHits reads rg lines until EOF, ctx cancellation, or limit
// hits, invoking emit with cumulative snapshots: periodically when
// new hits arrived, and once finally. It returns the accumulated
// hits and whether the limit stopped the read.
func streamRgHits(ctx context.Context, r io.Reader, limit int, interval time.Duration, emit func([]searchHit)) ([]searchHit, bool) {
	return streamRgHitsAnnotated(ctx, r, limit, interval, nil, emit)
}

// streamRgHitsAnnotated is streamRgHits that computes each new hit's
// highlight span once before storing it, so repeated snapshots never
// re-annotate the cumulative hit list.
func streamRgHitsAnnotated(ctx context.Context, r io.Reader, limit int, interval time.Duration, m *searchMatcher, emit func([]searchHit)) ([]searchHit, bool) {
	if limit <= 0 {
		return nil, false
	}
	var mu sync.Mutex
	var hits []searchHit
	dirty := false
	var emitMu sync.Mutex
	emitSnapshot := func(final bool) {
		if emit == nil {
			return
		}
		emitMu.Lock()
		defer emitMu.Unlock()
		mu.Lock()
		if !final && !dirty {
			mu.Unlock()
			return
		}
		snapshot := append([]searchHit(nil), hits...)
		dirty = false
		mu.Unlock()
		emit(snapshot)
	}

	stop := make(chan struct{})
	done := make(chan struct{})
	if interval > 0 && emit != nil {
		bg.Go(func() {
			defer close(done)
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-stop:
					return
				case <-ticker.C:
					emitSnapshot(false)
				}
			}
		})
	} else {
		close(done)
	}

	capped := false
	reader := bufio.NewReader(r)
	for {
		if ctx.Err() != nil {
			break
		}
		line, err := reader.ReadString('\n')
		if ctx.Err() != nil {
			break
		}
		if line != "" {
			if hit, ok := parseRgLine(strings.TrimRight(line, "\r\n")); ok {
				if m != nil && hit.Len == 0 {
					if s, e, found := m.find(hit.Text); found {
						hit.Col, hit.Len = s, e-s
					}
				}
				mu.Lock()
				hits = append(hits, hit)
				dirty = true
				n := len(hits)
				mu.Unlock()
				if n >= limit {
					capped = true
					break
				}
			}
		}
		if err != nil {
			break
		}
	}
	close(stop)
	<-done
	emitSnapshot(true)
	mu.Lock()
	defer mu.Unlock()
	return append([]searchHit(nil), hits...), capped
}

// buildSearchResults annotates, filters dirty rels, appends dirty
// hits, sorts, and caps rg hits into publishable results.
func buildSearchResults(rgHits, dirty []searchHit, dirtyRels []string, m *searchMatcher) ([]searchHit, bool) {
	hits := append([]searchHit(nil), rgHits...)
	annotateHits(hits, m)
	if len(dirtyRels) > 0 {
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
	return hits, capped
}

// publishStreamingSearch publishes already-annotated and sorted rg hits
// on the UI thread if gen is still current; the final publish settles
// ran/running. cancelled is sampled on the search goroutine at emit time,
// since the goroutine's deferred cancel runs before this callback drains.
func (a *App) publishStreamingSearch(gen int, bundle *projectBundle, cancelled bool, start time.Time, first time.Duration, hits []searchHit, capped bool, final bool) {
	if cancelled {
		if final {
			a.recordOpErrorLimited("search", "stream", start, context.Canceled)
			if a.searchCurrent(gen) && a.bundleIsActive(bundle) {
				a.search.running.Set(false)
			}
		}
		return
	}
	if !a.searchCurrent(gen) || !a.bundleIsActive(bundle) {
		return
	}
	a.search.results.Set(hits)
	a.search.capped.Set(capped)
	if final {
		a.search.ran.Set(true)
		a.search.running.Set(false)
		a.recordOpSuccessStage("search", "done", start, first)
	}
}

// finishStreamingSearchError settles a failed local Launch like
// deliverSearch settles a failed one-shot run.
func (a *App) finishStreamingSearchError(gen int, bundle *projectBundle, cancelled bool, start time.Time, err error, dirty []searchHit, dirtyRels []string, m *searchMatcher) {
	if cancelled {
		a.recordOpErrorLimited("search", "start", start, context.Canceled)
	} else if err != nil {
		a.recordOpErrorLimited("search", "start", start, err)
	}
	if !a.searchCurrent(gen) || !a.bundleIsActive(bundle) {
		return
	}
	if cancelled {
		a.search.running.Set(false)
		return
	}
	a.search.running.Set(false)
	a.search.ran.Set(true)
	if detail := searchErrorDetail(err); detail != "" {
		a.toastRateLimitedMsg(locales.ToastSearchError(detail))
		if len(dirty) == 0 {
			a.search.results.Set(nil)
			a.search.capped.Set(false)
			return
		}
	}
	hits, capped := buildSearchResults(nil, dirty, dirtyRels, m)
	a.search.results.Set(hits)
	a.search.capped.Set(capped)
}
