package app

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/transport"
)

func pinLines(pins []stickyPin) []string {
	out := make([]string, len(pins))
	for i, p := range pins {
		out[i] = fmt.Sprintf("%d:%s", p.line, p.text)
	}
	return out
}

func TestStickyScopeGoFunction(t *testing.T) {
	lines := []string{
		"package p",      // 0
		"",               // 1
		"func Alpha() {", // 2
		"\tx := 1",       // 3
		"\tif x > 0 {",   // 4
		"\t\ty := 2",     // 5
		"\t\t_ = y",      // 6
		"\t}",            // 7
		"\tz := 3",       // 8
		"}",              // 9
		"",               // 10
		"func Beta() {",  // 11
		"\treturn",       // 12
		"}",              // 13
	}
	cases := map[int][]string{
		0: nil,
		2: nil,
		5: {"2:func Alpha() {", "4:if x > 0 {"},
		8: {"2:func Alpha() {"},
	}
	for fv, want := range cases {
		got := pinLines(stickyPinsForLines(lines, fv, 2, true, 4))
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("pinsFor(%d) = %v, want %v", fv, got, want)
		}
	}
	// A blank first-visible line pins by the next non-blank line's indent.
	blankLines := []string{"func F() {", "\tx := 1", "", "\ty := 2", "}"}
	if got := pinLines(stickyPinsForLines(blankLines, 2, 2, true, 4)); strings.Join(got, "|") != "0:func F() {" {
		t.Errorf("blank first-visible pins = %v, want func line", got)
	}
}

func TestStickyScopeNestedStruct(t *testing.T) {
	lines := []string{
		"type Config struct {", // 0
		"\tServer struct {",    // 1
		"\t\tHost string",      // 2
		"\t\tPort int",         // 3
		"\t}",                  // 4
		"\tName string",        // 5
		"}",                    // 6
	}
	if got := pinLines(stickyPinsForLines(lines, 2, 2, true, 4)); strings.Join(got, "|") != "0:type Config struct {|1:Server struct {" {
		t.Errorf("struct pins = %v, want type + Server", got)
	}
	if got := pinLines(stickyPinsForLines(lines, 5, 2, true, 4)); strings.Join(got, "|") != "0:type Config struct {" {
		t.Errorf("after struct pins = %v, want type only", got)
	}
}

func TestStickyScopePlainText(t *testing.T) {
	lines := []string{
		"Chapter One",      // 0
		"  intro text",     // 1
		"  Section A",      // 2
		"    detail line",  // 3
		"    more detail",  // 4
		"  Section B",      // 5
		"    other detail", // 6
	}
	if got := pinLines(stickyPinsForLines(lines, 3, 2, false, 4)); strings.Join(got, "|") != "0:Chapter One|2:Section A" {
		t.Errorf("text pins = %v, want chapter + section A", got)
	}
	if got := pinLines(stickyPinsForLines(lines, 6, 2, false, 4)); strings.Join(got, "|") != "0:Chapter One|5:Section B" {
		t.Errorf("text pins in B = %v, want chapter + section B", got)
	}
}

func TestStickyScopeNoScope(t *testing.T) {
	lines := []string{"one", "two", "three", "four", "five", "six"}
	if got := stickyPinsForLines(lines, 3, 2, false, 4); len(got) != 0 {
		t.Errorf("flat text pins = %v, want none", pinLines(got))
	}
	if got := stickyPinsForLines(lines, 3, 2, true, 4); len(got) != 0 {
		t.Errorf("flat go pins = %v, want none", pinLines(got))
	}
}

func TestStickyScopeTwoLevelLimit(t *testing.T) {
	lines := []string{
		"func F() {",     // 0
		"\tif a {",       // 1
		"\t\tif b {",     // 2
		"\t\t\tif c {",   // 3
		"\t\t\t\tdeep()", // 4
		"\t\t\t}",        // 5
		"\t\t}",          // 6
		"\t}",            // 7
		"}",              // 8
	}
	got := pinLines(stickyPinsForLines(lines, 4, 2, true, 4))
	if strings.Join(got, "|") != "2:if b {|3:if c {" {
		t.Fatalf("two-level pins = %v, want innermost two", got)
	}
}

