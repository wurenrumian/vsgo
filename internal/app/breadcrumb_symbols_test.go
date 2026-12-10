package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/lsp"
	"vsgo/internal/transport"
)

// symbolChainAt over a hand-built two-level outline: the deepest
// containing symbol's ancestor stack wins; outside every range the
// chain is empty.
func TestSymbolChainAt(t *testing.T) {
	syms := []lsp.Symbol{
		{Name: "Outer", Line: 0, EndLine: 9, Depth: 0},
		{Name: "Inner", Line: 3, EndLine: 6, Depth: 1},
		{Name: "Deep", Line: 4, EndLine: 5, Depth: 2},
		{Name: "Sibling", Line: 7, EndLine: 8, Depth: 1},
		{Name: "Next", Line: 12, EndLine: 15, Depth: 0},
	}
	cases := map[int][]string{
		0:  {"Outer"},
		3:  {"Outer", "Inner"},
		4:  {"Outer", "Inner", "Deep"},
		5:  {"Outer", "Inner", "Deep"},
		6:  {"Outer", "Inner"},
		7:  {"Outer", "Sibling"},
		9:  {"Outer"},
		10: {},
		13: {"Next"},
	}
	for line, want := range cases {
		var gotNames []string
		for _, sy := range symbolChainAt(syms, line) {
			gotNames = append(gotNames, sy.Name)
		}
		if strings.Join(gotNames, ",") != strings.Join(want, ",") {
			t.Errorf("line %d: chain %v, want %v", line, gotNames, want)
		}
	}
}

// End-to-end: activation fetches the outline through the symbol
// seam, the breadcrumb strip gains the caret's symbol chain in
// order, moving out of every symbol drops the segments again, and
// clicking a segment lands the caret on the symbol's first line.
func TestBreadcrumbSymbolSegments(t *testing.T) {
	dir := writeFixture(t)
	// writeFixture's main.go: 0 package, 1 blank, 2 comment,
	// 3 helper, 4 blank, 5 main, 6 (trailing empty). Append two
	// more lines so a caret can sit below every symbol.
	p := filepath.Join(dir, "main.go")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, append(b, "// tail\n// tail2\n"...), 0o644); err != nil {
		t.Fatal(err)
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.symbolSource = func(ctx context.Context, uri string) ([]lsp.Symbol, error) {
		return []lsp.Symbol{
			{Name: "OuterSym", Line: 0, EndLine: 5, Depth: 0},
			{Name: "InnerSym", Line: 3, EndLine: 4, Depth: 1},
			{Name: "OtherSym", Line: 5, EndLine: 5, Depth: 0},
		}, nil
	}
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)

	d := a.openRel("main.go", nil, false)
	if d == nil {
		t.Fatal("openRel main.go = nil")
	}
	if !pollUntil(tt, func() bool { return len(a.docSyms["main.go"]) == 3 }) {
		t.Fatalf("outline never cached: %v", a.docSyms)
	}
	tt.Advance(100 * time.Millisecond)

	// Caret inside InnerSym: both names, outer first. (Poll: the
	// strip re-renders on caret/cache signals over settle steps.
	// GoTo is re-applied until it sticks: a one-shot GoTo can be
	// swallowed by the doc's pendingGoto restore on a slow runner —
	// the caret then stays at line 0 and InnerSym never renders.)
	if !pollUntil(tt, func() bool {
		if d.State.CursorPos().Line != 3 {
			d.State.GoTo(editor.Pos{Line: 3, Col: 0})
		}
		return indexOfText(tt.Texts(), "InnerSym") >= 0
	}) {
		t.Fatalf("InnerSym segment never rendered: texts=%q", tt.Texts())
	}
	texts := tt.Texts()
	oi, ii := indexOfText(texts, "OuterSym"), indexOfText(texts, "InnerSym")
	if oi < 0 || oi > ii {
		t.Fatalf("breadcrumb chain missing/out of order: outer=%d inner=%d texts=%q", oi, ii, texts)
	}
	if indexOfText(texts, "OtherSym") >= 0 {
		t.Fatalf("OtherSym segment shown while caret in InnerSym: texts=%q", texts)
	}

	// Clicking the inner segment lands on its first line. Move to
	// InnerSym's second line first so the click proves the landing,
	// not the starting point. (GoTo re-applied until it sticks, as
	// above.)
	if !pollUntil(tt, func() bool {
		if d.State.CursorPos().Line != 4 {
			d.State.GoTo(editor.Pos{Line: 4, Col: 0})
		}
		return indexOfText(tt.Texts(), "InnerSym") >= 0 && d.State.CursorPos().Line == 4
	}) {
		t.Fatalf("caret never settled on line 4: texts=%q", tt.Texts())
	}
	// The segment appears in the tree a frame before its rect
	// settles for hit-testing; retry the click across frames.
	var clickErr error
	for i := 0; i < 30; i++ {
		if clickErr = tt.Click("crumbsym:InnerSym"); clickErr == nil {
			break
		}
		tt.Frame()
	}
	if clickErr != nil {
		t.Fatalf("click inner segment: %v (texts=%q)", clickErr, tt.Texts())
	}
	if !pollUntil(tt, func() bool { return d.State.CursorPos().Line == 3 }) {
		t.Fatalf("caret after segment click = line %d, want 3", d.State.CursorPos().Line)
	}

	// Caret below every symbol: path segments only.
	if !pollUntil(tt, func() bool {
		if d.State.CursorPos().Line != 8 {
			d.State.GoTo(editor.Pos{Line: 8, Col: 0})
		}
		ts := tt.Texts()
		return indexOfText(ts, "OuterSym") < 0 && indexOfText(ts, "InnerSym") < 0
	}) {
		t.Fatalf("symbol segments shown with caret outside: texts=%q", tt.Texts())
	}
	if !tt.HasText("main.go") {
		t.Fatalf("file segment missing after symbols dropped: texts=%q", tt.Texts())
	}
}

func indexOfText(texts []string, want string) int {
	for i, t := range texts {
		if t == want {
			return i
		}
	}
	return -1
}
