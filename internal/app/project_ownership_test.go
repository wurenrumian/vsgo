package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestProjectOwnershipDuplicateOpenFocusesOwner(t *testing.T) {
	tempSettingsFile(t)
	a := New()
	closeAppOnCleanup(t, a)
	at := ui.NewTester(a.View, 1200, 800)
	at.Advance(150 * time.Millisecond)
	dir := t.TempDir()
	a.openProjectLocal(dir)
	at.Advance(150 * time.Millisecond)
	key := a.projectKey
	if key == "" {
		t.Fatal("precondition: main did not open project")
	}

	o := a.Orchestrator()
	e := o.openWindow(a)
	na := e.app
	closeAppOnCleanup(t, na)
	nt := ui.NewTester(na.View, 1200, 800)
	nt.Advance(150 * time.Millisecond)

	na.openProjectLocal(dir)
	if na.bundleByKey(key) != nil {
		t.Fatal("second window opened the owned project instead of focusing owner")
	}
	if a.activeBundle == nil || a.activeBundle.key != key {
		t.Fatalf("owner active bundle = %+v, want %q", a.activeBundle, key)
	}
	if o.active() != a {
		t.Fatal("duplicate open did not focus the owner window")
	}
	o.closeWindow(e.id)
}

func TestProjectOwnershipReleaseAllowsReopen(t *testing.T) {
	tempSettingsFile(t)
	a := New()
	closeAppOnCleanup(t, a)
	at := ui.NewTester(a.View, 1200, 800)
	at.Advance(150 * time.Millisecond)
	dir := t.TempDir()
	a.openProjectLocal(dir)
	at.Advance(150 * time.Millisecond)
	key := a.projectKey

	o := a.Orchestrator()
	e := o.openWindow(a)
	na := e.app
	closeAppOnCleanup(t, na)
	nt := ui.NewTester(na.View, 1200, 800)
	nt.Advance(150 * time.Millisecond)

	a.closeBundle(a.activeBundle)
	if _, ok := a.hub.projectOwnerSlot(key); ok {
		t.Fatal("closing the bundle did not release ownership")
	}
	na.openProjectLocal(dir)
	if na.bundleByKey(key) == nil {
		t.Fatal("reopen after release did not claim the project in the new window")
	}
	o.closeWindow(e.id)
}

func TestMoveProjectRestoresOpenFiles(t *testing.T) {
	tempSettingsFile(t)
	a := New()
	closeAppOnCleanup(t, a)
	at := ui.NewTester(a.View, 1200, 800)
	at.Advance(150 * time.Millisecond)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "x.txt"), []byte("body"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.openProjectLocal(dir)
	at.Advance(150 * time.Millisecond)
	a.openRel("x.txt", nil, false)
	at.Advance(100 * time.Millisecond)
	if a.activeBundle == nil {
		t.Fatal("precondition: no active bundle")
	}

	a.moveBundleToNewWindow(a.activeBundle)
	na := a.Orchestrator().active()
	if na == a {
		t.Fatal("move did not activate a new window")
	}
	closeAppOnCleanup(t, na)
	nt := ui.NewTester(na.View, 1200, 800)
	nt.Advance(200 * time.Millisecond)
	if na.bufs == nil {
		t.Fatal("moved window has no buffers")
	}
	if _, ok := na.bufs.Get("x.txt"); !ok {
		t.Fatalf("moved window did not restore open file x.txt: %v", na.bufs.Docs())
	}
	a.Orchestrator().closeWindow(a.Orchestrator().activeID)
}
