package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/transport"
)

// DocSource is what the manager needs from an open document. Implemented
// by buffers.Doc; all methods are safe from any goroutine.
type DocSource interface {
	URI() string
	LanguageID() string
	Snapshot() editor.Snapshot
}

// Spec describes one language server: how to start it and which files it
// serves. The registry is intentionally data, so adding a server is a
// table entry, not new code.
//
// Selection follows the VS Code model: one fast, dedicated server per
// language, running on the machine that hosts the files. Where several
// servers serve a language they form a preference chain — the first one
// found on the hosting machine wins (probed in order at start time).
type Spec struct {
	Name        string
	Command     string
	Args        []string
	Extensions  map[string]string // ".go" -> languageID "go"
	RootMarkers []string          // files/dirs marking a project root, probed upward
	// InitOptions, when set, is sent as the initialize request's
	// initializationOptions.
	InitOptions map[string]any
	// NeedsDataDir asks the launcher to pass `-data <abs>/.vsgo/<name>-data`
	// (created on the hosting machine first). jdtls requires its own
	// workspace storage directory distinct from the project.
	NeedsDataDir bool
}

var registry = []Spec{
	{
		Name:        "gopls",
		Command:     "gopls",
		Extensions:  map[string]string{".go": "go"},
		RootMarkers: []string{"go.mod", "go.work", ".git"},
	},
	// Python, fastest first: ty (Astral, Rust) and pyrefly (Meta, Rust)
	// lap pyright (Node) by roughly an order of magnitude in LSP latency
	// benchmarks; pyright remains the most mature fallback.
	{
		Name:        "ty",
		Command:     "ty",
		Args:        []string{"server"},
		Extensions:  map[string]string{".py": "python", ".pyi": "python"},
		RootMarkers: []string{"pyproject.toml", "setup.py", ".git"},
	},
	{
		Name:        "pyrefly",
		Command:     "pyrefly",
		Args:        []string{"lsp"},
		Extensions:  map[string]string{".py": "python", ".pyi": "python"},
		RootMarkers: []string{"pyproject.toml", "setup.py", ".git"},
	},
	{
		Name:        "pyright",
		Command:     "pyright-langserver",
		Args:        []string{"--stdio"},
		Extensions:  map[string]string{".py": "python", ".pyi": "python"},
		RootMarkers: []string{"pyproject.toml", "setup.py", ".git"},
	},
	{
		Name:    "vtsls",
		Command: "vtsls",
		Args:    []string{"--stdio"},
		Extensions: map[string]string{
			".ts": "typescript", ".tsx": "typescriptreact", ".mts": "typescript", ".cts": "typescript",
			".js": "javascript", ".jsx": "javascriptreact",
			".mjs": "javascript", ".cjs": "javascript",
		},
		RootMarkers: []string{"tsconfig.json", "package.json", ".git"},
	},
	{
		Name:    "typescript-language-server",
		Command: "typescript-language-server",
		Args:    []string{"--stdio"},
		Extensions: map[string]string{
			".ts": "typescript", ".tsx": "typescriptreact", ".mts": "typescript", ".cts": "typescript",
			".js": "javascript", ".jsx": "javascriptreact",
			".mjs": "javascript", ".cjs": "javascript",
		},
		RootMarkers: []string{"tsconfig.json", "package.json", ".git"},
	},
	{
		Name:    "clangd",
		Command: "clangd",
		Extensions: map[string]string{
			".c": "c", ".h": "c",
			".cpp": "cpp", ".cc": "cpp", ".cxx": "cpp", ".hpp": "cpp", ".hh": "cpp", ".hxx": "cpp",
			// CUDA sources: clangd compiles .cu as CUDA/C++; no server
			// (or VS Code language) recognises a "cuda" languageID, so
			// they ride the cpp ID like .cpp files (T-0051).
			".cu": "cpp", ".cuh": "cpp",
		},
		RootMarkers: []string{"compile_commands.json", "CMakeLists.txt", ".git"},
	},
	// C#: Microsoft's official Roslyn LSP (dotnet tool
	// roslyn-language-server, needs a .NET runtime on the host), with
	// automatic solution loading. csharp-ls is the community fallback;
	// OmniSharp is legacy and intentionally not offered.
	{
		Name:        "roslyn-language-server",
		Command:     "roslyn-language-server",
		Args:        []string{"--stdio"},
		Extensions:  map[string]string{".cs": "csharp"},
		RootMarkers: []string{"global.json", ".git"},
		InitOptions: map[string]any{"autoLoadProjects": 500},
	},
	{
		Name:        "csharp-ls",
		Command:     "csharp-ls",
		Extensions:  map[string]string{".cs": "csharp"},
		RootMarkers: []string{"global.json", ".git"},
	},
	// Java: Eclipse JDT LS (the server behind VS Code's Java extension).
	// Assumes a `jdtls` launcher on PATH (SDKMAN/Homebrew/pacman style);
	// it also needs JDK 21+ to run and imports Maven/Gradle projects.
	{
		Name:         "jdtls",
		Command:      "jdtls",
		Extensions:   map[string]string{".java": "java"},
		RootMarkers:  []string{"pom.xml", "build.gradle", "build.gradle.kts", "settings.gradle", ".project", ".git"},
		NeedsDataDir: true,
	},
}

// SpecsForLanguage returns the preference chain of specs serving a
// languageID (fastest first), possibly empty.
func SpecsForLanguage(languageID string) []Spec {
	var out []Spec
	for _, s := range registry {
		for _, id := range s.Extensions {
			if id == languageID {
				out = append(out, s)
				break
			}
		}
	}
	return out
}

// SpecForLanguage returns the first-choice spec serving a languageID.
func SpecForLanguage(languageID string) (Spec, bool) {
	specs := SpecsForLanguage(languageID)
	if len(specs) == 0 {
		return Spec{}, false
	}
	return specs[0], true
}

// LanguageIDForPath maps a file path to an LSP languageID via the
// registry, or "" when no server serves it.
func LanguageIDForPath(relPath string) string {
	ext := strings.ToLower(path.Ext(relPath))
	for _, s := range registry {
		if id, ok := s.Extensions[ext]; ok {
			return id
		}
	}
	return ""
}

// LanguageInfo is one languageID the registry can serve, with the
// extensions that map to it (picker surfaces, T-0037 余项).
type LanguageInfo struct {
	ID         string
	Extensions []string
}

