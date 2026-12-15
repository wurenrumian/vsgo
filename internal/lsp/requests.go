package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui/editor"
)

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

// PositionForOffset converts an editor byte offset to an LSP position.
func PositionForOffset(snap editor.Snapshot, offset int, encoding string) (line, character int) {
	p := lspPosFromOffset(snap, offset, encoding)
	return p.Line, p.Character
}

// OffsetForPosition converts an LSP position to an editor byte offset.
func OffsetForPosition(snap editor.Snapshot, line, character int, encoding string) int {
	return offsetFromLSPPos(snap, lspPosition{Line: line, Character: character}, encoding)
}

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

func (m *Manager) serverForURI(uri string) (*trackedDoc, *server) {
	td := m.doc(uri)
	if td == nil {
		return nil, nil
	}
	m.mu.Lock()
	s := td.server
	m.mu.Unlock()
	if s == nil {
		lang := td.docLang()
		if len(SpecsForLanguage(lang)) == 0 {
			return td, nil
		}
		s = m.serverForLanguage(lang, uri)
		if s == nil {
			return td, nil
		}
		m.mu.Lock()
		if td.closed {
			m.mu.Unlock()
			return nil, nil
		}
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

// completionItemToEditor: snippet items (format 2) become Snippet with
// empty Insert; unparseable snippets stay plain Insert. AdditionalTextEdits dropped.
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
	}
	if len(it.Documentation) > 0 {
		ec.Documentation = markupText(it.Documentation)
	}
	return ec
}

// Completion at offset; AdditionalTextEdits are dropped (no framework field).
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

// navigate gates typeDefinition/implementation on advertised providers
// (ErrUnsupportedNavigation); sourceDefinition is sent ungated.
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

func (m *Manager) Definition(ctx context.Context, uri string, offset int) ([]Location, error) {
	return m.navigate(ctx, uri, offset, "textDocument/definition")
}

func (m *Manager) References(ctx context.Context, uri string, offset int) ([]Location, error) {
	return m.navigate(ctx, uri, offset, "textDocument/references")
}

// TypeDefinition returns type-definition locations (ErrUnsupportedNavigation if unadvertised).
func (m *Manager) TypeDefinition(ctx context.Context, uri string, offset int) ([]Location, error) {
	return m.navigate(ctx, uri, offset, "textDocument/typeDefinition")
}

// Implementation returns implementation locations (ErrUnsupportedNavigation if unadvertised).
func (m *Manager) Implementation(ctx context.Context, uri string, offset int) ([]Location, error) {
	return m.navigate(ctx, uri, offset, "textDocument/implementation")
}

// SourceDefinition returns source-definition locations (ungated).
func (m *Manager) SourceDefinition(ctx context.Context, uri string, offset int) ([]Location, error) {
	return m.navigate(ctx, uri, offset, "textDocument/sourceDefinition")
}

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

// parseDocumentSymbols handles hierarchical and flat outline shapes (probed).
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
			out = append(out, Symbol{Name: sy.Name, Kind: sy.Kind, Line: r.Start.Line, Character: r.Start.Character, EndLine: r.End.Line, EndCharacter: r.End.Character, Encoding: encoding})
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
			out = append(out, Symbol{Name: sy.Name, Kind: sy.Kind, Line: sy.Range.Start.Line, Character: sy.Range.Start.Character, EndLine: sy.Range.End.Line, EndCharacter: sy.Range.End.Character, Depth: depth, Encoding: encoding})
			walk(sy.Children, depth+1)
		}
	}
	walk(syms, 0)
	return out, nil
}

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

// RangeFormat formats byte range [startOff, endOff] of uri using
// textDocument/rangeFormatting; returns ErrUnsupportedRangeFormat when
// the server did not advertise documentRangeFormattingProvider.
func (m *Manager) RangeFormat(ctx context.Context, uri string, startOff, endOff, tabSize int, insertSpaces bool) ([]Edit, error) {
	td, s := m.serverForURI(uri)
	if s == nil {
		return nil, fmt.Errorf("lsp: no server for %s", uri)
	}
	if !s.hasRangeFormatting {
		return nil, ErrUnsupportedRangeFormat
	}
	if endOff < startOff {
		startOff, endOff = endOff, startOff
	}
	snap := td.src.Snapshot()
	res, err := s.client.Call(ctx, "textDocument/rangeFormatting", map[string]any{
		"textDocument": map[string]any{"uri": uri},
		"range": map[string]any{
			"start": lspPosFromOffset(snap, startOff, s.encoding),
			"end":   lspPosFromOffset(snap, endOff, s.encoding),
		},
		"options": map[string]any{"tabSize": tabSize, "insertSpaces": insertSpaces},
	})
	if err != nil {
		return nil, err
	}
	return parseTextEdits(res, uri, s.encoding)
}

