package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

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
	a.OpenLaunchPaths("", []string{extFile})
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

func writeLaunchLines(t *testing.T, dir, name string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	content := "l0\nl1\nl2\nl3\nl4\nl5\n"
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func launchCursorPos(t *testing.T, a *App) editor.Pos {
	t.Helper()
	if st := a.activeEditorState(); st != nil {
		return st.CursorPos()
	}
	d, ok := a.bufs.Get(a.activeRel.Peek())
	if !ok || d.State == nil {
		t.Fatalf("no editor state for activeRel %q", a.activeRel.Peek())
	}
	return d.State.CursorPos()
}

func TestOpenLaunchPathsAtLandsCursor(t *testing.T) {
	tempSettingsFile(t)
	dir := t.TempDir()
	file := writeLaunchLines(t, dir, "README.md")
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenLaunchPathsAt(dir, []string{file}, map[string]editor.Pos{file: {Line: 4, Col: 2}})
	tt := ui.NewTester(a.View, 1100, 750)
	tt.Advance(200 * time.Millisecond)
	if got := a.activeRel.Peek(); got != "README.md" {
		t.Fatalf("activeRel = %q, want README.md", got)
	}
	if got := launchCursorPos(t, a); got != (editor.Pos{Line: 4, Col: 2}) {
		t.Fatalf("cursor = %v, want {4 2}", got)
	}
	if len(a.pendingFilePos) != 0 {
		t.Fatalf("pendingFilePos not consumed: %v", a.pendingFilePos)
	}
}

func TestOpenFileOnlyLaunchAtLandsCursor(t *testing.T) {
	tempSettingsFile(t)
	dir := t.TempDir()
	file := writeLaunchLines(t, dir, "note.txt")
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenFileOnlyLaunchAt([]string{file}, false, map[string]editor.Pos{file: {Line: 2, Col: 1}})
	if !a.isEditorOnly() {
		t.Fatal("fresh file-only launch did not set editorOnly")
	}
	tt := ui.NewTester(a.View, 1100, 750)
	tt.Advance(200 * time.Millisecond)
	if got := a.activeRel.Peek(); got != "note.txt" {
		t.Fatalf("activeRel = %q, want note.txt", got)
	}
	if got := launchCursorPos(t, a); got != (editor.Pos{Line: 2, Col: 1}) {
		t.Fatalf("cursor = %v, want {2 1}", got)
	}
	if len(a.pendingFilePos) != 0 {
		t.Fatalf("pendingFilePos not consumed: %v", a.pendingFilePos)
	}
}
