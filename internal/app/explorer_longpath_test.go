package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/transport"
	"vsgo/internal/workspace"
)

func TestMiddleEllipsisPreservesTailAndExtension(t *testing.T) {
	tests := []struct {
		name string
		in   string
		max  int
		want string
	}{
		{"short unchanged", "main.go", 36, "main.go"},
		{"long file keeps extension", strings.Repeat("a", 30) + ".go", 20,
			strings.Repeat("a", 13) + "…" + strings.Repeat("a", 3) + ".go"},
		{"long dir keeps tail", strings.Repeat("d", 30), 20,
			strings.Repeat("d", 13) + "…" + strings.Repeat("d", 6)},
		{"compact chain keeps last segment", strings.Repeat("a", 15) + "/" + strings.Repeat("b", 15) + "/" + strings.Repeat("c", 15), 24,
			strings.Repeat("a", 15) + "…" + strings.Repeat("c", 8)},
		{"unicode runes intact", strings.Repeat("界", 25) + ".go", 20,
			strings.Repeat("界", 13) + "…" + strings.Repeat("界", 3) + ".go"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := middleEllipsis(tc.in, tc.max)
			if got != tc.want {
				t.Fatalf("middleEllipsis(%q, %d) = %q, want %q", tc.in, tc.max, got, tc.want)
			}
			if n := utf8.RuneCountInString(got); n > tc.max {
				t.Errorf("result %d runes exceeds max %d", n, tc.max)
			}
		})
	}
}

func TestTreeIndentWidthCapped(t *testing.T) {
	for depth, want := range map[int]float32{-1: 0, 0: 0, 1: 14, 7: 98, 8: 112, 20: 112, 100: 112} {
		if got := treeIndentWidth(depth); got != want {
			t.Errorf("treeIndentWidth(%d) = %v, want %v", depth, got, want)
		}
	}
}

func TestTreeRowLabelDeepHintAndShallowUnchanged(t *testing.T) {
	// Shallow rows keep the full name and show no hint.
	label, hint := treeRowLabel(workspace.Node{Rel: "a/b/short.go", Name: "short.go"}, 2)
	if label != "short.go" || hint != "" {
		t.Fatalf("shallow = (%q, %q), want (short.go, \"\")", label, hint)
	}
	// Deep rows hint the last two parent segments.
	parts := make([]string, 0, 20)
	for i := 1; i <= 19; i++ {
		parts = append(parts, fmt.Sprintf("d%02d", i))
	}
	rel := strings.Join(append(parts, "deep.go"), "/")
	label, hint = treeRowLabel(workspace.Node{Rel: rel, Name: "deep.go"}, 19)
	if label != "deep.go" || hint != "d18/d19" {
		t.Fatalf("deep = (%q, %q), want (deep.go, d18/d19)", label, hint)
	}
	long := strings.Repeat("a", 15) + "/" + strings.Repeat("b", 15) + "/" + strings.Repeat("c", 15)
	label, _ = treeRowLabel(workspace.Node{Rel: long, Name: long, IsDir: true}, 0)
	if want := strings.Repeat("a", 15) + "/" + strings.Repeat("b", 7) + "…" + strings.Repeat("c", 12); label != want {
		t.Fatalf("long compact label = %q, want %q", label, want)
	}
	if got := treeParentHint("."); got != "" {
		t.Errorf("treeParentHint(.) = %q, want \"\"", got)
	}
	if got := treeParentHint("a/file.go"); got != "a" {
		t.Errorf("treeParentHint(a/file.go) = %q, want a", got)
	}
}

func TestTreeRenameSelectionUsesFullNameNotLabel(t *testing.T) {
	n := workspace.Node{Rel: strings.Repeat("a", 40) + ".go", Name: strings.Repeat("a", 40) + ".go"}
	lo, hi := treeRenameSelection(n)
	if lo != 0 || hi != 40 {
		t.Fatalf("selection = (%d, %d), want stem (0, 40)", lo, hi)
	}
}

func TestExplorerLongPathDeepTree(t *testing.T) {
	dir := tempDirRetry(t)
	longName := strings.Repeat("a", 40) + ".go"
	longLabel := strings.Repeat("a", 23) + "…" + strings.Repeat("a", 9) + ".go"
	files := []string{longName}
	rel := ""
	ancestors := []string{}
	for i := 1; i <= 19; i++ {
		d := fmt.Sprintf("d%02d", i)
		if rel == "" {
			rel = d
		} else {
			rel += "/" + d
		}
		ancestors = append(ancestors, rel)
		files = append(files, rel+"/keep"+d+".txt")
	}
	deepRel := rel + "/deep.go"
	files = append(files, deepRel)
	for _, f := range files {
		p := filepath.Join(dir, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1200, 1600)
	tt.Advance(200 * time.Millisecond)
	a.postRun(func() {
		for _, r := range ancestors {
			a.treeOpen.Add(r)
		}
	})
	tt.Advance(100 * time.Millisecond)

	// Long root file shows the middle-ellipsized label, clicks by real rel.
	if _, ok := tt.Find(longLabel); !ok {
		t.Fatalf("ellipsized long label %q not shown; texts=%q", longLabel, tt.Texts())
	}
	if err := tt.Click(longLabel); err != nil {
		t.Fatal(err)
	}
	tt.Advance(50 * time.Millisecond)
	if got := a.activeRel.Peek(); got != longName {
		t.Fatalf("activeRel after long-label click = %q, want %q", got, longName)
	}

	// Deep file: visible, marker and parent hint present. Find returns
	// the row box for named rows, but the hint is a plain text, so its
	// X measures the capped indent plus arrow, icon and name.
	_, ok1 := tt.Find("d01")
	deep, ok2 := tt.Find("deep.go")
	_, ok3 := tt.Find("d15")
	if !ok1 || !ok2 || !ok3 {
		t.Fatalf("deep tree rows missing d01=%v deep=%v d15=%v; texts=%q", ok1, ok2, ok3, tt.Texts())
	}
	if _, ok := tt.Find("↳"); !ok {
		t.Fatalf("deep marker missing; texts=%q", tt.Texts())
	}
	hintRect, ok := tt.Find("d18/d19")
	if !ok {
		t.Fatalf("parent hint d18/d19 missing; texts=%q", tt.Texts())
	}
	if d := hintRect.X - deep.X; d < 150 || d > 300 {
		t.Errorf("deep hint X - row X = %.1f, want capped indent + name within (150, 300); uncapped depth 19 would exceed it", d)
	}

	// Clicking the deep row opens its real rel.
	if err := tt.Click("deep.go"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if got := a.activeRel.Peek(); got != deepRel {
		t.Fatalf("activeRel after deep click = %q, want %q", got, deepRel)
	}

	// Rename still targets the real rel and the new name shows.
	a.postRun(func() {
		n, ok := a.proj.Find(deepRel)
		if !ok {
			return
		}
		a.startTreeRename(n)
		a.treeRenameInput.Set("renamed.go")
		a.commitTreeRename()
	})
	tt.Advance(100 * time.Millisecond)
	newRel := rel + "/renamed.go"
	if n, ok := a.proj.Find(newRel); !ok || n.Name != "renamed.go" {
		t.Fatalf("renamed deep file = %+v ok=%v, want %q; texts=%q", n, ok, newRel, tt.Texts())
	}
	if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(newRel))); err != nil {
		t.Fatalf("renamed file missing on disk: %v", err)
	}
	if !tt.HasText("renamed.go") {
		t.Fatalf("renamed.go not shown after rename; texts=%q", tt.Texts())
	}
}