// CodeActionsAtOffsets converts byte offsets to the server's negotiated
// position encoding and queries textDocument/codeAction.
func (m *Manager) CodeActionsAtOffsets(ctx context.Context, uri string, startOff, endOff int, kinds []string) ([]CodeAction, error) {
	return m.CodeActionsAtOffsetsWithDiagnostics(ctx, uri, startOff, endOff, kinds, nil)
}

// CodeActionsAtOffsetsWithDiagnostics converts byte offsets and overlapping
// editor diagnostics to the server's encoding for textDocument/codeAction.
func (m *Manager) CodeActionsAtOffsetsWithDiagnostics(ctx context.Context, uri string, startOff, endOff int, kinds []string, diags []editor.Diagnostic, codes ...string) ([]CodeAction, error) {
	td, s := m.serverForURI(uri)
	if s == nil {
		return nil, fmt.Errorf("lsp: no server for %s", uri)
	}
	if endOff < startOff {
		startOff, endOff = endOff, startOff
	}
	snap := td.src.Snapshot()
	sp := lspPosFromOffset(snap, startOff, s.encoding)
	ep := lspPosFromOffset(snap, endOff, s.encoding)
	var lspDiags []CodeActionDiagnostic
	for i, dg := range diags {
		if dg.End < startOff || dg.Start > endOff {
			continue
		}
		dsp := lspPosFromOffset(snap, dg.Start, s.encoding)
		dep := lspPosFromOffset(snap, dg.End, s.encoding)
		sev := 1
		switch dg.Severity {
		case editor.SeverityWarning:
			sev = 2
		case editor.SeverityInfo:
			sev = 3
		case editor.SeverityHint:
			sev = 4
		}
		code := ""
		if i < len(codes) {
			code = codes[i]
		}
		lspDiags = append(lspDiags, CodeActionDiagnostic{
			StartLine: dsp.Line, StartChar: dsp.Character,
			EndLine: dep.Line, EndChar: dep.Character,
			Severity: sev, Code: code, Message: dg.Message,
		})
	}
	return m.CodeActionsWithDiagnostics(ctx, uri, Range{
		StartLine: sp.Line, StartChar: sp.Character,
		EndLine: ep.Line, EndChar: ep.Character,
	}, kinds, lspDiags)
}

// WorkspaceSymbols queries workspace/symbol across all running servers
// that advertise workspaceSymbolProvider (starting hintURI's server when
// none are running yet). Returns ErrUnsupportedWorkspaceSymbol when
// running servers exist but none advertise the provider.
func (m *Manager) WorkspaceSymbols(ctx context.Context, hintURI, query string) ([]WorkspaceSymbol, error) {
	servers := m.runningServers()
	if len(servers) == 0 && hintURI != "" {
		if _, s := m.serverForURI(hintURI); s != nil {
			servers = []*server{s}
		}
	}
	if len(servers) == 0 {
		return nil, fmt.Errorf("lsp: no active language server")
	}
	supported := 0
	var out []WorkspaceSymbol
	var firstErr error
	for _, s := range servers {
		if !s.hasWorkspaceSymbol {
			continue
		}
		supported++
		res, err := s.client.Call(ctx, "workspace/symbol", map[string]any{"query": query})
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		syms, err := parseWorkspaceSymbols(res, s.encoding)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		out = append(out, syms...)
	}
	if supported == 0 {
		return nil, ErrUnsupportedWorkspaceSymbol
	}
	if len(out) == 0 && firstErr != nil {
		return nil, firstErr
	}
	return out, nil
}

