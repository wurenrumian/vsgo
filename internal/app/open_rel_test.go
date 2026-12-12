package app

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/lsp"
	"vsgo/internal/transport"
)

// --- Fix 5: first-open Track-before-fetch + tabs reactivity ---

// The breadcrumb fetch spawned by wireEditor must run against an
// already-tracked doc: the seam waits for the sync loop to sync the
// doc's version (only possible when tracked) before answering.
func TestOpenRelFirstOpenSymbolsObserveTrackedDoc(t *testing.T) {
	skipIfShort(t)
	skipIfNoGopls(t)
	dir := writeFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	var synced atomic.Bool
	a.symbolSource = func(ctx context.Context, uri string) ([]lsp.Symbol, error) {
		d, ok := a.bufs.ByURI(uri)
		if !ok {
			return nil, fmt.Errorf("seam: doc not open for %s", uri)
		}
		cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if a.lspm.WaitSynced(cctx, uri, d.Buffer.Version()) {
			synced.Store(true)
		}
		return []lsp.Symbol{{Name: "FirstOpenSym", Line: 0, EndLine: 1}}, nil
	}
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)
	d := a.openRel("main.go", nil, false)
	if d == nil {
		t.Fatal("openRel main.go nil")
	}
	if !pollWall(tt, 30*time.Second, func() bool { return len(a.docSyms["main.go"]) == 1 }) {
		t.Fatalf("first-open symbols never cached: %v (synced=%v)", a.docSyms, synced.Load())
	}
	if !synced.Load() {
		t.Error("symbol fetch ran before the doc was tracked+synced (first-open race)")
	}
}

// --- Fix 1: refreshGit batch path is async + single-flight ---
func TestAttachBaseAsyncAndSingleFlight(t *testing.T) {
	a, tt, _ := openBlameApp(t)
	d := a.openRel("blame.go", nil, false)
	if d == nil || d.State.DiffBase == nil {
		t.Fatal("precondition: first-open DiffBase installed")
	}
	// Single-flight: second claim for the same key is refused.
	k := baseFlightKey{bundle: a.activeBundle, rel: "blame.go", gen: 7}
	if !a.claimBaseFlight(k) {
		t.Fatal("first flight claim refused")
	}
	if a.claimBaseFlight(k) {
		t.Error("duplicate flight claim accepted (would spawn duplicate git show)")
	}
	a.releaseBaseFlight(k)
	if !a.claimBaseFlight(k) {
		t.Error("claim after release refused")
	}
	a.releaseBaseFlight(k)
	// Batch path: clear the base, refreshGit must reinstall it via
	// the async path (poll, not same-tick guarantee).
	d.State.DiffBase = nil
	a.refreshGit()
	if !pollUntil(tt, func() bool { return d.State.DiffBase != nil }) {
		t.Fatal("refreshGit async attach never installed DiffBase")
	}
}

// --- Fix 6 (session): quiet restore open ---
func TestOpenRelModeQuietMissingFile(t *testing.T) {
	dir := writeWatchFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)
	var toasts []string
	a.toast = func(m string) { toasts = append(toasts, m) }
	if d := a.openRelMode("missing.go", nil, false, true); d != nil {
		t.Fatalf("quiet open of missing file = %v, want nil", d)
	}
	if len(toasts) != 0 {
		t.Errorf("quiet restore open toast on missing file: %v", toasts)
	}
	if d := a.openRel("missing.go", nil, false); d != nil {
		t.Fatalf("loud open of missing file = %v, want nil", d)
	}
	if len(toasts) == 0 {
		t.Error("non-quiet open of missing file must toast the error")
	}
}