// AllLanguages returns every languageID served by the registry,
// sorted by ID, extensions sorted within each ID.
func AllLanguages() []LanguageInfo {
	byID := map[string]map[string]bool{}
	for _, s := range registry {
		for ext, id := range s.Extensions {
			if byID[id] == nil {
				byID[id] = map[string]bool{}
			}
			byID[id][ext] = true
		}
	}
	ids := make([]string, 0, len(byID))
	for id := range byID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]LanguageInfo, 0, len(ids))
	for _, id := range ids {
		exts := make([]string, 0, len(byID[id]))
		for ext := range byID[id] {
			exts = append(exts, ext)
		}
		sort.Strings(exts)
		out = append(out, LanguageInfo{ID: id, Extensions: exts})
	}
	return out
}

// Location is one definition/reference result. Character is in the
// units of Encoding ("utf-8" byte column or "utf-16" code units) of the
// target line; the caller converts using its line text.
type Location struct {
	URI       string
	Line      int
	Character int
	Encoding  string
}

type trackedDoc struct {
	src         DocSource
	server      *server
	opened      bool
	sentVersion uint64
	sentText    string
	pendingVer  uint64
	pendingAt   time.Time
	// openMu serialises didOpen sends (sync loop vs ensureOpened on
	// the request path) so a document is opened exactly once.
	openMu sync.Mutex
}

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

// ErrUnsupportedNavigation marks a navigation method whose provider
// the server did not advertise in its initialize result (see
// navigate). App code maps it to a "does not support" toast.
var ErrUnsupportedNavigation = errors.New("lsp: server does not support this navigation")

// WatchedFile is one workspace/didChangeWatchedFiles change (LSP
// FileEvent): Type follows the protocol — 1 Created, 2 Changed,
// 3 Deleted.
type WatchedFile struct {
	URI  string `json:"uri"`
	Type int    `json:"type"`
}

// Manager owns the language servers of one project (one transport).
// Notifications (diagnostics) are delivered on the server's read goroutine;
// OnDiagnostics must therefore be safe to call from any goroutine — the
// app re-posts them to the UI thread.
type Manager struct {
	t  transport.Transport
	mu sync.Mutex
	// startMu single-flights server starts: without it, a sync-loop
	// start racing a hover/completion request launched the same
	// server twice (two gopls processes, two console flashes).
	startMu sync.Mutex
	docs    map[string]*trackedDoc // by URI
	// forceSync marks URIs whose next syncOnce pass must skip the
	// 120ms debounce (save-chain / code-action callers that need the
	// server's copy current before they send a request); consumed by
	// the sync loop under mu.
	forceSync map[string]bool
	// servers keyed by spec name + root URI.
	servers map[string]*server
	// disabled (trust gate, T-0065) blocks every server start while
	// set: serverFor returns nil and the sync loop stays idle. Unlike
	// closed it is reversible (SetDisabled(false) re-enables; docs
	// stay tracked so the sync loop picks them up).
	disabled bool
	// closed is set by Close (under mu) so no server starts after it:
	// a start racing Close used to leak a live gopls holding the
	closed bool
	// stateMu guards restarts + lookMissing (kept off mu: startServer
	// runs under startMu and the exit goroutine must record failures
	// without contending the docs lock).
	stateMu     sync.Mutex
	restarts    map[string]*restartState // server key -> crash state
	lookMissing map[string]time.Time     // command -> negative-cache deadline
	lookMissTTL time.Duration            // test seam; 0 = 60s default

	CommandOverride map[string]string // spec name -> command path (settings)

	// OnDiagnostics delivers publishDiagnostics. codes is parallel to
	// diags (same order/length; "" when the server sent no code):
	// the framework editor.Diagnostic has no Code field, so codes
	// travel alongside (T-0036). Called on a server read goroutine.
	OnDiagnostics func(uri string, diags []editor.Diagnostic, codes []string)
	// ConfigurationFunc, when non-nil, answers workspace/configuration
	// per section (see handleServerRequest); nil keeps the historical
	// null-array answers. Called on a server read goroutine.
	ConfigurationFunc func(section string) any
	// OnWatchedFiles, when non-nil, observes every NotifyWatchedFiles
	// call (test seam: there is no fake client in this package, and
	// production leaves it nil).
	OnWatchedFiles func(changes []WatchedFile)
	OnServerState  func(specName string, running bool, err error)
	Logf           func(format string, args ...any)
}

func NewManager(t transport.Transport) *Manager {
	return &Manager{
		t:       t,
		docs:    map[string]*trackedDoc{},
		servers: map[string]*server{},
	}
}

func (m *Manager) logf(format string, args ...any) {
	if m.Logf != nil {
		m.Logf(format, args...)
	}
}

// Track registers a document. Its server (if any) is started and the
// document opened by the sync loop, so Track never blocks the caller.
func (m *Manager) Track(src DocSource) {
	m.mu.Lock()
	if _, ok := m.docs[src.URI()]; !ok {
		m.docs[src.URI()] = &trackedDoc{src: src}
	}
	m.mu.Unlock()
}

// Untrack deregisters a document (and tells its server, if open).
func (m *Manager) Untrack(uri string) {
	m.mu.Lock()
	td, ok := m.docs[uri]
	delete(m.docs, uri)
	var srv *server
	opened := false
	if ok {
		srv, opened = td.server, td.opened
	}
	m.mu.Unlock()
	if ok && opened && srv != nil && srv.client != nil {
		_ = srv.client.Notify("textDocument/didClose", map[string]any{
			"textDocument": map[string]any{"uri": uri},
		})
	}
}

