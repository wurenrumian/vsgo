package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/buffers"
)

func writeLaunchFile(t *testing.T, dir, name string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLaunchRoutingFolderOwnerFocuses(t *testing.T) {
	tempSettingsFile(t)
	a := New()
	closeAppOnCleanup(t, a)
	at := ui.NewTester(a.View, 1200, 800)
	at.Advance(150 * time.Millisecond)
	d1 := t.TempDir()
	f1 := writeLaunchFile(t, d1, "f1.txt")
	a.openProjectLocal(d1)
	at.Advance(150 * time.Millisecond)
	key1 := a.projectKey

	o := a.Orchestrator()
	e := o.openWindow(a)
	na := e.app
	closeAppOnCleanup(t, na)
	nt := ui.NewTester(na.View, 1200, 800)
	nt.Advance(150 * time.Millisecond)
	na.openProjectLocal(t.TempDir())
	nt.Advance(150 * time.Millisecond)

	// Active window is na; launching a's folder routes back to a.
	a.OpenLaunchPaths(d1, []string{f1})
	if o.active() != a {
		t.Fatal("launch did not focus the folder owner window")
	}
	if a.bufs == nil {
		t.Fatal("owner has no buffers after routed launch")
	}
	if _, ok := a.bufs.Get("f1.txt"); !ok {
		t.Fatalf("routed file not opened in owner: %v", a.bufs.Docs())
	}
	if na.bundleByKey(key1) != nil {
		t.Fatal("second window claimed the routed project")
	}
	o.closeWindow(e.id)
}

func TestLaunchRoutingNewWindow(t *testing.T) {
	tempSettingsFile(t)
	a := New()
	closeAppOnCleanup(t, a)
	at := ui.NewTester(a.View, 1200, 800)
	at.Advance(150 * time.Millisecond)
	a.openProjectLocal(t.TempDir())
	at.Advance(150 * time.Millisecond)

	o := a.Orchestrator()
	o.ensureRegistered(a)
	before := o.len()
	d2 := t.TempDir()
	a.OpenLaunchPathsNewWindow(d2, nil)
	if o.len() != before+1 {
		t.Fatalf("windows = %d, want %d after -n launch", o.len(), before+1)
	}
	na := o.active()
	if na == a {
		t.Fatal("-n launch did not activate the new window")
	}
	closeAppOnCleanup(t, na)
	if na.bundleByKey(localSessionKey(d2)) == nil {
		t.Fatalf("new window did not open %q: bundles=%v", d2, na.bundles)
	}
	o.closeWindow(o.activeID)
}

func TestLaunchRoutingFileExternalReadonly(t *testing.T) {
	tempSettingsFile(t)
	a := New()
	closeAppOnCleanup(t, a)
	at := ui.NewTester(a.View, 1200, 800)
	at.Advance(150 * time.Millisecond)
	a.openProjectLocal(t.TempDir())
	at.Advance(150 * time.Millisecond)

	extDir := t.TempDir()
	extFile := writeLaunchFile(t, extDir, "ext.txt")
	a.OpenLaunchPaths(extDir, []string{extFile})
	if a.bufs == nil {
		t.Fatal("active window has no buffers")
	}
	if _, ok := a.bufs.Get(buffers.KeyForExternal(extFile)); !ok {
		t.Fatalf("unowned file not opened read-only in active window: %v", a.bufs.Docs())
	}
	if a.bundleByKey(localSessionKey(extDir)) != nil {
		t.Fatal("unowned file's folder was claimed as a project instead of external open")
	}
}
