package lsp

import (
	"encoding/json"
	"io"
	"sync"
	"testing"
	"time"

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

func TestRPCClientDoesNotDispatchBeforeStart(t *testing.T) {
	clientR, serverW := io.Pipe()
	c := newRPCClient(clientR, io.Discard)
	got := make(chan string, 1)
	c.OnNotify = func(method string, params json.RawMessage) { got <- method }
	go func() {
		s2WriteFrame(serverW, rpcMessage{JSONRPC: "2.0", Method: "test/note"})
		_ = serverW.Close()
	}()
	select {
	case m := <-got:
		t.Fatalf("dispatched %q before Start", m)
	case <-time.After(50 * time.Millisecond):
	}
	c.Start()
	select {
	case m := <-got:
		if m != "test/note" {
			t.Fatalf("dispatch = %q, want test/note", m)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no dispatch after Start")
	}
}

func TestCloseInterruptsHungInitialize(t *testing.T) {
	tr := newS2Transport(s2Script{hangInitialize: true})
	mgr := NewManager(tr)
	started := make(chan struct{}, 1)
	mgr.OnServerStarting = func(string) {
		select {
		case started <- struct{}{}:
		default:
		}
	}
	doc := &s2Doc{uri: tr.RelURI("main.go"), lang: "go", buf: editor.NewBuffer("package main\n")}
	mgr.Track(doc)
	done := make(chan struct{})
	go func() {
		mgr.syncOnce()
		close(done)
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("server never started")
	}
	// Let initialize hit the wire and block waiting for a reply.
	time.Sleep(50 * time.Millisecond)
	t0 := time.Now()
	mgr.Close()
	if d := time.Since(t0); d > 2*time.Second {
		t.Fatalf("Close took %v, want prompt interruption of the hung initialize", d)
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("syncOnce still blocked after Close")
	}
}
