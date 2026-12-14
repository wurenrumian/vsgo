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

func siblingNames(syms []lsp.Symbol) []string {
	names := make([]string, len(syms))
	for i, sy := range syms {
		names[i] = sy.Name
	}
	return names
}

// symbolSiblings groups by Depth within the chain parent's range:
// methods under one struct, top-level and flat symbols, children-only
// parents, nested symbols, and the parent line bounds.
func TestSymbolSiblings(t *testing.T) {
	at := func(syms []lsp.Symbol, line int) []string {
		chain := symbolChainAt(syms, line)
		if len(chain) == 0 {
			t.Fatalf("line %d: empty chain", line)
		}
		return siblingNames(symbolSiblings(syms, chain, len(chain)-1))
	}
	check := func(name string, got []string, want string) {
		t.Helper()
		if strings.Join(got, ",") != want {
			t.Errorf("%s: siblings %v, want %v", name, got, want)
		}
	}

	t.Run("methods under same struct", func(t *testing.T) {
		syms := []lsp.Symbol{
			{Name: "Store", Line: 0, EndLine: 20, Depth: 0},
			{Name: "Save", Line: 1, EndLine: 5, Depth: 1},
			{Name: "Load", Line: 6, EndLine: 10, Depth: 1},
			{Name: "Close", Line: 11, EndLine: 15, Depth: 1},
		}
		check("in Save", at(syms, 2), "Save,Load,Close")
		check("in Load", at(syms, 7), "Save,Load,Close")
	})

	t.Run("nested struct inside function not listed", func(t *testing.T) {
		syms := []lsp.Symbol{
			{Name: "Func", Line: 0, EndLine: 30, Depth: 0},
			{Name: "Nested", Line: 2, EndLine: 9, Depth: 1},
			{Name: "NestedField", Line: 3, EndLine: 5, Depth: 2},
			{Name: "Local", Line: 10, EndLine: 12, Depth: 1},
			{Name: "Other", Line: 31, EndLine: 35, Depth: 0},
		}
		check("in Func", at(syms, 1), "Func,Other")
		check("in Nested", at(syms, 8), "Nested,Local")
	})

	t.Run("top-level functions", func(t *testing.T) {
		syms := []lsp.Symbol{
			{Name: "A", Line: 0, EndLine: 2, Depth: 0},
			{Name: "B", Line: 5, EndLine: 7, Depth: 0},
			{Name: "C", Line: 9, EndLine: 11, Depth: 0},
		}
		check("in B", at(syms, 6), "A,B,C")
	})

	t.Run("symbol with children only has no siblings", func(t *testing.T) {
		syms := []lsp.Symbol{
			{Name: "Parent", Line: 0, EndLine: 10, Depth: 0},
			{Name: "Child", Line: 2, EndLine: 3, Depth: 1},
		}
		check("in Parent", at(syms, 1), "Parent")
	})

	t.Run("flat symbol list without children", func(t *testing.T) {
		syms := []lsp.Symbol{
			{Name: "X", Line: 0, Depth: 0},
			{Name: "Y", Line: 3, Depth: 0},
			{Name: "Z", Line: 6, Depth: 0},
		}
		check("in Y", at(syms, 3), "X,Y,Z")
	})

	t.Run("parent line bounds respected", func(t *testing.T) {
		syms := []lsp.Symbol{
			{Name: "Before", Line: 2, EndLine: 3, Depth: 1},
			{Name: "Parent", Line: 10, EndLine: 15, Depth: 0},
			{Name: "Inside", Line: 11, EndLine: 12, Depth: 1},
			{Name: "Inside2", Line: 13, EndLine: 14, Depth: 1},
			{Name: "After", Line: 16, EndLine: 18, Depth: 1},
		}
		check("in Inside", at(syms, 11), "Inside,Inside2")
	})

	t.Run("out of range idx", func(t *testing.T) {
		syms := []lsp.Symbol{{Name: "A", Line: 0, Depth: 0}}
		if got := symbolSiblings(syms, nil, 0); got != nil {
			t.Errorf("empty chain: got %v, want nil", got)
		}
		if got := symbolSiblings(syms, syms, 1); got != nil {
			t.Errorf("idx past chain: got %v, want nil", got)
		}
		if got := symbolSiblings(syms, syms, -1); got != nil {
			t.Errorf("negative idx: got %v, want nil", got)
		}
	})
}

