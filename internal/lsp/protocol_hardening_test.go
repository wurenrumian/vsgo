package lsp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/transport"
)

// ---------- fake transport + fake language server ----------

type s2Doc struct {
	uri  string
	lang string
	buf  *editor.Buffer
}

func (d *s2Doc) URI() string               { return d.uri }
func (d *s2Doc) LanguageID() string        { return d.lang }
func (d *s2Doc) Snapshot() editor.Snapshot { return d.buf.Snapshot() }

type s2Recorded struct {
	Method string
	HasID  bool
	ID     string
	Params json.RawMessage
}

type s2Script struct {
	syncKindRaw       string // raw JSON for capabilities.textDocumentSync; "" = omit
	hangShutdown      bool
	hangInitialize    bool   // never answer initialize (simulates a hung server)
	symbolReply       string // raw JSON result for documentSymbol; "" = null
	completionCapsRaw string // raw JSON for capabilities.completionProvider; "" = omit
	completionReply   string // raw JSON result for textDocument/completion; "" = null
}

type s2Proc struct {
	mu       sync.Mutex
	recorded []s2Recorded
	procDone chan struct{}
	killOnce sync.Once
	serverW  *io.PipeWriter
	script   s2Script
}

func (p *s2Proc) kill() {
	p.killOnce.Do(func() { close(p.procDone) })
}

func (p *s2Proc) methods() []s2Recorded {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]s2Recorded(nil), p.recorded...)
}

func (p *s2Proc) find(method string) (s2Recorded, bool) {
	for _, r := range p.methods() {
		if r.Method == method {
			return r, true
		}
	}
	return s2Recorded{}, false
}

func (p *s2Proc) count(method string) int {
	n := 0
	for _, r := range p.methods() {
		if r.Method == method {
			n++
		}
	}
	return n
}

func s2WriteFrame(w io.Writer, m rpcMessage) {
	payload, err := json.Marshal(m)
	if err != nil {
		return
	}
	fmt.Fprintf(w, "Content-Length: %d\r\n\r\n", len(payload))
	_, _ = w.Write(payload)
}

func (p *s2Proc) serve(r io.Reader) {
	br := bufio.NewReader(r)
	for {
		contentLength := 0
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
				n, perr := strconv.Atoi(strings.TrimSpace(line[len("content-length:"):]))
				if perr != nil {
					return
				}
				contentLength = n
			}
		}
		if contentLength <= 0 {
			continue
		}
		payload := make([]byte, contentLength)
		if _, err := io.ReadFull(br, payload); err != nil {
			return
		}
		var msg rpcMessage
		if json.Unmarshal(payload, &msg) != nil {
			continue
		}
		rec := s2Recorded{Method: msg.Method, HasID: msg.hasID(), ID: string(msg.ID), Params: msg.Params}
		p.mu.Lock()
		p.recorded = append(p.recorded, rec)
		p.mu.Unlock()

		if msg.Method == "exit" {
			if !p.script.hangShutdown {
				p.kill()
			}
			continue
		}
		if !rec.HasID {
			continue
		}
		reply := func(result any) {
			raw, _ := json.Marshal(result)
			s2WriteFrame(p.serverW, rpcMessage{JSONRPC: "2.0", ID: append(json.RawMessage(nil), msg.ID...), Result: raw})
		}
		switch msg.Method {
		case "initialize":
			if p.script.hangInitialize {
				continue
			}
			caps := `"positionEncoding":"utf-16"`
			if p.script.syncKindRaw != "" {
				caps += `,"textDocumentSync":` + p.script.syncKindRaw
			}
			if p.script.completionCapsRaw != "" {
				caps += `,"completionProvider":` + p.script.completionCapsRaw
			}
			reply(json.RawMessage(fmt.Sprintf(`{"capabilities":{%s}}`, caps)))
		case "shutdown":
			if !p.script.hangShutdown {
				reply(nil)
			}
		case "textDocument/completion":
			if p.script.completionReply != "" {
				reply(json.RawMessage(p.script.completionReply))
			} else {
				reply(nil)
			}
		case "textDocument/documentSymbol":
			if p.script.symbolReply != "" {
				reply(json.RawMessage(p.script.symbolReply))
			} else {
				reply(nil)
			}
		case "textDocument/hover":
			reply(json.RawMessage(`{"contents":{"kind":"plaintext","value":"hello-hover"}}`))
		default:
			reply(nil)
		}
	}
}

