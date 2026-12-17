package lsp

import (
	"bufio"
	"encoding/json"
	"io"
	"strconv"
	"strings"
	"testing"
	"time"
)

type fakeWatchedServer struct {
	srv  *server
	msgs chan rpcMessage
}

func newFakeWatchedServer(t *testing.T, mgr *Manager, name, rootURI string) *fakeWatchedServer {
	t.Helper()
	clientR, serverW := io.Pipe()
	serverR, clientW := io.Pipe()
	c := newRPCClient(clientR, clientW)
	c.Start()
	srv := &server{client: c, rootURI: rootURI}
	mgr.servers[name] = srv
	f := &fakeWatchedServer{srv: srv, msgs: make(chan rpcMessage, 16)}
	go func() {
		br := bufio.NewReader(serverR)
		for {
			n := 0
			for {
				line, err := br.ReadString('\n')
				if err != nil {
					return
				}
				line = strings.TrimRight(line, "\r\n")
				if line == "" {
					break
				}
				if strings.HasPrefix(strings.ToLower(line), "content-length:") {
					n, _ = strconv.Atoi(strings.TrimSpace(line[len("content-length:"):]))
				}
			}
			payload := make([]byte, n)
			if _, err := io.ReadFull(br, payload); err != nil {
				return
			}
			var msg rpcMessage
			if json.Unmarshal(payload, &msg) == nil {
				f.msgs <- msg
			}
		}
	}()
	t.Cleanup(func() { _ = serverW.Close(); _ = clientW.Close() })
	return f
}

func (f *fakeWatchedServer) nextChanges(t *testing.T) []WatchedFile {
	t.Helper()
	select {
	case msg := <-f.msgs:
		if msg.Method != "workspace/didChangeWatchedFiles" {
			t.Fatalf("method = %q, want workspace/didChangeWatchedFiles", msg.Method)
		}
		var p struct {
			Changes []WatchedFile `json:"changes"`
		}
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			t.Fatal(err)
		}
		return p.Changes
	case <-time.After(3 * time.Second):
		t.Fatal("timeout waiting for didChangeWatchedFiles")
		return nil
	}
}

func (f *fakeWatchedServer) expectNone(t *testing.T) {
	t.Helper()
	select {
	case msg := <-f.msgs:
		t.Fatalf("unexpected message %q %s", msg.Method, msg.Params)
	case <-time.After(200 * time.Millisecond):
	}
}

func registerWatched(t *testing.T, mgr *Manager, srv *server, params string) {
	t.Helper()
	got, err := mgr.handleServerRequestFor(srv, "client/registerCapability", json.RawMessage(params))
	if err != nil || got != nil {
		t.Fatalf("registerCapability = %#v, %v; want nil, nil", got, err)
	}
}

func unregisterWatched(t *testing.T, mgr *Manager, srv *server, params string) {
	t.Helper()
	got, err := mgr.handleServerRequestFor(srv, "client/unregisterCapability", json.RawMessage(params))
	if err != nil || got != nil {
		t.Fatalf("unregisterCapability = %#v, %v; want nil, nil", got, err)
	}
}

func uris(changes []WatchedFile) []string {
	out := make([]string, len(changes))
	for i, c := range changes {
		out[i] = c.URI
	}
	return out
}

func TestWatchedFilesGlobFilterAndHook(t *testing.T) {
	mgr := NewManager(nil)
	defer mgr.Close()
	var hooked []WatchedFile
	mgr.OnWatchedFiles = func(changes []WatchedFile) { hooked = append([]WatchedFile(nil), changes...) }
	f := newFakeWatchedServer(t, mgr, "gopls", "file:///proj")
	registerWatched(t, mgr, f.srv, `{"registrations":[{"id":"w1","method":"workspace/didChangeWatchedFiles","registerOptions":{"watchers":[{"globPattern":"**/*.go"}]}}]}`)
	mgr.NotifyWatchedFiles([]WatchedFile{
		{URI: "file:///proj/a.go", Type: WatchedCreated},
		{URI: "file:///proj/b.md", Type: WatchedCreated},
		{URI: "file:///proj/sub/c.go", Type: WatchedChanged},
	})
	got := f.nextChanges(t)
	if len(got) != 2 || got[0].URI != "file:///proj/a.go" || got[1].URI != "file:///proj/sub/c.go" {
		t.Fatalf("sent = %v, want a.go + sub/c.go", uris(got))
	}
	if len(hooked) != 3 {
		t.Fatalf("hook got %d changes, want all 3", len(hooked))
	}
}

