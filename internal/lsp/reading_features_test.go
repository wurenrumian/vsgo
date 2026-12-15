package lsp

import (
	"encoding/json"
	"testing"
)

func TestParseDocumentSymbolsPreservesKind(t *testing.T) {
	raw := json.RawMessage(`[
		{
			"name": "Server",
			"kind": 23,
			"range": {"start":{"line":1,"character":0},"end":{"line":10,"character":1}},
			"children": [
				{
					"name": "Start",
					"kind": 6,
					"range": {"start":{"line":3,"character":1},"end":{"line":8,"character":1}}
				}
			]
		}
	]`)
	syms, err := parseDocumentSymbols(raw, "utf-8")
	if err != nil {
		t.Fatal(err)
	}
	if len(syms) != 2 {
		t.Fatalf("len(syms) = %d, want 2", len(syms))
	}
	if syms[0].Kind != 23 || syms[1].Kind != 6 {
		t.Fatalf("kinds = [%d, %d], want [23, 6]", syms[0].Kind, syms[1].Kind)
	}
}

func TestParseExtraCapabilitiesDocumentHighlight(t *testing.T) {
	raw := json.RawMessage(`{"capabilities":{"documentRangeFormattingProvider":true,"workspaceSymbolProvider":true,"documentHighlightProvider":true}}`)
	rf, ws, hl := parseExtraCapabilities(raw)
	if !rf || !ws || !hl {
		t.Fatalf("got rf=%v ws=%v hl=%v, want all true", rf, ws, hl)
	}
	rawOff := json.RawMessage(`{"capabilities":{"documentHighlightProvider":false}}`)
	_, _, hlOff := parseExtraCapabilities(rawOff)
	if hlOff {
		t.Fatal("documentHighlightProvider=false reported true")
	}
}
