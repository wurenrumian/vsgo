package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/bg"
	"vsgo/internal/transport"
)

func ctxDone(ctx context.Context) bool { return ctx != nil && ctx.Err() != nil }

// TestAppRootCtxCancelsBundlesOnShutdown: the window-close teardown
// cancels the root once, taking bundle ctxs and the watcher with it.
func TestAppRootCtxCancelsBundlesOnShutdown(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello\n"), 0o644); err != nil {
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
	if !pollUntil(tt, func() bool { return a.activeBundle != nil && a.activeBundle.built }) {
		t.Fatal("project never built")
	}
	bundle := a.activeBundle
	root := a.rootContext()
	if bundle.ctx == nil || bundle.ctx == root {
		t.Fatalf("bundle ctx must be a child of root, got %v root %v", bundle.ctx, root)
	}
	if ctxDone(root) || ctxDone(bundle.ctx) {
		t.Fatal("root/bundle ctx cancelled before shutdown")
	}
	lw := bundle.watcher
	if lw == nil {
		t.Fatal("local bundle has no watcher")
	}
	base := bg.Running()
	a.disposeForClose()
	if !ctxDone(root) {
		t.Fatal("root ctx alive after disposeForClose")
	}
	if !ctxDone(bundle.ctx) {
		t.Fatal("bundle ctx alive after disposeForClose")
	}
	select {
	case <-lw.done:
	case <-time.After(3 * time.Second):
		t.Fatal("watcher loop did not exit after shutdown")
	}
	deadline := time.Now().Add(3 * time.Second)
	for bg.Running() > base && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := bg.Running(); n > base {
		t.Fatalf("bg.Running()=%d above baseline %d after shutdown", n, base)
	}
	a.cancelRoot()
	a.cancelRoot()
	if got := a.rootContext(); got != root || !ctxDone(got) {
		t.Fatal("cancelRoot must be idempotent and never resurrect the root")
	}
}

// TestGitCtxFallsBackToRootCtx: with no project the git/delete
// lifecycle ctx is the cancellable root, never Background.
func TestGitCtxFallsBackToRootCtx(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	ctx := a.gitCtx()
	if ctx == context.Background() || ctx != a.rootContext() {
		t.Fatalf("gitCtx without project = %v, want root ctx", ctx)
	}
	a.cancelRoot()
	if !ctxDone(ctx) {
		t.Fatal("gitCtx not cancelled with root")
	}

	bare := &App{}
	bctx := bare.gitCtx()
	if bctx == context.Background() {
		t.Fatal("bare App gitCtx fell back to Background")
	}
	if got := bare.deleteLifecycleCtx(nil, nil); got != bare.rootContext() {
		t.Fatalf("deleteLifecycleCtx fallback = %v, want root ctx", got)
	}
	bare.cancelRoot()
	if !ctxDone(bctx) || !ctxDone(bare.rootContext()) {
		t.Fatal("bare App root cancellation did not reach gitCtx/rootContext")
	}
}

// TestSSHDialCancelledByRootCtx: a handled dial runs on a root-derived
// ctx, so cancelling the root aborts the dial and drains its goroutine.
func TestSSHDialCancelledByRootCtx(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(100 * time.Millisecond)
	_ = bgBaseline(tt) // pin before the dial starts its counted goroutine

	started := make(chan context.Context, 1)
	a.dialTransportCtx = func(ctx context.Context, cfg transport.SSHConfig) (transport.Transport, error) {
		select {
		case started <- ctx:
		default:
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	errCh := make(chan error, 1)
	okCh := make(chan transport.Transport, 1)
	a.dialSSHHandled(transport.SSHConfig{Host: "example.com", User: "wuren"},
		func(tr transport.Transport) { okCh <- tr },
		func(err error) { errCh <- err })
	var dialCtx context.Context
	select {
	case dialCtx = <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("dial never started")
	}
	if dialCtx == context.Background() || dialCtx == a.rootContext() {
		t.Fatalf("dial ctx must be derived from root, got %v", dialCtx)
	}
	if ctxDone(dialCtx) {
		t.Fatal("dial ctx cancelled before root cancel")
	}
	a.cancelRoot()
	if !ctxDone(dialCtx) {
		t.Fatal("dial ctx alive after root cancel")
	}
	var dialErr error
	if !pollUntil(tt, func() bool {
		select {
		case dialErr = <-errCh:
			return true
		default:
			return false
		}
	}) {
		t.Fatal("dial onError never fired after root cancel")
	}
	if !errors.Is(dialErr, context.Canceled) {
		t.Fatalf("dial error = %v, want context.Canceled", dialErr)
	}
	settle(t, tt)
	select {
	case tr := <-okCh:
		_ = tr.Close()
		t.Fatal("cancelled dial reported success")
	default:
	}
}

// TestBundleSwitchCancelsOnlyClosedBundleCtx: switching parks (keeps
// the old bundle alive); closing the parked bundle cancels only it.
func TestBundleSwitchCancelsOnlyClosedBundleCtx(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	dirA := t.TempDir()
	dirB := t.TempDir()
	lt, err := transport.NewLocal(dirA)
	if err != nil {
		t.Fatal(err)
	}
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)
	a.openProjectLocal(dirB)
	if !pollUntil(tt, func() bool {
		return a.activeBundle != nil && a.activeBundle.built && a.activeBundle.ctx != nil
	}) {
		t.Fatal("second project never built")
	}
	newBundle := a.activeBundle
	var oldBundle *projectBundle
	for _, b := range a.bundles {
		if b != newBundle && b.ctx != nil {
			oldBundle = b
		}
	}
	if oldBundle == nil {
		t.Fatal("parked first bundle not found")
	}
	root := a.rootContext()
	if ctxDone(oldBundle.ctx) || ctxDone(newBundle.ctx) || ctxDone(root) {
		t.Fatal("switching projects cancelled a live ctx (park must keep old bundle alive)")
	}
	a.closeBundle(oldBundle)
	if !ctxDone(oldBundle.ctx) {
		t.Fatal("closed bundle ctx alive")
	}
	if ctxDone(newBundle.ctx) || ctxDone(root) {
		t.Fatal("closing old bundle cancelled the new bundle or root")
	}
	if a.activeBundle != newBundle {
		t.Fatal("active bundle changed by closing the parked bundle")
	}
}
