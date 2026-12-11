// Package lsp is the language-server client: server registry and
// project-root detection (specs.go), server start/stop, backoff and
// the trust gate (lifecycle.go), document sync (sync.go), and
// editor-facing requests (requests.go). This file holds the Manager
// core and the shared result types.

package lsp

import (
	"errors"
	"sync"
	"time"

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

// Location is one definition/reference result. Character is in the
// units of Encoding ("utf-8" byte column or "utf-16" code units) of the
// target line; the caller converts using its line text.
type Location struct {
	URI       string
	Line      int
	Character int
	Encoding  string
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