func TestWatchedFilesKindFilter(t *testing.T) {
	mgr := NewManager(nil)
	defer mgr.Close()
	f := newFakeWatchedServer(t, mgr, "s", "file:///proj")
	registerWatched(t, mgr, f.srv, `{"registrations":[{"id":"w1","method":"workspace/didChangeWatchedFiles","registerOptions":{"watchers":[{"globPattern":"**/*.go","kind":1}]}}]}`)
	mgr.NotifyWatchedFiles([]WatchedFile{
		{URI: "file:///proj/a.go", Type: WatchedChanged},
		{URI: "file:///proj/a.go", Type: WatchedDeleted},
	})
	f.expectNone(t)
	mgr.NotifyWatchedFiles([]WatchedFile{{URI: "file:///proj/a.go", Type: WatchedCreated}})
	if got := f.nextChanges(t); len(got) != 1 {
		t.Fatalf("created sent = %v, want 1", got)
	}

	f2 := newFakeWatchedServer(t, mgr, "s2", "file:///proj")
	registerWatched(t, mgr, f2.srv, `{"registrations":[{"id":"w1","method":"workspace/didChangeWatchedFiles","registerOptions":{"watchers":[{"globPattern":"**/*.go","kind":4}]}}]}`)
	mgr.NotifyWatchedFiles([]WatchedFile{{URI: "file:///proj/a.go", Type: WatchedDeleted}})
	if got := f2.nextChanges(t); len(got) != 1 {
		t.Fatalf("deleted sent = %v, want 1", got)
	}
	f2.expectNone(t)
}

func TestWatchedFilesKindBitmaskDoesNotConflateDelete(t *testing.T) {
	mgr := NewManager(nil)
	defer mgr.Close()
	f := newFakeWatchedServer(t, mgr, "s", "file:///proj")
	// WatchKind 3 = Create|Change. FileChangeType Deleted is also 3,
	// but it must not be treated as a delete watcher.
	registerWatched(t, mgr, f.srv, `{"registrations":[{"id":"w1","method":"workspace/didChangeWatchedFiles","registerOptions":{"watchers":[{"globPattern":"**/*.go","kind":3}]}}]}`)
	mgr.NotifyWatchedFiles([]WatchedFile{{URI: "file:///proj/a.go", Type: WatchedDeleted}})
	f.expectNone(t)
	mgr.NotifyWatchedFiles([]WatchedFile{{URI: "file:///proj/a.go", Type: WatchedCreated}})
	if got := f.nextChanges(t); len(got) != 1 {
		t.Fatalf("created sent = %v, want 1", got)
	}
}

func TestWatchedFilesRelativePatternStaysUnderBase(t *testing.T) {
	mgr := NewManager(nil)
	defer mgr.Close()
	f := newFakeWatchedServer(t, mgr, "s", "file:///proj")
	registerWatched(t, mgr, f.srv, `{"registrations":[{"id":"w1","method":"workspace/didChangeWatchedFiles","registerOptions":{"watchers":[{"globPattern":{"baseUri":"file:///proj/sub","pattern":"**/*.go"}}]}}]}`)
	mgr.NotifyWatchedFiles([]WatchedFile{
		{URI: "file:///proj/sub/x.go", Type: WatchedCreated},
		{URI: "file:///proj/other/x.go", Type: WatchedCreated},
	})
	got := f.nextChanges(t)
	if len(got) != 1 || got[0].URI != "file:///proj/sub/x.go" {
		t.Fatalf("sent = %v, want only sub/x.go", uris(got))
	}
}

