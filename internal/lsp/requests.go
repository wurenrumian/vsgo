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
