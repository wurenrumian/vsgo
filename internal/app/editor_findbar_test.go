package app

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/locales"
	"vsgo/internal/transport"
)

func advanceTopBarClose(t *testing.T, tt *ui.Tester) {
	t.Helper()
	tt.Advance(editorTopBarCloseDelay + motionExit + 24*time.Millisecond)
}

func openLongFindApp(t *testing.T) (*App, *ui.Tester, *editor.State) {
	t.Helper()
	dir := t.TempDir()
	var b strings.Builder
	for i := 1; i <= 400; i++ {
		switch i {
		case 300:
			fmt.Fprintf(&b, "needle one match\n")
		case 380:
			fmt.Fprintf(&b, "needle two match\n")
		default:
			fmt.Fprintf(&b, "line %d ordinary text\n", i)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "long.txt"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1200, 800)
	t.Cleanup(tt.Close)
	tt.Advance(200 * time.Millisecond)
	waitTreePrefetched(t, tt, a)
	a.openRel("long.txt", nil, false)
	tt.Advance(200 * time.Millisecond)
	doc, ok := a.bufs.Get("long.txt")
	if !ok || doc.State == nil {
		t.Fatal("long.txt did not open")
	}
	a.editorEl.Focus()
	settleMotion(t, tt)
	return a, tt, doc.State
}

func firstDefaultShortcut(t *testing.T, cmd editor.Command) (ui.Modifiers, ui.Key) {
	t.Helper()
	for _, b := range editor.DefaultBindings() {
		if b.Command == cmd && b.ThenKey == 0 {
			return b.Mods, b.Key
		}
	}
	t.Fatalf("no default single-stroke binding for command %v", cmd)
	return 0, 0
}

func TestFindBarToggleShortcuts(t *testing.T) {
	a, tt := openTreeApp(t)
	a.openRel("src/sub/deep.go", nil, false)
	tt.Advance(200 * time.Millisecond)

	doc, ok := a.bufs.Get("src/sub/deep.go")
	if !ok || doc.State == nil {
		t.Fatal("doc not open")
	}
	st := doc.State
	a.editorEl.Focus()
	tt.Advance(50 * time.Millisecond)

	findMods, findKey := firstDefaultShortcut(t, editor.Find)
	replMods, replKey := firstDefaultShortcut(t, editor.FindReplace)

	// Ctrl+F opens Find; a second Ctrl+F closes it while focus is in the Find bar.
	tt.Key(findMods, findKey)
	tt.Advance(80 * time.Millisecond)
	if !a.editorTopBarOpen(st) {
		t.Fatal("first Find shortcut did not open Find bar")
	}
	if _, ok := tt.Find("Replace all"); ok {
		t.Fatal("Find-only bar unexpectedly showed Replace all")
	}

	tt.Key(findMods, findKey)
	advanceTopBarClose(t, tt)
	if a.editorTopBarOpen(st) {
		t.Fatal("second Find shortcut did not close Find bar")
	}

	// Reopen Find, click back into editor text, then press Ctrl+F to close.
	tt.Key(findMods, findKey)
	tt.Advance(80 * time.Millisecond)
	if !a.editorTopBarOpen(st) {
		t.Fatal("Find shortcut did not reopen Find bar")
	}
	eb := a.editorEl.Bounds()
	tt.ClickAt(ui.Point{X: eb.X + 90, Y: eb.Y + eb.H - 40})
	tt.Advance(50 * time.Millisecond)
	tt.Key(findMods, findKey)
	advanceTopBarClose(t, tt)
	if a.editorTopBarOpen(st) {
		t.Fatal("Find shortcut with editor focused did not close open Find bar")
	}

	// Ctrl+H opens Replace; a second Ctrl+H closes it.
	tt.Key(replMods, replKey)
	tt.Advance(80 * time.Millisecond)
	if !a.editorTopBarOpen(st) {
		t.Fatal("first Replace shortcut did not open Replace bar")
	}
	if _, ok := tt.Find("Replace all"); !ok {
		t.Fatalf("Replace shortcut did not show Replace all; texts=%q", tt.Texts())
	}

	tt.Key(replMods, replKey)
	advanceTopBarClose(t, tt)
	if a.editorTopBarOpen(st) {
		t.Fatal("second Replace shortcut did not close Replace bar")
	}

	// Ctrl+F -> Ctrl+H expands Replace -> Ctrl+H closes it.
	tt.Key(findMods, findKey)
	tt.Advance(80 * time.Millisecond)
	tt.Key(replMods, replKey)
	tt.Advance(80 * time.Millisecond)
	if _, ok := tt.Find("Replace all"); !ok {
		t.Fatalf("Replace shortcut from Find bar did not expand Replace row; texts=%q", tt.Texts())
	}
	tt.Key(replMods, replKey)
	advanceTopBarClose(t, tt)
	if a.editorTopBarOpen(st) {
		t.Fatal("Replace shortcut while Replace row expanded did not close bar")
	}
}

func rectsOverlap(a, b ui.Rect) bool {
	return a.X < b.X+b.W && b.X < a.X+a.W && a.Y < b.Y+b.H && b.Y < a.Y+a.H
}

// Find and Go to Line can stay open together; the go-to-line bar moves
// below the find bar (and below its replacement row) instead of overlapping,
// and its right edge aligns with the find bar.
func TestFindAndGoToLineBarsCoexist(t *testing.T) {
	assertRightAligned := func(t *testing.T, tt *ui.Tester, find ui.Rect) {
		t.Helper()
		gotoPanel, ok := tt.AccessByRole(ui.RoleDialog, "Go to line")
		if !ok {
			t.Fatalf("go-to-line panel missing; texts=%q", tt.Texts())
		}
		findRight := find.X + find.W
		gotoRight := gotoPanel.Bounds.X + gotoPanel.Bounds.W
		if d := gotoRight - findRight; d < -0.5 || d > 0.5 {
			t.Fatalf("go-to-line right edge %.1f != find bar right edge %.1f (find=%+v goto=%+v)",
				gotoRight, findRight, find, gotoPanel.Bounds)
		}
	}
	a, tt := openTreeApp(t)
	a.openRel("src/sub/deep.go", nil, false)
	tt.Advance(200 * time.Millisecond)
	doc, ok := a.bufs.Get("src/sub/deep.go")
	if !ok || doc.State == nil {
		t.Fatal("doc not open")
	}
	st := doc.State
	a.editorEl.Focus()
	tt.Advance(50 * time.Millisecond)

	st.Run(editor.GoToLine)
	tt.Advance(100 * time.Millisecond)
	if _, ok := tt.Find(locales.FindGotoLine()); !ok {
		t.Fatalf("go-to-line input not found alone; texts=%q", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleGroup, "Find"); ok {
		t.Fatal("find bar unexpectedly open before Find")
	}

	st.Run(editor.Find)
	tt.Advance(100 * time.Millisecond)
	findInfo, ok := tt.AccessByRole(ui.RoleGroup, "Find")
	if !ok {
		t.Fatalf("find bar not found; texts=%q", tt.Texts())
	}
	gotoRect, ok := tt.Find(locales.FindGotoLine())
	if !ok {
		t.Fatalf("go-to-line input disappeared while find is open; texts=%q", tt.Texts())
	}
	if rectsOverlap(findInfo.Bounds, gotoRect) || gotoRect.Y < findInfo.Bounds.Y+findInfo.Bounds.H {
		t.Fatalf("go-to-line overlaps find bar: find=%+v goto=%+v", findInfo.Bounds, gotoRect)
	}
	assertRightAligned(t, tt, findInfo.Bounds)

	st.Run(editor.FindReplace)
	tt.Advance(100 * time.Millisecond)
	replaceInfo, ok := tt.AccessByRole(ui.RoleGroup, "Find")
	if !ok {
		t.Fatal("find bar missing after expanding replace")
	}
	gotoRect, ok = tt.Find(locales.FindGotoLine())
	if !ok {
		t.Fatalf("go-to-line input disappeared after expanding replace; texts=%q", tt.Texts())
	}
	if replaceInfo.Bounds.H <= findInfo.Bounds.H {
		t.Fatalf("replace row did not grow find bar: %+v -> %+v", findInfo.Bounds, replaceInfo.Bounds)
	}
	if rectsOverlap(replaceInfo.Bounds, gotoRect) || gotoRect.Y < replaceInfo.Bounds.Y+replaceInfo.Bounds.H {
		t.Fatalf("go-to-line overlaps find+replace bar: find=%+v goto=%+v", replaceInfo.Bounds, gotoRect)
	}
	assertRightAligned(t, tt, replaceInfo.Bounds)

	// The reverse order: Find opens first, then Go to Line appears below it.
	a2, tt2 := openTreeApp(t)
	a2.openRel("src/sub/deep.go", nil, false)
	tt2.Advance(200 * time.Millisecond)
	doc2, ok := a2.bufs.Get("src/sub/deep.go")
	if !ok || doc2.State == nil {
		t.Fatal("doc2 not open")
	}
	st2 := doc2.State
	a2.editorEl.Focus()
	tt2.Advance(50 * time.Millisecond)
	st2.Run(editor.Find)
	tt2.Advance(100 * time.Millisecond)
	findInfo2, ok := tt2.AccessByRole(ui.RoleGroup, "Find")
	if !ok {
		t.Fatalf("find bar not found in reverse order; texts=%q", tt2.Texts())
	}
	st2.Run(editor.GoToLine)
	tt2.Advance(100 * time.Millisecond)
	gotoRect2, ok := tt2.Find(locales.FindGotoLine())
	if !ok {
		t.Fatalf("go-to-line input missing in reverse order; texts=%q", tt2.Texts())
	}
	if rectsOverlap(findInfo2.Bounds, gotoRect2) || gotoRect2.Y < findInfo2.Bounds.Y+findInfo2.Bounds.H {
		t.Fatalf("reverse-order go-to-line overlaps find bar: find=%+v goto=%+v", findInfo2.Bounds, gotoRect2)
	}
	assertRightAligned(t, tt2, findInfo2.Bounds)
}

// Closing Find must stay clickable while Go to Line is open, and Escape
// closes the focused bar only.
func TestFindCloseButtonAndEscapeWithGoToOpen(t *testing.T) {
	a, tt := openTreeApp(t)
	a.openRel("src/sub/deep.go", nil, false)
	tt.Advance(200 * time.Millisecond)
	doc, _ := a.bufs.Get("src/sub/deep.go")
	st := doc.State
	a.editorEl.Focus()
	settleMotion(t, tt)
	findMods, findKey := firstDefaultShortcut(t, editor.Find)
	gotoMods, gotoKey := firstDefaultShortcut(t, editor.GoToLine)

	tt.Key(findMods, findKey)
	tt.Advance(200 * time.Millisecond)
	tt.Key(gotoMods, gotoKey)
	tt.Advance(200 * time.Millisecond)
	if _, ok := tt.AccessByRole(ui.RoleDialog, "Go to line"); !ok {
		t.Fatalf("go-to-line bar did not open; texts=%q", tt.Texts())
	}
	if err := tt.Click("Close"); err != nil {
		t.Fatalf("Find close button blocked while Go to Line is open: %v", err)
	}
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleGroup, "Find"); !ok {
		t.Fatal("Find vanished before its exit animation")
	}
	if !tt.Animating() {
		t.Fatal("closing Find did not animate")
	}
	settleMotion(t, tt)
	if _, ok := tt.AccessByRole(ui.RoleGroup, "Find"); ok {
		t.Fatal("Find stayed open after clicking Close")
	}
	if _, ok := tt.AccessByRole(ui.RoleDialog, "Go to line"); !ok {
		t.Fatal("Go to Line closed along with Find")
	}

	// Reopen Find and close only it with Escape while Go to Line remains.
	tt.Key(findMods, findKey)
	tt.Advance(200 * time.Millisecond)
	tt.Key(0, ui.KeyEscape)
	settleMotion(t, tt)
	if _, ok := tt.AccessByRole(ui.RoleGroup, "Find"); ok {
		t.Fatal("Escape in Find closed or kept the wrong bar")
	}
	if _, ok := tt.AccessByRole(ui.RoleDialog, "Go to line"); !ok {
		t.Fatal("Escape in Find closed Go to Line")
	}

	// Ctrl+F while Go to Line's input has focus closes only Find.
	tt.Key(findMods, findKey)
	tt.Advance(200 * time.Millisecond)
	gotoInput, ok := tt.Find(locales.FindGotoLine())
	if !ok {
		t.Fatalf("Go to Line input not found; texts=%q", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: gotoInput.X + gotoInput.W/2, Y: gotoInput.Y + gotoInput.H/2})
	tt.Advance(50 * time.Millisecond)
	tt.Key(findMods, findKey)
	settleMotion(t, tt)
	if _, ok := tt.AccessByRole(ui.RoleGroup, "Find"); ok {
		t.Fatal("Ctrl+F in Go to Line input did not close Find")
	}
	if _, ok := tt.AccessByRole(ui.RoleDialog, "Go to line"); !ok {
		t.Fatal("Ctrl+F in Go to Line input closed Go to Line")
	}
	_ = st
}

// Ctrl+G toggles Go to Line both from the editor and while its input has
// focus, with a real close animation.
func TestGoToLineToggleShortcutAnimatesClose(t *testing.T) {
	_, tt, st := openLongFindApp(t)
	findMods, findKey := firstDefaultShortcut(t, editor.Find)
	gotoMods, gotoKey := firstDefaultShortcut(t, editor.GoToLine)

	tt.Key(gotoMods, gotoKey)
	tt.Advance(200 * time.Millisecond)
	if _, ok := tt.AccessByRole(ui.RoleDialog, "Go to line"); !ok {
		t.Fatalf("first Ctrl+G did not open Go to Line; texts=%q", tt.Texts())
	}
	tt.Key(gotoMods, gotoKey)
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleDialog, "Go to line"); !ok {
		t.Fatal("Go to Line vanished before its exit animation")
	}
	if !tt.Animating() {
		t.Fatal("second Ctrl+G did not animate Go to Line closed")
	}
	settleMotion(t, tt)
	if _, ok := tt.AccessByRole(ui.RoleDialog, "Go to line"); ok {
		t.Fatal("second Ctrl+G did not close Go to Line")
	}

	// With Find open, Ctrl+G closes only Go to Line.
	tt.Key(findMods, findKey)
	tt.Advance(200 * time.Millisecond)
	tt.Key(gotoMods, gotoKey)
	tt.Advance(200 * time.Millisecond)
	if _, ok := tt.AccessByRole(ui.RoleDialog, "Go to line"); !ok {
		t.Fatalf("Ctrl+G with Find open did not open Go to Line; scroll=%.1f", st.ScrollY())
	}
	tt.Key(gotoMods, gotoKey)
	settleMotion(t, tt)
	if _, ok := tt.AccessByRole(ui.RoleDialog, "Go to line"); ok {
		t.Fatal("Ctrl+G while Go to Line focused did not close it")
	}
	if _, ok := tt.AccessByRole(ui.RoleGroup, "Find"); !ok {
		t.Fatal("Ctrl+G closing Go to Line also closed Find")
	}
}