func TestWatchedFilesEmptyUnregisterDoesNotClearAll(t *testing.T) {
	mgr := NewManager(nil)
	defer mgr.Close()
	f := newFakeWatchedServer(t, mgr, "s", "file:///proj")
	registerWatched(t, mgr, f.srv, `{"registrations":[{"id":"w1","method":"workspace/didChangeWatchedFiles","registerOptions":{"watchers":[{"globPattern":"**/*.go"}]}}]}`)
	unregisterWatched(t, mgr, f.srv, `{"unregistrations":[{"id":"","method":"workspace/didChangeWatchedFiles"}]}`)
	mgr.NotifyWatchedFiles([]WatchedFile{{URI: "file:///proj/x.go", Type: WatchedCreated}})
	if got := f.nextChanges(t); len(got) != 1 {
		t.Fatalf("after empty-id unregister sent = %v, want 1", got)
	}
}

func TestWatchedFilesBaseURIForm(t *testing.T) {
	mgr := NewManager(nil)
	defer mgr.Close()
	f := newFakeWatchedServer(t, mgr, "s", "file:///proj")
	registerWatched(t, mgr, f.srv, `{"registrations":[{"id":"w1","method":"workspace/didChangeWatchedFiles","registerOptions":{"watchers":[{"globPattern":{"baseUri":"file:///proj/sub","pattern":"*.go"}}]}}]}`)
	mgr.NotifyWatchedFiles([]WatchedFile{
		{URI: "file:///proj/sub/x.go", Type: WatchedCreated},
		{URI: "file:///proj/other/x.go", Type: WatchedCreated},
		{URI: "file:///proj/sub/nested/x.go", Type: WatchedCreated},
	})
	got := f.nextChanges(t)
	if len(got) != 1 || got[0].URI != "file:///proj/sub/x.go" {
		t.Fatalf("sent = %v, want only sub/x.go", uris(got))
	}
}

func TestWatchedFilesMultiServerAndUnregistered(t *testing.T) {
	mgr := NewManager(nil)
	defer mgr.Close()
	a := newFakeWatchedServer(t, mgr, "a", "file:///proj")
	b := newFakeWatchedServer(t, mgr, "b", "file:///proj")
	c := newFakeWatchedServer(t, mgr, "c", "file:///proj")
	registerWatched(t, mgr, a.srv, `{"registrations":[{"id":"w1","method":"workspace/didChangeWatchedFiles","registerOptions":{"watchers":[{"globPattern":"**/*.go"}]}}]}`)
	registerWatched(t, mgr, b.srv, `{"registrations":[{"id":"w1","method":"workspace/didChangeWatchedFiles","registerOptions":{"watchers":[{"globPattern":"**/*.md"}]}}]}`)
	mgr.NotifyWatchedFiles([]WatchedFile{
		{URI: "file:///proj/x.go", Type: WatchedCreated},
		{URI: "file:///proj/y.md", Type: WatchedCreated},
	})
	if got := a.nextChanges(t); len(got) != 1 || got[0].URI != "file:///proj/x.go" {
		t.Fatalf("a sent = %v, want x.go only", uris(got))
	}
	if got := b.nextChanges(t); len(got) != 1 || got[0].URI != "file:///proj/y.md" {
		t.Fatalf("b sent = %v, want y.md only", uris(got))
	}
	c.expectNone(t)
}

