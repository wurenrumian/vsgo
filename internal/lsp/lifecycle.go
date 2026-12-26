package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"vsgo/internal/transport"
)

type server struct {
	spec         Spec
	rootRel      string
	rootURI      string
	client       *rpcClient
	failed       atomic.Bool
	shuttingDown atomic.Bool
	stdin        io.Closer
	done         chan struct{}
	// ctx/cancel own the child: cancel force-kills it (Launch/exec ctx).
	ctx    context.Context
	cancel context.CancelFunc
	// syncKind: advertised change kind 0 None, 1 Full (default), 2 Incremental.
	syncKind  int
	startedAt time.Time
	// encoding: negotiated "utf-8" (identity columns) or "utf-16".
	encoding string
	// Provider presence from initialize (true/object counts); gates
	// typeDefinition/implementation only, never sourceDefinition.
	hasTypeDefinition    bool
	hasImplementation    bool
	hasRangeFormatting   bool
	hasWorkspaceSymbol   bool
	hasDocumentHighlight bool
	completionTriggers   []string
	foldCase             bool
	// watchMu guards watchers: registration id -> dynamic
	// didChangeWatchedFiles watchers (cleared on exit/shutdown).
	watchMu  sync.RWMutex
	watchers map[string][]watchedRegistration
	// cfgMu guards overlaid and cached clangd config/CDB metadata.
	cfgMu        sync.Mutex
	overlaid     map[string]bool
	clangdCfgBy  map[string]cachedClangdCfg
	clangdCDB    []compileCommandEntry
	clangdHasCDB bool
	clangdCDBAt  time.Time
}

// restartState is per-key crash backoff/breaker state (under stateMu).
type restartState struct {
	failures     []time.Time
	backoffUntil time.Time
	tripped      bool
	lastStart    time.Time
}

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

// recordStartFailure: exponential backoff; >=5 failures/2min trips breaker.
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

// clearRestartState resets breaker/backoff, the LookPath negative cache,
// and the cached clangd binary probe.
func (m *Manager) clearRestartState() {
	m.stateMu.Lock()
	m.restarts = nil
	m.lookMissing = nil
	m.stateMu.Unlock()
	m.resetClangdProbe()
	m.clearRootStatCache()
}

// SetCommandOverride replaces the server command overrides safely and
// clears any cached clangd probe result.
func (m *Manager) SetCommandOverride(overrides map[string]string) {
	m.stateMu.Lock()
	if len(overrides) == 0 {
		m.CommandOverride = nil
	} else {
		cp := make(map[string]string, len(overrides))
		maps.Copy(cp, overrides)
		m.CommandOverride = cp
	}
	m.stateMu.Unlock()
	m.resetClangdProbe()
	m.clearRootStatCache()
}

// lookPathOK caches misses 60s by command string; hits are never cached.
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

// shutdownServer: shutdown(1s) -> exit -> close stdin -> wait 2s -> cancel.
// A watchdog closes stdin and cancels the process if the graceful handshake
// wedges on a full stdin pipe.
func shutdownServer(s *server) {
	if s == nil {
		return
	}
	s.clearWatchedRegistrations()
	s.failed.Store(true)
	s.shuttingDown.Store(true)
	if s.client != nil {
		watchdog := time.AfterFunc(1500*time.Millisecond, func() {
			if s.stdin != nil {
				_ = s.stdin.Close()
			}
			if s.cancel != nil {
				s.cancel()
			}
		})
		shutCtx, cancel := context.WithTimeout(context.Background(), 1*time.Second)
		_, _ = s.client.Call(shutCtx, "shutdown", nil)
		cancel()
		_ = s.client.Notify("exit", nil)
		watchdog.Stop()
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
	m.stateMu.Lock()
	var override string
	if m.CommandOverride != nil {
		override = m.CommandOverride[spec.Name]
	}
	m.stateMu.Unlock()
	if override != "" {
		return override
	}
	if spec.Name == "clangd" {
		if best := m.resolveClangdCommand(); best != "" {
			return best
		}
	}
	return spec.Command
}

// serverForLanguage starts the first chain server found on the host.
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

// serverFor returns the running server, starting it synchronously if needed.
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
			s.clearWatchedRegistrations()
			delete(m.servers, key)
		}
		return nil
	}
	if s := lookup(); s != nil {
		return s
	}

	// Per-key single-flight: only a concurrent start of the same
	// spec+root queues here; other languages start in parallel.
	lock := m.startLock(key)
	lock.Lock()
	defer lock.Unlock()
	if s := lookup(); s != nil {
		return s
	}
	if !m.canStartServer(key) {
		return nil
	}
	sctx, scancel, gen, finish, ok := m.beginStart()
	if !ok {
		return nil
	}
	s := m.startServer(sctx, scancel, spec, rootRel, rootURI)
	finish()
	if s == nil {
		return nil
	}
	m.mu.Lock()
	stale := m.closed || gen != m.gen
	if !stale {
		m.servers[key] = s
	}
	m.mu.Unlock()
	if stale {
		// StopServers/Close raced this start: never leave the new
		// server running after the caller cleared the registry.
		go shutdownServer(s)
		return nil
	}
	return s
}

