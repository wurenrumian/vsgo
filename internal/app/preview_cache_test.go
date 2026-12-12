package app

import (
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
)

// --- Fix 4: mermaid + image caches ---
func TestMermaidImageSourceCacheHitAndBound(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1200, 800)
	a.themeMode.Set("dark") // forced mode: effectiveDark needs no window
	src := "flowchart LR\n  A[Alpha] --> B[Beta]\n"
	// Sentinel: pre-seed the exact production key with impossible
	// dimensions. A cache hit returns them verbatim; a re-render
	// through pele could never produce 12345x999.
	key := mermaidCacheKey(a.effectiveDark(), a.effectivePreviewMermaid(), src) + "/w640"
	a.mermaidCache = map[string]mermaidCacheEntry{
		key: {width: 12345, height: 999},
	}
	_, w, h, err := a.mermaidImageSource(src)
	if err != nil || w != 12345 || h != 999 {
		t.Fatalf("identical source/theme/width must hit cache: w=%v h=%v err=%v", w, h, err)
	}
	if len(a.mermaidCache) != 1 {
		t.Fatalf("cache hit grew cache to %d entries, want 1", len(a.mermaidCache))
	}
	// Bound: 70 more distinct diagrams never exceed 64 entries.
	for i := range 70 {
		s := fmt.Sprintf("flowchart LR\n  A[Node %d] --> B\n", i)
		v0 := a.previewVersion().Peek()
		a.mermaidImageSource(s) // pending; published on the tester thread
		if !pollUntil(tt, func() bool { return a.previewVersion().Peek() > v0 }) {
			t.Fatalf("diagram %d never published", i)
		}
		if _, _, _, err := a.mermaidImageSource(s); err != nil {
			t.Fatalf("diagram %d: %v", i, err)
		}
		if len(a.mermaidCache) > 64 {
			t.Fatalf("mermaid cache grew to %d entries, cap 64", len(a.mermaidCache))
		}
	}
}

func TestImageCacheProjectIsolationBoundAndEvictOnClose(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	png := []byte{0x89, 'P', 'N', 'G'}
	mk := func(proj string) *buffers.Doc {
		a.projectKey = proj
		return &buffers.Doc{Rel: "logo.png", IsImage: true, ImageData: png}
	}
	// Same rel + same bytes under two projects: two entries, no
	// cross-project collision.
	a.imageSourceFor(mk("projA"))
	a.imageSourceFor(mk("projB"))
	if len(a.imageCache) != 2 {
		t.Fatalf("cross-project same-rel images collided: %d entries, want 2", len(a.imageCache))
	}
	// Same project + same bytes: cache hit, no new entry.
	a.imageSourceFor(mk("projA"))
	if len(a.imageCache) != 2 {
		t.Fatalf("identical re-decode grew cache to %d, want 2", len(a.imageCache))
	}
	// Bound: 40 more distinct byte versions stay <= 32 entries.
	for i := range 40 {
		d := &buffers.Doc{Rel: fmt.Sprintf("img%d.png", i), IsImage: true,
			ImageData: []byte(fmt.Sprintf("bytes-%d", i))}
		a.imageSourceFor(d)
		if len(a.imageCache) > maxDecodedImages {
			t.Fatalf("image cache grew to %d, cap %d", len(a.imageCache), maxDecodedImages)
		}
	}
	// Eviction helper drops one rel across projects.
	a.evictImageCacheRel("logo.png")
	for k := range a.imageCache {
		if k.rel == "logo.png" {
			t.Errorf("evictImageCacheRel kept key %+v", k)
		}
	}
	// closeDocNow evicts the closed doc's decoded image.
	dir := writeViewsFixture(t)
	a2, _ := openViewsApp(t, dir)
	d := a2.openPreviewRel("pic.png", nil)
	if d == nil {
		t.Fatal("pic.png did not open")
	}
	if a2.imageSourceFor(d) == nil {
		t.Fatal("pic.png did not decode")
	}
	a2.closeDocNow("pic.png")
	for k := range a2.imageCache {
		if k.rel == "pic.png" {
			t.Errorf("closeDocNow kept decoded image for pic.png: %+v", k)
		}
	}
}

func TestPinEditedPreviewNotifiesTabs(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	doc := a.openPreviewRel("note.md", nil)
	if doc == nil || !doc.Transient {
		t.Fatalf("note.md should open transient: %+v", doc)
	}
	var fires atomic.Int64
	ui.WatchFunc(func() []*buffers.Doc { return a.tabs.Get() },
		func(v, prev []*buffers.Doc) { fires.Add(1) }, nil)
	tt.Advance(100 * time.Millisecond)
	base := fires.Load()
	a.pinEditedPreview(doc)
	if doc.Transient {
		t.Fatal("pinEditedPreview did not pin")
	}
	tt.Advance(100 * time.Millisecond)
	if fires.Load() <= base {
		t.Error("pinEditedPreview did not notify tabs signal (tab chip would stay italic)")
	}
}

func TestReloadConflictNotifiesTabs(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	doc := a.openRel("note.md", nil, false)
	if doc == nil {
		t.Fatal("note.md did not open")
	}
	end := len(doc.Buffer.String())
	doc.Buffer.Edit(editor.Edit{Start: end, End: end, Text: "\nlocal dirty edit\n"})
	var fires atomic.Int64
	ui.WatchFunc(func() []*buffers.Doc { return a.tabs.Get() },
		func(v, prev []*buffers.Doc) { fires.Add(1) }, nil)
	tt.Advance(100 * time.Millisecond)
	base := fires.Load()
	// External change + one poll round flags ReloadConflict.
	p := filepath.Join(dir, "note.md")
	if err := os.WriteFile(p, []byte("# HelloTitle\n\n- external change\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.pollExternalOnce(a.bufs, a.activeBundle)
	if !pollUntil(tt, func() bool { return doc.Conflict }) {
		t.Fatal("dirty doc never flagged conflict")
	}
	tt.Advance(100 * time.Millisecond)
	if fires.Load() <= base {
		t.Error("ReloadConflict did not notify tabs signal (conflict badge invisible)")
	}
}
