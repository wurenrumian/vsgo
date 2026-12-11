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

	"vsgo/internal/transport"
)

func openLongFileForScrollTest(t *testing.T) (*App, *ui.Tester, float32, float32) {
	t.Helper()
	dir := t.TempDir()
	var b strings.Builder
	for i := range 400 {
		fmt.Fprintf(&b, "line %03d: the quick brown fox jumps over the lazy dog\n", i+1)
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
	tt := ui.NewTester(a.View, 1100, 700)
	t.Cleanup(tt.Close)
	tt.Advance(200 * time.Millisecond)
	doc := a.openRel("long.txt", nil, false)
	if doc == nil {
		t.Fatal("openRel(long.txt) returned nil")
	}
	tt.Advance(50 * time.Millisecond)
	r := a.editorEl.Bounds()
	if r.W <= 0 || r.H <= 0 {
		t.Fatalf("editor bounds empty: %+v", r)
	}
	return a, tt, r.X + r.W/2, r.Y + r.H/2
}

func TestEditorSmoothScrollGlidesAcrossFrames(t *testing.T) {
	a, tt, cx, cy := openLongFileForScrollTest(t)
	doc := a.activeDoc()
	if doc == nil {
		t.Fatal("activeDoc nil")
	}

	p := ui.Point{X: cx, Y: cy}
	tt.Wheel(p, 0, 120, false, 0)
	// First frame partway through the 150ms glide must not jump straight to 120.
	tt.Advance(50 * time.Millisecond)
	mid := doc.State.ScrollY()
	if mid <= 0 || mid >= 119 {
		t.Fatalf("mid-glide ScrollY = %.2f, want strictly between 0 and 120", mid)
	}
	// After the 150ms glide completes, it must land cleanly on 120.
	tt.Advance(150 * time.Millisecond)
	end := doc.State.ScrollY()
	if math.Abs(end-120) > 1 {
		t.Fatalf("end-of-glide ScrollY = %.2f, want ~120", end)
	}
}

func TestEditorSmoothScrollPreciseBypassesGlide(t *testing.T) {
	a, tt, cx, cy := openLongFileForScrollTest(t)
	doc := a.activeDoc()

	p := ui.Point{X: cx, Y: cy}
	tt.Wheel(p, 0, 80, true, 0)
	if got := doc.State.ScrollY(); math.Abs(got-80) > 1 {
		t.Fatalf("precise ScrollY = %.2f, want immediate ~80", got)
	}
}

func TestEditorSmoothScrollAccumulatesAndReverses(t *testing.T) {
	a, tt, cx, cy := openLongFileForScrollTest(t)
	doc := a.activeDoc()
	p := ui.Point{X: cx, Y: cy}

	tt.Wheel(p, 0, 100, false, 0)
	tt.Advance(40 * time.Millisecond)
	tt.Wheel(p, 0, 100, false, 0)
	tt.Advance(200 * time.Millisecond)
	if got := doc.State.ScrollY(); math.Abs(got-200) > 1 {
		t.Fatalf("accumulated ScrollY = %.2f, want ~200", got)
	}

	// Reversing mid-glide turns back immediately instead of overshooting forward.
	tt.Wheel(p, 0, 120, false, 0)
	tt.Advance(30 * time.Millisecond)
	atTurn := doc.State.ScrollY()
	tt.Wheel(p, 0, -80, false, 0)
	tt.Advance(200 * time.Millisecond)
	if got := doc.State.ScrollY(); got >= atTurn {
		t.Fatalf("after reverse ScrollY = %.2f, want < turn position %.2f", got, atTurn)
	}
}

func TestEditorSmoothScrollYieldsToExternalJump(t *testing.T) {
	a, tt, cx, cy := openLongFileForScrollTest(t)
	doc := a.activeDoc()
	p := ui.Point{X: cx, Y: cy}

	tt.Wheel(p, 0, 240, false, 0)
	tt.Advance(30 * time.Millisecond)
	doc.State.SetScrollY(900)
	doc.State.Refresh()
	tt.Advance(200 * time.Millisecond)
	if got := doc.State.ScrollY(); math.Abs(got-900) > 1 {
		t.Fatalf("glide fought external SetScrollY: got %.2f, want ~900", got)
	}
}