func TestStickyScopeDepthLimit(t *testing.T) {
	lines := []string{
		"func F() {",     // 0
		"\tif a {",       // 1
		"\t\tif b {",     // 2
		"\t\t\tif c {",   // 3
		"\t\t\t\tdeep()", // 4
	}
	cases := map[int]string{
		1: "3:if c {",
		2: "2:if b {|3:if c {",
		3: "1:if a {|2:if b {|3:if c {",
	}
	for depth, want := range cases {
		got := pinLines(stickyPinsForLines(lines, 4, depth, true, 4))
		if strings.Join(got, "|") != want {
			t.Errorf("depth %d pins = %v, want %v", depth, got, want)
		}
	}
}

func TestStickyScrollDepthEffective(t *testing.T) {
	three := 3
	a, _, _, _ := openPanelProjectAppUser(t, `{"editorStickyScrollDepth":1}`, &Settings{EditorStickyScrollDepth: &three})
	if got := a.effectiveEditorStickyScrollDepth(); got != 1 {
		t.Fatalf("folder depth = %d, want 1", got)
	}
	a.folder = folderPrefs{}
	if got := a.effectiveEditorStickyScrollDepth(); got != 3 {
		t.Fatalf("user depth = %d, want 3", got)
	}
	a.settings.EditorStickyScrollDepth = nil
	if got := a.effectiveEditorStickyScrollDepth(); got != 2 {
		t.Fatalf("unset depth = %d, want default 2", got)
	}
	big, zero := 99, 0
	a.settings.EditorStickyScrollDepth = &big
	if got := a.effectiveEditorStickyScrollDepth(); got != 3 {
		t.Fatalf("depth 99 = %d, want clamped 3", got)
	}
	a.settings.EditorStickyScrollDepth = &zero
	if got := a.effectiveEditorStickyScrollDepth(); got != 1 {
		t.Fatalf("depth 0 = %d, want clamped 1", got)
	}
}

func TestStickyScrollDepthSettingsPanelRow(t *testing.T) {
	_, tt, p, _ := openPanelProjectApp(t, "")
	panelOpen(t, tt)
	panelClick(t, tt, "Editor category")
	if !tt.HasText("Sticky Scroll Depth") {
		t.Fatalf("depth row missing; texts=%q", tt.Texts())
	}
	panelClick(t, tt, "Sticky Scroll Depth increase")
	if !pollUntil(tt, func() bool {
		d := loadSettings(p).EditorStickyScrollDepth
		return d != nil && *d == 3
	}) {
		t.Fatalf("depth after increase = %v, want 3", loadSettings(p).EditorStickyScrollDepth)
	}
	panelClick(t, tt, "Sticky Scroll Depth decrease")
	if !pollUntil(tt, func() bool {
		d := loadSettings(p).EditorStickyScrollDepth
		return d != nil && *d == 2
	}) {
		t.Fatalf("depth after decrease = %v, want 2", loadSettings(p).EditorStickyScrollDepth)
	}
}

func writeStickyFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	lines := []string{
		"package main",   // 0
		"",               // 1
		"func Alpha() {", // 2
		"\tx := 0",       // 3
		"\tif x >= 0 {",  // 4
	}
	for range 40 {
		lines = append(lines, "\t\tx += 1") // 5..44
	}
	lines = append(lines,
		"\t}",           // 45
		"\tz := x",      // 46
		"\t_ = z",       // 47
		"}",             // 48
		"",              // 49
		"func Beta() {", // 50
	)
	for range 60 {
		lines = append(lines, "\tx++") // 51..110
	}
	lines = append(lines, "}") // 111
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module fixture\n\ngo 1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func openStickyDoc(t *testing.T, off bool) (*App, *ui.Tester, float32, float32) {
	t.Helper()
	lt, err := transport.NewLocal(writeStickyFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	if off {
		f := false
		a.settings.EditorStickyScroll = &f
	}
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1200, 800)
	t.Cleanup(tt.Close)
	tt.Advance(200 * time.Millisecond)
	doc := a.openRel("main.go", nil, false)
	if doc == nil {
		t.Fatal("openRel(main.go) = nil")
	}
	tt.Advance(100 * time.Millisecond)
	r := a.editorEl.Bounds()
	if r.W <= 0 || r.H <= 0 {
		t.Fatalf("editor bounds empty: %+v", r)
	}
	return a, tt, r.X + r.W/2, r.Y + r.H/2 + 60
}

func TestStickyScrollPinsAndClick(t *testing.T) {
	a, tt, cx, cy := openStickyDoc(t, false)
	doc := a.activeDoc()
	if doc == nil || doc.State == nil {
		t.Fatal("active doc/state nil")
	}
	st := doc.State
	if !pollUntil(tt, func() bool {
		return st.ViewportHeight() > 0 && st.LineTop(112) > 2*st.ViewportHeight()
	}) {
		t.Fatalf("layout not ready: vh=%.1f total=%.1f", st.ViewportHeight(), st.LineTop(112))
	}

	// Precise wheel to put line 10 first-visible, inside the if block.
	dy := float32(st.LineTop(10) - st.ScrollY())
	tt.Wheel(ui.Point{X: cx, Y: cy}, 0, dy, true, 0)
	if !pollUntil(tt, func() bool {
		return tt.HasExactText("func Alpha() {") && tt.HasExactText("if x >= 0 {")
	}) {
		t.Fatalf("pinned rows missing; texts=%q scrollY=%.1f", tt.Texts(), st.ScrollY())
	}

	// Clicking the func pin scrolls it to the top and leaves the caret.
	caretLine := st.CursorPos().Line
	var clickErr error
	for range 30 {
		if clickErr = tt.Click("sticky:2"); clickErr == nil {
			break
		}
		tt.Frame()
	}
	if clickErr != nil {
		t.Fatalf("click sticky pin: %v (texts=%q)", clickErr, tt.Texts())
	}
	if !pollUntil(tt, func() bool { return math.Abs(st.ScrollY()-st.LineTop(2)) < 1 }) {
		t.Fatalf("after pin click ScrollY = %.1f, want LineTop(2)=%.1f", st.ScrollY(), st.LineTop(2))
	}
	if got := st.CursorPos().Line; got != caretLine {
		t.Fatalf("caret after pin click = line %d, want unchanged %d", got, caretLine)
	}

	// Scroll back in and edit the scope line: the pin must not go stale.
	st.ScrollTo(10)
	a.publishStickyScroll()
	if !pollUntil(tt, func() bool { return tt.HasExactText("func Alpha() {") }) {
		t.Fatalf("pins did not return after ScrollTo; texts=%q", tt.Texts())
	}
	st.GoTo(editor.Pos{Line: 2, Col: 5})
	st.Insert("Z")
	st.ScrollTo(10)
	a.publishStickyScroll()
	if !pollUntil(tt, func() bool {
		return tt.HasExactText("func ZAlpha() {") && !tt.HasExactText("func Alpha() {")
	}) {
		t.Fatalf("stale pin after edit; texts=%q", tt.Texts())
	}
}