func TestWatchedFilesUnregister(t *testing.T) {
	mgr := NewManager(nil)
	defer mgr.Close()
	f := newFakeWatchedServer(t, mgr, "s", "file:///proj")
	registerWatched(t, mgr, f.srv, `{"registrations":[{"id":"w1","method":"workspace/didChangeWatchedFiles","registerOptions":{"watchers":[{"globPattern":"**/*.go"}]}}]}`)
	// Wrong method in unregister: registration stays.
	unregisterWatched(t, mgr, f.srv, `{"unregistrations":[{"id":"w1","method":"workspace/didChangeConfiguration"}]}`)
	mgr.NotifyWatchedFiles([]WatchedFile{{URI: "file:///proj/x.go", Type: WatchedCreated}})
	if got := f.nextChanges(t); len(got) != 1 {
		t.Fatalf("after wrong-method unregister sent = %v, want 1", got)
	}
	unregisterWatched(t, mgr, f.srv, `{"unregistrations":[{"id":"w1","method":"workspace/didChangeWatchedFiles"}]}`)
	mgr.NotifyWatchedFiles([]WatchedFile{{URI: "file:///proj/x.go", Type: WatchedCreated}})
	f.expectNone(t)
}

func TestWatchedFilesOtherMethodIgnored(t *testing.T) {
	mgr := NewManager(nil)
	defer mgr.Close()
	f := newFakeWatchedServer(t, mgr, "s", "file:///proj")
	registerWatched(t, mgr, f.srv, `{"registrations":[{"id":"w1","method":"workspace/didChangeConfiguration","registerOptions":{"watchers":[{"globPattern":"**/*.go"}]}}]}`)
	mgr.NotifyWatchedFiles([]WatchedFile{{URI: "file:///proj/x.go", Type: WatchedCreated}})
	f.expectNone(t)
}

func TestWatchedFilesMalformedParams(t *testing.T) {
	mgr := NewManager(nil)
	defer mgr.Close()
	f := newFakeWatchedServer(t, mgr, "s", "file:///proj")
	for _, params := range []string{
		`not json`,
		``,
		`{"registrations":[{"id":"w1","method":"workspace/didChangeWatchedFiles","registerOptions":{"watchers":[{"globPattern":123}]}}]}`,
		`{"registrations":[{"id":"w1","method":"workspace/didChangeWatchedFiles","registerOptions":{"watchers":[{"globPattern":{"baseUri":"file:///proj"}}]}}]}`,
		`{"registrations":[{"id":"w1","method":"workspace/didChangeWatchedFiles","registerOptions":"nope"}]}`,
	} {
		got, err := mgr.handleServerRequestFor(f.srv, "client/registerCapability", json.RawMessage(params))
		if err != nil || got != nil {
			t.Fatalf("params %q: got %#v, %v; want nil, nil", params, got, err)
		}
	}
	got, err := mgr.handleServerRequestFor(f.srv, "client/unregisterCapability", json.RawMessage(`{bad`))
	if err != nil || got != nil {
		t.Fatalf("bad unregister = %#v, %v; want nil, nil", got, err)
	}
	// Nil-server wrapper (legacy handleServerRequest) also acks null.
	got, _ = mgr.handleServerRequest("client/registerCapability", json.RawMessage(`{}`))
	if got != nil {
		t.Fatalf("legacy registerCapability = %#v, want nil", got)
	}
	mgr.NotifyWatchedFiles([]WatchedFile{{URI: "file:///proj/x.go", Type: WatchedCreated}})
	f.expectNone(t)
}

func TestWatchedFilesClearOnServerStop(t *testing.T) {
	mgr := NewManager(nil)
	defer mgr.Close()
	f := newFakeWatchedServer(t, mgr, "s", "file:///proj")
	registerWatched(t, mgr, f.srv, `{"registrations":[{"id":"w1","method":"workspace/didChangeWatchedFiles","registerOptions":{"watchers":[{"globPattern":"**/*.go"}]}}]}`)
	f.srv.clearWatchedRegistrations()
	mgr.NotifyWatchedFiles([]WatchedFile{{URI: "file:///proj/x.go", Type: WatchedCreated}})
	f.expectNone(t)
	// Re-register under the same id replaces, not duplicates.
	registerWatched(t, mgr, f.srv, `{"registrations":[{"id":"w1","method":"workspace/didChangeWatchedFiles","registerOptions":{"watchers":[{"globPattern":"**/*.md"}]}}]}`)
	mgr.NotifyWatchedFiles([]WatchedFile{
		{URI: "file:///proj/x.go", Type: WatchedCreated},
		{URI: "file:///proj/y.md", Type: WatchedCreated},
	})
	got := f.nextChanges(t)
	if len(got) != 1 || got[0].URI != "file:///proj/y.md" {
		t.Fatalf("replaced sent = %v, want y.md only", uris(got))
	}
}

