package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path"
	"strings"
	"sync/atomic"
	"time"
)

type server struct {
	spec         Spec
	rootURI      string
	client       *rpcClient
	failed       atomic.Bool
	shuttingDown atomic.Bool
	stdin        io.Closer
	done         chan struct{}
	// ctx/cancel own the child process: cancelling kills it (local
	// exec.CommandContext / SSH session) — the force-kill path.
	ctx    context.Context
	cancel context.CancelFunc
	// syncKind is the server's advertised textDocumentSync change
	// kind: 0 None, 1 Full (default), 2 Incremental. Written once
	// during startServer before the server is published.
	syncKind  int
	startedAt time.Time
	// encoding is the negotiated position encoding: "utf-8" when the
	// server accepted it (byte columns = editor columns, conversion is
	// the identity), else "utf-16".
	encoding string
	// Navigation capability presence from the initialize result
	// (typeDefinitionProvider / implementationProvider): a present
	// bool true or any object counts; absent/false/null does not.
	// SourceDefinition has no standard provider field, so it is
	// never gated on these (see navigate).
	hasTypeDefinition bool
	hasImplementation bool
}

// restartState is the per-server-key crash backoff / circuit-breaker
// state (guarded by Manager.stateMu).
type restartState struct {
	failures     []time.Time
	backoffUntil time.Time
	tripped      bool
	lastStart    time.Time
}

// --- crash backoff / circuit breaker + LookPath negative cache ---

func restartBackoff(failures int) time.Duration {
	switch {
	case failures <= 1:
		return 1 * time.Second
	case failures == 2:
		return 2 * time.Second
	case failures == 3:
		return 5 * time.Second
	default:
		return 15 * time.Second
	}
}

func (m *Manager) restartStateFor(key string) *restartState {
	if m.restarts == nil {
		m.restarts = map[string]*restartState{}
	}
	st := m.restarts[key]
	if st == nil {
		st = &restartState{}
		m.restarts[key] = st
	}
	return st
}

// pruneFailures drops failures older than the 2-minute window. Caller holds stateMu.
func pruneFailures(st *restartState, now time.Time) {
	cutoff := now.Add(-2 * time.Minute)
	kept := st.failures[:0]
	for _, f := range st.failures {
		if f.After(cutoff) {
			kept = append(kept, f)
		}
	}
	st.failures = kept
}

func (m *Manager) recordServerStarted(key string, at time.Time) {
	m.stateMu.Lock()
	m.restartStateFor(key).lastStart = at
	m.stateMu.Unlock()
}

// recordStartFailure notes a crash/initialize failure: exponential
// backoff, and >=5 failures within 2 minutes trips the breaker.
func (m *Manager) recordStartFailure(key string) {
	now := time.Now()
	m.stateMu.Lock()
	st := m.restartStateFor(key)
	if !st.lastStart.IsZero() && now.Sub(st.lastStart) > 60*time.Second {
		st.failures = nil
		st.tripped = false
	}
	pruneFailures(st, now)
	st.failures = append(st.failures, now)
	st.backoffUntil = now.Add(restartBackoff(len(st.failures)))
	trippedNow := false
	if len(st.failures) >= 5 && !st.tripped {
		st.tripped = true
		trippedNow = true
	}
	m.stateMu.Unlock()
	if trippedNow {
		m.logf("lsp: %s crashed repeatedly; stopped restarting", key)
	}
}

// canStartServer reports whether a (re)start is allowed now.
func (m *Manager) canStartServer(key string) bool {
	m.stateMu.Lock()
	defer m.stateMu.Unlock()
	st := m.restarts[key]
	if st == nil {
		return true
	}
	if st.tripped {
		return false
	}
	pruneFailures(st, time.Now())
	return !time.Now().Before(st.backoffUntil)
}

func (m *Manager) breakerTripped(key string) bool {
	m.stateMu.Lock()
	defer m.stateMu.Unlock()
	st := m.restarts[key]
	return st != nil && st.tripped
}

// clearRestartState resets the breaker/backoff and the LookPath
// negative cache (StopServers / re-enable are the manual restart).
func (m *Manager) clearRestartState() {
	m.stateMu.Lock()
	m.restarts = nil
	m.lookMissing = nil
	m.stateMu.Unlock()
}