func (m *Manager) doc(uri string) *trackedDoc {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.docs[uri]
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

// ensureOpened sends didOpen synchronously (once per server) so a
// request-triggered start never races the sync loop's didOpen.
func (m *Manager) ensureOpened(td *trackedDoc, srv *server) bool {
	if td == nil || srv == nil || srv.client == nil {
		return false
	}
	td.openMu.Lock()
	defer td.openMu.Unlock()
	m.mu.Lock()
	if td.opened && td.server == srv {
		m.mu.Unlock()
		return true
	}
	uri, lang := td.src.URI(), td.src.LanguageID()
	m.mu.Unlock()
	snap := td.src.Snapshot()
	version, text := snap.Version(), snap.String()
	if err := srv.client.Notify("textDocument/didOpen", map[string]any{
		"textDocument": map[string]any{
			"uri": uri, "languageId": lang,
			"version": int(version), "text": text,
		},
	}); err != nil {
		m.logf("lsp: didOpen %s: %v", uri, err)
		return false
	}
	m.mu.Lock()
	if td.server == srv {
		td.opened = true
		td.sentVersion = version
		td.sentText = text
		td.pendingVer = 0
	}
	m.mu.Unlock()
	return true
}

// SyncLoop starts servers and pushes document changes. It is meant to run
// in its own goroutine for the life of the project. didChange is a
// line-granularity incremental range (see lineDiff), debounced until the
// version is stable for ~120ms — VS Code's text-sync model, minus the
// char-level ranges.
func (m *Manager) SyncLoop(ctx context.Context) {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.syncOnce()
		}
	}
}

func (m *Manager) syncOnce() {
	m.mu.Lock()
	docs := make([]*trackedDoc, 0, len(m.docs))
	for _, td := range m.docs {
		docs = append(docs, td)
	}
	m.mu.Unlock()

	for _, td := range docs {
		uri := td.src.URI()
		if len(SpecsForLanguage(td.src.LanguageID())) == 0 {
			continue
		}
		m.mu.Lock()
		srv := td.server
		m.mu.Unlock()
		if srv == nil {
			s := m.serverForLanguage(td.src.LanguageID(), uri)
			if s == nil {
				continue
			}
			m.mu.Lock()
			td.server = s
			m.mu.Unlock()
			srv = s
		}
		snap := td.src.Snapshot()
		version := snap.Version()
		// Consume a pending force-sync request for this doc (see
		// RequestSync): the debounce below is skipped for this pass.
		m.mu.Lock()
		force := m.forceSync[uri]
		delete(m.forceSync, uri)
		opened, sentVersion, sentText := td.opened, td.sentVersion, td.sentText
		pendingVer, pendingAt := td.pendingVer, td.pendingAt
		m.mu.Unlock()
		if !opened {
			m.ensureOpened(td, srv)
			continue
		}
		if version == sentVersion {
			m.mu.Lock()
			td.pendingVer = 0
			m.mu.Unlock()
			continue
		}
		if !force && pendingVer != version {
			m.mu.Lock()
			td.pendingVer = version
			td.pendingAt = time.Now()
			m.mu.Unlock()
			continue
		}
		if !force && time.Since(pendingAt) < 120*time.Millisecond {
			continue
		}
		// TextDocumentSyncKind.None (0): the server takes no sync
		// notifications; just advance the sent markers so
		// WaitSynced does not stall.
		if srv.syncKind == 0 {
			m.mu.Lock()
			td.sentVersion = version
			td.sentText = snap.String()
			td.pendingVer = 0
			m.mu.Unlock()
			continue
		}
		text := snap.String()
		change := map[string]any{"text": text}
		// Incremental range edits only when the server advertised
		// TextDocumentSyncKind.Incremental (2); Full (1, the default)
		// sends the whole document.
		if srv.syncKind == 2 {
			if startLine, endLine, endChar, repl, ok := lineDiff(sentText, text, srv.encoding); ok {
				change = map[string]any{
					"range": map[string]any{
						"start": map[string]any{"line": startLine, "character": 0},
						"end":   map[string]any{"line": endLine, "character": endChar},
					},
					"text": repl,
				}
			}
		}
		if err := srv.client.Notify("textDocument/didChange", map[string]any{
			"textDocument":   map[string]any{"uri": uri, "version": int(version)},
			"contentChanges": []map[string]any{change},
		}); err != nil {
			m.logf("lsp: didChange %s: %v", uri, err)
			continue
		}
		m.mu.Lock()
		td.sentVersion = version
		td.sentText = text
		td.pendingVer = 0
		m.mu.Unlock()
	}
}

// RequestSync asks the sync loop to push the document's current
// buffer to its server on the next pass, skipping the usual
// debounce. Callers that issue a request whose result depends on
// the server seeing the latest text (code actions, the save chain)
// pair it with WaitSynced.
func (m *Manager) RequestSync(uri string) {
	m.mu.Lock()
	if m.forceSync == nil {
		m.forceSync = map[string]bool{}
	}
	m.forceSync[uri] = true
	m.mu.Unlock()
}