// Find and Go to Line scroll the viewport smoothly instead of snapping.
func TestFindAndGoToLineScrollAnimate(t *testing.T) {
	_, tt, st := openLongFindApp(t)
	findMods, findKey := firstDefaultShortcut(t, editor.Find)
	gotoMods, gotoKey := firstDefaultShortcut(t, editor.GoToLine)

	tt.Key(findMods, findKey)
	tt.Advance(200 * time.Millisecond)
	tt.Type("needle")
	firstTarget := editorGoToCenterY(st, 299)
	if y := st.ScrollY(); y <= 0 || y >= firstTarget-1 {
		t.Fatalf("Find query jump did not animate: scroll=%.1f, target=%.1f", y, firstTarget)
	}
	settleMotion(t, tt)
	if st.CursorPos().Line != 299 {
		t.Fatalf("Find query selected line %d, want 299", st.CursorPos().Line)
	}
	if math.Abs(st.ScrollY()-firstTarget) > 4 {
		t.Fatalf("Find query settled at %.1f, want ~%.1f", st.ScrollY(), firstTarget)
	}

	// Enter on the query selects the next hit with another glide.
	prevY := st.ScrollY()
	secondTarget := editorGoToCenterY(st, 379)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if st.CursorPos().Line != 379 {
		t.Fatalf("Find Enter selected line %d, want 379", st.CursorPos().Line)
	}
	if y := st.ScrollY(); y <= prevY+1 || y >= secondTarget-1 {
		t.Fatalf("Find next jump did not animate: scroll=%.1f (prev %.1f, target %.1f)", y, prevY, secondTarget)
	}
	settleMotion(t, tt)
	if math.Abs(st.ScrollY()-secondTarget) > 4 {
		t.Fatalf("Find next settled at %.1f, want ~%.1f", st.ScrollY(), secondTarget)
	}

	// Go to Line preview glides as the target is typed, and Enter closes
	// with the fade while keeping the smooth landing.
	tt.Key(gotoMods, gotoKey)
	tt.Advance(200 * time.Millisecond)
	beforeGoto := st.ScrollY()
	tt.Type("50")
	gotoTarget := editorGoToCenterY(st, 49)
	if y := st.ScrollY(); y >= beforeGoto-1 || y <= gotoTarget+1 {
		t.Fatalf("Go to Line preview did not animate: scroll=%.1f (from %.1f, target %.1f)", y, beforeGoto, gotoTarget)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleDialog, "Go to line"); !ok {
		t.Fatal("Go to Line vanished before its close animation")
	}
	settleMotion(t, tt)
	if _, ok := tt.AccessByRole(ui.RoleDialog, "Go to line"); ok {
		t.Fatal("Go to Line stayed open after Enter")
	}
	if st.CursorPos().Line != 49 {
		t.Fatalf("Go to Line landed on line %d, want 49", st.CursorPos().Line)
	}
	if math.Abs(st.ScrollY()-gotoTarget) > 4 {
		t.Fatalf("Go to Line settled at %.1f, want ~%.1f", st.ScrollY(), gotoTarget)
	}
}

