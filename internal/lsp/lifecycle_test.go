package lsp

import (
	"sync"
	"testing"

	"github.com/egoist/mygo/ui/editor"
)

func TestManagerOnServerStartingOrderAndMissingBinary(t *testing.T) {
	tr := newS2Transport(s2Script{})
	mgr := NewManager(tr)
	defer mgr.Close()

	var mu sync.Mutex
	var events []string
	mgr.OnServerStarting = func(spec string) {
		mu.Lock()
		events = append(events, "starting:"+spec)
		mu.Unlock()
	}
	mgr.OnServerState = func(spec string, running bool, err error) {
		mu.Lock()
		if running {
			events = append(events, "running:"+spec)
		} else if err != nil {
			events = append(events, "failed:"+spec)
		}
		mu.Unlock()
	}

	goDoc := &s2Doc{uri: tr.RelURI("main.go"), lang: "go", buf: editor.NewBuffer("package main\n")}
	mgr.Track(goDoc)
	mgr.syncOnce()
	mu.Lock()
	got := append([]string(nil), events...)
	mu.Unlock()
	if len(got) < 2 || got[0] != "starting:gopls" || got[1] != "running:gopls" {
		t.Fatalf("events = %v, want [starting:gopls running:gopls ...]", got)
	}

	// Missing binary (s2Transport only has gopls) must not fire OnServerStarting.
	fired := false
	mgr.OnServerStarting = func(string) { fired = true }
	pyDoc := &s2Doc{uri: tr.RelURI("app.py"), lang: "python", buf: editor.NewBuffer("x = 1\n")}
	mgr.Track(pyDoc)
	mgr.syncOnce()
	if fired {
		t.Fatal("OnServerStarting fired when LookPath returned false")
	}
}
