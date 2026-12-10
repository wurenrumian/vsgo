package lsp

import (
	"encoding/json"
	"strconv"
	"strings"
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

const (
	codeActionURI      = "file:///proj/main.go"
	codeActionOtherURI = "file:///proj/other.go"
)

func editJSON(line int, newText string) string {
	return `{"range":{"start":{"line":` + strconv.Itoa(line) + `,"character":0},"end":{"line":` + strconv.Itoa(line) + `,"character":0}},"newText":` + quote(newText) + `}`
}

func quote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// documentChanges form: same-document edits kept, other-document
// edits dropped and counted.
func TestParseCodeActionsDocumentChangesFiltersOtherDoc(t *testing.T) {
	res := json.RawMessage(`[{
		"title": "Organize Imports",
		"kind": "source.organizeImports",
		"edit": {"documentChanges": [
			{"textDocument": {"uri": "` + codeActionURI + `", "version": 3},
			 "edits": [` + editJSON(2, "\"fmt\"\n") + `]},
			{"textDocument": {"uri": "` + codeActionOtherURI + `"},
			 "edits": [` + editJSON(0, "other") + `]}
		]}
	}]`)
	out, stats, err := parseCodeActions(res, codeActionURI, "utf-16", 3, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 {
		t.Fatalf("actions = %d, want 1 (%+v)", len(out), out)
	}
	if out[0].Title != "Organize Imports" || out[0].Kind != "source.organizeImports" {
		t.Errorf("action = %+v", out[0])
	}
	if len(out[0].Edits) != 1 || out[0].Edits[0].URI != codeActionURI ||
		out[0].Edits[0].NewText != "\"fmt\"\n" {
		t.Errorf("edits = %+v", out[0].Edits)
	}
	if stats.DroppedOtherDoc != 1 {
		t.Errorf("DroppedOtherDoc = %d, want 1", stats.DroppedOtherDoc)
	}
}

// changes map form: only the requested document's edits survive.
func TestParseCodeActionsChangesForm(t *testing.T) {
	res := json.RawMessage(`[{
		"title": "Fix All",
		"kind": "source.fixAll",
		"edit": {"changes": {
			"` + codeActionURI + `": [` + editJSON(1, "any") + `],
			"` + codeActionOtherURI + `": [` + editJSON(1, "x") + `, ` + editJSON(2, "y") + `]
		}}
	}]`)
	out, stats, err := parseCodeActions(res, codeActionURI, "utf-8", 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 || len(out[0].Edits) != 1 || out[0].Edits[0].NewText != "any" {
		t.Fatalf("out = %+v", out)
	}
	if stats.DroppedOtherDoc != 2 {
		t.Errorf("DroppedOtherDoc = %d, want 2", stats.DroppedOtherDoc)
	}
}

// Command-only entries are rejected (counted), never surfaced.
func TestParseCodeActionsCommandOnlyRejected(t *testing.T) {
	res := json.RawMessage(`[
		{"title": "Run Thing", "command": {"title": "Run Thing", "command": "thing.do", "arguments": [1]}},
		{"title": "Organize Imports", "kind": "source.organizeImports",
		 "edit": {"changes": {"` + codeActionURI + `": [` + editJSON(0, "z") + `]}}}
	]`)
	out, stats, err := parseCodeActions(res, codeActionURI, "utf-16", 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 || out[0].Kind != "source.organizeImports" {
		t.Fatalf("out = %+v, want only the edit-bearing action", out)
	}
	if stats.SkippedCommands != 1 {
		t.Errorf("SkippedCommands = %d, want 1", stats.SkippedCommands)
	}
	for _, a := range out {
		if strings.Contains(a.Title, "Run Thing") {
			t.Errorf("command-only action surfaced: %+v", a)
		}
	}
}

// A TextDocumentEdit.version that does not match the version last
// sent to the server rejects the whole action; a matching version
// (or no version) passes, and checkVersion=false skips the check.
func TestParseCodeActionsVersionMismatchRejects(t *testing.T) {
	mk := func(version string) json.RawMessage {
		v := ""
		if version != "" {
			v = `, "version": ` + version
		}
		return json.RawMessage(`[{"title": "Fix All", "kind": "source.fixAll",
			"edit": {"documentChanges": [
				{"textDocument": {"uri": "` + codeActionURI + `"` + v + `},
				 "edits": [` + editJSON(0, "z") + `]}]}}]`)
	}
	out, stats, err := parseCodeActions(mk("9"), codeActionURI, "utf-16", 3, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 0 || stats.RejectedVersion != 1 {
		t.Fatalf("mismatch: out=%+v stats=%+v, want rejected", out, stats)
	}
	out, stats, err = parseCodeActions(mk("3"), codeActionURI, "utf-16", 3, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 || stats.RejectedVersion != 0 {
		t.Fatalf("match: out=%+v stats=%+v", out, stats)
	}
	out, _, err = parseCodeActions(mk(""), codeActionURI, "utf-16", 3, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 {
		t.Fatalf("no version field: out=%+v, want accepted", out)
	}
	out, _, err = parseCodeActions(mk("9"), codeActionURI, "utf-16", 3, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 {
		t.Fatalf("check disabled: out=%+v, want accepted", out)
	}
}