// startLock returns the single-flight mutex for one spec+root key.
func (m *Manager) startLock(key string) *sync.Mutex {
	m.startMu.Lock()
	defer m.startMu.Unlock()
	if m.startLocks == nil {
		m.startLocks = map[string]*sync.Mutex{}
	}
	l := m.startLocks[key]
	if l == nil {
		l = &sync.Mutex{}
		m.startLocks[key] = l
	}
	return l
}

// beginStart derives a cancelable context from the manager lifetime and
// registers its cancel so StopServers can interrupt the in-flight
// initialize. finish unregisters it once the start attempt settles.
func (m *Manager) beginStart() (ctx context.Context, cancel context.CancelFunc, gen uint64, finish func(), ok bool) {
	m.mu.Lock()
	if m.closed || m.disabled {
		m.mu.Unlock()
		return nil, nil, 0, nil, false
	}
	gen = m.gen
	ctx, cancel = context.WithCancel(m.lifeCtx)
	id := m.registerStart(cancel)
	m.mu.Unlock()
	return ctx, cancel, gen, func() { m.unregisterStart(id) }, true
}

func (m *Manager) registerStart(cancel context.CancelFunc) uint64 {
	m.startMu.Lock()
	defer m.startMu.Unlock()
	id := m.nextStart
	m.nextStart++
	if m.startCancels == nil {
		m.startCancels = map[uint64]context.CancelFunc{}
	}
	m.startCancels[id] = cancel
	return id
}

func (m *Manager) unregisterStart(id uint64) {
	m.startMu.Lock()
	delete(m.startCancels, id)
	m.startMu.Unlock()
}

// cancelStarts interrupts every in-flight start; their own failure
// paths then unwind without waiting out the initialize timeout.
func (m *Manager) cancelStarts() {
	m.startMu.Lock()
	cancels := make([]context.CancelFunc, 0, len(m.startCancels))
	for _, c := range m.startCancels {
		cancels = append(cancels, c)
	}
	m.startMu.Unlock()
	for _, c := range cancels {
		c()
	}
}

func (m *Manager) startServer(sctx context.Context, scancel context.CancelFunc, spec Spec, rootRel, rootURI string) *server {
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
	// Launch ties the child to sctx: cancel() force-kills a hung server.
	key := spec.Name + "|" + rootURI
	if m.OnServerStarting != nil {
		m.OnServerStarting(spec.Name)
	}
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
	s := &server{spec: spec, rootRel: rootRel, rootURI: rootURI, client: client, stdin: stdin, done: make(chan struct{}), encoding: "utf-16", ctx: sctx, cancel: scancel, syncKind: 1, startedAt: time.Now(), foldCase: transport.CaseInsensitiveTransport(m.t)}
	client.OnNotify = func(method string, params json.RawMessage) {
		m.handleNotify(s, method, params)
	}
	client.OnRequest = func(method string, params json.RawMessage) (any, error) {
		return m.handleServerRequestFor(s, method, params)
	}
	// Start only after both callbacks are bound: the read loop reads
	// them without synchronization.
	client.Start()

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
				// Literal kinds only; dataSupport off (edits inline, no resolve).
				"codeAction": map[string]any{
					"codeActionLiteralSupport": map[string]any{
						"codeActionKind": map[string]any{
							"valueSet": []string{
								"quickfix", "refactor", "refactor.extract",
								"refactor.inline", "refactor.rewrite",
								"source", "source.organizeImports", "source.fixAll",
							},
						},
					},
				},
				"publishDiagnostics": map[string]any{
					"relatedInformation": true,
				},
				"definition": map[string]any{},
			},
			"general": map[string]any{
				// Prefer utf-8 (identity columns); utf-16 servers fall back.
				"positionEncodings": []string{"utf-8", "utf-16"},
			},
			"window": map[string]any{
				"workDoneProgress": false,
			},
			"workspace": map[string]any{
				// registerCapability handled by handleServerRequestFor (null ack).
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
		hasRangeFmt, hasWsSym, hasDocHL := parseExtraCapabilities(initResult)
		if enc != "" {
			s.encoding = enc
		}
		s.syncKind = syncKind
		s.hasTypeDefinition = hasType
		s.hasImplementation = hasImpl
		s.hasRangeFormatting = hasRangeFmt
		s.hasWorkspaceSymbol = hasWsSym
		s.hasDocumentHighlight = hasDocHL
		s.completionTriggers = parseCompletionTriggers(initResult)
		m.recordServerStarted(key, s.startedAt)
		m.logf("lsp: %s (%s) position encoding %s", spec.Name, command, s.encoding)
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
		s.clearWatchedRegistrations()
		intentional := sctx.Err() != nil || s.shuttingDown.Load()
		var clearedURIs []string
		m.mu.Lock()
		for uri, td := range m.docs {
			if td.server == s {
				td.server = nil
				td.opened = false
				td.sentVersion = 0
				td.sentText = ""
				td.pendingVer = 0
				clearedURIs = append(clearedURIs, uri)
			}
		}
		m.mu.Unlock()
		if !intentional {
			m.recordStartFailure(key)
			if m.OnDiagnostics != nil {
				for _, uri := range clearedURIs {
					m.OnDiagnostics(uri, nil, nil)
				}
			}
		}
		m.logf("lsp: %s exited", spec.Name)
		if m.OnServerState != nil {
			var exitErr error
			if !intentional {
				exitErr = fmt.Errorf("%s exited", spec.Name)
			}
			m.OnServerState(spec.Name, false, exitErr)
		}
	}()
	if m.OnServerState != nil {
		m.OnServerState(spec.Name, true, nil)
	}
	return s
}