// lookPathOK is transport LookPath with a 60s negative cache keyed by
// the resolved command string (a CommandOverride change therefore
// misses the cache naturally). Positive results are never cached.
func (m *Manager) lookPathOK(command string) bool {
	ttl := m.lookMissTTL
	if ttl == 0 {
		ttl = 60 * time.Second
	}
	m.stateMu.Lock()
	if until, ok := m.lookMissing[command]; ok && time.Now().Before(until) {
		m.stateMu.Unlock()
		return false
	}
	m.stateMu.Unlock()
	if m.t == nil {
		return false
	}
	ok := m.t.LookPath(command)
	if !ok {
		m.stateMu.Lock()
		if m.lookMissing == nil {
			m.lookMissing = map[string]time.Time{}
		}
		m.lookMissing[command] = time.Now().Add(ttl)
		m.stateMu.Unlock()
	}
	return ok
}

// shutdownServer runs the LSP shutdown handshake on s, then forces
// the process down: shutdown Request (1s) -> exit -> close stdin ->
// wait up to 2s -> cancel() (kills local process / SSH session).
func shutdownServer(s *server) {
	if s == nil {
		return
	}
	s.failed.Store(true)
	s.shuttingDown.Store(true)
	if s.client != nil {
		shutCtx, cancel := context.WithTimeout(context.Background(), 1*time.Second)
		_, _ = s.client.Call(shutCtx, "shutdown", nil)
		cancel()
		_ = s.client.Notify("exit", nil)
	}
	if s.stdin != nil {
		_ = s.stdin.Close()
	}
	if s.done != nil {
		select {
		case <-s.done:
		case <-time.After(2 * time.Second):
			if s.cancel != nil {
				s.cancel()
			}
			select {
			case <-s.done:
			case <-time.After(2 * time.Second):
			}
		}
	} else if s.cancel != nil {
		s.cancel()
	}
}

func (m *Manager) commandFor(spec Spec) string {
	if m.CommandOverride != nil {
		if override := m.CommandOverride[spec.Name]; override != "" {
			return override
		}
	}
	return spec.Command
}

// serverForLanguage walks the preference chain for a language and starts
// the first server that exists on the hosting machine.
func (m *Manager) serverForLanguage(languageID, docURI string) *server {
	specs := SpecsForLanguage(languageID)
	for _, spec := range specs {
		if !m.lookPathOK(m.commandFor(spec)) {
			continue
		}
		if s := m.serverFor(spec, docURI); s != nil {
			return s
		}
	}
	if len(specs) > 0 {
		names := make([]string, len(specs))
		for i, s := range specs {
			names[i] = s.Name
		}
		m.logf("lsp: no %s server found on the hosting machine (looked for %s)", languageID, strings.Join(names, ", "))
	}
	return nil
}

// serverFor returns the running server for the document's project root,
// starting it (synchronously, on the sync goroutine) when needed.
func (m *Manager) serverFor(spec Spec, docURI string) *server {
	rootRel, rootURI := m.findRoot(spec, docURI)
	key := spec.Name + "|" + rootURI
	lookup := func() *server {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.closed || m.disabled {
			return nil
		}
		if s, ok := m.servers[key]; ok {
			if !s.failed.Load() {
				return s
			}
			delete(m.servers, key)
		}
		return nil
	}
	if s := lookup(); s != nil {
		return s
	}

	// Single-flight the start: concurrent callers (sync loop plus a
	// hover/completion request) queue here and reuse the first
	// server instead of launching duplicates.
	m.startMu.Lock()
	defer m.startMu.Unlock()
	m.mu.Lock()
	unavailable := m.closed || m.disabled
	m.mu.Unlock()
	if unavailable {
		return nil
	}
	if s := lookup(); s != nil {
		return s
	}
	if !m.canStartServer(key) {
		// Backoff/breaker already logged once in recordStartFailure;
		// stay silent here (this runs on every sync tick).
		return nil
	}
	s := m.startServer(spec, rootRel, rootURI)
	if s == nil {
		return nil
	}
	m.mu.Lock()
	m.servers[key] = s
	m.mu.Unlock()
	return s
}

