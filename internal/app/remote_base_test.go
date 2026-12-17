package app

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/transport"
)

// Batch25 W2 (T-0072/T-0074) regression tests: single-flight dial
// with generation guard, destroyed-stub landing, per-bundle
// transport independence, and the remote DiffBase cache
// (prewarm hit = synchronous install, HEAD-move invalidation,
// bounded-sync timeout fallback).

type closeCountingTransport struct {
	transport.Transport
	closes atomic.Int32
}

func (c *closeCountingTransport) Close() error {
	c.closes.Add(1)
	return c.Transport.Close()
}

// delayedShowTransport stands in for a remote transport whose
// `git show` (BaseText) pays an injected latency. The delay
// respects ctx, like a real exec session killed on timeout.
type delayedShowTransport struct {
	transport.Transport
	delayMs  atomic.Int64
	showRuns atomic.Int32
	doneRuns atomic.Int32
}

func (d *delayedShowTransport) Run(ctx context.Context, dirRel, name string, args ...string) ([]byte, error) {
	// gitsvc prepends "-c k=v" config overrides and
	// --no-optional-locks before the subcommand, so skip those when
	// looking for "show".
	subcmd := ""
	for i := 0; i < len(args); i++ {
		if args[i] == "-c" {
			i++
			continue
		}
		if args[i] == "--no-optional-locks" {
			continue
		}
		subcmd = args[i]
		break
	}
	if name == "git" && subcmd == "show" {
		d.showRuns.Add(1)
		defer d.doneRuns.Add(1)
		if ms := d.delayMs.Load(); ms > 0 {
			select {
			case <-time.After(time.Duration(ms) * time.Millisecond):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
	}
	return d.Transport.Run(ctx, dirRel, name, args...)
}

func addSSHStub(a *App, host, root string) *projectBundle {
	desc := RecentProject{Kind: "ssh", Host: host, User: "u", Port: 22, Root: root}
	b := &projectBundle{desc: desc, key: sessionKeyForDesc(desc)}
	a.bundles = append(a.bundles, b)
	return b
}

// gatedDial returns a dial seam whose per-host completion waits on
// gates[host] (closed by the test), counting dials per host and
// handing out a fresh counting transport per dial. made is guarded by
// a sync.Map so concurrent dial goroutines and test polling stay
// race-free under -race.
func gatedDial(gates map[string]chan struct{}, dirs map[string]string, dials *atomic.Int32, made *sync.Map) func(transport.SSHConfig) (transport.Transport, error) {
	return func(cfg transport.SSHConfig) (transport.Transport, error) {
		dials.Add(1)
		if gate, ok := gates[cfg.Host]; ok {
			<-gate
		}
		ct := localTransportNoT(dirs[cfg.Host])
		if made != nil {
			made.Store(cfg.Host, ct)
		}
		return ct, nil
	}
}

func madeTransport(made *sync.Map, host string) *closeCountingTransport {
	v, ok := made.Load(host)
	if !ok {
		return nil
	}
	return v.(*closeCountingTransport)
}

func localTransportNoT(dir string) *closeCountingTransport {
	lt, err := transport.NewLocal(dir)
	if err != nil {
		panic(err)
	}
	return &closeCountingTransport{Transport: lt}
}

// T-0072: rapid A -> B -> A stub activation. The second A click
// joins A's in-flight dial (single flight: one dial per identity),
// B lands first but is superseded (its transport is closed, its
// bundle never activates), and the final active bundle is A.
func TestSSHStubRapidSwitchABA(t *testing.T) {
	a, tt := newBundleTesterApp(t, 1200)
	dirLocal := bundleProjDir(t, "home", map[string]string{"h.txt": "h\n"})
	dirA := bundleProjDir(t, "alpha", map[string]string{"a.txt": "a\n"})
	dirB := bundleProjDir(t, "beta", map[string]string{"b.txt": "b\n"})
	home := openBundleDir(t, a, dirLocal)

	stubA := addSSHStub(a, "host-a", dirA)
	stubB := addSSHStub(a, "host-b", dirB)
	gates := map[string]chan struct{}{"host-a": make(chan struct{}), "host-b": make(chan struct{})}
	dirs := map[string]string{"host-a": dirA, "host-b": dirB}
	var dials atomic.Int32
	var made sync.Map
	a.dialTransport = gatedDial(gates, dirs, &dials, &made)

	if a.activateBundle(stubA) {
		t.Fatal("stub A activated synchronously despite gated dial")
	}
	a.activateBundle(stubB)
	a.activateBundle(stubA) // joins A's in-flight dial

	// B lands first, out of order.
	close(gates["host-b"])
	if !pollUntil(tt, func() bool {
		ct := madeTransport(&made, "host-b")
		return ct != nil && ct.closes.Load() == 1
	}) {
		t.Fatalf("superseded B transport never closed (dials=%d)", dials.Load())
	}
	if a.activeBundle != home {
		t.Fatalf("superseded B landing hijacked activation: active=%v", a.activeBundle.key)
	}
	if stubB.built {
		t.Fatal("superseded B stub was materialized")
	}

	close(gates["host-a"])
	if !pollUntil(tt, func() bool { return a.activeBundle == stubA }) {
		t.Fatal("final A activation never landed")
	}
	if got := dials.Load(); got != 2 {
		t.Fatalf("dials = %d, want 2 (one per host, A shared)", got)
	}
	if madeTransport(&made, "host-a").closes.Load() != 0 {
		t.Fatal("active A transport was closed")
	}
	tt.Advance(50 * time.Millisecond)
}

// T-0072: a stub destroyed while its dial is in flight is never
// resurrected; the late transport is closed exactly once.
func TestSSHStubDestroyedDuringDial(t *testing.T) {
	a, tt := newBundleTesterApp(t, 1200)
	dirLocal := bundleProjDir(t, "home", map[string]string{"h.txt": "h\n"})
	dirD := bundleProjDir(t, "doomed", map[string]string{"d.txt": "d\n"})
	home := openBundleDir(t, a, dirLocal)
	stubD := addSSHStub(a, "host-d", dirD)
	gates := map[string]chan struct{}{"host-d": make(chan struct{})}
	dirs := map[string]string{"host-d": dirD}
	var dials atomic.Int32
	var made sync.Map
	a.dialTransport = gatedDial(gates, dirs, &dials, &made)

	a.activateBundle(stubD)
	if !a.destroyBundle(stubD) {
		t.Fatal("destroyBundle refused the dialing stub")
	}
	close(gates["host-d"])
	if !pollUntil(tt, func() bool {
		ct := madeTransport(&made, "host-d")
		return ct != nil && ct.closes.Load() == 1
	}) {
		t.Fatal("late transport for destroyed stub never closed")
	}
	if stubD.built {
		t.Fatal("destroyed stub was materialized by the late dial")
	}
	if a.activeBundle != home {
		t.Fatal("destroyed stub landing changed the active bundle")
	}
	if a.bundleByKey(stubD.key) != nil {
		t.Fatal("destroyed stub still resolvable")
	}
}

// T-0072: same-host projects own independent connections (the
// decided sharing model: one transport per bundle, never shared).
// Parking A must not close A's transport; destroying A closes
// only A's; B keeps working throughout.
func TestSSHStubSameHostIndependentTransports(t *testing.T) {
	a, tt := newBundleTesterApp(t, 1200)
	dirA := bundleProjDir(t, "alpha", map[string]string{"a.txt": "a\n"})
	dirB := bundleProjDir(t, "beta", map[string]string{"b.txt": "b\n"})
	stubA := addSSHStub(a, "shared-host", dirA)
	stubB := addSSHStub(a, "shared-host", dirB)
	var dials atomic.Int32
	var order atomic.Int32
	madeByOrder := map[int32]*closeCountingTransport{}
	a.dialTransport = func(cfg transport.SSHConfig) (transport.Transport, error) {
		dials.Add(1)
		ct := localTransportNoT(cfg.Root)
		madeByOrder[order.Add(1)] = ct
		return ct, nil
	}

	a.activateBundle(stubA)
	if !pollUntil(tt, func() bool { return a.activeBundle == stubA }) {
		t.Fatal("A never activated")
	}
	a.activateBundle(stubB)
	if !pollUntil(tt, func() bool { return a.activeBundle == stubB }) {
		t.Fatal("B never activated")
	}
	tA, tB := madeByOrder[1], madeByOrder[2]
	if a.activeBundle != stubB || !stubB.built {
		t.Fatal("B not active/built")
	}
	if tA.closes.Load() != 0 {
		t.Fatal("parking A closed A's transport (cross-bundle kill)")
	}
	if !a.destroyBundle(stubA) {
		t.Fatal("destroy A refused")
	}
	if tA.closes.Load() != 1 {
		t.Fatalf("destroy A closes = %d, want 1", tA.closes.Load())
	}
	if tB.closes.Load() != 0 {
		t.Fatal("destroying A closed B's transport")
	}
	if _, err := tB.Stat(context.Background(), "."); err != nil {
		t.Fatalf("B transport unusable after A destroy: %v", err)
	}
	if got := dials.Load(); got != 2 {
		t.Fatalf("dials = %d, want 2 (one per bundle, no sharing)", got)
	}
}

func remoteBaseRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := tempDirRetry(t)
	for rel, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	blameGit(t, dir, "Alice", "2024-01-02T03:04:05Z", "init", "-q", "-b", "main")
	blameGit(t, dir, "Alice", "2024-01-02T03:04:05Z", "config", "user.email", "alice@example.com")
	blameGit(t, dir, "Alice", "2024-01-02T03:04:05Z", "config", "user.name", "Alice")
	blameGit(t, dir, "Alice", "2024-01-02T03:04:05Z", "config", "core.autocrlf", "false")
	blameGit(t, dir, "Alice", "2024-01-02T03:04:05Z", "add", ".")
	blameGit(t, dir, "Alice", "2024-01-02T03:04:05Z", "commit", "-qm", "head")
	return dir
}

func openDelayedRemoteApp(t *testing.T, dir string, delayMs int64) (*App, *ui.Tester, *delayedShowTransport) {
	t.Helper()
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	wrapped := &delayedShowTransport{Transport: lt}
	wrapped.delayMs.Store(delayMs)
	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1200, 800)
	a.openProject(wrapped)
	tt.Advance(200 * time.Millisecond)
	return a, tt, wrapped
}

