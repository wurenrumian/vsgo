package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/transport"
)

// openTreeAppThemed is openTreeApp with the window content main.go uses.
func openTreeAppThemed(t *testing.T) (*App, *ui.Tester) {
	t.Helper()
	dir := writeTreeFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.ThemedView, 1200, 800)
	tt.Advance(200 * time.Millisecond)
	waitTreePrefetched(t, tt, a)
	return a, tt
}

// ThemedView draws the tab menu in-window: no system menu, and choosing
// from the drawn menu still works.
func TestThemedViewDrawsTabContextMenu(t *testing.T) {
	a, tt := openTreeAppThemed(t)
	a.openRel("src/top.go", nil, false)
	a.openRel(".hidden/secret.txt", nil, false)
	tt.Advance(150 * time.Millisecond)

	if err := tt.RightClick("secret.txt"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(50 * time.Millisecond)
	if tt.SystemMenu() != nil {
		t.Fatalf("ThemedView shows a system menu: %v", tt.Menu())
	}
	if !tt.HasText("Close Others") {
		t.Fatalf("drawn tab menu missing Close Others: %q", tt.Texts())
	}
	if err := tt.Click("Close Others"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if _, ok := a.bufs.Get(".hidden/secret.txt"); !ok {
		t.Error("secret.txt should survive Close Others")
	}
	if _, ok := a.bufs.Get("src/top.go"); ok {
		t.Error("top.go should have been closed by Close Others")
	}
}

// View alone keeps the system-menu presentation the existing harness uses.
func TestViewShowsSystemTabContextMenu(t *testing.T) {
	a, tt := openTreeApp(t)
	a.openRel("src/top.go", nil, false)
	a.openRel(".hidden/secret.txt", nil, false)
	tt.Advance(150 * time.Millisecond)

	if err := tt.RightClick("secret.txt"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(50 * time.Millisecond)
	if tt.SystemMenu() == nil {
		t.Fatal("View should show a system menu")
	}
	if !menuHas(tt.Menu(), "Close Others") {
		t.Fatalf("system tab menu = %v, want Close Others", tt.Menu())
	}
}
