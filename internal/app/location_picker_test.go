package app

import (
	"testing"

	"vsgo/internal/lsp"
)

// T-0032①: location rows are "basename:line" (":col" when a line
// holds several places or the result is references), deduped by
// (path, line, col), with the directory as Sub — project-relative
// inside, absolute outside. The full file:// URI never titles a row.
func TestLocationPickItemsLabelsDedupeAndDirs(t *testing.T) {
	a, _ := openTreeApp(t)
	uriToRel := a.proj.T.URIToRel
	relURI := func(rel string) string { return a.proj.T.RelURI(rel) }
	outURI := a.proj.T.AbsURI("/outside/pkg/strings.go")

	locs := []lsp.Location{
		{URI: relURI("src/sub/deep.go"), Line: 2, Character: 5},
		{URI: relURI("src/sub/deep.go"), Line: 2, Character: 10}, // same line: gets a column
		{URI: relURI("src/sub/deep.go"), Line: 2, Character: 5},  // exact duplicate: dropped
		{URI: relURI("src/top.go"), Line: 0, Character: 0},
		{URI: relURI("README.md"), Line: 0, Character: 3},
		{URI: outURI, Line: 41, Character: 7},
	}
	items := locationPickItems(locs, false, uriToRel)
	if len(items) != 5 {
		t.Fatalf("items = %d, want 5 after dedupe: %+v", len(items), items)
	}
	want := []struct{ title, sub, rel string }{
		{"deep.go:3:6", "src/sub", "src/sub/deep.go"},
		{"deep.go:3:11", "src/sub", "src/sub/deep.go"},
		{"top.go:1", "src", "src/top.go"},
		{"README.md:1", ".", "README.md"},
		{"strings.go:42", "/outside/pkg", ""},
	}
	for i, w := range want {
		it := items[i]
		if it.Title != w.title || it.Sub != w.sub || it.Rel != w.rel {
			t.Errorf("row %d = {Title:%q Sub:%q Rel:%q}, want {%q %q %q}", i, it.Title, it.Sub, it.Rel, w.title, w.sub, w.rel)
		}
		if it.Loc == nil {
			t.Errorf("row %d: Loc nil, choosing it must jump", i)
		}
	}
	// References: every row carries its column, even a lone one.
	refs := locationPickItems(locs[:1], true, uriToRel)
	if len(refs) != 1 || refs[0].Title != "deep.go:3:6" {
		t.Errorf("references row = %+v, want deep.go:3:6", refs)
	}
	// The app wiring (project transport) agrees with the helper,
	// and the outside row keeps Rel empty so jumpToLocation's
	// outside-project refusal (③, unchanged) still owns it.
	a.openLocationsPicker(locs)
	if len(a.locItems) != 5 || a.locItems[4].Title != "strings.go:42" || a.locItems[4].Sub != "/outside/pkg" {
		t.Errorf("locItems = %+v", a.locItems)
	}
	a.closePicker()
}