func (m *Manager) startServer(spec Spec, rootRel, rootURI string) *server {
	command := m.commandFor(spec)
	args := spec.Args
	if spec.NeedsDataDir {
		dataRel := ".vsgo/" + spec.Name + "-data"
		if rootRel != "." {
			dataRel = rootRel + "/" + dataRel
		}
		if err := m.t.MkdirAll(dataRel); err == nil {
			args = append(append([]string{}, args...), "-data", m.t.RelToAbs(dataRel))
		}
	}
	// Per-server cancellable ctx: Launch ties the child process / SSH
	// session to it, so cancel() force-kills a hung server.
	sctx, scancel := context.WithCancel(context.Background())
	key := spec.Name + "|" + rootURI
	stdin, stdout, wait, err := m.t.Launch(sctx, rootRel, command, args...)
	if err != nil {
		scancel()
		m.logf("lsp: starting %s: %v", spec.Name, err)
		m.recordStartFailure(key)
		if m.OnServerState != nil {
			m.OnServerState(spec.Name, false, err)
		}
		return nil
	}
	client := newRPCClient(stdout, stdin)
	s := &server{spec: spec, rootURI: rootURI, client: client, stdin: stdin, done: make(chan struct{}), encoding: "utf-16", ctx: sctx, cancel: scancel, syncKind: 1, startedAt: time.Now()}
	client.OnNotify = func(method string, params json.RawMessage) {
		m.handleNotify(s, method, params)
	}
	client.OnRequest = func(method string, params json.RawMessage) (any, error) {
		return m.handleServerRequest(method, params)
	}

	params := map[string]any{
		"processId": nil,
		"rootUri":   rootURI,
		"capabilities": map[string]any{
			"textDocument": map[string]any{
				"synchronization": map[string]any{"didSave": true},
				"hover":           map[string]any{"contentFormat": []string{"markdown", "plaintext"}},
				"completion": map[string]any{
					"completionItem": map[string]any{"snippetSupport": true},
				},
				// codeActionLiteralSupport advertises the two source
				// kinds the app drives (organize imports, fix all);
				// dataSupport stays off: gopls answers these kinds
				// with a full edit inline, so no resolve round-trip
				// (and no data echo) is needed.
				"codeAction": map[string]any{
					"codeActionLiteralSupport": map[string]any{
						"codeActionKind": map[string]any{
							"valueSet": []string{"source.organizeImports", "source.fixAll"},
						},
					},
				},
				"publishDiagnostics": map[string]any{
					"relatedInformation": true,
				},
				"definition": map[string]any{},
			},
			"general": map[string]any{
				// Prefer UTF-8: columns then match the editor's byte
				// columns exactly and conversion is free. Servers that
				// only offer UTF-16 fall back (still converted).
				"positionEncodings": []string{"utf-8", "utf-16"},
			},
			"window": map[string]any{
				"workDoneProgress": false,
			},
			"workspace": map[string]any{
				// Dynamic registration stays answered with null by
				// handleServerRequest (client/registerCapability);
				// gopls depends on that answer not breaking.
				"didChangeWatchedFiles": map[string]any{"dynamicRegistration": true},
			},
		},
		"workspaceFolders": []map[string]any{{"uri": rootURI, "name": path.Base(rootURI)}},
	}
	if spec.InitOptions != nil {
		params["initializationOptions"] = spec.InitOptions
	}
	initCtx, cancelInit := context.WithTimeout(sctx, 30*time.Second)
	defer cancelInit()
	initResult, err := client.Call(initCtx, "initialize", params)
	if err == nil {
		enc, syncKind, hasType, hasImpl := parseInitCapabilities(initResult)
		if enc != "" {
			s.encoding = enc
		}
		s.syncKind = syncKind
		s.hasTypeDefinition = hasType
		s.hasImplementation = hasImpl
		m.recordServerStarted(key, s.startedAt)
		m.logf("lsp: %s position encoding %s", spec.Name, s.encoding)
	}
	if err != nil {
		m.logf("lsp: %s initialize: %v", spec.Name, err)
		m.recordStartFailure(key)
		scancel()
		_ = stdin.Close()
		go func() { _ = wait() }()
		if m.OnServerState != nil {
			m.OnServerState(spec.Name, false, err)
		}
		return nil
	}
	_ = client.Notify("initialized", map[string]any{})
	go func() {
		_ = wait()
		close(s.done)
		s.failed.Store(true)
		intentional := sctx.Err() != nil || s.shuttingDown.Load()
		m.mu.Lock()
		for _, td := range m.docs {
			if td.server == s {
				td.server = nil
				td.opened = false
				td.sentVersion = 0
			}
		}
		m.mu.Unlock()
		if !intentional {
			m.recordStartFailure(key)
		}
		m.logf("lsp: %s exited", spec.Name)
		if m.OnServerState != nil {
			m.OnServerState(spec.Name, false, fmt.Errorf("%s exited", spec.Name))
		}
	}()
	if m.OnServerState != nil {
		m.OnServerState(spec.Name, true, nil)
	}
	return s
}

