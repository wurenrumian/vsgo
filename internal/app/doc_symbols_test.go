package app

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
	"vsgo/internal/lsp"
	"vsgo/internal/transport"
)

// fetchDocSymbols must capture symbolSource/lspm on the UI thread:
// swapping them (bundle switch/teardown) while the background fetch
// is blocked must not change which source the fetch completes with.
func TestFetchDocSymbolsCapturesSource(t *testing.T) {
	dir := writeFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	a.symbolSource = func(ctx context.Context, uri string) ([]lsp.Symbol, error) {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
		return []lsp.Symbol{{Name: "CapturedSym", Line: 3, EndLine: 4, Encoding: "utf-16"}}, nil
	}
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)

	d := a.openRel("main.go", nil, false)
	if d == nil {
		t.Fatal("openRel main.go = nil")
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("symbol fetch never entered the seam")
	}
	// Bundle-switch style teardown while the fetch is in flight.
	a.symbolSource = nil
	a.lspm = nil
	close(release)

	if !pollUntil(tt, func() bool {
		syms := a.docSyms["main.go"]
		return len(syms) == 1 && syms[0].Name == "CapturedSym"
	}) {
		t.Fatalf("captured fetch never landed in cache: %v", a.docSyms)
	}
}

// With neither source set, fetchDocSymbols returns early without
// marking the doc requested or spawning a fetch.
func TestFetchDocSymbolsNoSourceEarlyReturn(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	a.symbolSource = nil
	a.lspm = nil
	d := &buffers.Doc{Rel: "main.go"}
	a.fetchDocSymbols(d)
	if a.docSymsRequested != nil {
		if a.docSymsRequested["main.go"] {
			t.Fatal("doc marked requested despite no symbol source")
		}
	}
	if len(a.docSyms) != 0 {
		t.Fatalf("cache populated without a source: %v", a.docSyms)
	}
}

// A symbol result that lands after the buffer changed must be dropped
// and the request re-armed, so stale line numbers never feed sticky
// scroll or sibling menus.
func TestFetchDocSymbolsDropsResultAfterEdit(t *testing.T) {
	a, tt := openTreeApp(t)
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	a.symbolSource = func(ctx context.Context, uri string) ([]lsp.Symbol, error) {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
		return []lsp.Symbol{{Name: "StaleSym", Line: 1, EndLine: 2}}, nil
	}
	d := a.openRel("src/top.go", nil, false)
	if d == nil {
		t.Fatal("openRel src/top.go = nil")
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("symbol fetch never entered the seam")
	}
	d.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "// edit\n"})
	close(release)
	if !pollUntil(tt, func() bool {
		return !a.docSymsRequested[d.Rel]
	}) {
		t.Fatalf("request not re-armed after stale result: requested=%v syms=%v", a.docSymsRequested, a.docSyms)
	}
	if syms := a.docSyms[d.Rel]; len(syms) != 0 {
		t.Fatalf("stale symbols stored: %v", syms)
	}
}
