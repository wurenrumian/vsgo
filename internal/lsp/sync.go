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
	uri         string
	lang        string
	server      *server
	opened      bool
	closed      bool
	sentVersion uint64
	sentText    string
	pendingVer  uint64
	pendingAt   time.Time
	// openMu serializes didOpen so a doc opens exactly once per server.
	openMu sync.Mutex
}

func (td *trackedDoc) docURI() string { return td.uri }

func (td *trackedDoc) docLang() string { return td.lang }

// Track registers a doc without blocking on in-flight server startup.
func (m *Manager) Track(src DocSource) {
	uri, lang := src.URI(), src.LanguageID()
	m.mu.Lock()
	added := false
	if _, ok := m.docs[uri]; !ok {
		m.docs[uri] = &trackedDoc{src: src, uri: uri, lang: lang}
		added = true
	}
	m.mu.Unlock()
	if added {
		m.wakeSync()
	}
}

func (m *Manager) wakeSync() {
	if m.wakeCh == nil {
		return
	}
	select {
	case m.wakeCh <- struct{}{}:
	default:
	}
}

func (m *Manager) Untrack(uri string) {
	m.mu.Lock()
	td, ok := m.docs[uri]
	delete(m.docs, uri)
	var srv *server
	opened := false
	if ok {
		td.closed = true
		srv, opened = td.server, td.opened
		td.opened = false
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

// ensureOpened didOpens synchronously once per server (no sync-loop race).
func (m *Manager) ensureOpened(td *trackedDoc, srv *server) bool {
	if td == nil || srv == nil || srv.client == nil {
		return false
	}
	td.openMu.Lock()
	defer td.openMu.Unlock()
	m.mu.Lock()
	if td.closed {
		m.mu.Unlock()
		return false
	}
	if td.opened && td.server == srv {
		m.mu.Unlock()
		return true
	}
	uri, lang := td.docURI(), td.docLang()
	m.mu.Unlock()
	snap := td.src.Snapshot()
	version, text := snap.Version(), snap.String()
	if err := m.prepareClangdDoc(srv, td); err != nil {
		m.logf("lsp: configure %s: %v", uri, err)
		return false
	}
	m.mu.Lock()
	closedBeforeOpen := td.closed
	m.mu.Unlock()
	if closedBeforeOpen {
		return false
	}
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
	if td.closed {
		m.mu.Unlock()
		_ = srv.client.Notify("textDocument/didClose", map[string]any{
			"textDocument": map[string]any{"uri": uri},
		})
		return false
	}
	if td.server == srv {
		td.opened = true
		td.sentVersion = version
		td.sentText = ""
		if srv.syncKind == 2 {
			td.sentText = text
		}
		td.pendingVer = 0
		m.notifySyncedLocked()
	}
	m.mu.Unlock()
	return true
}

// SyncLoop pushes changes debounced ~120ms (line-granularity ranges).
func (m *Manager) SyncLoop(ctx context.Context) {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-m.wakeCh:
			m.syncOnce()
		case <-ticker.C:
			m.syncOnce()
		}
	}
}

func (m *Manager) syncOnce() {
	m.syncMu.Lock()
	defer m.syncMu.Unlock()
	m.mu.Lock()
	docs := make([]*trackedDoc, 0, len(m.docs))
	for _, td := range m.docs {
		docs = append(docs, td)
	}
	m.mu.Unlock()

	// Group by language. A pass that needs a cold server start runs
	// each language in its own goroutine so one slow/hung initialize
	// never freezes the didChange of languages already running.
	groups := map[string][]*trackedDoc{}
	var order []string
	needStart := false
	for _, td := range docs {
		lang := td.docLang()
		if len(SpecsForLanguage(lang)) == 0 {
			continue
		}
		if _, ok := groups[lang]; !ok {
			order = append(order, lang)
		}
		groups[lang] = append(groups[lang], td)
		m.mu.Lock()
		if td.server == nil {
			needStart = true
		}
		m.mu.Unlock()
	}
	if len(order) <= 1 || !needStart {
		for _, td := range docs {
			m.syncDoc(td)
		}
		return
	}
	var wg sync.WaitGroup
	for _, lang := range order {
		group := groups[lang]
		wg.Go(func() {
			for _, td := range group {
				m.syncDoc(td)
			}
		})
	}
	wg.Wait()
}

// syncDoc pushes one tracked doc's state to its server, starting the
// server first when needed.
func (m *Manager) syncDoc(td *trackedDoc) {
	uri, lang := td.docURI(), td.docLang()
	if len(SpecsForLanguage(lang)) == 0 {
		return
	}
	m.mu.Lock()
	if td.closed {
		m.mu.Unlock()
		return
	}
	srv := td.server
	m.mu.Unlock()
	if srv == nil {
		s := m.serverForLanguage(lang, uri)
		if s == nil {
			return
		}
		m.mu.Lock()
		if td.closed {
			m.mu.Unlock()
			return
		}
		td.server = s
		m.mu.Unlock()
		srv = s
	}
	snap := td.src.Snapshot()
	version := snap.Version()
	// Force-sync pending: skip debounce this pass.
	m.mu.Lock()
	if td.closed {
		m.mu.Unlock()
		return
	}
	force := m.forceSync[uri]
	delete(m.forceSync, uri)
	opened, sentVersion, sentText := td.opened, td.sentVersion, td.sentText
	pendingVer, pendingAt := td.pendingVer, td.pendingAt
	m.mu.Unlock()
	if !opened {
		m.ensureOpened(td, srv)
		return
	}
	if version == sentVersion {
		m.mu.Lock()
		td.pendingVer = 0
		m.mu.Unlock()
		return
	}
	if !force && pendingVer != version {
		m.mu.Lock()
		td.pendingVer = version
		td.pendingAt = time.Now()
		m.mu.Unlock()
		return
	}
	if !force && time.Since(pendingAt) < 120*time.Millisecond {
		return
	}
	// SyncKind None: advance markers only, so WaitSynced never stalls.
	if srv.syncKind == 0 {
		m.mu.Lock()
		if !td.closed && td.opened && td.server == srv {
			td.sentVersion = version
			td.sentText = ""
			td.pendingVer = 0
			m.notifySyncedLocked()
		}
		m.mu.Unlock()
		return
	}
	text := snap.String()
	// Incremental server already holds identical text (e.g. edit + undo within debounce).
	if srv.syncKind == 2 && sentText == text {
		m.mu.Lock()
		if !td.closed && td.opened && td.server == srv {
			td.sentVersion = version
			td.pendingVer = 0
			m.notifySyncedLocked()
		}
		m.mu.Unlock()
		return
	}
	change := map[string]any{"text": text}
	// Incremental (2) sends ranges; Full (1, default) the whole doc.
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
		return
	}
	m.mu.Lock()
	if !td.closed && td.opened && td.server == srv {
		td.sentVersion = version
		td.sentText = ""
		if srv.syncKind == 2 {
			td.sentText = text
		}
		td.pendingVer = 0
		m.notifySyncedLocked()
	}
	m.mu.Unlock()
}