// WaitSynced blocks until the sync loop has sent version to the
// server (didOpen/didChange recorded), or ctx ends. It polls the
// tracked doc's sentVersion under mu; the sync loop is the only
// writer of that field (under mu since the force-sync path).
func (m *Manager) WaitSynced(ctx context.Context, uri string, version uint64) bool {
	for {
		td := m.doc(uri)
		if td != nil {
			m.mu.Lock()
			ok := td.opened && td.sentVersion >= version
			m.mu.Unlock()
			if ok {
				return true
			}
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// sentVersionOf reports the version last sent to the server for uri
// (the value a TextDocumentEdit.version echoes back) and whether the
// document is tracked at all.
func (m *Manager) sentVersionOf(uri string) (uint64, bool) {
	td := m.doc(uri)
	if td == nil {
		return 0, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return td.sentVersion, true
}

// DidSave tells the server a document was saved to disk.
func (m *Manager) DidSave(uri string) {
	td := m.doc(uri)
	if td == nil {
		return
	}
	m.mu.Lock()
	srv, opened := td.server, td.opened
	m.mu.Unlock()
	if srv == nil || !opened || srv.client == nil {
		return
	}
	_ = srv.client.Notify("textDocument/didSave", map[string]any{
		"textDocument": map[string]any{"uri": uri},
	})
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

func (m *Manager) findRoot(spec Spec, docURI string) (rootRel, rootURI string) {
	rel, ok := m.t.URIToRel(docURI)
	if !ok {
		return ".", m.t.RelURI(".")
	}
	dir := path.Dir(rel)
	for {
		for _, marker := range spec.RootMarkers {
			candidate := marker
			if dir != "." {
				candidate = dir + "/" + marker
			}
			if _, err := m.t.Stat(candidate); err == nil {
				return dir, m.t.RelURI(dir)
			}
		}
		if dir == "." || dir == "/" {
			break
		}
		dir = path.Dir(dir)
	}
	return ".", m.t.RelURI(".")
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

// handleServerRequest answers the requests a server may send us during
// normal operation. Everything else gets a benign answer.
// workspace/configuration: with no ConfigurationFunc, the historical
// null per item; with one, ConfigurationFunc(section) per item and a
// nil return becomes {} (never null) so servers requesting a section
// always see an object.
func (m *Manager) handleServerRequest(method string, params json.RawMessage) (any, error) {
	switch method {
	case "workspace/configuration":
		var p struct {
			Items []struct {
				Section string `json:"section"`
			} `json:"items"`
		}
		_ = json.Unmarshal(params, &p)
		n := 1
		if len(p.Items) > 0 {
			n = len(p.Items)
		}
		out := make([]any, n)
		if m != nil && m.ConfigurationFunc != nil {
			for i := range out {
				section := ""
				if i < len(p.Items) {
					section = p.Items[i].Section
				}
				if v := m.ConfigurationFunc(section); v != nil {
					out[i] = v
				} else {
					out[i] = map[string]any{}
				}
			}
		}
		return out, nil
	default:
		// window/workDoneProgress/create, client/registerCapability, and
		// anything unknown: acknowledge with null.
		return nil, nil
	}
}

// NotifyDidChangeConfiguration tells every running server to re-pull
// workspace/configuration (settings: nil makes the server ask again,
// pairing with ConfigurationFunc answers). A no-op with no servers.
// It never triggers a save: callers invoke it after one.
func (m *Manager) NotifyDidChangeConfiguration() {
	for _, s := range m.runningServers() {
		_ = s.client.Notify("workspace/didChangeConfiguration", map[string]any{"settings": nil})
	}
}

// Watched-file change types (LSP FileChangeType).
const (
	WatchedCreated = 1
	WatchedChanged = 2
	WatchedDeleted = 3
)

// watchedFilesParams builds the didChangeWatchedFiles payload. Pure.
func watchedFilesParams(changes []WatchedFile) map[string]any {
	return map[string]any{"changes": changes}
}

// NotifyWatchedFiles forwards local filesystem changes to every
// running server. A no-op for an empty change set or with no
// servers; OnWatchedFiles (when set) still observes the call.
func (m *Manager) NotifyWatchedFiles(changes []WatchedFile) {
	if len(changes) == 0 {
		return
	}
	if m.OnWatchedFiles != nil {
		m.OnWatchedFiles(changes)
	}
	for _, s := range m.runningServers() {
		_ = s.client.Notify("workspace/didChangeWatchedFiles", watchedFilesParams(changes))
	}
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

type lspPosition struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

func lspPosFromOffset(snap editor.Snapshot, offset int, encoding string) lspPosition {
	if offset < 0 {
		offset = 0
	}
	if offset > snap.Len() {
		offset = snap.Len()
	}
	p := snap.Pos(offset)
	if encoding == "utf-8" {
		return lspPosition{Line: p.Line, Character: p.Col}
	}
	line := TrimLineEnding(snap.Line(p.Line))
	return lspPosition{Line: p.Line, Character: ByteColToUTF16(line, p.Col)}
}

func offsetFromLSPPos(snap editor.Snapshot, pos lspPosition, encoding string) int {
	line := 0
	if pos.Line < 0 {
		line = 0
	} else if pos.Line < snap.LineCount() {
		line = pos.Line
	} else if snap.LineCount() > 0 {
		line = snap.LineCount() - 1
	}
	text := TrimLineEnding(snap.Line(line))
	col := pos.Character
	if encoding != "utf-8" {
		col = UTF16ColToByteCol(text, pos.Character)
	}
	if col > len(text) {
		col = len(text)
	}
	if col < 0 {
		col = 0
	}
	return snap.Offset(editor.Pos{Line: line, Col: col})
}

// PositionForOffset converts an editor byte offset to an LSP position in
// the given encoding. Exported for edit application (format/rename).
func PositionForOffset(snap editor.Snapshot, offset int, encoding string) (line, character int) {
	p := lspPosFromOffset(snap, offset, encoding)
	return p.Line, p.Character
}

// OffsetForPosition converts an LSP position in the given encoding to an
// editor byte offset. Exported for edit application (format/rename).
func OffsetForPosition(snap editor.Snapshot, line, character int, encoding string) int {
	return offsetFromLSPPos(snap, lspPosition{Line: line, Character: character}, encoding)
}

// wordRangeAt expands offset to the surrounding word (letters, digits, _).
func wordRangeAt(snap editor.Snapshot, offset int) (int, int) {
	text := snap.String()
	start := offset
	for start > 0 {
		r, size := lastRune(text[:start])
		if !isWordRune(r) {
			break
		}
		start -= size
	}
	end := offset
	for end < len(text) {
		r, size := firstRune(text[end:])
		if !isWordRune(r) {
			break
		}
		end += size
	}
	if start == end && end < len(text) {
		_, size := firstRune(text[end:])
		end += size
	}
	return start, end
}

func isWordRune(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

func firstRune(s string) (rune, int) {
	if s == "" {
		return 0, 0
	}
	r, size := utf8.DecodeRuneInString(s)
	if size == 0 {
		return 0, 0
	}
	return r, size
}

func lastRune(s string) (rune, int) {
	r, size := utf8.DecodeLastRuneInString(s)
	if r == utf8.RuneError && size == 0 {
		return 0, 0
	}
	return r, size
}

// --- requests (called from app-spawned goroutines) ---

func (m *Manager) serverForURI(uri string) (*trackedDoc, *server) {
	td := m.doc(uri)
	if td == nil {
		return nil, nil
	}
	m.mu.Lock()
	s := td.server
	m.mu.Unlock()
	if s == nil {
		if len(SpecsForLanguage(td.src.LanguageID())) == 0 {
			return td, nil
		}
		s = m.serverForLanguage(td.src.LanguageID(), uri)
		if s == nil {
			return td, nil
		}
		m.mu.Lock()
		td.server = s
		m.mu.Unlock()
	}
	m.ensureOpened(td, s)
	return td, s
}

type hoverResult struct {
	Contents json.RawMessage `json:"contents"`
	Range    *struct {
		Start lspPosition `json:"start"`
		End   lspPosition `json:"end"`
	} `json:"range,omitempty"`
}

// Hover returns display text plus the byte range to underline.
func (m *Manager) Hover(ctx context.Context, uri string, offset int) (string, int, int, bool) {
	td, s := m.serverForURI(uri)
	if s == nil {
		return "", 0, 0, false
	}
	snap := td.src.Snapshot()
	res, err := s.client.Call(ctx, "textDocument/hover", map[string]any{
		"textDocument": map[string]any{"uri": uri},
		"position":     lspPosFromOffset(snap, offset, s.encoding),
	})
	if err != nil || len(res) == 0 || string(res) == "null" {
		return "", 0, 0, false
	}
	var h hoverResult
	if err := json.Unmarshal(res, &h); err != nil {
		return "", 0, 0, false
	}
	text := markupText(h.Contents)
	if strings.TrimSpace(text) == "" {
		return "", 0, 0, false
	}
	start, end := wordRangeAt(snap, offset)
	if h.Range != nil {
		start = offsetFromLSPPos(snap, h.Range.Start, s.encoding)
		end = offsetFromLSPPos(snap, h.Range.End, s.encoding)
	}
	return text, start, end, true
}

func markupText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var obj struct {
		Value string `json:"value"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		return obj.Value
	}
	var arr []struct {
		Value string `json:"value"`
	}
	if json.Unmarshal(raw, &arr) == nil && len(arr) > 0 {
		parts := make([]string, len(arr))
		for i, a := range arr {
			parts[i] = a.Value
		}
		return strings.Join(parts, "\n\n")
	}
	return ""
}

type completionList struct {
	IsIncomplete bool             `json:"isIncomplete"`
	Items        []completionItem `json:"items"`
}

type completionItem struct {
	Label               string            `json:"label"`
	Kind                int               `json:"kind,omitempty"`
	Detail              string            `json:"detail,omitempty"`
	Documentation       json.RawMessage   `json:"documentation,omitempty"`
	InsertText          string            `json:"insertText,omitempty"`
	InsertTextFormat    int               `json:"insertTextFormat,omitempty"`
	FilterText          string            `json:"filterText,omitempty"`
	TextEdit            json.RawMessage   `json:"textEdit,omitempty"`
	AdditionalTextEdits []json.RawMessage `json:"additionalTextEdits,omitempty"`
}

func completionKind(kind int) editor.CompletionKind {
	switch kind {
	case 2:
		return editor.CompletionMethod
	case 3:
		return editor.CompletionFunction
	case 5:
		return editor.CompletionField
	case 6, 12, 24:
		return editor.CompletionVariable
	case 7, 8, 10, 13, 22, 23, 25:
		return editor.CompletionType
	case 9:
		return editor.CompletionModule
	case 11, 21:
		return editor.CompletionConstant
	case 14:
		return editor.CompletionKeyword
	case 15:
		return editor.CompletionSnippet
	default:
		return editor.CompletionText
	}
}

// completionItemToEditor converts one wire completionItem to the
// framework editor shape. Plain items keep the historical mapping
// (InsertText, with TextEdit.NewText as the empty-InsertText
// fallback). A snippet item (InsertTextFormat 2) with non-empty
// text is parsed into editor.Completion.Snippet — which the
// framework applies instead of Insert — and Insert stays empty; an
// unparseable snippet falls back to the raw text as plain Insert.
// AdditionalTextEdits have no framework field and no reliable
// accept-time hook (batch18 spike), so they are dropped here; the
// organize-imports action/save chain is the fallback path.
func completionItemToEditor(it completionItem) editor.Completion {
	ec := editor.Completion{
		Label:      it.Label,
		Detail:     it.Detail,
		Kind:       completionKind(it.Kind),
		Insert:     it.InsertText,
		FilterText: it.FilterText,
	}
	if ec.Insert == "" && len(it.TextEdit) > 0 {
		var te struct {
			NewText string `json:"newText"`
		}
		if json.Unmarshal(it.TextEdit, &te) == nil {
			ec.Insert = te.NewText
		}
	}
	if it.InsertTextFormat == 2 && ec.Insert != "" {
		if snip, err := editor.ParseSnippet(ec.Insert); err == nil {
			ec.Snippet = snip
			ec.Insert = ""
		}
		// Parse failure: keep ec.Insert as the plain-text fallback.
	}
	if len(it.Documentation) > 0 {
		ec.Documentation = markupText(it.Documentation)
	}
	return ec
}

// Completion returns editor completions at offset. Text edits carrying a
// range are honored by narrowing Insert to the replacement text; the
// editor replaces only the current word, which matches gopls behavior
// for the common cases. Snippet items (InsertTextFormat 2) are parsed
// by completionItemToEditor. AdditionalTextEdits (imports etc.) are
// still skipped: the framework Completion has no field for them and
// no accept-time hook exists (batch18 spike) — the imported name
// still completes, and organize-imports covers the import.
func (m *Manager) Completion(ctx context.Context, uri string, offset int, explicit bool) ([]editor.Completion, error) {
	td, s := m.serverForURI(uri)
	if s == nil {
		return nil, fmt.Errorf("lsp: no server for %s", uri)
	}
	snap := td.src.Snapshot()
	triggerKind := 1 // invoked
	triggerChar := ""
	if explicit {
		triggerKind = 1
	} else {
		// Typing-triggered: if the char before the caret is a trigger
		// character like '.', report kind 2.
		text := snap.String()
		if offset > 0 && offset <= len(text) {
			c := text[offset-1]
			if c == '.' || c == '(' || c == '<' {
				triggerKind = 2
				triggerChar = string(c)
			}
		}
	}
	params := map[string]any{
		"textDocument": map[string]any{"uri": uri},
		"position":     lspPosFromOffset(snap, offset, s.encoding),
	}
	if triggerKind == 2 {
		params["context"] = map[string]any{"triggerKind": triggerKind, "triggerCharacter": triggerChar}
	}
	res, err := s.client.Call(ctx, "textDocument/completion", params)
	if err != nil {
		return nil, err
	}
	if len(res) == 0 || string(res) == "null" {
		return nil, nil
	}
	var list completionList
	var items []completionItem
	if json.Unmarshal(res, &list) == nil && list.Items != nil {
		items = list.Items
	} else if json.Unmarshal(res, &items) != nil {
		return nil, fmt.Errorf("lsp: unexpected completion result")
	}
	out := make([]editor.Completion, 0, len(items))
	for _, it := range items {
		out = append(out, completionItemToEditor(it))
	}
	return out, nil
}

// navigate is the shared body of the textDocument/* navigation
// requests. Capability gates: typeDefinition/implementation answer
// ErrUnsupportedNavigation when the initialize result did not
// advertise the provider; sourceDefinition has no standard provider
// field, so it is sent ungated and a method-not-found reply surfaces
// as a call error (the app maps both to "does not support").
// References keeps its includeDeclaration context verbatim.
func (m *Manager) navigate(ctx context.Context, uri string, offset int, method string) ([]Location, error) {
	td, s := m.serverForURI(uri)
	if s == nil {
		return nil, fmt.Errorf("lsp: no server for %s", uri)
	}
	switch method {
	case "textDocument/typeDefinition":
		if !s.hasTypeDefinition {
			return nil, ErrUnsupportedNavigation
		}
	case "textDocument/implementation":
		if !s.hasImplementation {
			return nil, ErrUnsupportedNavigation
		}
	}
	snap := td.src.Snapshot()
	params := map[string]any{
		"textDocument": map[string]any{"uri": uri},
		"position":     lspPosFromOffset(snap, offset, s.encoding),
	}
	if method == "textDocument/references" {
		params["context"] = map[string]any{"includeDeclaration": true}
	}
	res, err := s.client.Call(ctx, method, params)
	if err != nil {
		return nil, err
	}
	return parseLocations(res, s.encoding)
}

// Definition returns all definition locations for the word at offset.
func (m *Manager) Definition(ctx context.Context, uri string, offset int) ([]Location, error) {
	return m.navigate(ctx, uri, offset, "textDocument/definition")
}

// References returns all reference locations for the word at offset.
func (m *Manager) References(ctx context.Context, uri string, offset int) ([]Location, error) {
	return m.navigate(ctx, uri, offset, "textDocument/references")
}

// TypeDefinition returns the type-definition locations for the word
// at offset (ErrUnsupportedNavigation when unadvertised).
func (m *Manager) TypeDefinition(ctx context.Context, uri string, offset int) ([]Location, error) {
	return m.navigate(ctx, uri, offset, "textDocument/typeDefinition")
}

// Implementation returns the implementation locations for the word
// at offset (ErrUnsupportedNavigation when unadvertised).
func (m *Manager) Implementation(ctx context.Context, uri string, offset int) ([]Location, error) {
	return m.navigate(ctx, uri, offset, "textDocument/implementation")
}

// SourceDefinition returns the source-definition locations for the
// word at offset. Ungated: see navigate.
func (m *Manager) SourceDefinition(ctx context.Context, uri string, offset int) ([]Location, error) {
	return m.navigate(ctx, uri, offset, "textDocument/sourceDefinition")
}

// DocumentSymbols returns (name, line) pairs for the outline.
func (m *Manager) DocumentSymbols(ctx context.Context, uri string) ([]Symbol, error) {
	_, s := m.serverForURI(uri)
	if s == nil {
		return nil, fmt.Errorf("lsp: no server for %s", uri)
	}
	res, err := s.client.Call(ctx, "textDocument/documentSymbol", map[string]any{
		"textDocument": map[string]any{"uri": uri},
	})
	if err != nil {
		return nil, err
	}
	if len(res) == 0 || string(res) == "null" {
		return nil, nil
	}
	return parseDocumentSymbols(res, s.encoding)
}

// parseDocumentSymbols decodes both LSP outline shapes. The probe
// distinguishes them: hierarchical DocumentSymbol carries "range",
// flat SymbolInformation carries "location" instead (plain
// unmarshal into []docSym would silently zero flat ranges).
func parseDocumentSymbols(res json.RawMessage, encoding string) ([]Symbol, error) {
	type probe struct {
		Range    *rawRange `json:"range"`
		Location *struct {
			Range rawRange `json:"range"`
		} `json:"location"`
	}
	var probes []probe
	if err := json.Unmarshal(res, &probes); err != nil {
		return nil, err
	}
	flat := len(probes) > 0 && probes[0].Range == nil && probes[0].Location != nil
	if flat {
		type flatSym struct {
			Name     string `json:"name"`
			Kind     int    `json:"kind"`
			Location struct {
				Range rawRange `json:"range"`
			} `json:"location"`
		}
		var syms []flatSym
		if err := json.Unmarshal(res, &syms); err != nil {
			return nil, err
		}
		out := make([]Symbol, 0, len(syms))
		for _, sy := range syms {
			r := sy.Location.Range
			out = append(out, Symbol{Name: sy.Name, Line: r.Start.Line, Character: r.Start.Character, EndLine: r.End.Line, EndCharacter: r.End.Character, Encoding: encoding})
		}
		return out, nil
	}
	type docSym struct {
		Name     string   `json:"name"`
		Kind     int      `json:"kind"`
		Range    rawRange `json:"range"`
		Children []docSym `json:"children,omitempty"`
	}
	var syms []docSym
	if err := json.Unmarshal(res, &syms); err != nil {
		return nil, err
	}
	var out []Symbol
	var walk func(list []docSym, depth int)
	walk = func(list []docSym, depth int) {
		for _, sy := range list {
			out = append(out, Symbol{Name: sy.Name, Line: sy.Range.Start.Line, Character: sy.Range.Start.Character, EndLine: sy.Range.End.Line, EndCharacter: sy.Range.End.Character, Depth: depth, Encoding: encoding})
			walk(sy.Children, depth+1)
		}
	}
	walk(syms, 0)
	return out, nil
}

// Symbol is one outline entry. Line/Character is the range start and
// EndLine/EndCharacter the range end, both in the server's Encoding
// units of the target file's lines (the breadcrumb containment test
// uses the lines; a zero EndLine with a nonzero Line means the
// server only reported a point).
type Symbol struct {
	Name         string
	Line         int
	Character    int
	EndLine      int
	EndCharacter int
	Depth        int
	Encoding     string
}

// Edit is one text replacement from a WorkspaceEdit (format, rename).
// Positions are in Encoding units of the target file's lines.
type Edit struct {
	URI       string
	StartLine int
	StartChar int
	EndLine   int
	EndChar   int
	NewText   string
	Encoding  string
}

// Range is an LSP range in the server's Encoding units (line and
// character columns of the target document).
type Range struct {
	StartLine int
	StartChar int
	EndLine   int
	EndChar   int
}

// CodeAction is one executable code action (organize imports, fix
// all) reduced to the edits this document needs: Title/Kind for
// display and matching, Edits already filtered to the requested
// document by the manager.
type CodeAction struct {
	Title string
	Kind  string
	Edits []Edit
}

// Format returns the edits that format the whole document.
func (m *Manager) Format(ctx context.Context, uri string, tabSize int, insertSpaces bool) ([]Edit, error) {
	_, s := m.serverForURI(uri)
	if s == nil {
		return nil, fmt.Errorf("lsp: no server for %s", uri)
	}
	res, err := s.client.Call(ctx, "textDocument/formatting", map[string]any{
		"textDocument": map[string]any{"uri": uri},
		"options":      map[string]any{"tabSize": tabSize, "insertSpaces": insertSpaces},
	})
	if err != nil {
		return nil, err
	}
	return parseTextEdits(res, uri, s.encoding)
}

// CodeActions returns the server's code actions of the given kinds
// (may be empty for all) over rng in uri. Only actions carrying a
// WorkspaceEdit are returned, and only their edits for uri itself:
// the app's apply path is single-document (organize-imports /
// fix-all on the active file), so other documents' edits are
// dropped (counted in the log). Command-only entries are rejected:
// executing workspace/executeCommand is out of scope, and a bare
// command would silently do nothing here. An edit whose
// TextDocumentEdit.version does not match the version last sent to
// the server rejects its whole action (stale snapshot).
func (m *Manager) CodeActions(ctx context.Context, uri string, rng Range, kinds []string) ([]CodeAction, error) {
	_, s := m.serverForURI(uri)
	if s == nil {
		return nil, fmt.Errorf("lsp: no server for %s", uri)
	}
	expectVersion, tracked := m.sentVersionOf(uri)
	codeCtx := map[string]any{"diagnostics": []any{}}
	if len(kinds) > 0 {
		codeCtx["only"] = kinds
	}
	res, err := s.client.Call(ctx, "textDocument/codeAction", map[string]any{
		"textDocument": map[string]any{"uri": uri},
		"range": map[string]any{
			"start": map[string]any{"line": rng.StartLine, "character": rng.StartChar},
			"end":   map[string]any{"line": rng.EndLine, "character": rng.EndChar},
		},
		"context": codeCtx,
	})
	if err != nil {
		return nil, err
	}
	out, stats, err := parseCodeActions(res, uri, s.encoding, expectVersion, tracked)
	if err != nil {
		return nil, err
	}
	if stats.SkippedCommands > 0 || stats.DroppedOtherDoc > 0 || stats.RejectedVersion > 0 {
		m.logf("lsp: codeAction %s: skipped %d command-only, dropped %d other-doc edits, rejected %d stale-version actions",
			uri, stats.SkippedCommands, stats.DroppedOtherDoc, stats.RejectedVersion)
	}
	return out, nil
}

// codeActionStats counts what parseCodeActions refused to surface.
type codeActionStats struct {
	SkippedCommands int
	DroppedOtherDoc int
	RejectedVersion int
}

// parseCodeActions decodes a textDocument/codeAction result: an
// array mixing CodeAction (edit-bearing) and Command entries.
// checkVersion compares a TextDocumentEdit.version against
// expectVersion (the tracked doc's last-sent version); when the
// document is untracked the caller passes checkVersion=false and
// the check is skipped.
func parseCodeActions(res json.RawMessage, uri, encoding string, expectVersion uint64, checkVersion bool) ([]CodeAction, codeActionStats, error) {
	var stats codeActionStats
	if len(res) == 0 || string(res) == "null" {
		return nil, stats, nil
	}
	var raw []struct {
		Title   string          `json:"title"`
		Kind    string          `json:"kind,omitempty"`
		Edit    json.RawMessage `json:"edit,omitempty"`
		Command json.RawMessage `json:"command,omitempty"`
	}
	if err := json.Unmarshal(res, &raw); err != nil {
		return nil, stats, err
	}
	var out []CodeAction
	for _, a := range raw {
		if len(a.Edit) == 0 || string(a.Edit) == "null" {
			// Command-only (or empty) entry: rejected, never
			// executed — see CodeActions.
			if len(a.Command) > 0 {
				stats.SkippedCommands++
			}
			continue
		}
		edits, wst, err := parseWorkspaceEditFiltered(a.Edit, encoding, uri, expectVersion, checkVersion)
		if err != nil {
			return nil, stats, err
		}
		if wst.VersionMismatch {
			stats.RejectedVersion++
			continue
		}
		stats.DroppedOtherDoc += wst.DroppedOtherDoc
		out = append(out, CodeAction{Title: a.Title, Kind: a.Kind, Edits: edits})
	}
	return out, stats, nil
}

// Rename returns the edits renaming the symbol at offset to newName.
func (m *Manager) Rename(ctx context.Context, uri string, offset int, newName string) ([]Edit, error) {
	td, s := m.serverForURI(uri)
	if s == nil {
		return nil, fmt.Errorf("lsp: no server for %s", uri)
	}
	snap := td.src.Snapshot()
	res, err := s.client.Call(ctx, "textDocument/rename", map[string]any{
		"textDocument": map[string]any{"uri": uri},
		"position":     lspPosFromOffset(snap, offset, s.encoding),
		"newName":      newName,
	})
	if err != nil {
		return nil, err
	}
	return parseWorkspaceEdit(res, s.encoding)
}

func parseTextEdits(res json.RawMessage, uri, encoding string) ([]Edit, error) {
	if len(res) == 0 || string(res) == "null" {
		return nil, nil
	}
	var raw []struct {
		Range   rawRange `json:"range"`
		NewText string   `json:"newText"`
	}
	if err := json.Unmarshal(res, &raw); err != nil {
		return nil, err
	}
	out := make([]Edit, 0, len(raw))
	for _, e := range raw {
		out = append(out, Edit{
			URI:       uri,
			StartLine: e.Range.Start.Line, StartChar: e.Range.Start.Character,
			EndLine: e.Range.End.Line, EndChar: e.Range.End.Character,
			NewText: e.NewText, Encoding: encoding,
		})
	}
	return out, nil
}

func parseWorkspaceEdit(res json.RawMessage, encoding string) ([]Edit, error) {
	out, _, err := parseWorkspaceEditFiltered(res, encoding, "", 0, false)
	return out, err
}

// workspaceEditStats counts what parseWorkspaceEditFiltered refused
// to surface under its filters.
type workspaceEditStats struct {
	DroppedOtherDoc int
	VersionMismatch bool
}

// parseWorkspaceEditFiltered is parseWorkspaceEdit with the
// code-action filters: onlyURI ("" keeps every document) keeps only
// that document's edits — the app's apply path is single-document,
// so other documents' edits are dropped and counted — and, when
// checkVersion is set, a TextDocumentEdit whose version differs
// from expectVersion (the version last sent to the server for the
// tracked doc) rejects the whole edit (VersionMismatch).
func parseWorkspaceEditFiltered(res json.RawMessage, encoding, onlyURI string, expectVersion uint64, checkVersion bool) ([]Edit, workspaceEditStats, error) {
	var stats workspaceEditStats
	if len(res) == 0 || string(res) == "null" {
		return nil, stats, nil
	}
	var we struct {
		Changes map[string][]struct {
			Range   rawRange `json:"range"`
			NewText string   `json:"newText"`
		} `json:"changes"`
		DocumentChanges []struct {
			TextDocument struct {
				URI     string `json:"uri"`
				Version *int   `json:"version,omitempty"`
			} `json:"textDocument"`
			Edits []struct {
				Range   rawRange `json:"range"`
				NewText string   `json:"newText"`
			} `json:"edits"`
		} `json:"documentChanges"`
	}
	if err := json.Unmarshal(res, &we); err != nil {
		return nil, stats, err
	}
	var out []Edit
	for uri, edits := range we.Changes {
		if onlyURI != "" && uri != onlyURI {
			stats.DroppedOtherDoc += len(edits)
			continue
		}
		for _, e := range edits {
			out = append(out, Edit{URI: uri, StartLine: e.Range.Start.Line, StartChar: e.Range.Start.Character, EndLine: e.Range.End.Line, EndChar: e.Range.End.Character, NewText: e.NewText, Encoding: encoding})
		}
	}
	for _, dc := range we.DocumentChanges {
		if onlyURI != "" && dc.TextDocument.URI != onlyURI {
			stats.DroppedOtherDoc += len(dc.Edits)
			continue
		}
		if checkVersion && dc.TextDocument.Version != nil && uint64(*dc.TextDocument.Version) != expectVersion {
			stats.VersionMismatch = true
			return nil, stats, nil
		}
		for _, e := range dc.Edits {
			out = append(out, Edit{URI: dc.TextDocument.URI, StartLine: e.Range.Start.Line, StartChar: e.Range.Start.Character, EndLine: e.Range.End.Line, EndChar: e.Range.End.Character, NewText: e.NewText, Encoding: encoding})
		}
	}
	return out, stats, nil
}

func parseLocations(res json.RawMessage, encoding string) ([]Location, error) {
	if len(res) == 0 || string(res) == "null" {
		return nil, nil
	}
	type locLink struct {
		TargetURI       string    `json:"targetUri"`
		TargetRange     rawRange  `json:"targetRange"`
		TargetSelection *rawRange `json:"targetSelectionRange,omitempty"`
		URI             string    `json:"uri,omitempty"`
		Range           *rawRange `json:"range,omitempty"`
	}
	var links []locLink
	if err := json.Unmarshal(res, &links); err == nil && len(links) > 0 {
		out := make([]Location, 0, len(links))
		for _, l := range links {
			uri := l.TargetURI
			rng := l.TargetRange
			if l.TargetSelection != nil {
				rng = *l.TargetSelection
			}
			if uri == "" {
				uri = l.URI
				if l.Range != nil {
					rng = *l.Range
				}
			}
			out = append(out, Location{URI: uri, Line: rng.Start.Line, Character: rng.Start.Character, Encoding: encoding})
		}
		return out, nil
	}
	var one locLink
	if err := json.Unmarshal(res, &one); err != nil {
		return nil, err
	}
	uri := one.TargetURI
	rng := one.TargetRange
	if one.TargetSelection != nil {
		rng = *one.TargetSelection
	}
	if uri == "" {
		uri = one.URI
		if one.Range != nil {
			rng = *one.Range
		}
	}
	return []Location{{URI: uri, Line: rng.Start.Line, Character: rng.Start.Character, Encoding: encoding}}, nil
}

type rawPos struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

type rawRange struct {
	Start rawPos `json:"start"`
	End   rawPos `json:"end"`
}

func (m *Manager) handleNotify(s *server, method string, params json.RawMessage) {
	if method != "textDocument/publishDiagnostics" {
		return
	}
	var p struct {
		URI         string `json:"uri"`
		Diagnostics []struct {
			Range    rawRange        `json:"range"`
			Severity int             `json:"severity,omitempty"`
			Message  string          `json:"message"`
			Source   string          `json:"source,omitempty"`
			Code     json.RawMessage `json:"code,omitempty"`
		} `json:"diagnostics"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return
	}
	td := m.doc(p.URI)
	if td == nil {
		// Servers may normalize URIs (drive-letter case, escaping);
		// fall back to matching by project-relative path.
		if rel, ok := m.t.URIToRel(p.URI); ok {
			td = m.doc(m.t.RelURI(rel))
		}
	}
	if td == nil || m.OnDiagnostics == nil {
		m.logf("lsp: diagnostics for unknown uri %s", p.URI)
		return
	}
	snap := td.src.Snapshot()
	diags := make([]editor.Diagnostic, 0, len(p.Diagnostics))
	codes := make([]string, 0, len(p.Diagnostics))
	for _, d := range p.Diagnostics {
		diags = append(diags, editor.Diagnostic{
			Start:    offsetFromLSPPos(snap, lspPosition(d.Range.Start), s.encoding),
			End:      offsetFromLSPPos(snap, lspPosition(d.Range.End), s.encoding),
			Severity: severity(d.Severity),
			Message:  d.Message,
			Source:   d.Source,
		})
		codes = append(codes, diagCodeString(d.Code))
	}
	m.OnDiagnostics(p.URI, diags, codes)
}

// diagCodeString renders an LSP diagnostic code (integer|string per
// spec) as text; absent/null/other shapes yield "".
func diagCodeString(raw json.RawMessage) string {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return ""
	}
	var str string
	if json.Unmarshal(raw, &str) == nil {
		return str
	}
	var num float64
	if json.Unmarshal(raw, &num) == nil {
		return strconv.FormatFloat(num, 'f', -1, 64)
	}
	return ""
}

func severity(s int) editor.Severity {
	switch s {
	case 2:
		return editor.SeverityWarning
	case 3:
		return editor.SeverityInfo
	case 4:
		return editor.SeverityHint
	default:
		return editor.SeverityError
	}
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