// parseInitCapabilities: encoding, sync kind, provider presence
// (true/object present; absent/false/null absent). Pure.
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

// parseExtraCapabilities reads range-formatting, workspace-symbol, and
// document-highlight provider presence from an initialize result. Pure.
func parseExtraCapabilities(result json.RawMessage) (hasRangeFormatting, hasWorkspaceSymbol, hasDocumentHighlight bool) {
	var parsed struct {
		Capabilities struct {
			RangeFormatting   json.RawMessage `json:"documentRangeFormattingProvider"`
			WorkspaceSymbol   json.RawMessage `json:"workspaceSymbolProvider"`
			DocumentHighlight json.RawMessage `json:"documentHighlightProvider"`
		} `json:"capabilities"`
	}
	if json.Unmarshal(result, &parsed) != nil {
		return false, false, false
	}
	return providerPresent(parsed.Capabilities.RangeFormatting),
		providerPresent(parsed.Capabilities.WorkspaceSymbol),
		providerPresent(parsed.Capabilities.DocumentHighlight)
}

// parseCompletionTriggers reads completionProvider.triggerCharacters from an
// initialize result. Pure.
func parseCompletionTriggers(result json.RawMessage) []string {
	var parsed struct {
		Capabilities struct {
			CompletionProvider struct {
				TriggerCharacters []string `json:"triggerCharacters"`
			} `json:"completionProvider"`
		} `json:"capabilities"`
	}
	if json.Unmarshal(result, &parsed) != nil {
		return nil
	}
	var out []string
	for _, ch := range parsed.Capabilities.CompletionProvider.TriggerCharacters {
		if ch != "" {
			out = append(out, ch)
		}
	}
	return out
}

// parseSyncKind accepts int 0|1|2 or object form. Default Full (1).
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

// SetDisabled is the trust gate: while disabled no server starts and
// docs stay tracked, so re-enabling didOpens on the next sync pass.
func (m *Manager) SetDisabled(disabled bool) {
	m.mu.Lock()
	m.disabled = disabled
	m.mu.Unlock()
	if !disabled {
		m.clearRestartState()
	}
}

func (m *Manager) Disabled() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.disabled
}

// StopServers shuts servers down but keeps the manager usable; docs
// forget server state so re-enable reopens them on a fresh server.
func (m *Manager) StopServers() {
	// Bump the generation first: a start that lands after the registry
	// is cleared must shut itself down instead of registering.
	m.mu.Lock()
	m.gen++
	m.mu.Unlock()
	m.cancelStarts()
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
	shutdownServers(servers)
}

func shutdownServers(servers []*server) {
	if len(servers) == 0 {
		return
	}
	if len(servers) == 1 {
		shutdownServer(servers[0])
		return
	}
	var wg sync.WaitGroup
	for _, s := range servers {
		wg.Add(1)
		go func(srv *server) {
			defer wg.Done()
			shutdownServer(srv)
		}(s)
	}
	wg.Wait()
}

// Close shuts every server down; caller cancels the SyncLoop context.
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	servers := make([]*server, 0, len(m.servers))
	for _, s := range m.servers {
		servers = append(servers, s)
	}
	m.servers = map[string]*server{}
	m.mu.Unlock()
	// Interrupt in-flight starts, then shut down the registered ones.
	m.cancelStarts()
	shutdownServers(servers)
	m.lifeCancel()
}
