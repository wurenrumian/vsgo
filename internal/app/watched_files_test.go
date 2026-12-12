package app

import (
	"context"
	"testing"

	"vsgo/internal/buffers"
	"vsgo/internal/lsp"
	"vsgo/internal/transport"
	"vsgo/internal/workspace"
)

// T-0036: localWatcher.flush forwards its files set as
// didChangeWatchedFiles changes (existing path -> Changed(2),
// missing path -> Deleted(3)), observed through the manager hook.
func TestWatcherFlushNotifiesWatchedFiles(t *testing.T) {
	dir := writeWatchFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.proj = workspace.NewProject(lt)
	a.bufs = buffers.NewManager(lt)
	mgr := lsp.NewManager(lt)
	defer mgr.Close()
	bundle := &projectBundle{proj: a.proj, bufs: a.bufs, lspm: mgr}
	bundle.active.Store(true)
	a.activeBundle = bundle
	a.lspm = mgr
	var got []lsp.WatchedFile
	mgr.OnWatchedFiles = func(changes []lsp.WatchedFile) {
		got = append([]lsp.WatchedFile(nil), changes...)
	}
	lw := &localWatcher{
		app:     a,
		root:    dir,
		proj:    a.proj,
		bufs:    a.bufs,
		bundle:  bundle,
		watched: map[string]bool{},
		failed:  map[string]bool{},
	}
	// post is nil on this hand-built app: postRun runs inline.
	lw.flush(context.Background(),
		map[string]bool{".": true},
		map[string]bool{"top.go": true, "gone.go": true},
	)
	if len(got) != 2 {
		t.Fatalf("watched changes = %#v, want 2 (gone.go, top.go sorted)", got)
	}
	byURI := map[string]int{}
	for _, c := range got {
		byURI[c.URI] = c.Type
	}
	if byURI[lt.RelURI("top.go")] != lsp.WatchedChanged {
		t.Fatalf("top.go type = %d, want Changed(2); all=%#v", byURI[lt.RelURI("top.go")], got)
	}
	if byURI[lt.RelURI("gone.go")] != lsp.WatchedDeleted {
		t.Fatalf("gone.go type = %d, want Deleted(3); all=%#v", byURI[lt.RelURI("gone.go")], got)
	}
}