// The caret after the symbol segments lists the innermost symbol's
// siblings with the current one checked; choosing another sibling
// lands the caret on its first line, and outside every symbol the
// caret disappears with the segments.
func TestBreadcrumbSiblingDropdown(t *testing.T) {
	dir := writeFixture(t)
	p := filepath.Join(dir, "main.go")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, append(b, strings.Repeat("// tail\n", 30)...), 0o644); err != nil {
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
			{Name: "Store", Line: 0, EndLine: 20, Depth: 0},
			{Name: "Save", Line: 1, EndLine: 5, Depth: 1},
			{Name: "Load", Line: 6, EndLine: 10, Depth: 1},
			{Name: "Close", Line: 11, EndLine: 15, Depth: 1},
		}, nil
	}
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.ThemedView, 1200, 800)
	tt.Advance(200 * time.Millisecond)

	d := a.openRel("main.go", nil, false)
	if d == nil {
		t.Fatal("openRel main.go = nil")
	}
	if !pollUntil(tt, func() bool { return len(a.docSyms["main.go"]) == 4 }) {
		t.Fatalf("outline never cached: %v", a.docSyms)
	}
	tt.Advance(100 * time.Millisecond)

	if !pollUntil(tt, func() bool {
		if d.State.CursorPos().Line != 3 {
			d.State.GoTo(editor.Pos{Line: 3, Col: 0})
		}
		return indexOfText(tt.Texts(), "Save") >= 0 && indexOfText(tt.Texts(), "▾") >= 0
	}) {
		t.Fatalf("sibling caret never rendered: texts=%q", tt.Texts())
	}

	openMenu := func() {
		t.Helper()
		var clickErr error
		for range 30 {
			if clickErr = tt.Click("crumbsym:siblings"); clickErr == nil {
				break
			}
			tt.Frame()
		}
		if clickErr != nil {
			t.Fatalf("click sibling caret: %v (texts=%q)", clickErr, tt.Texts())
		}
		tt.Advance(100 * time.Millisecond)
		if tt.SystemMenu() != nil {
			t.Fatal("sibling menu should be drawn in-window, not native")
		}
		for _, want := range []string{"Save", "Load", "Close", "Ln 2", "Ln 7", "Ln 12"} {
			if !tt.HasText(want) {
				t.Fatalf("sibling menu missing %q; texts=%q", want, tt.Texts())
			}
		}
	}
	clickMenuItem := func(name string) {
		t.Helper()
		for _, info := range tt.AccessAll() {
			if (info.Role == ui.RoleMenuItem || info.Role == ui.RoleMenuItemCheckBox) && info.Name == name {
				tt.ClickAt(info.Bounds.Center())
				tt.Advance(100 * time.Millisecond)
				return
			}
		}
		t.Fatalf("menu item %q not found; texts=%q", name, tt.Texts())
	}
	menuChecked := func(name string) bool {
		for _, info := range tt.AccessAll() {
			if (info.Role == ui.RoleMenuItem || info.Role == ui.RoleMenuItemCheckBox) && info.Name == name {
				return info.Checked
			}
		}
		return false
	}

	openMenu()
	if !menuChecked("Save") || menuChecked("Load") {
		t.Fatal("current sibling should be the only checked menu item")
	}
	// Choosing the current symbol only closes the menu.
	clickMenuItem("Save")
	if d.State.CursorPos().Line != 3 {
		t.Fatalf("caret after choosing current = line %d, want 3", d.State.CursorPos().Line)
	}
	if tt.HasText("Ln 2") {
		t.Fatal("menu stayed open after choosing current sibling")
	}

	openMenu()
	clickMenuItem("Load")
	if !pollUntil(tt, func() bool { return d.State.CursorPos().Line == 6 }) {
		t.Fatalf("caret after sibling choice = line %d, want 6", d.State.CursorPos().Line)
	}

	// Caret below every symbol: segments and caret both gone.
	if !pollUntil(tt, func() bool {
		if d.State.CursorPos().Line != 30 {
			d.State.GoTo(editor.Pos{Line: 30, Col: 0})
		}
		ts := tt.Texts()
		return indexOfText(ts, "Save") < 0 && indexOfText(ts, "▾") < 0
	}) {
		t.Fatalf("sibling caret shown with caret outside: texts=%q", tt.Texts())
	}
}
