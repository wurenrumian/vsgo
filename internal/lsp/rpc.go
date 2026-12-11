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
)

// Minimal JSON-RPC over LSP framing (Content-Length headers). One client
// per language-server process; the read loop runs in its own goroutine and
// dispatches responses, notifications and server->client requests.

type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *rpcError) Error() string { return fmt.Sprintf("lsp error %d: %s", e.Code, e.Message) }

// maxRPCMessageBytes bounds a single LSP frame. A corrupt or malicious
// Content-Length must not drive an unbounded allocation.
const maxRPCMessageBytes = 64 << 20

type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// hasID reports whether ID carries a real JSON-RPC id (absent/null are
// notifications). The raw bytes are preserved so string ids (jdtls/lsp4j)
// echo verbatim in replies.
func (m *rpcMessage) hasID() bool {
	return len(m.ID) > 0 && string(m.ID) != "null"
}

type rpcResult struct {
	result json.RawMessage
	err    error
}

type rpcClient struct {
	r io.Reader
	w io.Writer

	writeMu  sync.Mutex
	mu       sync.Mutex
	nextID   int
	pending  map[int]chan rpcResult
	closed   bool
	dead     chan struct{}
	deadOnce sync.Once

	// Set before first use (right after construction, before initialize).
	OnNotify  func(method string, params json.RawMessage)
	OnRequest func(method string, params json.RawMessage) (any, error)
}

func newRPCClient(r io.Reader, w io.Writer) *rpcClient {
	c := &rpcClient{r: r, w: w, pending: map[int]chan rpcResult{}, dead: make(chan struct{})}
	go c.readLoop()
	return c
}

func (c *rpcClient) markDead(err error) {
	c.deadOnce.Do(func() {
		c.mu.Lock()
		c.closed = true
		pending := c.pending
		c.pending = map[int]chan rpcResult{}
		c.mu.Unlock()
		for _, ch := range pending {
			ch <- rpcResult{err: err}
		}
		close(c.dead)
	})
}

func (c *rpcClient) writeMessage(m rpcMessage) error {
	payload, err := json.Marshal(m)
	if err != nil {
		return err
	}
	c.mu.Lock()
	closed := c.closed
	c.mu.Unlock()
	if closed {
		return io.ErrClosedPipe
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if _, err := fmt.Fprintf(c.w, "Content-Length: %d\r\n\r\n", len(payload)); err != nil {
		return err
	}
	_, err = c.w.Write(payload)
	return err
}

func (c *rpcClient) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, io.ErrClosedPipe
	}
	c.nextID++
	id := c.nextID
	ch := make(chan rpcResult, 1)
	c.pending[id] = ch
	c.mu.Unlock()

	if err := c.writeMessage(rpcMessage{JSONRPC: "2.0", ID: json.RawMessage(strconv.Itoa(id)), Method: method, Params: raw}); err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, err
	}
	select {
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		// Best-effort $/cancelRequest.
		_ = c.writeMessage(rpcMessage{JSONRPC: "2.0", Method: "$/cancelRequest", Params: json.RawMessage(fmt.Sprintf(`{"id":%d}`, id))})
		return nil, ctx.Err()
	case res := <-ch:
		return res.result, res.err
	case <-c.dead:
		return nil, io.ErrClosedPipe
	}
}

func (c *rpcClient) Notify(method string, params any) error {
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	return c.writeMessage(rpcMessage{JSONRPC: "2.0", Method: method, Params: raw})
}

func (c *rpcClient) readLoop() {
	br := bufio.NewReader(c.r)
	err := c.readLoopErr(br)
	c.markDead(fmt.Errorf("lsp: connection closed: %w", err))
}

func (c *rpcClient) readLoopErr(br *bufio.Reader) error {
	for {
		contentLength := 0
		for {
			line, err := br.ReadString('\n')
			if err != nil {
				return err
			}
			line = strings.TrimRight(line, "\r\n")
			if line == "" {
				break
			}
			if strings.HasPrefix(strings.ToLower(line), "content-length:") {
				n, perr := strconv.Atoi(strings.TrimSpace(line[len("content-length:"):]))
				if perr != nil {
					return fmt.Errorf("lsp: bad Content-Length %q", line)
				}
				contentLength = n
			}
		}
		if contentLength < 0 || contentLength > maxRPCMessageBytes {
			return fmt.Errorf("lsp: Content-Length %d exceeds limit %d", contentLength, maxRPCMessageBytes)
		}
		if contentLength == 0 {
			continue
		}
		payload := make([]byte, contentLength)
		if _, err := io.ReadFull(br, payload); err != nil {
			return err
		}
		var msg rpcMessage
		if err := json.Unmarshal(payload, &msg); err != nil {
			continue
		}
		switch {
		case msg.Method != "" && msg.hasID(): // request from server
			go c.answerRequest(append(json.RawMessage(nil), msg.ID...), msg.Method, msg.Params)
		case msg.Method != "": // notification
			if c.OnNotify != nil {
				c.OnNotify(msg.Method, msg.Params)
			}
		case msg.hasID(): // response
			id, ok := responseID(msg.ID)
			if !ok {
				continue
			}
			c.mu.Lock()
			ch, ok := c.pending[id]
			if ok {
				delete(c.pending, id)
			}
			c.mu.Unlock()
			if !ok {
				continue
			}
			if msg.Error != nil {
				ch <- rpcResult{err: msg.Error}
			} else {
				ch <- rpcResult{result: msg.Result}
			}
		}
	}
}

// responseID maps a response id (integer, or a numeric string) to the
// pending-call key. Non-numeric string ids never match a client call.
func responseID(raw json.RawMessage) (int, bool) {
	var id int
	if json.Unmarshal(raw, &id) == nil {
		return id, true
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if n, err := strconv.Atoi(s); err == nil {
			return n, true
		}
	}
	return 0, false
}

func (c *rpcClient) answerRequest(id json.RawMessage, method string, params json.RawMessage) {
	var result any
	var err error
	if c.OnRequest != nil {
		result, err = c.OnRequest(method, params)
	}
	msg := rpcMessage{JSONRPC: "2.0", ID: append(json.RawMessage(nil), id...)}
	if err != nil {
		msg.Error = &rpcError{Code: -32603, Message: err.Error()}
	} else {
		raw, merr := json.Marshal(result)
		if merr != nil {
			msg.Error = &rpcError{Code: -32603, Message: merr.Error()}
		} else {
			msg.Result = raw
		}
	}
	_ = c.writeMessage(msg)
}
