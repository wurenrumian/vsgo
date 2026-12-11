package lsp

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui/editor"
)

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