func TestRemoteBasePrewarmHitInstallsSynchronously(t *testing.T) {
	dir := remoteBaseRepo(t, map[string]string{"a.txt": "head one\n"})
	a, tt, wrapped := openDelayedRemoteApp(t, dir, 0)
	b := a.activeBundle
	a.prewarmBundleBase(b, []string{"a.txt"})
	if !pollUntil(tt, func() bool { _, _, hit := b.cachedBase("a.txt"); return hit }) {
		t.Fatal("prewarm cache never filled")
	}
	// Any further git show would now stall for a minute: a cache
	// hit must install synchronously without touching the network.
	wrapped.delayMs.Store(60000)
	d := a.openRel("a.txt", nil, false)
	if d == nil {
		t.Fatal("openRel nil")
	}
	if d.State.DiffBase == nil {
		t.Fatal("DiffBase not installed synchronously from prewarm cache")
	}
	if got := d.State.DiffBase.String(); got != "head one\n" {
		t.Fatalf("DiffBase = %q, want HEAD text", got)
	}

	// HEAD moves: refreshGit's rev check invalidates the cache
	// and the new base gets installed.
	wrapped.delayMs.Store(0)
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("head two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	blameGit(t, dir, "Alice", "2024-01-03T03:04:05Z", "commit", "-aqm", "head two")
	a.refreshGit()
	if !pollUntil(tt, func() bool {
		return d.State.DiffBase != nil && d.State.DiffBase.String() == "head two\n"
	}) {
		t.Fatalf("DiffBase after HEAD move = %v, want new HEAD text", d.State.DiffBase)
	}
	if _, _, hit := b.cachedBase("a.txt"); !hit {
		t.Fatal("cache not re-warmed under the new rev")
	}
}

// T-0074: on a cache miss with a slow remote, attachBase makes
// one bounded synchronous attempt (budget), then falls back to
// async — and stops attempting sync for the rest of the episode,
// so a batch open pays at most one budget stall.
func TestRemoteBaseBoundedSyncTimeoutFallback(t *testing.T) {
	dir := remoteBaseRepo(t, map[string]string{"a.txt": "head a\n", "b.txt": "head b\n"})
	// Long remote delay (3s) vs a short 80ms budget makes the bound
	// meaningful without racing wall-clock: even under sharded load the
	// synchronous attempt must return well before the remote would.
	a, tt, wrapped := openDelayedRemoteApp(t, dir, 3000)
	a.remoteBaseBudget = 80 * time.Millisecond

	start := time.Now()
	d := a.openRel("a.txt", nil, false)
	if d == nil {
		t.Fatal("openRel nil")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("openRel blocked %v on a 3s-slow remote, want bounded ~80ms sync attempt", elapsed)
	}
	if !a.activeBundle.baseSyncSlow.Load() {
		t.Fatal("baseSyncSlow not set after sync timeout")
	}
	// Second doc: no sync attempt at all (straight to async).
	start = time.Now()
	d2 := a.openRel("b.txt", nil, false)
	if d2 == nil {
		t.Fatal("openRel b nil")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("second open blocked %v, want async-only after timeout", elapsed)
	}
	// Async fallbacks still land the real bases (~3s remote, sharded load).
	if !pollUntilFor(tt, 15*time.Second, func() bool { return d.State.DiffBase != nil }) {
		t.Fatal("async fallback never installed a.txt base")
	}
	if got := d.State.DiffBase.String(); got != "head a\n" {
		t.Fatalf("a.txt DiffBase = %q, want HEAD", got)
	}
	_ = wrapped
}

// T-0072/T-0074: a BaseText landing for a bundle destroyed while
// the fetch was in flight is dropped (generation guard) — the
// orphaned doc never receives a base, and nothing panics.
func TestRemoteBaseLateLandingAfterDestroyDropped(t *testing.T) {
	dir := remoteBaseRepo(t, map[string]string{"a.txt": "head\n"})
	a, tt, wrapped := openDelayedRemoteApp(t, dir, 2000)
	a.remoteBaseBudget = 100 * time.Millisecond
	b := a.activeBundle
	d := a.openRel("a.txt", nil, false)
	if d == nil {
		t.Fatal("openRel nil")
	}
	// Opening a local project retires the remote bundle (one project per
	// window); the in-flight fetch is cancelled with it.
	dirLocal := bundleProjDir(t, "local2", map[string]string{"l.txt": "l\n"})
	a.openProjectLocal(dirLocal)
	if !b.destroyed {
		t.Fatal("remote bundle survived the local open")
	}
	wrapped.delayMs.Store(0) // doesn't affect the in-flight fetch
	// Run #1 was the bounded sync attempt (timed out). Wait until
	// the async fallback fetch (#2) has actually completed — the
	// destroy cancelled its ctx, so it lands promptly — and its
	// postRun install has been pumped, then assert the drop.
	if !pollUntil(tt, func() bool { return wrapped.doneRuns.Load() >= 2 }) {
		t.Fatalf("async fetch never completed (doneRuns=%d)", wrapped.doneRuns.Load())
	}
	tt.Advance(200 * time.Millisecond)
	if d.State.DiffBase != nil {
		t.Fatalf("destroyed bundle's doc received DiffBase %q, want nil (late landing dropped)", d.State.DiffBase.String())
	}
}

func TestRemoteBaseDefaultSkipsSyncBlocking(t *testing.T) {
	dir := remoteBaseRepo(t, map[string]string{"a.txt": "head a\n"})
	a, tt, _ := openDelayedRemoteApp(t, dir, 1500)
	start := time.Now()
	d := a.openRel("a.txt", nil, false)
	if d == nil {
		t.Fatal("openRel nil")
	}
	if elapsed := time.Since(start); elapsed > 300*time.Millisecond {
		t.Fatalf("default remote openRel blocked %v waiting for git show, want immediate async", elapsed)
	}
	if !pollUntilFor(tt, 10*time.Second, func() bool { return d.State.DiffBase != nil && d.State.DiffBase.String() == "head a\n" }) {
		t.Fatal("async DiffBase never landed")
	}
}

func TestOpenRelAsyncRapidClickLatestWins(t *testing.T) {
	dir := bundleProjDir(t, "remote-open", map[string]string{"a.txt": "alpha\n", "b.txt": "beta\n"})
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	gateA := make(chan struct{})
	wrapped := &gatedReadTransport{Transport: lt, gates: map[string]chan struct{}{"a.txt": gateA}}
	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1200, 800)
	a.openProject(wrapped)
	tt.Advance(200 * time.Millisecond)

	a.openRelAsync("a.txt", nil, true, false)
	a.openRelAsync("b.txt", nil, true, false)
	if !pollUntil(tt, func() bool { return a.activeDoc() != nil && a.activeDoc().Rel == "b.txt" }) {
		t.Fatal("b.txt never opened")
	}
	close(gateA)
	tt.Advance(150 * time.Millisecond)
	if got := a.activeDoc().Rel; got != "b.txt" {
		t.Fatalf("late a.txt hijacked active doc: got %q, want b.txt", got)
	}
}

