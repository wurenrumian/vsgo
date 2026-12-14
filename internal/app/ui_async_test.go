package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/transport"
)

type blockingStatTransport struct {
	transport.Transport
	release chan struct{}
	entered chan struct{}
	once    sync.Once
}

func (b *blockingStatTransport) Stat(ctx context.Context, rel string) (transport.Info, error) {
	if rel == folderSettingsRel {
		b.once.Do(func() { close(b.entered) })
		<-b.release
	}
	return b.Transport.Stat(ctx, rel)
}

func TestOpenFolderSettingsDoesNotBlockOnSlowStat(t *testing.T) {
	_ = tempSettingsFile(t)
	dir := tempDirRetry(t)
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	bt := &blockingStatTransport{Transport: lt, release: make(chan struct{}), entered: make(chan struct{})}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(bt)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)
	if a.bufs == nil {
		t.Fatal("project did not open (bufs nil)")
	}

	done := make(chan struct{})
	go func() {
		a.openFolderSettings()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("openFolderSettings blocked on slow Stat")
	}
	select {
	case <-bt.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("background Stat never started")
	}
	if _, ok := a.bufs.Get(folderSettingsRel); ok {
		t.Fatal("folder settings opened before slow Stat returned")
	}

	close(bt.release)
	deadline := time.Now().Add(5 * time.Second)
	for {
		settleStep(tt)
		if _, ok := a.bufs.Get(folderSettingsRel); ok && a.activeRel.Peek() == folderSettingsRel {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("folder settings never opened after release; tabs=%v", a.tabs.Peek())
		}
	}
	data, err := os.ReadFile(filepath.Join(dir, ".vsgo", "settings.json"))
	if err != nil || string(data) != "{}" {
		t.Fatalf(".vsgo/settings.json = %q, %v; want {} via Transport", data, err)
	}
}

func TestMermaidRenderIsAsync(t *testing.T) {
	orig := mermaidRender
	release := make(chan struct{})
	entered := make(chan struct{})
	var once sync.Once
	mermaidRender = func(ctx context.Context, srcText string, dark bool) mermaidCacheEntry {
		once.Do(func() { close(entered) })
		<-release
		return mermaidCacheEntry{width: 640, height: 480}
	}
	t.Cleanup(func() { mermaidRender = orig })

	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1200, 800)
	a.themeMode.Set("dark")
	src := "flowchart LR\n  A --> B\n"
	v0 := a.previewVersion().Peek()

	start := time.Now()
	_, _, _, err := a.mermaidImageSource(src)
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("first mermaidImageSource took %v, want immediate pending", elapsed)
	}
	if !errors.Is(err, errMermaidPending) {
		t.Fatalf("first call err = %v, want pending", err)
	}
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("background render never started")
	}
	if _, _, _, err := a.mermaidImageSource(src); !errors.Is(err, errMermaidPending) {
		t.Fatalf("in-flight call err = %v, want pending", err)
	}
	if a.previewVersion().Peek() != v0 {
		t.Fatal("previewVer bumped before render finished")
	}

	close(release)
	if !pollUntil(tt, func() bool { return a.previewVersion().Peek() > v0 }) {
		t.Fatal("mermaid render never published")
	}
	_, w, h, err := a.mermaidImageSource(src)
	if err != nil || w != 640 || h != 480 {
		t.Fatalf("after release: w=%v h=%v err=%v, want cache hit 640x480", w, h, err)
	}
	if len(a.mermaidPending) != 0 {
		t.Fatalf("pending left after publish: %v", a.mermaidPending)
	}
}

func TestMermaidStaleBundleDropped(t *testing.T) {
	orig := mermaidRender
	release := make(chan struct{})
	entered := make(chan struct{})
	var once sync.Once
	mermaidRender = func(ctx context.Context, srcText string, dark bool) mermaidCacheEntry {
		once.Do(func() { close(entered) })
		<-release
		return mermaidCacheEntry{width: 640, height: 480}
	}
	t.Cleanup(func() { mermaidRender = orig })

	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1200, 800)
	a.themeMode.Set("dark")
	a.activeBundle = &projectBundle{}
	src := "flowchart LR\n  A --> B\n"
	v0 := a.previewVersion().Peek()

	if _, _, _, err := a.mermaidImageSource(src); !errors.Is(err, errMermaidPending) {
		t.Fatalf("first call err = %v, want pending", err)
	}
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("background render never started")
	}
	a.activeBundle = &projectBundle{}
	close(release)

	if !pollUntil(tt, func() bool { return len(a.mermaidPending) == 0 }) {
		t.Fatal("stale render never drained")
	}
	key := mermaidCacheKey(a.effectiveDark(), a.effectivePreviewMermaid(), src) + "/w640"
	if _, ok := a.mermaidCache[key]; ok {
		t.Fatal("stale-bundle result published into cache")
	}
	if len(a.mermaidPending) != 0 {
		t.Fatalf("pending left after stale drop: %v", a.mermaidPending)
	}
	if a.previewVersion().Peek() != v0 {
		t.Fatal("previewVer bumped for stale-bundle result")
	}
}
