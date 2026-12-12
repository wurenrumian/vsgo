package lsp

import (
	"encoding/json"
	"testing"
)

// Snippet mapping (T-0034): format 2 with parseable text becomes
// editor.Completion.Snippet with Insert cleared; unparseable text
// and non-snippet formats keep the historical plain mapping.
func TestCompletionItemToEditorSnippet(t *testing.T) {
	cases := []struct {
		name       string
		it         completionItem
		wantInsert string
		wantSnip   string // "" = no snippet expected
	}{
		{
			name: "format2 valid snippet from InsertText",
			it: completionItem{
				Label: "println", InsertTextFormat: 2,
				InsertText: "println($1)",
			},
			wantInsert: "", wantSnip: "println()",
		},
		{
			name: "format2 valid snippet via TextEdit fallback text",
			it: completionItem{
				Label: "foo", InsertTextFormat: 2,
				TextEdit: json.RawMessage(`{"newText":"foo($0)"}`),
			},
			wantInsert: "", wantSnip: "foo()",
		},
		{
			name: "format2 unsupported variable falls back to plain Insert",
			it: completionItem{
				Label: "x", InsertTextFormat: 2,
				InsertText: "${TM_FILENAME}",
			},
			wantInsert: "${TM_FILENAME}",
		},
		{
			name: "format1 keeps snippet syntax as plain Insert",
			it: completionItem{
				Label: "println", InsertTextFormat: 1,
				InsertText: "println($1)",
			},
			wantInsert: "println($1)",
		},
		{
			name: "format0 with TextEdit fallback is unchanged",
			it: completionItem{
				Label:    "bar",
				TextEdit: json.RawMessage(`{"newText":"bar($1)"}`),
			},
			wantInsert: "bar($1)",
		},
		{
			name:       "format2 with no text at all stays empty",
			it:         completionItem{Label: "empty", InsertTextFormat: 2},
			wantInsert: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ec := completionItemToEditor(tc.it)
			if ec.Insert != tc.wantInsert {
				t.Errorf("Insert = %q, want %q", ec.Insert, tc.wantInsert)
			}
			if tc.wantSnip == "" {
				if ec.Snippet != nil {
					t.Errorf("Snippet = %q, want nil", ec.Snippet.Text())
				}
				return
			}
			if ec.Snippet == nil {
				t.Fatalf("Snippet = nil, want text %q", tc.wantSnip)
			}
			if got := ec.Snippet.Text(); got != tc.wantSnip {
				t.Errorf("Snippet.Text() = %q, want %q", got, tc.wantSnip)
			}
		})
	}
}