// parseInitCapabilities extracts the initialize-result fields the
// manager acts on: the negotiated position encoding plus the
// presence of the typeDefinition / implementation providers. A
// provider counts as present when its key carries bool true or any
// object; absent, false and null count as absent. Pure — unit
// tested without a server.
func parseInitCapabilities(result json.RawMessage) (encoding string, syncKind int, hasTypeDefinition, hasImplementation bool) {
	var parsed struct {
		Capabilities struct {
			PositionEncoding string          `json:"positionEncoding"`
			TextDocumentSync json.RawMessage `json:"textDocumentSync"`
			TypeDefinition   json.RawMessage `json:"typeDefinitionProvider"`
			Implementation   json.RawMessage `json:"implementationProvider"`
		} `json:"capabilities"`
	}
	if json.Unmarshal(result, &parsed) != nil {
		return "", 1, false, false
	}
	return parsed.Capabilities.PositionEncoding,
		parseSyncKind(parsed.Capabilities.TextDocumentSync),
		providerPresent(parsed.Capabilities.TypeDefinition),
		providerPresent(parsed.Capabilities.Implementation)
}

// parseSyncKind reads textDocumentSync in either LSP shape: integer
// 0|1|2, or object {"openClose":..., "change":0|1|2}. Default Full (1).
func parseSyncKind(raw json.RawMessage) int {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return 1
	}
	var n int
	if json.Unmarshal(raw, &n) == nil {
		return clampSyncKind(n)
	}
	var obj struct {
		Change *int `json:"change"`
	}
	if json.Unmarshal(raw, &obj) == nil && obj.Change != nil {
		return clampSyncKind(*obj.Change)
	}
	return 1
}

func clampSyncKind(n int) int {
	if n < 0 || n > 2 {
		return 1
	}
	return n
}

func providerPresent(raw json.RawMessage) bool {
	s := strings.TrimSpace(string(raw))
	return s != "" && s != "null" && s != "false"
}

func (m *Manager) runningServers() []*server {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*server, 0, len(m.servers))
	for _, s := range m.servers {
		if s != nil && s.client != nil {
			out = append(out, s)
		}
	}
	return out
}

// SetDisabled flips the trust gate (T-0065): while disabled no
// server starts (serverFor returns nil, so the sync loop and every
// request path stay idle). Tracked docs are kept, so re-enabling
// lets the sync loop start servers and didOpen them on its next
// pass. Safe to call concurrently with in-flight requests.
func (m *Manager) SetDisabled(disabled bool) {
	m.mu.Lock()
	m.disabled = disabled
	m.mu.Unlock()
	if !disabled {
		m.clearRestartState()
	}
}

// Disabled reports the trust gate state (test seam; production
// reads the bundle flag).
func (m *Manager) Disabled() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.disabled
}

// StopServers shuts every running server down like Close but keeps
// the manager usable: tracked docs forget their server/open state
// so a later SetDisabled(false) reopens them on a fresh server.
// This is the restrict-project path (T-0065): stopping is immediate
// and complete, no "next activation" deferral.
func (m *Manager) StopServers() {
	m.startMu.Lock()
	defer m.startMu.Unlock()
	m.mu.Lock()
	servers := make([]*server, 0, len(m.servers))
	for _, s := range m.servers {
		servers = append(servers, s)
	}
	m.servers = map[string]*server{}
	for _, td := range m.docs {
		td.server = nil
		td.opened = false
		td.sentVersion = 0
		td.sentText = ""
		td.pendingVer = 0
	}
	m.mu.Unlock()
	m.clearRestartState()
	for _, s := range servers {
		shutdownServer(s)
	}
}

// Close shuts every server down (shutdown request, then stdin EOF) and
// waits briefly for each to exit. The caller owns cancelling the
// SyncLoop context.
func (m *Manager) Close() {
	// Wait out any in-flight start so its server lands in the map
	// (and gets shut down below) instead of leaking past Close.
	m.startMu.Lock()
	defer m.startMu.Unlock()
	m.mu.Lock()
	m.closed = true
	servers := make([]*server, 0, len(m.servers))
	for _, s := range m.servers {
		servers = append(servers, s)
	}
	m.servers = map[string]*server{}
	m.mu.Unlock()
	for _, s := range servers {
		shutdownServer(s)
	}
}