func (m *Manager) notifySyncedLocked() {
	if m.syncCh != nil {
		close(m.syncCh)
		m.syncCh = nil
	}
}

func (m *Manager) syncWaitChLocked() <-chan struct{} {
	if m.syncCh == nil {
		m.syncCh = make(chan struct{})
	}
	return m.syncCh
}

// RequestSync pushes the buffer next pass, skipping debounce; pair
// with WaitSynced when a request needs the server's copy current.
func (m *Manager) RequestSync(uri string) {
	m.mu.Lock()
	if m.forceSync == nil {
		m.forceSync = map[string]bool{}
	}
	m.forceSync[uri] = true
	m.mu.Unlock()
	m.wakeSync()
}

// WaitSynced blocks until version is sent (sync loop writes sentVersion).
func (m *Manager) WaitSynced(ctx context.Context, uri string, version uint64) bool {
	for {
		m.mu.Lock()
		td := m.docs[uri]
		if td != nil && td.opened && td.sentVersion >= version {
			m.mu.Unlock()
			return true
		}
		ch := m.syncWaitChLocked()
		m.mu.Unlock()
		select {
		case <-ctx.Done():
			return false
		case <-ch:
		}
	}
}

// sentVersionOf returns the last sent version and tracked-ness for uri.
func (m *Manager) sentVersionOf(uri string) (uint64, bool) {
	td := m.doc(uri)
	if td == nil {
		return 0, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return td.sentVersion, true
}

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

// handleServerRequest answers server->client requests not tied to a
// specific server (registration parsed but discarded; see
// handleServerRequestFor used by live servers).
func (m *Manager) handleServerRequest(method string, params json.RawMessage) (any, error) {
	return m.handleServerRequestFor(nil, method, params)
}

// handleServerRequestFor: workspace/configuration via
// ConfigurationFunc (nil func = null per item; nil result = {}),
// watched-files register/unregisterCapability stored on s,
// everything else null.
func (m *Manager) handleServerRequestFor(s *server, method string, params json.RawMessage) (any, error) {
	switch method {
	case "client/registerCapability":
		regs, err := parseRegisterWatchedFilesFor(params, s != nil && s.foldCase)
		if err != nil && m != nil {
			m.logf("lsp: registerCapability: %v", err)
		}
		if s != nil {
			for id, list := range regs {
				s.addWatchedRegistrations(id, list)
			}
		}
		return nil, nil
	case "client/unregisterCapability":
		ids, err := parseUnregisterWatchedFiles(params)
		if err != nil && m != nil {
			m.logf("lsp: unregisterCapability: %v", err)
		}
		if s != nil {
			for _, id := range ids {
				s.removeWatchedRegistration(id)
			}
		}
		return nil, nil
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
		// workDoneProgress/create, unknown: null.
		return nil, nil
	}
}

// NotifyDidChangeConfiguration makes servers re-pull configuration.
func (m *Manager) NotifyDidChangeConfiguration() {
	for _, s := range m.runningServers() {
		_ = s.client.Notify("workspace/didChangeConfiguration", map[string]any{"settings": nil})
	}
}

const (
	WatchedCreated = 1
	WatchedChanged = 2
	WatchedDeleted = 3
)

func watchedFilesParams(changes []WatchedFile) map[string]any {
	return map[string]any{"changes": changes}
}

// NotifyWatchedFiles forwards changes to servers whose dynamic
// watched-files registrations match (unregistered servers get
// nothing); the hook still observes the full set. No-op if empty.
func (m *Manager) NotifyWatchedFiles(changes []WatchedFile) {
	if len(changes) == 0 {
		return
	}
	if m.OnWatchedFiles != nil {
		m.OnWatchedFiles(changes)
	}
	invalidateClangd := false
	for _, ch := range changes {
		if strings.HasSuffix(ch.URI, "/.clangd") || strings.HasSuffix(ch.URI, "/compile_commands.json") {
			invalidateClangd = true
			break
		}
	}
	for _, s := range m.runningServers() {
		if invalidateClangd && s.spec.Name == "clangd" {
			s.invalidateClangdCache()
		}
		filtered := s.filterWatchedChanges(changes)
		if len(filtered) == 0 {
			continue
		}
		_ = s.client.Notify("workspace/didChangeWatchedFiles", watchedFilesParams(filtered))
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
		// Servers may normalize URIs; fall back to rel-path match.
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

// diagCodeString renders an int|string diagnostic code; other shapes = "".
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
