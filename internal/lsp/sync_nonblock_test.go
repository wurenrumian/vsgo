package lsp

import (
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/editor"
)

func TestTrackUntrackDoNotBlockOnSyncMu(t *testing.T) {
	tr := newS2Transport(s2Script{})
	mgr := NewManager(tr)
	defer mgr.Close()

	// Simulate an in-flight slow syncOnce holding syncMu (e.g. cold server start).
	mgr.syncMu.Lock()
	done := make(chan struct{})
	go func() {
		doc := &s2Doc{uri: tr.RelURI("main.go"), lang: "go", buf: editor.NewBuffer("package main\n")}
		mgr.Track(doc)
		mgr.Untrack(doc.URI())
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		mgr.syncMu.Unlock()
		t.Fatal("Track/Untrack blocked while syncMu was held")
	}
	mgr.syncMu.Unlock()
}

func TestStopServersReportsNilErrorOnIntentionalShutdown(t *testing.T) {
	tr := newS2Transport(s2Script{})
	mgr := NewManager(tr)
	defer mgr.Close()

	var mu sync.Mutex
	var stopErrs []error
	stopped := make(chan struct{}, 1)
	mgr.OnServerState = func(spec string, running bool, err error) {
		if !running {
			mu.Lock()
			stopErrs = append(stopErrs, err)
			mu.Unlock()
			select {
			case stopped <- struct{}{}:
			default:
			}
		}
	}

	doc := &s2Doc{uri: tr.RelURI("main.go"), lang: "go", buf: editor.NewBuffer("package main\n")}
	mgr.Track(doc)
	mgr.syncOnce()
	mgr.StopServers()

	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for server exit callback")
	}
	mu.Lock()
	defer mu.Unlock()
	for _, err := range stopErrs {
		if err != nil {
			t.Fatalf("intentional StopServers reported error %v, want nil", err)
		}
	}
}