func TestMatchGlobWatchedFiles(t *testing.T) {
	cases := []struct {
		pattern, path string
		want          bool
	}{
		{"**/*.go", "a.go", true},
		{"**/*.go", "sub/deep/a.go", true},
		{"**/*.go", "a.md", false},
		{"**/*.go", "sub/a.md", false},
		{"**/*.{ts,tsx}", "a.ts", true},
		{"**/*.{ts,tsx}", "src/a.tsx", true},
		{"**/*.{ts,tsx}", "a.js", false},
		{"**/*", "a/b/c.txt", true},
		{"**/*", "a.txt", true},
		{"**", "a/b/c", true},
		{"*.go", "a.go", true},
		{"*.go", "sub/a.go", false},
		{"src/*.go", "src/a.go", true},
		{"src/*.go", "src/sub/a.go", false},
		{"src/**/*.go", "src/sub/a.go", true},
		{"src/**/*.go", "src/a.go", true},
		{"src/**", "src/a/b.go", true},
		{"?.go", "a.go", true},
		{"?.go", "ab.go", false},
		{"[ab].go", "a.go", true},
		{"[ab].go", "c.go", false},
		{"/proj/**/*.go", "/proj/sub/a.go", true},
		{"/proj/**/*.go", "/other/a.go", false},
		{"**/*.test.{go,ts}", "x/y.test.ts", true},
	}
	for _, c := range cases {
		if got := matchGlob(c.pattern, c.path); got != c.want {
			t.Errorf("matchGlob(%q, %q) = %v, want %v", c.pattern, c.path, got, c.want)
		}
	}
}

func TestNormalizeURIPathWatchedFiles(t *testing.T) {
	// Percent-decoding and separator folding are platform-stable here;
	// Windows case folding is covered by construction (lowercased).
	if got := normalizeURIPath("file:///proj/my%20file.go"); got != "/proj/my file.go" && !strings.HasSuffix(got, "my file.go") {
		t.Fatalf("percent decode = %q", got)
	}
	if got := normalizeURIPath(`file:///proj\sub\a.go`); !strings.HasSuffix(got, "/sub/a.go") {
		t.Fatalf("backslash fold = %q", got)
	}
}

// T-0036: watchedFiles payload shape.
func TestWatchedFilesParams(t *testing.T) {
	changes := []WatchedFile{{URI: "file:///x/a.go", Type: WatchedChanged}, {URI: "file:///x/b.go", Type: WatchedDeleted}}
	data, err := json.Marshal(watchedFilesParams(changes))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"changes":[{"uri":"file:///x/a.go","type":2},{"uri":"file:///x/b.go","type":3}]}`
	if string(data) != want {
		t.Fatalf("params = %s, want %s", data, want)
	}
}

// T-0036: NotifyWatchedFiles with no servers still observes via the
// hook and never panics.
func TestNotifyWatchedFilesHook(t *testing.T) {
	mgr := NewManager(nil)
	var got []WatchedFile
	mgr.OnWatchedFiles = func(changes []WatchedFile) { got = changes }
	mgr.NotifyWatchedFiles([]WatchedFile{{URI: "file:///x/a.go", Type: WatchedCreated}})
	if len(got) != 1 || got[0].Type != 1 {
		t.Fatalf("hook got %#v, want the Created change", got)
	}
	mgr.NotifyWatchedFiles(nil) // empty: no-op, no hook call
	if len(got) != 1 {
		t.Fatalf("empty notify changed hook state: %#v", got)
	}
	mgr.NotifyDidChangeConfiguration() // no servers: must not panic
}
