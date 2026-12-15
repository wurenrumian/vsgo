package app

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

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/bg"
	"vsgo/internal/buffers"
	"vsgo/internal/lsp"
	"vsgo/internal/transport"
)

// ---------- slow fake LSP server over pipes ----------

type slowLSPTransport struct {
	transport.Transport
	gate       chan struct{} // non-nil: hover/completion/nav replies wait for it
	locURI     string
	failMethod string

	mu    sync.Mutex
	calls []string
	proc  *slowLSPServer
}

type slowLSPServer struct {
	t    *slowLSPTransport
	w    io.Writer
	wmu  sync.Mutex
	done chan struct{}
	once sync.Once
}

func (t *slowLSPTransport) LookPath(name string) bool { return name == "gopls" }

func (t *slowLSPTransport) saw(method string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, m := range t.calls {
		if m == method {
			return true
		}
	}
	return false
}

func (t *slowLSPTransport) setFail(method string) {
	t.mu.Lock()
	t.failMethod = method
	t.mu.Unlock()
}

func (t *slowLSPTransport) Launch(ctx context.Context, dirRel, name string, args ...string) (io.WriteCloser, io.Reader, func() error, error) {
	clientR, serverW := io.Pipe()
	serverR, clientW := io.Pipe()
	p := &slowLSPServer{t: t, w: serverW, done: make(chan struct{})}
	t.mu.Lock()
	t.proc = p
	t.mu.Unlock()
	go p.serve(serverR)
	wait := func() error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-p.done:
			_ = serverW.Close()
			return nil
		}
	}
	return clientW, clientR, wait, nil
}

func (p *slowLSPServer) writeFrame(m map[string]any) {
	payload, err := json.Marshal(m)
	if err != nil {
		return
	}
	p.wmu.Lock()
	defer p.wmu.Unlock()
	fmt.Fprintf(p.w, "Content-Length: %d\r\n\r\n", len(payload))
	_, _ = p.w.Write(payload)
}

func (p *slowLSPServer) reply(id json.RawMessage, result string) {
	p.writeFrame(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  json.RawMessage(result),
	})
}

