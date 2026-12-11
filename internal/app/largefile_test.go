package app

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vsgo/internal/buffers"
)

func TestOpenLargeFilePreviewReadOnly(t *testing.T) {
	a, tt, dir := setupSaveConflictApp(t, nil, nil)
	// First MaxPreviewSize are 'a'; sparse tail pushes past 16 MiB.
	path := filepath.Join(dir, "big.log")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(bytes.Repeat([]byte("a"), buffers.MaxPreviewSize)); err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(17 << 20); err != nil {
		t.Fatal(err)
	}
	f.Close()

	var toasts []string
	a.toast = func(m string) { toasts = append(toasts, m) }

	d := a.openRel("big.log", nil, false)
	if d == nil {
		t.Fatal("openRel(17 MiB) = nil, want preview doc")
	}
	tt.Advance(50 * time.Millisecond)
	if !d.Truncated {
		t.Error("Truncated = false, want true")
	}
	if !d.State.ReadOnly {
		t.Error("State.ReadOnly = false, want true")
	}
	if a.wired[d.Rel] {
		t.Error("truncated doc was LSP-wired, want unwired")
	}
	if d.State.DiffBase != nil {
		t.Error("truncated doc has git DiffBase, want nil")
	}
	if a.activeDoc() != d {
		t.Fatal("preview doc is not the active doc")
	}
	if _, ok := a.bufs.Get("big.log"); !ok {
		t.Fatal("preview doc not in buffer manager (no tab)")
	}
	wantToast := "big.log is large; showing a read-only preview of the first 2 MiB."
	found := false
	for _, m := range toasts {
		if m == wantToast {
			found = true
		}
	}
	if !found {
		t.Fatalf("preview toast not seen; toasts=%q", toasts)
	}
	if tip := tabTooltip(d, false); !strings.Contains(tip, "large file, read-only preview (first 2 MiB of 17 MiB)") {
		t.Errorf("tab tooltip = %q, want read-only preview marker", tip)
	}
	before, _ := os.ReadFile(path)
	if a.saveDoc(d) {
		t.Error("saveDoc(truncated) = true, want refused")
	}
	a.SaveActive()
	if err := a.bufs.Save(d); err == nil {
		t.Error("bufs.Save(truncated) err = nil, want refusal")
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Fatal("large file changed on disk after save attempts")
	}
	if fi, _ := os.Stat(path); fi.Size() != 17<<20 {
		t.Errorf("on-disk size = %d, want unchanged", fi.Size())
	}
}