func TestStickyScrollOffPinsNothing(t *testing.T) {
	a, tt, cx, cy := openStickyDoc(t, true)
	doc := a.activeDoc()
	if doc == nil || doc.State == nil {
		t.Fatal("active doc/state nil")
	}
	st := doc.State
	if !pollUntil(tt, func() bool { return st.ViewportHeight() > 0 }) {
		t.Fatal("layout never ready")
	}
	dy := float32(st.LineTop(10) - st.ScrollY())
	tt.Wheel(ui.Point{X: cx, Y: cy}, 0, dy, true, 0)
	tt.Advance(200 * time.Millisecond)
	if tt.HasExactText("func Alpha() {") || tt.HasExactText("if x >= 0 {") {
		t.Fatalf("pins shown with setting off; texts=%q", tt.Texts())
	}
	for _, c := range a.stickyControllers {
		if c.indexOK {
			t.Fatal("sticky index built with setting off, want zero measure")
		}
	}
}

func TestStickyScrollFlushTop(t *testing.T) {
	a, tt, cx, cy := openStickyDoc(t, false)
	doc := a.activeDoc()
	if doc == nil || doc.State == nil {
		t.Fatal("active doc/state nil")
	}
	st := doc.State
	if !pollUntil(tt, func() bool {
		return st.ViewportHeight() > 0 && st.LineTop(112) > 2*st.ViewportHeight()
	}) {
		t.Fatalf("layout not ready: vh=%.1f total=%.1f", st.ViewportHeight(), st.LineTop(112))
	}
	dy := float32(st.LineTop(10) - st.ScrollY())
	tt.Wheel(ui.Point{X: cx, Y: cy}, 0, dy, true, 0)
	if !pollUntil(tt, func() bool { return tt.HasExactText("func Alpha() {") }) {
		t.Fatalf("pinned row missing; texts=%q", tt.Texts())
	}
	tt.Advance(100 * time.Millisecond)
	// Top(0) against the editor column: the pin starts at the column
	// top, 2px above the editor element (its MarginTop(2) strip), so
	// no background gap shows between the pin and the tab bar above.
	eb := a.editorEl.Bounds()
	r, ok := tt.Find("sticky:2")
	if !ok {
		t.Fatalf("sticky:2 not found; texts=%q", tt.Texts())
	}
	if r.Y != eb.Y-2 || r.X != eb.X || r.W != eb.W {
		t.Fatalf("sticky rect=%+v editor=%+v, want flush top (editor.Y-2) and full editor width", r, eb)
	}
}

func TestStickyScrollHidesWhileFindBarOpen(t *testing.T) {
	a, tt, cx, cy := openStickyDoc(t, false)
	doc := a.activeDoc()
	if doc == nil || doc.State == nil {
		t.Fatal("active doc/state nil")
	}
	st := doc.State
	if !pollUntil(tt, func() bool {
		return st.ViewportHeight() > 0 && st.LineTop(112) > 2*st.ViewportHeight()
	}) {
		t.Fatalf("layout not ready: vh=%.1f total=%.1f", st.ViewportHeight(), st.LineTop(112))
	}
	st.GoTo(editor.Pos{Line: 10, Col: 4})
	dy := float32(st.LineTop(10) - st.ScrollY())
	tt.Wheel(ui.Point{X: cx, Y: cy}, 0, dy, true, 0)
	if !pollUntil(tt, func() bool { return tt.HasExactText("func Alpha() {") }) {
		t.Fatalf("pinned row missing before Find; texts=%q", tt.Texts())
	}

	st.Run(editor.Find)
	if !pollUntil(tt, func() bool { return a.editorTopBarOpen(st) && !tt.HasExactText("func Alpha() {") }) {
		t.Fatalf("sticky pin still visible while Find bar is open; topBar=%v texts=%q", a.editorTopBarOpen(st), tt.Texts())
	}

	tt.Key(0, ui.KeyEscape)
	if !pollUntil(tt, func() bool { return !a.editorTopBarOpen(st) && tt.HasExactText("func Alpha() {") }) {
		t.Fatalf("sticky pin did not auto-return after closing Find bar; topBar=%v scrollY=%.1f texts=%q", a.editorTopBarOpen(st), st.ScrollY(), tt.Texts())
	}
}