// Both top bars use native popover enter motion and visibly fade before closing.
func TestMotionFindAndGoToBarsAnimate(t *testing.T) {
	_, tt, _ := openLongFindApp(t)
	findMods, findKey := firstDefaultShortcut(t, editor.Find)
	gotoMods, gotoKey := firstDefaultShortcut(t, editor.GoToLine)

	findInput := func() ui.Rect {
		t.Helper()
		n, ok := tt.AccessByRole(ui.RoleTextField, locales.FindPlaceholder())
		if !ok {
			t.Fatalf("Find input not found; texts=%q", tt.Texts())
		}
		return n.Bounds
	}
	tt.Key(findMods, findKey)
	findIn := findInput()
	if findIn.W >= 219.9 {
		t.Fatalf("opening Find skipped its enter scale: width=%.2f", findIn.W)
	}
	tt.Frame()
	midIn := findInput()
	if midIn.W <= findIn.W || midIn.W >= 219.9 {
		t.Fatalf("opening Find did not animate: width %.2f -> %.2f", findIn.W, midIn.W)
	}
	tt.Advance(100 * time.Millisecond)
	if lateIn := findInput(); lateIn.W >= 219.9 {
		t.Fatalf("opening Find finished too abruptly: width=%.2f", lateIn.W)
	}
	settleMotion(t, tt)
	fullIn := findInput()
	if math.Abs(float64(fullIn.W)-220) > 0.05 {
		t.Fatalf("Find input settled at width %.2f, want 220", fullIn.W)
	}
	tt.Key(findMods, findKey)
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleGroup, "Find"); !ok || !tt.Animating() {
		t.Fatalf("closing Find lost its exit animation (open=%v anim=%v)", ok, tt.Animating())
	}
	settleMotion(t, tt)

	gotoInput := func() ui.Rect {
		t.Helper()
		n, ok := tt.AccessByRole(ui.RoleTextField, locales.FindGotoLine())
		if !ok {
			t.Fatalf("Go to Line input not found; texts=%q", tt.Texts())
		}
		return n.Bounds
	}
	tt.Key(gotoMods, gotoKey)
	gotoIn := gotoInput()
	if gotoIn.W >= 219.9 {
		t.Fatalf("opening Go to Line skipped its enter scale: width=%.2f", gotoIn.W)
	}
	tt.Frame()
	midGoto := gotoInput()
	if midGoto.W <= gotoIn.W || midGoto.W >= 219.9 {
		t.Fatalf("opening Go to Line did not animate: width %.2f -> %.2f", gotoIn.W, midGoto.W)
	}
	tt.Advance(100 * time.Millisecond)
	if lateGoto := gotoInput(); lateGoto.W >= 219.9 {
		t.Fatalf("opening Go to Line finished too abruptly: width=%.2f", lateGoto.W)
	}
	settleMotion(t, tt)
	fullGoto := gotoInput()
	if math.Abs(float64(fullGoto.W)-220) > 0.05 {
		t.Fatalf("Go to Line input settled at width %.2f, want 220", fullGoto.W)
	}
	tt.Key(gotoMods, gotoKey)
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleDialog, "Go to line"); !ok || !tt.Animating() {
		t.Fatalf("closing Go to Line lost its exit animation (open=%v anim=%v)", ok, tt.Animating())
	}
	settleMotion(t, tt)
}

