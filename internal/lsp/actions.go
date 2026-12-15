package lsp

import (
	"context"
	"encoding/json"
	"fmt"
)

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