type s2Transport struct {
	script s2Script

	mu        sync.Mutex
	lookPaths map[string]int
	last      *s2Proc
	launches  int
}

func newS2Transport(script s2Script) *s2Transport {
	return &s2Transport{script: script, lookPaths: map[string]int{}}
}

func (t *s2Transport) lastProc() *s2Proc {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.last
}

func (t *s2Transport) lookCount(cmd string) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.lookPaths[cmd]
}

func (t *s2Transport) RootAbs() string { return "C:\\proj" }
func (t *s2Transport) RelToAbs(rel string) string {
	if rel == "." {
		return "C:\\proj"
	}
	return "C:\\proj\\" + strings.ReplaceAll(rel, "/", "\\")
}
func (t *s2Transport) AbsURI(abs string) string {
	return "file:///" + strings.ReplaceAll(strings.TrimPrefix(abs, "C:\\"), "\\", "/")
}
func (t *s2Transport) URIToRel(uri string) (string, bool) {
	const p = "file:///proj"
	if uri == p {
		return ".", true
	}
	if strings.HasPrefix(uri, p+"/") {
		return strings.TrimPrefix(uri, p+"/"), true
	}
	return "", false
}
func (t *s2Transport) AbsFromURI(uri string) (string, bool) {
	rel, ok := t.URIToRel(uri)
	if !ok {
		return "", false
	}
	return t.RelToAbs(rel), true
}
func (t *s2Transport) ReadAbs(abs string) ([]byte, error) { return nil, fmt.Errorf("nope") }
func (t *s2Transport) RelURI(rel string) string {
	if rel == "." {
		return "file:///proj"
	}
	return "file:///proj/" + rel
}
func (t *s2Transport) List(ctx context.Context, rel string) ([]transport.DirEntry, error) {
	return nil, fmt.Errorf("nope")
}
func (t *s2Transport) Stat(ctx context.Context, rel string) (transport.Info, error) {
	return transport.Info{}, fmt.Errorf("not exist")
}
func (t *s2Transport) Read(ctx context.Context, rel string) ([]byte, error) {
	return nil, fmt.Errorf("nope")
}
func (t *s2Transport) ReadPrefix(rel string, n int64) ([]byte, error)        { return nil, fmt.Errorf("nope") }
func (t *s2Transport) Write(ctx context.Context, rel string, b []byte) error { return nil }
func (t *s2Transport) MkdirAll(rel string) error                             { return nil }
func (t *s2Transport) Remove(ctx context.Context, rel string) error          { return nil }
func (t *s2Transport) Rename(o, n string) error                              { return nil }
func (t *s2Transport) Run(ctx context.Context, d, name string, args ...string) ([]byte, error) {
	return nil, fmt.Errorf("nope")
}
func (t *s2Transport) LookPath(name string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.lookPaths[name]++
	return name == "gopls"
}
func (t *s2Transport) Close() error { return nil }

func (t *s2Transport) Launch(ctx context.Context, dirRel, name string, args ...string) (io.WriteCloser, io.Reader, func() error, error) {
	clientR, serverW := io.Pipe() // server -> client (stdout)
	serverR, clientW := io.Pipe() // client -> server (stdin)
	proc := &s2Proc{procDone: make(chan struct{}), serverW: serverW, script: t.script}
	t.mu.Lock()
	t.launches++
	t.last = proc
	t.mu.Unlock()
	go proc.serve(serverR)
	wait := func() error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-proc.procDone:
			_ = serverW.Close()
			return nil
		}
	}
	return clientW, clientR, wait, nil
}

func s2NewManager(t *testing.T, script s2Script) (*Manager, *s2Transport, *s2Doc) {
	t.Helper()
	ft := newS2Transport(script)
	mgr := NewManager(ft)
	buf := editor.NewBuffer("package x\n\nfunc helper() {}\n")
	doc := &s2Doc{uri: "file:///proj/main.go", lang: "go", buf: buf}
	mgr.Track(doc)
	return mgr, ft, doc
}

func s2WaitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", what)
}

// ---------- 3. string IDs + Content-Length cap ----------