func parseWorkspaceSymbols(res json.RawMessage, encoding string) ([]WorkspaceSymbol, error) {
	if len(res) == 0 || string(res) == "null" {
		return nil, nil
	}
	type rawSym struct {
		Name          string `json:"name"`
		Kind          int    `json:"kind"`
		ContainerName string `json:"containerName"`
		Location      struct {
			URI   string    `json:"uri"`
			Range *rawRange `json:"range,omitempty"`
		} `json:"location"`
	}
	var raw []rawSym
	if err := json.Unmarshal(res, &raw); err != nil {
		return nil, err
	}
	out := make([]WorkspaceSymbol, 0, len(raw))
	for _, sy := range raw {
		if sy.Name == "" || sy.Location.URI == "" {
			continue
		}
		loc := Location{URI: sy.Location.URI, Encoding: encoding}
		if sy.Location.Range != nil {
			loc.Line = sy.Location.Range.Start.Line
			loc.Character = sy.Location.Range.Start.Character
		}
		out = append(out, WorkspaceSymbol{
			Name:      sy.Name,
			Container: sy.ContainerName,
			Kind:      sy.Kind,
			Location:  loc,
		})
	}
	return out, nil
}

// CodeActions: edit-bearing actions only, edits for uri only (single-doc
// apply path); command-only rejected; stale TextDocumentEdit.version rejects all.
func (m *Manager) CodeActions(ctx context.Context, uri string, rng Range, kinds []string) ([]CodeAction, error) {
	return m.CodeActionsWithDiagnostics(ctx, uri, rng, kinds, nil)
}

// CodeActionsWithDiagnostics is CodeActions with context.diagnostics populated.
func (m *Manager) CodeActionsWithDiagnostics(ctx context.Context, uri string, rng Range, kinds []string, diags []CodeActionDiagnostic) ([]CodeAction, error) {
	_, s := m.serverForURI(uri)
	if s == nil {
		return nil, fmt.Errorf("lsp: no server for %s", uri)
	}
	expectVersion, tracked := m.sentVersionOf(uri)
	rawDiags := make([]any, 0, len(diags))
	for _, dg := range diags {
		entry := map[string]any{
			"range": map[string]any{
				"start": map[string]any{"line": dg.StartLine, "character": dg.StartChar},
				"end":   map[string]any{"line": dg.EndLine, "character": dg.EndChar},
			},
			"severity": dg.Severity,
			"message":  dg.Message,
		}
		if dg.Code != "" {
			entry["code"] = dg.Code
		}
		rawDiags = append(rawDiags, entry)
	}
	codeCtx := map[string]any{"diagnostics": rawDiags}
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

// DocumentHighlights returns semantic symbol occurrences for offset, or nil
// when the server does not advertise documentHighlightProvider.
func (m *Manager) DocumentHighlights(ctx context.Context, uri string, offset int) ([]DocumentHighlight, error) {
	td, s := m.serverForURI(uri)
	if s == nil || !s.hasDocumentHighlight {
		return nil, nil
	}
	snap := td.src.Snapshot()
	res, err := s.client.Call(ctx, "textDocument/documentHighlight", map[string]any{
		"textDocument": map[string]any{"uri": uri},
		"position":     lspPosFromOffset(snap, offset, s.encoding),
	})
	if err != nil {
		return nil, err
	}
	if len(res) == 0 || string(res) == "null" {
		return nil, nil
	}
	var raw []struct {
		Range rawRange `json:"range"`
		Kind  int      `json:"kind"`
	}
	if err := json.Unmarshal(res, &raw); err != nil {
		return nil, err
	}
	out := make([]DocumentHighlight, 0, len(raw))
	for _, item := range raw {
		start := offsetFromLSPPos(snap, lspPosition{Line: item.Range.Start.Line, Character: item.Range.Start.Character}, s.encoding)
		end := offsetFromLSPPos(snap, lspPosition{Line: item.Range.End.Line, Character: item.Range.End.Character}, s.encoding)
		if end <= start {
			continue
		}
		kind := item.Kind
		if kind == 0 {
			kind = 1
		}
		out = append(out, DocumentHighlight{Start: start, End: end, Kind: kind})
	}
	return out, nil
}

type codeActionStats struct {
	SkippedCommands int
	DroppedOtherDoc int
	RejectedVersion int
}

// parseCodeActions decodes mixed CodeAction/Command results; checkVersion
// compares TextDocumentEdit.version to the last sent version.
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
			// Command-only: rejected, never executed.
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

// Rename returns edits renaming the symbol at offset.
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

type workspaceEditStats struct {
	DroppedOtherDoc int
	VersionMismatch bool
}

// parseWorkspaceEditFiltered: onlyURI keeps one doc's edits; checkVersion
// rejects the whole edit on version mismatch.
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
