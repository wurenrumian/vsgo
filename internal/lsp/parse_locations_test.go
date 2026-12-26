package lsp

import (
	"encoding/json"
	"testing"
)

func TestParseLocationsEmptyArray(t *testing.T) {
	locs, err := parseLocations(json.RawMessage(`[]`), "utf-16")
	if err != nil {
		t.Fatalf("parseLocations([]) error = %v, want nil", err)
	}
	if len(locs) != 0 {
		t.Fatalf("parseLocations([]) len = %d, want 0", len(locs))
	}
}

func TestParseGlobPatternWorkspaceFolderBaseURI(t *testing.T) {
	raw := json.RawMessage(`{"baseUri":{"uri":"file:///proj/sub","name":"sub"},"pattern":"**/*.go"}`)
	pat, base, err := parseGlobPatternFold(raw, false)
	if err != nil {
		t.Fatalf("parseGlobPatternFold error = %v", err)
	}
	if pat != "**/*.go" || base != "/proj/sub" {
		t.Fatalf("got pat=%q base=%q, want **/*.go and /proj/sub", pat, base)
	}
}
