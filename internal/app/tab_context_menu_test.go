package app

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
)

func s3MustDoc(t *testing.T, a *App, rel string) *buffers.Doc {
	t.Helper()
	d, ok := a.bufs.Get(rel)
	if !ok {
		t.Fatalf("%s is not open", rel)
	}
	return d
}

// --- 1. Tab management: close to the right / close saved ---
func TestTabContextMenuCloseToRight(t *testing.T) {
	a, tt := openTreeApp(t)
	a.openRel("src/top.go", nil, false)
	a.openRel(".hidden/secret.txt", nil, false)
	a.openRel("src/sub/deep.go", nil, false)
	tt.Advance(150 * time.Millisecond)

	if err := tt.RightClick("secret.txt"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(50 * time.Millisecond)
	menu := tt.Menu()
	for _, want := range []string{"Close to the Right", "Close Saved"} {
		found := false
		for _, m := range menu {
			if m == want {
				found = true
			}
		}
		if !found {
			t.Errorf("tab context menu = %v, want %q", menu, want)
		}
	}
	if err := tt.ChooseMenuItem("Close to the Right"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if _, ok := a.bufs.Get("src/top.go"); !ok {
		t.Error("top.go (left of clicked tab) should survive Close to the Right")
	}
	if _, ok := a.bufs.Get(".hidden/secret.txt"); !ok {
		t.Error("secret.txt (clicked tab) should survive Close to the Right")
	}
	if _, ok := a.bufs.Get("src/sub/deep.go"); ok {
		t.Error("deep.go (right of clicked tab) should be closed")
	}
}

func TestCloseToRightPromptsDirtyAndCloseSavedSkipsDirty(t *testing.T) {
	a, _, _ := openBatch20App(t, map[string]string{
		"a.txt": "a\n", "b.txt": "b\n", "c.txt": "c\n", "d.txt": "d\n",
	})
	for _, rel := range []string{"a.txt", "b.txt", "c.txt", "d.txt"} {
		if a.openRel(rel, nil, false) == nil {
			t.Fatalf("openRel %s nil", rel)
		}
	}
	c := s3MustDoc(t, a, "c.txt")
	c.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "x"})

	prompts := 0
	a.closeDialog = func(*buffers.Doc) closeChoice { prompts++; return closeCancel }
	a.closeEditorsToTheRight("a.txt")
	if prompts != 1 {
		t.Fatalf("dirty prompt count = %d, want 1 (only c.txt)", prompts)
	}
	for _, rel := range []string{"a.txt", "c.txt"} {
		if _, ok := a.bufs.Get(rel); !ok {
			t.Errorf("%s should still be open after Close to the Right", rel)
		}
	}
	for _, rel := range []string{"b.txt", "d.txt"} {
		if _, ok := a.bufs.Get(rel); ok {
			t.Errorf("%s should be closed by Close to the Right", rel)
		}
	}

	a.closeSavedEditors()
	if _, ok := a.bufs.Get("a.txt"); ok {
		t.Error("clean a.txt should be closed by Close Saved")
	}
	if _, ok := a.bufs.Get("c.txt"); !ok {
		t.Error("dirty c.txt must survive Close Saved")
	}
}

func TestTabBarManyTabsStillRender(t *testing.T) {
	files := map[string]string{}
	for i := range 20 {
		files[filepath.ToSlash(filepath.Join("d", string(rune('a'+i))+".txt"))] = "x\n"
	}
	a, tt, _ := openBatch20App(t, files)
	for rel := range files {
		a.openRel(rel, nil, false)
	}
	tt.Advance(200 * time.Millisecond)
	if !tt.HasText("t.txt") {
		t.Fatalf("last tab t.txt missing from tab bar; texts=%q", tt.Texts())
	}
}