func TestStringIDRequestEchoedVerbatim(t *testing.T) {
	clientR, serverW := io.Pipe()
	serverR, clientW := io.Pipe()
	c := newRPCClient(clientR, clientW)
	c.OnRequest = func(method string, params json.RawMessage) (any, error) {
		return map[string]any{"echo": method}, nil
	}
	c.Start()
	defer clientW.Close()
	// Server -> client request with string id, then int id.
	go func() {
		s2WriteFrame(serverW, rpcMessage{JSONRPC: "2.0", ID: json.RawMessage(`"srv-1"`), Method: "workspace/configuration", Params: json.RawMessage(`{"items":[]}`)})
		s2WriteFrame(serverW, rpcMessage{JSONRPC: "2.0", ID: json.RawMessage(`7`), Method: "client/registerCapability", Params: json.RawMessage(`{}`)})
	}()
	br := bufio.NewReader(serverR)
	readResp := func() string {
		t.Helper()
		var n int
		for {
			line, err := br.ReadString('\n')
			if err != nil {
				t.Fatalf("read resp header: %v", err)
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
			t.Fatalf("read resp body: %v", err)
		}
		var msg rpcMessage
		if err := json.Unmarshal(payload, &msg); err != nil {
			t.Fatalf("unmarshal resp %s: %v", payload, err)
		}
		return string(msg.ID)
	}
	// Replies race (one goroutine per request): collect both ids.
	got := map[string]bool{readResp(): true, readResp(): true}
	if !got[`"srv-1"`] || !got[`7`] {
		t.Fatalf("reply ids = %v, want verbatim \"srv-1\" and 7", got)
	}
	_ = serverW.Close()
}

func TestOversizedContentLengthRejected(t *testing.T) {
	for _, header := range []string{
		"Content-Length: 1000000000\r\n\r\n", // > 64 MiB cap
		"Content-Length: -5\r\n\r\n",
	} {
		r, w := io.Pipe()
		c := newRPCClient(r, io.Discard)
		c.Start()
		go func() {
			_, _ = io.WriteString(w, header)
			w.Close()
		}()
		select {
		case <-c.dead:
		case <-time.After(3 * time.Second):
			t.Fatalf("client did not die on header %q", header)
		}
	}
}

// ---------- 1. shutdown Request + force kill ----------

func TestStopServersForceKillsHungServer(t *testing.T) {
	mgr, ft, doc := s2NewManager(t, s2Script{hangShutdown: true})
	ctx := context.Background()
	if _, s := mgr.serverForURI(doc.uri); s == nil {
		t.Fatal("server did not start")
	} else {
		defer func() {
			if s.ctx == nil || s.ctx.Err() == nil {
				t.Errorf("server ctx not cancelled after StopServers (hung process leaked)")
			}
		}()
	}
	start := time.Now()
	mgr.StopServers()
	if elapsed := time.Since(start); elapsed > 8*time.Second {
		t.Fatalf("StopServers took %v with hung server, want force-kill bound", elapsed)
	}
	proc := ft.lastProc()
	if proc == nil {
		t.Fatal("no fake proc")
	}
	recs := proc.methods()
	shutIdx, exitIdx := -1, -1
	for i, r := range recs {
		if r.Method == "shutdown" && shutIdx < 0 {
			shutIdx = i
			if !r.HasID || r.ID == "" {
				t.Errorf("shutdown sent as notification (id=%q); want Request with id", r.ID)
			}
		}
		if r.Method == "exit" && exitIdx < 0 {
			exitIdx = i
			if r.HasID {
				t.Errorf("exit sent with id %s; want Notification", r.ID)
			}
		}
	}
	if shutIdx < 0 || exitIdx < 0 || exitIdx < shutIdx {
		t.Fatalf("recorded %v, want shutdown Request before exit Notification", recs)
	}
	_ = ctx
}

func TestCloseCooperativeServer(t *testing.T) {
	mgr, ft, doc := s2NewManager(t, s2Script{})
	if _, s := mgr.serverForURI(doc.uri); s == nil {
		t.Fatal("server did not start")
	}
	mgr.Close()
	proc := ft.lastProc()
	if proc == nil {
		t.Fatal("no fake proc")
	}
	if _, ok := proc.find("exit"); !ok {
		t.Fatalf("exit not sent on Close: %v", proc.methods())
	}
	shut, ok := proc.find("shutdown")
	if !ok || !shut.HasID {
		t.Fatalf("shutdown on Close = %+v ok=%v, want Request", shut, ok)
	}
}

// ---------- 2. backoff / breaker / LookPath cache ----------

func TestCrashBackoffAndBreaker(t *testing.T) {
	if restartBackoff(1) != 1*time.Second || restartBackoff(2) != 2*time.Second ||
		restartBackoff(3) != 5*time.Second || restartBackoff(4) != 15*time.Second ||
		restartBackoff(9) != 15*time.Second {
		t.Fatalf("backoff schedule wrong: %v %v %v %v", restartBackoff(1), restartBackoff(2), restartBackoff(3), restartBackoff(9))
	}
	mgr, _, _ := s2NewManager(t, s2Script{})
	key := "gopls|file:///proj"
	expire := func() {
		mgr.stateMu.Lock()
		if st := mgr.restarts[key]; st != nil {
			st.backoffUntil = time.Time{}
		}
		mgr.stateMu.Unlock()
	}
	if !mgr.canStartServer(key) {
		t.Fatal("fresh key must be startable")
	}
	for i := 1; i <= 4; i++ {
		mgr.recordStartFailure(key)
		if mgr.canStartServer(key) {
			t.Fatalf("after %d failures backoff must block start", i)
		}
		if mgr.breakerTripped(key) {
			t.Fatalf("breaker tripped early at %d failures", i)
		}
		expire()
	}
	mgr.recordStartFailure(key) // 5th within window
	if !mgr.breakerTripped(key) {
		t.Fatal("breaker must trip at 5 failures within 2 minutes")
	}
	expire()
	if mgr.canStartServer(key) {
		t.Fatal("tripped breaker must block start even after backoff expiry")
	}
	mgr.clearRestartState()
	if !mgr.canStartServer(key) || mgr.breakerTripped(key) {
		t.Fatal("clearRestartState (StopServers/re-enable) must reset breaker")
	}
	// Healthy >60s resets the failure count.
	mgr.recordStartFailure(key)
	mgr.recordStartFailure(key)
	mgr.stateMu.Lock()
	mgr.restarts[key].lastStart = time.Now().Add(-61 * time.Second)
	mgr.stateMu.Unlock()
	mgr.recordStartFailure(key)
	mgr.stateMu.Lock()
	n := len(mgr.restarts[key].failures)
	mgr.stateMu.Unlock()
	if n != 1 {
		t.Fatalf("failures after healthy>60s reset = %d, want 1", n)
	}
}

func TestLookPathNegativeCache(t *testing.T) {
	mgr, ft, _ := s2NewManager(t, s2Script{})
	for range 5 {
		if mgr.lookPathOK("missing-cmd") {
			t.Fatal("missing-cmd must not be found")
		}
	}
	if got := ft.lookCount("missing-cmd"); got != 1 {
		t.Fatalf("LookPath calls for missing cmd = %d, want 1 (60s negative cache)", got)
	}
	// A different command (e.g. after CommandOverride change) is a fresh lookup.
	if !mgr.lookPathOK("gopls") {
		t.Fatal("gopls fake must be found")
	}
	if !mgr.lookPathOK("gopls") {
		t.Fatal("gopls fake must be found again")
	}
	if got := ft.lookCount("gopls"); got != 2 {
		t.Fatalf("positive LookPath results must not be cached negatively: calls=%d want 2", got)
	}
	// Expired negative entry re-probes.
	mgr.stateMu.Lock()
	mgr.lookMissing["missing-cmd"] = time.Now().Add(-time.Second)
	mgr.stateMu.Unlock()
	_ = mgr.lookPathOK("missing-cmd")
	if got := ft.lookCount("missing-cmd"); got != 2 {
		t.Fatalf("LookPath calls after cache expiry = %d, want 2", got)
	}
	// StopServers clears the cache (via clearRestartState path).
	mgr.clearRestartState()
	_ = mgr.lookPathOK("missing-cmd")
	if got := ft.lookCount("missing-cmd"); got != 3 {
		t.Fatalf("LookPath calls after clear = %d, want 3", got)
	}
}

// ---------- 4. DocumentSymbols both shapes ----------

func TestParseDocumentSymbolsBothShapes(t *testing.T) {
	hier := json.RawMessage(`[{"name":"Outer","kind":12,"range":{"start":{"line":2,"character":0},"end":{"line":9,"character":1}},"children":[{"name":"Inner","kind":6,"range":{"start":{"line":4,"character":2},"end":{"line":6,"character":3}}}]}]`)
	out, err := parseDocumentSymbols(hier, "utf-16")
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 || out[0].Name != "Outer" || out[0].Line != 2 || out[0].EndLine != 9 ||
		out[1].Name != "Inner" || out[1].Line != 4 || out[1].Character != 2 || out[1].Depth != 1 {
		t.Fatalf("hierarchical = %+v", out)
	}
	flatRes := json.RawMessage(`[{"name":"FlatA","kind":6,"location":{"uri":"file:///x.go","range":{"start":{"line":7,"character":3},"end":{"line":7,"character":9}}}},{"name":"FlatB","kind":12,"location":{"uri":"file:///x.go","range":{"start":{"line":11,"character":1},"end":{"line":15,"character":2}}}}]`)
	out, err = parseDocumentSymbols(flatRes, "utf-8")
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 || out[0].Name != "FlatA" || out[0].Line != 7 || out[0].Character != 3 || out[0].EndLine != 7 ||
		out[1].Name != "FlatB" || out[1].Line != 11 || out[1].EndLine != 15 {
		t.Fatalf("flat SymbolInformation = %+v, want real non-zero ranges", out)
	}
}

// ---------- 5. textDocumentSync kinds + didOpen before requests ----------

func TestParseSyncKindShapes(t *testing.T) {
	cases := map[string]int{
		`{"capabilities":{"textDocumentSync":1}}`:                             1,
		`{"capabilities":{"textDocumentSync":2}}`:                             2,
		`{"capabilities":{"textDocumentSync":0}}`:                             0,
		`{"capabilities":{"textDocumentSync":{"openClose":true,"change":2}}}`: 2,
		`{"capabilities":{"textDocumentSync":{"openClose":true,"change":1}}}`: 1,
		`{"capabilities":{"textDocumentSync":{"openClose":true,"change":0}}}`: 0,
		`{"capabilities":{}}`:                      1,
		`{"capabilities":{"textDocumentSync":99}}`: 1,
		`garbage`: 1,
	}
	for raw, want := range cases {
		if _, got, _, _ := parseInitCapabilities(json.RawMessage(raw)); got != want {
			t.Errorf("parseSyncKind(%s) = %d, want %d", raw, got, want)
		}
	}
}

func s2DidChangeChange(t *testing.T, mgr *Manager, ft *s2Transport, doc *s2Doc, wantIncremental bool) {
	t.Helper()
	mgr.syncOnce() // start + didOpen
	s2WaitFor(t, "didOpen", func() bool { return ft.lastProc() != nil && ft.lastProc().count("textDocument/didOpen") == 1 })
	// Edit one line, force an immediate sync pass.
	end := doc.buf.Snapshot().Len()
	doc.buf.Edit(editor.Edit{Start: end, End: end, Text: "func added() {}\n"})
	mgr.RequestSync(doc.uri)
	mgr.syncOnce()
	proc := ft.lastProc()
	s2WaitFor(t, "didChange", func() bool { return proc.count("textDocument/didChange") == 1 })
	rec, _ := proc.find("textDocument/didChange")
	var params struct {
		ContentChanges []map[string]any `json:"contentChanges"`
	}
	if err := json.Unmarshal(rec.Params, &params); err != nil {
		t.Fatal(err)
	}
	if len(params.ContentChanges) != 1 {
		t.Fatalf("contentChanges = %v", params.ContentChanges)
	}
	ch := params.ContentChanges[0]
	_, hasRange := ch["range"]
	if wantIncremental && !hasRange {
		t.Fatalf("syncKind=2 must send range edit, got %v", ch)
	}
	if !wantIncremental && hasRange {
		t.Fatalf("syncKind=Full must send full text without range, got %v", ch)
	}
	if !wantIncremental {
		text, _ := ch["text"].(string)
		if !strings.Contains(text, "func added() {}") || !strings.Contains(text, "package x") {
			t.Fatalf("full change text = %q, want whole document", text)
		}
	}
}

func TestSyncKindFullSendsFullText(t *testing.T) {
	mgr, ft, doc := s2NewManager(t, s2Script{syncKindRaw: `1`})
	defer mgr.Close()
	s2DidChangeChange(t, mgr, ft, doc, false)
}

func TestSyncKindIncrementalSendsRange(t *testing.T) {
	mgr, ft, doc := s2NewManager(t, s2Script{syncKindRaw: `{"openClose":true,"change":2}`})
	defer mgr.Close()
	s2DidChangeChange(t, mgr, ft, doc, true)
}

func TestSyncKindNoneSkipsDidChange(t *testing.T) {
	mgr, ft, doc := s2NewManager(t, s2Script{syncKindRaw: `0`})
	defer mgr.Close()
	mgr.syncOnce()
	s2WaitFor(t, "didOpen", func() bool { return ft.lastProc() != nil && ft.lastProc().count("textDocument/didOpen") == 1 })
	end := doc.buf.Snapshot().Len()
	doc.buf.Edit(editor.Edit{Start: end, End: end, Text: "func added() {}\n"})
	version := doc.buf.Snapshot().Version()
	mgr.RequestSync(doc.uri)
	mgr.syncOnce()
	time.Sleep(200 * time.Millisecond)
	if got := ft.lastProc().count("textDocument/didChange"); got != 0 {
		t.Fatalf("syncKind=None sent %d didChange, want 0", got)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if !mgr.WaitSynced(ctx, doc.uri, version) {
		t.Fatal("WaitSynced must succeed for syncKind=None (sent markers advanced)")
	}
}

func TestDidOpenBeforeFirstRequest(t *testing.T) {
	mgr, ft, doc := s2NewManager(t, s2Script{})
	defer mgr.Close()
	// No syncOnce: Hover itself must didOpen first.
	text, _, _, ok := mgr.Hover(context.Background(), doc.uri, 0)
	if !ok || !strings.Contains(text, "hello-hover") {
		t.Fatalf("hover ok=%v text=%q", ok, text)
	}
	proc := ft.lastProc()
	recs := proc.methods()
	openIdx, hoverIdx := -1, -1
	for i, r := range recs {
		if r.Method == "textDocument/didOpen" && openIdx < 0 {
			openIdx = i
		}
		if r.Method == "textDocument/hover" && hoverIdx < 0 {
			hoverIdx = i
		}
	}
	if openIdx < 0 || hoverIdx < 0 || openIdx > hoverIdx {
		t.Fatalf("order didOpen=%d hover=%d recs=%v, want didOpen before hover", openIdx, hoverIdx, recs)
	}
	// DocumentSymbols also goes through serverForURI (second manager: no sync tick either).
	mgr2, ft2, doc2 := s2NewManager(t, s2Script{symbolReply: `[]`})
	defer mgr2.Close()
	if _, err := mgr2.DocumentSymbols(context.Background(), doc2.uri); err != nil {
		t.Fatal(err)
	}
	recs2 := ft2.lastProc().methods()
	openIdx, symIdx := -1, -1
	for i, r := range recs2 {
		if r.Method == "textDocument/didOpen" && openIdx < 0 {
			openIdx = i
		}
		if r.Method == "textDocument/documentSymbol" && symIdx < 0 {
			symIdx = i
		}
	}
	if openIdx < 0 || symIdx < 0 || openIdx > symIdx {
		t.Fatalf("order didOpen=%d documentSymbol=%d recs=%v", openIdx, symIdx, recs2)
	}
}

// ---------- 7. convert / offset / WaitSynced / workspace edit ----------

func TestInvalidUTF8Conversions(t *testing.T) {
	// Each invalid byte is one UTF-16 unit and one byte.
	line := "\xff\xfeabc"
	for byteCol, want := range map[int]int{0: 0, 1: 1, 2: 2, 3: 3, 5: 5, 999: 5} {
		if got := ByteColToUTF16(line, byteCol); got != want {
			t.Errorf("ByteColToUTF16(invalid, %d) = %d, want %d", byteCol, got, want)
		}
	}
	for u16, want := range map[int]int{0: 0, 1: 1, 2: 2, 3: 3, 5: 5, 999: 5} {
		if got := UTF16ColToByteCol(line, u16); got != want {
			t.Errorf("UTF16ColToByteCol(invalid, %d) = %d, want %d", u16, got, want)
		}
	}
	mixed := "a\xffb"
	if got := ByteColToUTF16(mixed, 2); got != 2 {
		t.Errorf("ByteColToUTF16(mixed,2)=%d want 2", got)
	}
	if got := UTF16ColToByteCol(mixed, 2); got != 2 {
		t.Errorf("UTF16ColToByteCol(mixed,2)=%d want 2", got)
	}
	if got := UTF16ColToByteCol(mixed, 3); got != 3 {
		t.Errorf("UTF16ColToByteCol(mixed,3)=%d want 3", got)
	}
	if _, size := firstRune("\xffx"); size != 1 {
		t.Errorf("firstRune(invalid) size=%d want 1", size)
	}
	if _, size := firstRune("éx"); size != 2 {
		t.Errorf("firstRune(é) size=%d want 2", size)
	}
}

func TestOffsetFromLSPPosNegativeLine(t *testing.T) {
	snap := editor.NewBuffer("ab\ncd\nef").Snapshot()
	if got := offsetFromLSPPos(snap, lspPosition{Line: -3, Character: 1}, "utf-8"); got != 1 {
		t.Fatalf("negative line offset = %d, want 1 (line 0 col 1)", got)
	}
	if got := offsetFromLSPPos(snap, lspPosition{Line: 999, Character: 1}, "utf-8"); got != 7 {
		t.Fatalf("overflow line offset = %d, want 7 (last line col 1)", got)
	}
	if got := offsetFromLSPPos(snap, lspPosition{Line: 1, Character: 2}, "utf-8"); got != 5 {
		t.Fatalf("normal offset = %d, want 5", got)
	}
}

func TestWaitSyncedSentVersionAhead(t *testing.T) {
	mgr, _, doc := s2NewManager(t, s2Script{})
	mgr.mu.Lock()
	td := mgr.docs[doc.uri]
	td.opened = true
	td.sentVersion = 5
	mgr.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if !mgr.WaitSynced(ctx, doc.uri, 3) {
		t.Fatal("WaitSynced must succeed when sentVersion (5) >= version (3)")
	}
	if !mgr.WaitSynced(ctx, doc.uri, 5) {
		t.Fatal("WaitSynced must succeed at equal version")
	}
}

func TestParseWorkspaceEditFiltersURIBeforeVersion(t *testing.T) {
	res := json.RawMessage(`{"documentChanges":[
		{"textDocument":{"uri":"file:///other.go","version":99},"edits":[{"range":{"start":{"line":0,"character":0},"end":{"line":0,"character":1}},"newText":"X"}]},
		{"textDocument":{"uri":"file:///target.go","version":3},"edits":[{"range":{"start":{"line":1,"character":0},"end":{"line":1,"character":2}},"newText":"Y"}]}
	]}`)
	out, stats, err := parseWorkspaceEditFiltered(res, "utf-16", "file:///target.go", 3, true)
	if err != nil {
		t.Fatal(err)
	}
	if stats.VersionMismatch {
		t.Fatalf("unrelated doc version must not reject: stats=%+v", stats)
	}
	if stats.DroppedOtherDoc != 1 || len(out) != 1 || out[0].URI != "file:///target.go" || out[0].NewText != "Y" {
		t.Fatalf("out=%+v stats=%+v, want only target edit, dropped=1", out, stats)
	}
	// Target-doc version mismatch still rejects the whole edit.
	res2 := json.RawMessage(`{"documentChanges":[{"textDocument":{"uri":"file:///target.go","version":9},"edits":[{"range":{"start":{"line":0,"character":0},"end":{"line":0,"character":1}},"newText":"Z"}]}]}`)
	out, stats, err = parseWorkspaceEditFiltered(res2, "utf-16", "file:///target.go", 3, true)
	if err != nil {
		t.Fatal(err)
	}
	if !stats.VersionMismatch || len(out) != 0 {
		t.Fatalf("target mismatch: out=%+v stats=%+v, want rejected", out, stats)
	}
}

// ---------- 6. concurrency (panic under old unlocked reads) ----------

func TestConcurrentUntrackDidSaveExit(t *testing.T) {
	mgr, ft, doc := s2NewManager(t, s2Script{})
	if _, s := mgr.serverForURI(doc.uri); s == nil {
		t.Fatal("server did not start")
	}
	var wg sync.WaitGroup
	for i := 0; i < 24; i++ {
		wg.Add(3)
		go func() { defer wg.Done(); mgr.DidSave(doc.uri) }()
		go func() { defer wg.Done(); mgr.Untrack(doc.uri) }()
		go func() {
			defer wg.Done()
			// Simulate the server-exit goroutine clearing td.server.
			mgr.mu.Lock()
			if td := mgr.docs[doc.uri]; td != nil {
				td.server = nil
				td.opened = false
			}
			mgr.mu.Unlock()
			if p := ft.lastProc(); p != nil {
				p.kill()
			}
		}()
	}
	wg.Wait()
	// Re-track + DidSave on a doc whose server vanished must not panic.
	mgr.Track(doc)
	mgr.DidSave(doc.uri)
	mgr.Close()
}