type gatedReadTransport struct {
	transport.Transport
	gates map[string]chan struct{}
}

func (g *gatedReadTransport) Read(ctx context.Context, rel string) ([]byte, error) {
	if ch, ok := g.gates[rel]; ok {
		select {
		case <-ch:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return g.Transport.Read(ctx, rel)
}

// Opening a remote file must install DiffBase on the first frame even when
// the base was not prewarmed: the base fetch runs alongside the file read
// so the gutter never widens after the text appears.
func TestOpenRelAsyncFirstFrameHasDiffBase(t *testing.T) {
	dir := remoteBaseRepo(t, map[string]string{"a.txt": "head one\n"})
	a, tt, wrapped := openDelayedRemoteApp(t, dir, 0)
	wrapped.delayMs.Store(120)
	b := a.activeBundle
	b.resetBaseCache()
	a.openRelAsync("a.txt", nil, false, false)
	if !pollUntilFor(tt, 5*time.Second, func() bool {
		d := a.activeDoc()
		return d != nil && d.Rel == "a.txt"
	}) {
		t.Fatal("a.txt never opened")
	}
	d := a.activeDoc()
	if d.State.DiffBase == nil {
		t.Fatal("first frame rendered without DiffBase (gutter will jump +6px)")
	}
	if got := d.State.DiffBase.String(); got != "head one\n" {
		t.Fatalf("DiffBase = %q, want HEAD text", got)
	}
}