func TestTopBarsOpenInstantlyWithReduceMotion(t *testing.T) {
	_, tt, _ := openLongFindApp(t)
	tt.SetReduceMotion(true)
	tt.Frame()
	findMods, findKey := firstDefaultShortcut(t, editor.Find)
	gotoMods, gotoKey := firstDefaultShortcut(t, editor.GoToLine)

	tt.Key(findMods, findKey)
	findIn, ok := tt.AccessByRole(ui.RoleTextField, locales.FindPlaceholder())
	if !ok || math.Abs(float64(findIn.Bounds.W)-220) > 0.05 {
		t.Fatalf("Find under ReduceMotion did not show at full width: ok=%v rect=%+v", ok, findIn.Bounds)
	}
	tt.Key(findMods, findKey)
	if _, ok := tt.AccessByRole(ui.RoleGroup, "Find"); ok {
		t.Fatal("Find under ReduceMotion did not close immediately")
	}

	tt.Key(gotoMods, gotoKey)
	gotoIn, ok := tt.AccessByRole(ui.RoleTextField, locales.FindGotoLine())
	if !ok || math.Abs(float64(gotoIn.Bounds.W)-220) > 0.05 {
		t.Fatalf("Go to Line under ReduceMotion did not show at full width: ok=%v rect=%+v", ok, gotoIn.Bounds)
	}
	tt.Key(gotoMods, gotoKey)
	if _, ok := tt.AccessByRole(ui.RoleDialog, "Go to line"); ok {
		t.Fatal("Go to Line under ReduceMotion did not close immediately")
	}
}

