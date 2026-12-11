package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
	"vsgo/internal/lsp"
	"vsgo/internal/transport"
	"vsgo/internal/workspace"
)

// T-0036: the three navigation commands are registered as Editor
// commands with the audited chords (Cmd+F12 free in the framework
// editor's DefaultBindings, which bind only bare F12).
func TestBatch19NavigationCommandsRegistered(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	byID := map[string]Command{}
	for _, c := range a.commandList() {
		byID[c.ID] = c
	}
	want := map[string]struct {
		title string
		mods  ui.Modifiers
		key   ui.Key
	}{
		"editor.action.goToTypeDefinition":   {"Go to Type Definition", 0, 0},
		"editor.action.goToImplementation":   {"Go to Implementation", ui.Cmd, ui.KeyF12},
		"editor.action.goToSourceDefinition": {"Go to Source Definition", 0, 0},
	}
	for id, w := range want {
		c, ok := byID[id]
		if !ok {
			t.Errorf("registry missing %q", id)
			continue
		}
		if c.Title != w.title || c.Category != "Editor" || c.DefaultMods != w.mods || c.DefaultKey != w.key || c.EditorHandled {
			t.Errorf("%s = %+v, want title=%q Editor mods=%v key=%v not EditorHandled", id, c, w.title, w.mods, w.key)
		}
		if c.Run == nil {
			t.Errorf("%s has no Run", id)
		}
	}
}

// T-0036: the three commands on a doc no server serves (.md) are a
// silent no-op — no panic, no navigation, still on the same doc.
func TestBatch19NavigationOnMarkdownNoOp(t *testing.T) {
	a, tt := openTreeApp(t)
	d := a.openRel("README.md", nil, false)
	if d == nil {
		t.Fatal("README.md did not open")
	}
	tt.Advance(100 * time.Millisecond)
	for _, id := range []string{
		"editor.action.goToTypeDefinition",
		"editor.action.goToImplementation",
		"editor.action.goToSourceDefinition",
	} {
		if !a.runCommandByID(id) {
			t.Fatalf("runCommandByID(%s) = false", id)
		}
	}
	tt.Advance(200 * time.Millisecond)
	if got := a.activeRel.Peek(); got != "README.md" {
		t.Fatalf("active doc = %q, want README.md (no-op navigation)", got)
	}
}

// T-0036: workspace/configuration answers come from the merged
// effective settings (user + folder .vsgo/settings.json): a custom
// folder section object is returned for its section; an unknown
// section returns {}; the empty section returns the full object.
func TestBatch19ConfigurationFromFolderSettings(t *testing.T) {
	_ = tempSettingsFile(t)
	dir := writeTreeFixture(t)
	writeFolderSettings(t, dir, `{"mySection":{"alpha":1},"editorTabSize":3}`)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)
	if a.lspm == nil || a.lspm.ConfigurationFunc == nil {
		t.Fatal("bundle manager has no ConfigurationFunc")
	}
	got := a.lspm.ConfigurationFunc("mySection")
	obj, ok := got.(map[string]any)
	if !ok || obj["alpha"] != float64(1) {
		t.Fatalf("mySection = %#v, want map[alpha:1] from folder settings", got)
	}
	if miss := a.lspm.ConfigurationFunc("noSuchSection"); miss == nil {
		t.Fatal("unknown section returned nil, want {}")
	} else if obj, ok := miss.(map[string]any); !ok || len(obj) != 0 {
		t.Fatalf("unknown section = %#v, want {}", miss)
	}
	full := a.lspm.ConfigurationFunc("")
	fullObj, ok := full.(map[string]any)
	if !ok {
		t.Fatalf("empty section = %#v, want the full merged object", full)
	}
	if _, ok := fullObj["mySection"]; !ok {
		t.Fatalf("full object missing mySection: keys present=%v", len(fullObj))
	}
	// Folder-whitelisted keys ride the effective rules: the folder
	// set editorTabSize 3, so the merged object carries 3.
	if fullObj["editorTabSize"] != 3 {
		t.Fatalf("full[editorTabSize] = %#v, want 3 (folder override)", fullObj["editorTabSize"])
	}
}

// T-0036: diagnostic codes reach the Problems text as [code]; a
// diagnostic without a code renders exactly as before.
func TestBatch19ProblemsShowCode(t *testing.T) {
	a, tt := openTreeApp(t)
	top := a.openRel("src/top.go", nil, false)
	if top == nil {
		t.Fatal("src/top.go did not open")
	}
	tt.Advance(150 * time.Millisecond)
	off := strings.Index(top.Snapshot().String(), "src")
	injectDiagCodes(t, a, "src/top.go", []string{"U1000", ""},
		editor.Diagnostic{Start: off, End: off + 3, Severity: editor.SeverityError, Message: "first problem", Source: "gopls"},
		editor.Diagnostic{Start: off, End: off + 3, Severity: editor.SeverityWarning, Message: "second problem", Source: "gopls"},
	)
	tt.Advance(150 * time.Millisecond)
	groups := a.problemGroups()
	if len(groups) != 1 || len(groups[0].Items) != 2 {
		t.Fatalf("groups = %+v, want one group of two", groups)
	}
	first := problemText(groups[0].Items[0])
	if !strings.Contains(first, "first problem [U1000]") {
		t.Fatalf("first text = %q, want it to contain [U1000]", first)
	}
	second := problemText(groups[0].Items[1])
	if !strings.Contains(second, "second problem") || strings.Contains(second, "[") {
		t.Fatalf("second text = %q, want no code suffix (pre-T-0036 form)", second)
	}
}

// T-0036: localWatcher.flush forwards its files set as
// didChangeWatchedFiles changes (existing path -> Changed(2),
// missing path -> Deleted(3)), observed through the manager hook.
func TestBatch19WatcherFlushNotifiesWatchedFiles(t *testing.T) {
	dir := writeWatchFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.proj = workspace.NewProject(lt)
	a.bufs = buffers.NewManager(lt)
	mgr := lsp.NewManager(lt)
	defer mgr.Close()
	bundle := &projectBundle{proj: a.proj, bufs: a.bufs, lspm: mgr}
	bundle.active.Store(true)
	a.activeBundle = bundle
	a.lspm = mgr
	var got []lsp.WatchedFile
	mgr.OnWatchedFiles = func(changes []lsp.WatchedFile) {
		got = append([]lsp.WatchedFile(nil), changes...)
	}
	lw := &localWatcher{
		app:     a,
		root:    dir,
		proj:    a.proj,
		bufs:    a.bufs,
		bundle:  bundle,
		watched: map[string]bool{},
		failed:  map[string]bool{},
	}
	// post is nil on this hand-built app: postRun runs inline.
	lw.flush(context.Background(),
		map[string]bool{".": true},
		map[string]bool{"top.go": true, "gone.go": true},
	)
	if len(got) != 2 {
		t.Fatalf("watched changes = %#v, want 2 (gone.go, top.go sorted)", got)
	}
	byURI := map[string]int{}
	for _, c := range got {
		byURI[c.URI] = c.Type
	}
	if byURI[lt.RelURI("top.go")] != lsp.WatchedChanged {
		t.Fatalf("top.go type = %d, want Changed(2); all=%#v", byURI[lt.RelURI("top.go")], got)
	}
	if byURI[lt.RelURI("gone.go")] != lsp.WatchedDeleted {
		t.Fatalf("gone.go type = %d, want Deleted(3); all=%#v", byURI[lt.RelURI("gone.go")], got)
	}
}
