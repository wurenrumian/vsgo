package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/transport"
)

func TestCloseDocReleasesAnimationsAndStateMaps(t *testing.T) {
	t.Setenv("VSGO_SETTINGS", filepath.Join(t.TempDir(), "settings.json"))
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package p\nfunc f() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.openProject(lt)
	a.openRel("a.go", nil, false)
	d, ok := a.bufs.Get("a.go")
	if !ok || d.State == nil {
		t.Fatal("expected open doc with primary state")
	}
	a.ensureDocSaveRev(d)

	// Split so a secondary state exists alongside d.State.
	a.splitEditorRight()
	groups := a.leafGroups()
	if len(groups) < 2 {
		t.Fatalf("expected 2 groups after split, got %d", len(groups))
	}
	sec := a.ensureStateForTab(groups[1], fileGroupTab("a.go"))
	if sec == nil || sec == d.State {
		t.Fatal("expected distinct secondary state")
	}

	a.searchJumps = map[*editor.State]*searchJumpAnim{
		d.State: {},
		sec:     {},
	}
	a.jumpScrolls = map[*editor.State]*editorJumpScroll{
		d.State: {},
		sec:     {},
	}

	a.closeDocNow("a.go")

	for name, st := range map[string]*editor.State{"primary": d.State, "secondary": sec} {
		if a.wiredStates[st] {
			t.Fatalf("%s state still in wiredStates after close", name)
		}
		if _, ok := a.searchJumps[st]; ok {
			t.Fatalf("%s state still in searchJumps after close", name)
		}
		if _, ok := a.jumpScrolls[st]; ok {
			t.Fatalf("%s state still in jumpScrolls after close", name)
		}
	}
	if a.docSaveRev(d) != nil {
		t.Fatal("saveRevs still holds closed doc")
	}
}

func TestDestroyAndRebuildBundleReleasesSaveRevsAndStates(t *testing.T) {
	t.Setenv("VSGO_SETTINGS", filepath.Join(t.TempDir(), "settings.json"))
	dir1 := t.TempDir()
	dir2 := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir1, "one.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir2, "two.txt"), []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lt1, err := transport.NewLocal(dir1)
	if err != nil {
		t.Fatal(err)
	}
	lt2, err := transport.NewLocal(dir2)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.openProject(lt1)
	a.openRel("one.txt", nil, false)
	d1, ok := a.bufs.Get("one.txt")
	if !ok || d1.State == nil {
		t.Fatal("expected doc in first bundle")
	}
	a.ensureDocSaveRev(d1)
	a.searchJumps = map[*editor.State]*searchJumpAnim{d1.State: {}}
	a.jumpScrolls = map[*editor.State]*editorJumpScroll{d1.State: {}}

	// Rebuild transport in place: old doc's saveRev and state hooks must drop.
	lt1b, err := transport.NewLocal(dir1)
	if err != nil {
		t.Fatal(err)
	}
	a.rebuildBundleTransport(a.activeBundle, lt1b)
	if a.docSaveRev(d1) != nil {
		t.Fatal("saveRevs leaked old doc after rebuildBundleTransport")
	}
	if _, ok := a.searchJumps[d1.State]; ok {
		t.Fatal("searchJumps leaked old state after rebuildBundleTransport")
	}
	if _, ok := a.jumpScrolls[d1.State]; ok {
		t.Fatal("jumpScrolls leaked old state after rebuildBundleTransport")
	}

	// Open a doc in the rebuilt bundle, then switch to dir2 so dir1's bundle is destroyed.
	a.openRel("one.txt", nil, false)
	d1b, ok := a.bufs.Get("one.txt")
	if !ok || d1b.State == nil {
		t.Fatal("expected doc after rebuild")
	}
	a.ensureDocSaveRev(d1b)
	a.searchJumps = map[*editor.State]*searchJumpAnim{d1b.State: {}}
	a.jumpScrolls = map[*editor.State]*editorJumpScroll{d1b.State: {}}

	a.openProject(lt2)
	if a.docSaveRev(d1b) != nil {
		t.Fatal("saveRevs leaked doc from destroyed bundle")
	}
	if _, ok := a.searchJumps[d1b.State]; ok {
		t.Fatal("searchJumps leaked state from destroyed bundle")
	}
	if _, ok := a.jumpScrolls[d1b.State]; ok {
		t.Fatal("jumpScrolls leaked state from destroyed bundle")
	}
}

func TestRemoveEmptyGroupAndResetLayoutStopMinimapAndStateMotion(t *testing.T) {
	t.Setenv("VSGO_SETTINGS", filepath.Join(t.TempDir(), "settings.json"))
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("alpha\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.openProject(lt)
	a.openRel("a.txt", nil, false)
	a.splitEditorRight()
	groups := a.leafGroups()
	if len(groups) < 2 {
		t.Fatalf("expected 2 groups, got %d", len(groups))
	}

	g2 := groups[1]
	sec := a.ensureStateForTab(g2, fileGroupTab("a.txt"))
	if sec == nil {
		t.Fatal("expected secondary state for split group")
	}
	idleCanceled := false
	mc := a.minimapStateFor(g2)
	mc.sbIdleCancel = func() { idleCanceled = true }
	mc.sbAlpha = minimapThumbHoverAlpha
	a.searchJumps = map[*editor.State]*searchJumpAnim{sec: {}}
	a.jumpScrolls = map[*editor.State]*editorJumpScroll{sec: {}}

	// Clear tabs so removeEmptyGroup accepts g2.
	g2.Tabs = nil
	a.removeEmptyGroup(g2)
	if !idleCanceled {
		t.Fatal("removeEmptyGroup did not stop minimap idle timer")
	}
	if mc.sbAlpha != minimapThumbIdleAlpha {
		t.Fatalf("sbAlpha = %v, want idle %v", mc.sbAlpha, minimapThumbIdleAlpha)
	}
	if _, ok := a.searchJumps[sec]; ok {
		t.Fatal("removeEmptyGroup leaked searchJumps for group state")
	}
	if _, ok := a.jumpScrolls[sec]; ok {
		t.Fatal("removeEmptyGroup leaked jumpScrolls for group state")
	}

	// Verify resetLayout also stops minimap thumb motion on surviving groups.
	g1 := a.focusedGroupPeek()
	resetCanceled := false
	mc1 := a.minimapStateFor(g1)
	mc1.sbIdleCancel = func() { resetCanceled = true }
	mc1.sbAlpha = minimapThumbDragAlpha
	a.resetLayout()
	if !resetCanceled {
		t.Fatal("resetLayout did not stop minimap idle timer")
	}
	if mc1.sbAlpha != minimapThumbIdleAlpha {
		t.Fatalf("resetLayout sbAlpha = %v, want idle %v", mc1.sbAlpha, minimapThumbIdleAlpha)
	}
}