func TestFindBarHoverCursors(t *testing.T) {
	a, tt := openTreeApp(t)
	a.openRel("src/sub/deep.go", nil, false)
	tt.Advance(200 * time.Millisecond)

	doc, ok := a.bufs.Get("src/sub/deep.go")
	if !ok || doc.State == nil {
		t.Fatal("doc not open")
	}
	doc.State.Run(editor.Find)
	tt.Advance(100 * time.Millisecond)
	tt.Type("package")
	tt.Advance(100 * time.Millisecond)

	// Hovering buttons on the Find bar shows Pointer, never the editor's Text cursor.
	for _, label := range []string{"Close", "Match case", "Next match"} {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("find bar control %q not found; texts=%q", label, tt.Texts())
		}
		tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
		if got := tt.Cursor(); got != s.CursorPointer {
			t.Errorf("over find bar %q: cursor = %v, want Pointer", label, got)
		}
	}

	// Hovering the match status text shows Default arrow, not Text I-beam.
	statusRect, ok := tt.Find("1 of 1")
	if !ok {
		t.Fatalf("find bar status not found; texts=%q", tt.Texts())
	}
	tt.MoveTo(ui.Point{X: statusRect.X + statusRect.W/2, Y: statusRect.Y + statusRect.H/2})
	if got := tt.Cursor(); got != s.CursorDefault {
		t.Errorf("over find bar status: cursor = %v, want Default", got)
	}

	// Hovering the query input (just left of the Match case toggle) shows Text I-beam.
	aaRect, ok := tt.Find("Match case")
	if !ok {
		t.Fatal("Match case button not found")
	}
	tt.MoveTo(ui.Point{X: aaRect.X - 40, Y: aaRect.Y + aaRect.H/2})
	if got := tt.Cursor(); got != s.CursorText {
		t.Errorf("over find query input: cursor = %v, want Text", got)
	}

	// Moving back onto code below the Find bar restores the editor's Text cursor.
	eb := a.editorEl.Bounds()
	tt.MoveTo(ui.Point{X: eb.X + 90, Y: eb.Y + eb.H - 40})
	if got := tt.Cursor(); got != s.CursorText {
		t.Errorf("back over editor text: cursor = %v, want Text", got)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked signal reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("static effects: %v", se)
	}
}

