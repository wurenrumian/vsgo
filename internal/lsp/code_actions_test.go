package lsp

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
)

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
