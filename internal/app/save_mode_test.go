package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/buffers"
	"vsgo/internal/transport"
)

// --- Fix 5 (save chain): IsBinary guard + bundle-plain error ---
func TestSaveDocModeSkipsBinary(t *testing.T) {
	dir := t.TempDir()
	bin := []byte{0x00, 0x01, 0x02, 0x00, 'x'}
	if err := os.WriteFile(filepath.Join(dir, "data.bin"), bin, 0o644); err != nil {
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
	tt.Advance(200 * time.Millisecond)
	var toasts []string
	a.toast = func(m string) { toasts = append(toasts, m) }
	d := a.openRel("data.bin", nil, false)
	if d == nil || !d.IsBinary {
		t.Fatalf("data.bin should open binary: %+v", d)
	}
	if a.saveDocMode(d, false) {
		t.Error("saveDocMode must refuse IsBinary docs")
	}
	if a.saveDocMode(d, true) {
		t.Error("saveDocMode(force) must still refuse IsBinary docs")
	}
	after, err := os.ReadFile(filepath.Join(dir, "data.bin"))
	if err != nil || string(after) != string(bin) {
		t.Fatalf("binary file changed on disk: %v %q", err, after)
	}
	found := false
	for _, m := range toasts {
		if strings.Contains(m, "binary") {
			found = true
		}
	}
	if !found {
		t.Errorf("no binary refusal toast, got %v", toasts)
	}
}

func TestSaveDocBundlePlainSurfacesError(t *testing.T) {
	dir := writeWatchFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	var toasts []string
	a.toast = func(m string) { toasts = append(toasts, m) }
	b := &projectBundle{
		desc: RecentProject{Kind: "local", Path: dir},
		bufs: buffers.NewManager(&failWriteTransport{lt}),
	}
	d, err := b.bufs.Open("top.go")
	if err != nil {
		t.Fatal(err)
	}
	a.saveDocBundlePlain(b, d)
	found := false
	for _, m := range toasts {
		if strings.Contains(m, "save (") && strings.Contains(m, "boom write") {
			found = true
		}
	}
	if !found {
		t.Fatalf("bundle save error swallowed silently; toasts=%v", toasts)
	}
}