func TestFindBarLongDocDefersSearchAndShowsSpinner(t *testing.T) {
	dir := t.TempDir()
	var b strings.Builder
	for i := 1; i <= 1500; i++ {
		if i == 1200 {
			fmt.Fprintf(&b, "needle_target here\n")
		} else {
			fmt.Fprintf(&b, "line %d ordinary text\n", i)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "huge.txt"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1200, 800)
	t.Cleanup(tt.Close)
	tt.Advance(200 * time.Millisecond)
	waitTreePrefetched(t, tt, a)
	a.openRel("huge.txt", nil, false)
	tt.Advance(200 * time.Millisecond)
	doc, ok := a.bufs.Get("huge.txt")
	if !ok || doc.State == nil {
		t.Fatal("huge.txt did not open")
	}
	st := doc.State
	a.editorEl.Focus()
	settleMotion(t, tt)

	findMods, findKey := firstDefaultShortcut(t, editor.Find)
	tt.Key(findMods, findKey)
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("opening Find on long doc did not animate")
	}
	tt.Advance(motionSlow + 40*time.Millisecond)
	tt.Type("needle_target")
	if _, ok := tt.Find(locales.SearchStatusSearching()); !ok {
		t.Fatalf("long-doc Find did not show searching spinner while debouncing; texts=%q", tt.Texts())
	}
	tt.Advance(editorFindTypeDebounce + 250*time.Millisecond)
	if _, ok := tt.Find(locales.SearchStatusSearching()); ok {
		t.Fatal("long-doc Find spinner did not clear after search settled")
	}
	if !tt.HasText("1 of 1") {
		t.Fatalf("long-doc Find status missing after settle; texts=%q", tt.Texts())
	}
	if st.CursorPos().Line != 1199 {
		t.Fatalf("long-doc Find landed on line %d, want 1199", st.CursorPos().Line)
	}
	// Pressing Escape mid-debounce cancels cleanly.
	tt.Type("x")
	if _, ok := tt.Find(locales.SearchStatusSearching()); !ok {
		t.Fatal("spinner missing on second long-doc query")
	}
	tt.Key(0, ui.KeyEscape)
	advanceTopBarClose(t, tt)
	if _, ok := tt.AccessByRole(ui.RoleGroup, "Find"); ok {
		t.Fatal("Find bar stayed open after Escape mid-debounce")
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked signal reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("static effects: %v", se)
	}
}