func (p *slowLSPServer) serve(r io.Reader) {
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
		var msg struct {
			Method string          `json:"method"`
			ID     json.RawMessage `json:"id"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(payload, &msg) != nil {
			continue
		}
		p.t.mu.Lock()
		p.t.calls = append(p.t.calls, msg.Method)
		p.t.mu.Unlock()
		if msg.Method == "exit" {
			p.once.Do(func() { close(p.done) })
			return
		}
		if len(msg.ID) == 0 {
			continue // notification ($/cancelRequest, didOpen, ...)
		}
		id := append(json.RawMessage(nil), msg.ID...)
		switch msg.Method {
		case "initialize":
			p.reply(id, `{"capabilities":{"positionEncoding":"utf-16","textDocumentSync":1,"hoverProvider":true,"definitionProvider":true,"referencesProvider":true,"completionProvider":{},"typeDefinitionProvider":true,"implementationProvider":true}}`)
		case "shutdown":
			p.reply(id, `null`)
		case "textDocument/documentSymbol":
			p.reply(id, `null`)
		case "textDocument/hover", "textDocument/completion", "textDocument/definition", "textDocument/references":
			method := msg.Method
			p.t.mu.Lock()
			fail := p.t.failMethod == method
			p.t.mu.Unlock()
			go func() {
				if fail {
					p.writeFrame(map[string]any{
						"jsonrpc": "2.0",
						"id":      id,
						"error":   map[string]any{"code": -32603, "message": "fake request exploded"},
					})
					return
				}
				if p.t.gate != nil {
					select {
					case <-p.t.gate:
					case <-p.done:
						return
					}
				}
				switch method {
				case "textDocument/hover":
					p.reply(id, `{"contents":{"kind":"plaintext","value":"slow-lsp-hover"}}`)
				case "textDocument/completion":
					p.reply(id, `{"isIncomplete":false,"items":[{"label":"slowItem"}]}`)
				case "textDocument/definition":
					p.reply(id, fmt.Sprintf(`[{"uri":%q,"range":{"start":{"line":2,"character":5},"end":{"line":2,"character":11}}}]`, p.t.locURI))
				case "textDocument/references":
					p.reply(id, fmt.Sprintf(`[{"uri":%q,"range":{"start":{"line":2,"character":5},"end":{"line":2,"character":11}}},{"uri":%q,"range":{"start":{"line":4,"character":20},"end":{"line":4,"character":26}}}]`, p.t.locURI, p.t.locURI))
				}
			}()
		default:
			p.reply(id, `null`)
		}
	}
}

// ---------- fixture ----------

const lspCancelSrc = "package main\n\nfunc helper() int { return 1 }\n\nfunc main() { _ = helper() }\n"

func setupSlowLSPApp(t *testing.T, gate chan struct{}) (*App, *ui.Tester, *buffers.Doc, *editor.State, *slowLSPTransport) {
	t.Helper()
	a, tt, _ := openBatch20App(t, map[string]string{"main.go": lspCancelSrc})
	fake := &slowLSPTransport{Transport: a.proj.T, gate: gate, locURI: a.proj.T.RelURI("main.go")}
	mgr := lsp.NewManager(fake)
	t.Cleanup(mgr.Close)
	a.lspm = mgr
	d := a.openRel("main.go", nil, false)
	if d == nil {
		t.Fatal("main.go did not open")
	}
	st := a.focusedEditorStateFor(d)
	if st == nil {
		st = d.State
	}
	if st == nil || st.OnHover == nil || st.OnCompletion == nil {
		t.Fatal("editor state not LSP-wired")
	}
	return a, tt, d, st, fake
}

func lspPosAt(src string, off int) editor.Pos {
	line := strings.Count(src[:off], "\n")
	last := strings.LastIndex(src[:off], "\n")
	return editor.Pos{Line: line, Col: off - last - 1}
}

func waitForSlowCall(t *testing.T, fake *slowLSPTransport, method string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if fake.saw(method) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("server never received %s (calls=%v)", method, fake.calls)
}

// waitLSPSettled advances the tester until the postRun callback for
// st's request ran (its cancel entry is released by endLSPRequest).
func waitLSPSettled(t *testing.T, tt *ui.Tester, a *App, st *editor.State) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		tt.Advance(20 * time.Millisecond)
		if _, ok := a.lspCancels[st]; !ok {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("LSP request callback never ran")
}

func pollCond(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", what)
}

// ---------- generation bookkeeping (no server round-trip) ----------

func TestLSPRequestGenerationStaleRules(t *testing.T) {
	a, _, d, st, _ := setupSlowLSPApp(t, nil)
	off := strings.Index(lspCancelSrc, "helper()") + len("helper")

	st.GoTo(lspPosAt(lspCancelSrc, off))
	req1, ctx1 := a.beginLSPRequest(st, d, off, context.Background(), time.Minute, true)
	if !a.lspRequestCurrent(req1) {
		t.Fatal("fresh request should be current")
	}
	req2, _ := a.beginLSPRequest(st, d, off, context.Background(), time.Minute, true)
	if a.lspRequestCurrent(req1) {
		t.Fatal("superseded request should be stale")
	}
	if ctx1.Err() == nil {
		t.Fatal("superseded request ctx should be cancelled")
	}
	if !a.lspRequestCurrent(req2) {
		t.Fatal("newest request should be current")
	}

	// Buffer edit invalidates.
	req3, _ := a.beginLSPRequest(st, d, off, context.Background(), time.Minute, true)
	d.Buffer.Edit(editor.Edit{Start: len(lspCancelSrc), End: len(lspCancelSrc), Text: "//typed\n"})
	if a.lspRequestCurrent(req3) {
		t.Fatal("request should be stale after buffer edit")
	}

	// Caret move invalidates a caret-checked request.
	req4, _ := a.beginLSPRequest(st, d, off, context.Background(), time.Minute, true)
	st.GoTo(editor.Pos{Line: 0, Col: 0})
	if a.lspRequestCurrent(req4) {
		t.Fatal("caret-checked request should be stale after caret move")
	}
	if req4.checkCursor == false {
		t.Fatal("test setup: req4 should check cursor")
	}

	// Pointer-hover style request (no caret check) survives the
	// same move but not forget.
	req5, ctx5 := a.beginLSPRequest(st, d, off, context.Background(), time.Minute, false)
	if !a.lspRequestCurrent(req5) {
		t.Fatal("unchecked request should survive caret move")
	}
	a.forgetLSPState(st)
	if a.lspRequestCurrent(req5) {
		t.Fatal("forgotten request should be stale")
	}
	if ctx5.Err() == nil {
		t.Fatal("forgotten request ctx should be cancelled")
	}
	if _, ok := a.lspSeq[st]; ok {
		t.Fatal("forgetLSPState should drop the seq entry")
	}

	// Rekey (rel change) invalidates.
	req6, _ := a.beginLSPRequest(st, d, off, context.Background(), time.Minute, false)
	d.Rel = "renamed.go"
	stale := !a.lspRequestCurrent(req6)
	d.Rel = "main.go"
	if !stale {
		t.Fatal("request should be stale after rekey")
	}
	a.endLSPRequest(req6)
}

// ---------- hover ----------

func TestHoverResultShowsWhenCurrent(t *testing.T) {
	a, tt, _, st, fake := setupSlowLSPApp(t, nil)
	off := strings.LastIndex(lspCancelSrc, "helper()") + 2
	st.OnHover(editor.HoverRequest{Offset: off})
	waitForSlowCall(t, fake, "textDocument/hover")
	pollCond(t, "hover text", func() bool {
		tt.Advance(20 * time.Millisecond)
		return tt.HasText("slow-lsp-hover")
	})
	if a.errorCount() != 0 {
		t.Fatalf("successful hover recorded errors: %+v", a.errorEntries.Peek())
	}
}

func TestHoverStaleAfterEditDropped(t *testing.T) {
	a, tt, d, st, fake := setupSlowLSPApp(t, make(chan struct{}))
	off := strings.LastIndex(lspCancelSrc, "helper()") + 2
	st.OnHover(editor.HoverRequest{Offset: off})
	waitForSlowCall(t, fake, "textDocument/hover")
	d.Buffer.Edit(editor.Edit{Start: len(lspCancelSrc), End: len(lspCancelSrc), Text: "//typed\n"})
	close(fake.gate)
	waitLSPSettled(t, tt, a, st)
	if tt.HasText("slow-lsp-hover") {
		t.Fatal("stale hover was shown after buffer edit")
	}
}

// ---------- completion ----------

func completionTestOffset() int {
	// Caret right after "= " on the call line: empty prefix word.
	return strings.Index(lspCancelSrc, "_ = ") + len("_ = ")
}

func TestCompletionShowsWhenCurrent(t *testing.T) {
	a, tt, _, st, fake := setupSlowLSPApp(t, nil)
	off := completionTestOffset()
	st.GoTo(lspPosAt(lspCancelSrc, off))
	st.OnCompletion(editor.CompletionRequest{Offset: off})
	waitForSlowCall(t, fake, "textDocument/completion")
	pollCond(t, "completion item", func() bool {
		tt.Advance(20 * time.Millisecond)
		return tt.HasText("slowItem")
	})
	if a.errorCount() != 0 {
		t.Fatalf("successful completion recorded errors: %+v", a.errorEntries.Peek())
	}
}

func TestCompletionStaleAfterCaretMoveDropped(t *testing.T) {
	a, tt, _, st, fake := setupSlowLSPApp(t, make(chan struct{}))
	off := completionTestOffset()
	st.GoTo(lspPosAt(lspCancelSrc, off))
	st.OnCompletion(editor.CompletionRequest{Offset: off})
	waitForSlowCall(t, fake, "textDocument/completion")
	st.GoTo(editor.Pos{Line: 0, Col: 0})
	close(fake.gate)
	waitLSPSettled(t, tt, a, st)
	if tt.HasText("slowItem") {
		t.Fatal("stale completion was shown after caret move")
	}
}

// ---------- definition / references ----------

func TestDefinitionJumpsWhenCurrent(t *testing.T) {
	a, tt, d, st, fake := setupSlowLSPApp(t, nil)
	off := strings.LastIndex(lspCancelSrc, "helper()") + 2
	a.gotoDefinition(d, off)
	waitForSlowCall(t, fake, "textDocument/definition")
	pollCond(t, "caret at definition line", func() bool {
		tt.Advance(20 * time.Millisecond)
		return st.CursorPos().Line == 2
	})
}

func TestDefinitionStaleAfterEditNoJump(t *testing.T) {
	a, tt, d, st, fake := setupSlowLSPApp(t, make(chan struct{}))
	off := strings.LastIndex(lspCancelSrc, "helper()") + 2
	before := st.CursorPos()
	a.gotoDefinition(d, off)
	waitForSlowCall(t, fake, "textDocument/definition")
	d.Buffer.Edit(editor.Edit{Start: len(lspCancelSrc), End: len(lspCancelSrc), Text: "//typed\n"})
	close(fake.gate)
	waitLSPSettled(t, tt, a, st)
	if got := st.CursorPos(); got != before {
		t.Fatalf("stale definition moved caret: before=%+v after=%+v", before, got)
	}
	if a.pickerOpen.Peek() {
		t.Fatal("stale definition opened the picker")
	}
}

func TestReferencesPickerWhenCurrent(t *testing.T) {
	a, tt, d, _, fake := setupSlowLSPApp(t, nil)
	off := strings.LastIndex(lspCancelSrc, "helper()") + 2
	a.findReferences(d, off)
	waitForSlowCall(t, fake, "textDocument/references")
	pollCond(t, "references panel", func() bool {
		tt.Advance(20 * time.Millisecond)
		return a.showRefs.Peek() && len(a.refsItems.Peek()) > 0
	})
}

func TestReferencesStaleAfterEditNoPicker(t *testing.T) {
	a, tt, d, st, fake := setupSlowLSPApp(t, make(chan struct{}))
	off := strings.LastIndex(lspCancelSrc, "helper()") + 2
	a.findReferences(d, off)
	waitForSlowCall(t, fake, "textDocument/references")
	d.Buffer.Edit(editor.Edit{Start: len(lspCancelSrc), End: len(lspCancelSrc), Text: "//typed\n"})
	close(fake.gate)
	waitLSPSettled(t, tt, a, st)
	if a.showRefs.Peek() || a.pickerOpen.Peek() {
		t.Fatal("stale references opened the panel or picker")
	}
}

// ---------- timeout against a server that never answers ----------

func TestSlowLSPHoverTimeoutRecordsDiag(t *testing.T) {
	a, tt, _, st, fake := setupSlowLSPApp(t, make(chan struct{}))
	defer close(fake.gate)

	old := lspHoverTimeout
	lspHoverTimeout = 60 * time.Millisecond
	defer func() { lspHoverTimeout = old }()

	var mu sync.Mutex
	var msgs []string
	a.toast = func(s string) {
		mu.Lock()
		msgs = append(msgs, s)
		mu.Unlock()
	}
	baseline := bg.Running()
	start := time.Now()
	off := strings.LastIndex(lspCancelSrc, "helper()") + 2
	st.OnHover(editor.HoverRequest{Offset: off})
	waitForSlowCall(t, fake, "textDocument/hover")
	waitLSPSettled(t, tt, a, st)
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("hover did not settle promptly after timeout: %v", elapsed)
	}
	// The client must have cancelled the in-flight call.
	pollCond(t, "$/cancelRequest", func() bool { return fake.saw("$/cancelRequest") })
	// Background goroutine returns to baseline.
	pollCond(t, "bg.Running back to baseline", func() bool { return bg.Running() <= baseline })
	if tt.HasText("slow-lsp-hover") {
		t.Fatal("timed-out hover was shown")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(msgs) != 0 {
		t.Fatalf("timeout produced toasts: %q", msgs)
	}
	if a.errorCount() != 1 {
		t.Fatalf("timeout diag entries = %+v, want one timeout entry", a.errorEntries.Peek())
	}
	e := a.errorEntries.Peek()[0]
	if !strings.HasPrefix(e.Msg, "lsp hover: timeout: context deadline exceeded (") {
		t.Fatalf("timeout summary = %q", e.Msg)
	}
	if e.Detail != "context deadline exceeded" || !strings.Contains(formatErrorEntry(e), "\ncontext deadline exceeded") {
		t.Fatalf("timeout copy detail missing: entry=%+v copy=%q", e, formatErrorEntry(e))
	}
}

func TestLSPCompletionTimeoutRecordsDiag(t *testing.T) {
	a, tt, _, st, fake := setupSlowLSPApp(t, make(chan struct{}))
	defer close(fake.gate)

	old := lspCompletionTimeout
	lspCompletionTimeout = 60 * time.Millisecond
	defer func() { lspCompletionTimeout = old }()

	var mu sync.Mutex
	var msgs []string
	a.toast = func(s string) {
		mu.Lock()
		msgs = append(msgs, s)
		mu.Unlock()
	}
	off := completionTestOffset()
	st.GoTo(lspPosAt(lspCancelSrc, off))
	st.OnCompletion(editor.CompletionRequest{Offset: off})
	waitForSlowCall(t, fake, "textDocument/completion")
	waitLSPSettled(t, tt, a, st)
	if a.errorCount() != 1 {
		t.Fatalf("completion timeout entries = %+v, want one", a.errorEntries.Peek())
	}
	e := a.errorEntries.Peek()[0]
	if !strings.HasPrefix(e.Msg, "lsp completion: timeout:") || !strings.Contains(e.Msg, "context deadline exceeded") {
		t.Fatalf("completion timeout summary = %q", e.Msg)
	}
	if e.Detail == "" || !strings.Contains(formatErrorEntry(e), e.Detail) {
		t.Fatalf("completion timeout copy missing detail: %+v", e)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(msgs) != 0 {
		t.Fatalf("completion timeout produced toasts: %q", msgs)
	}
}

func TestLSPDefinitionExecRecordsDiag(t *testing.T) {
	a, tt, d, st, fake := setupSlowLSPApp(t, nil)
	fake.setFail("textDocument/definition")

	var mu sync.Mutex
	var msgs []string
	a.toast = func(s string) {
		mu.Lock()
		msgs = append(msgs, s)
		mu.Unlock()
	}
	off := strings.LastIndex(lspCancelSrc, "helper()") + 2
	a.gotoDefinition(d, off)
	waitForSlowCall(t, fake, "textDocument/definition")
	waitLSPSettled(t, tt, a, st)
	if a.errorCount() != 1 {
		t.Fatalf("definition exec entries = %+v, want one", a.errorEntries.Peek())
	}
	e := a.errorEntries.Peek()[0]
	if !strings.HasPrefix(e.Msg, "lsp definition: exec:") {
		t.Fatalf("definition exec summary = %q", e.Msg)
	}
	if cp := formatErrorEntry(e); !strings.Contains(cp, "fake request exploded") {
		t.Fatalf("definition exec copy missing detail: %q", cp)
	}
	mu.Lock()
	defer mu.Unlock()
	found := false
	for _, m := range msgs {
		if strings.HasPrefix(m, "definition: ") && strings.Contains(m, "fake request exploded") {
			found = true
		}
	}
	if !found {
		t.Fatalf("toasts = %q, want definition exec toast", msgs)
	}
}
