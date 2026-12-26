// Package lsp is the language-server client: registry, lifecycle,
// document sync, and editor-facing requests for one transport.

package lsp

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/transport"
)

// DocSource is what the manager needs from a doc; safe from any goroutine.
type DocSource interface {
	URI() string
	LanguageID() string
	Snapshot() editor.Snapshot
}

// Location: Character is in the server Encoding units of the target line.
type Location struct {
	URI       string
	Line      int
	Character int
	Encoding  string
}

// ErrUnsupportedNavigation: provider absent from the initialize result.
var ErrUnsupportedNavigation = errors.New("lsp: server does not support this navigation")

// ErrUnsupportedRangeFormat: documentRangeFormattingProvider absent.
var ErrUnsupportedRangeFormat = errors.New("lsp: server does not support range formatting")

// ErrUnsupportedWorkspaceSymbol: workspaceSymbolProvider absent.
var ErrUnsupportedWorkspaceSymbol = errors.New("lsp: server does not support workspace symbols")

// WatchedFile is one didChangeWatchedFiles change (1/2/3 = created/changed/deleted).
type WatchedFile struct {
	URI  string `json:"uri"`
	Type int    `json:"type"`
}

// Manager owns one project's language servers. Callbacks run on server
// read goroutines and must be safe from any goroutine.
type Manager struct {
	t  transport.Transport
	mu sync.Mutex
	// startMu guards startLocks and startCancels only; it is never held
	// across a server start, so one slow language cannot block another.
	startMu      sync.Mutex
	startLocks   map[string]*sync.Mutex
	startCancels map[uint64]context.CancelFunc
	nextStart    uint64
	// lifeCtx/lifeCancel own every start attempt: Close cancels them so
	// an in-flight initialize returns instead of running out its 30s.
	lifeCtx    context.Context
	lifeCancel context.CancelFunc
	// gen bumps on StopServers: a start that lands afterwards is shut
	// down instead of registering (its servers map was already cleared).
	gen uint64
	// syncMu serializes background syncOnce passes (Track/Untrack use mu only).
	syncMu sync.Mutex
	docs   map[string]*trackedDoc // by URI
	// forceSync URIs skip the 120ms debounce on the next sync pass.
	forceSync map[string]bool
	wakeCh    chan struct{}
	syncCh    chan struct{}
	servers   map[string]*server
	// disabled (trust gate): blocks starts, reversible; docs stay tracked.
	disabled bool
	// closed: set by Close under mu; no server starts after it.
	closed bool
	// stateMu guards restarts + lookMissing, off mu (exit goroutine records failures).
	stateMu     sync.Mutex
	restarts    map[string]*restartState // server key -> crash state
	lookMissing map[string]time.Time     // command -> negative-cache deadline
	lookMissTTL time.Duration            // test seam; 0 = 60s default

	CommandOverride map[string]string // spec name -> command path (settings)

	// clangdProbeMu guards lazy best-version clangd resolution on POSIX hosts.
	clangdProbeMu   sync.Mutex
	clangdProbed    bool
	clangdProbedCmd string
	clangdProbeDone chan struct{} // non-nil while a probe is in flight

	// rootStatMu caches findRoot marker Stat lookups (30s TTL) to avoid
	// repeated serial SFTP Stat RTTs over SSH when opening files.
	rootStatMu sync.Mutex
	rootStats  map[string]cachedRootStat

	// OnDiagnostics: codes parallel to diags ("" = no code). Read goroutine.
	OnDiagnostics func(uri string, diags []editor.Diagnostic, codes []string)
	// ConfigurationFunc answers workspace/configuration (nil = null arrays).
	ConfigurationFunc func(section string) any
	OnWatchedFiles    func(changes []WatchedFile)
	OnServerStarting  func(specName string)
	OnServerState     func(specName string, running bool, err error)
	Logf              func(format string, args ...any)
}

func NewManager(t transport.Transport) *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	return &Manager{
		t:          t,
		lifeCtx:    ctx,
		lifeCancel: cancel,
		docs:       map[string]*trackedDoc{},
		wakeCh:     make(chan struct{}, 1),
		servers:    map[string]*server{},
	}
}

func (m *Manager) logf(format string, args ...any) {
	if m.Logf != nil {
		m.Logf(format, args...)
	}
}

func (m *Manager) lifeContext() context.Context {
	if m != nil && m.lifeCtx != nil {
		return m.lifeCtx
	}
	return context.Background()
}

// Symbol is one outline entry; Line/Character in server Encoding units.
type Symbol struct {
	Name         string
	Kind         int
	Line         int
	Character    int
	EndLine      int
	EndCharacter int
	Depth        int
	Encoding     string
}

// CodeActionDiagnostic carries an editor diagnostic into textDocument/codeAction.
type CodeActionDiagnostic struct {
	StartLine int
	StartChar int
	EndLine   int
	EndChar   int
	Severity  int
	Code      string
	Message   string
}

// DocumentHighlight is a byte-offset semantic occurrence returned by
// textDocument/documentHighlight (Kind: 1=Text, 2=Read, 3=Write).
type DocumentHighlight struct {
	Start int
	End   int
	Kind  int
}

// WorkspaceSymbol is one workspace/symbol result entry.
type WorkspaceSymbol struct {
	Name      string
	Container string
	Kind      int
	Location  Location
}

// Edit is one WorkspaceEdit replacement in Encoding units.
type Edit struct {
	URI       string
	StartLine int
	StartChar int
	EndLine   int
	EndChar   int
	NewText   string
	Encoding  string
}

// Range is an LSP range in server Encoding units.
type Range struct {
	StartLine int
	StartChar int
	EndLine   int
	EndChar   int
}

// CodeAction: edits already filtered to the requested document.
type CodeAction struct {
	Title string
	Kind  string
	Edits []Edit
}

// CompletionResult pairs a framework completion item with LSP additionalTextEdits.
type CompletionResult struct {
	Item            editor.Completion
	AdditionalEdits []Edit
}
