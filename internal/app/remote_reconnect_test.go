package app

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/transport"
)

// T-0021 T6 (batch 22 W1): automatic reconnect after a DETECTED loss.
// The dial seam (a.dialTransport) is the counting/injection point the
// manual-reconnect tests already use; reconnectBackoff shrinks the
// ladder so chains run in milliseconds.

func TestAutoReconnectDelayLadder(t *testing.T) {
	want := []time.Duration{
		1 * time.Second, 2 * time.Second, 4 * time.Second,
		8 * time.Second, 16 * time.Second, 30 * time.Second,
	}
	if len(want) != autoReconnectMaxAttempts {
		t.Fatalf("test ladder len %d != max attempts %d", len(want), autoReconnectMaxAttempts)
	}
	prev := time.Duration(0)
	for attempt, w := range want {
		got := autoReconnectDelayForAttempt(attempt)
		if got != w {
			t.Errorf("attempt %d: delay = %v, want %v", attempt, got, w)
		}
		if got < prev {
			t.Errorf("attempt %d: delay %v went backwards from %v", attempt, got, prev)
		}
		prev = got
	}
	// Bounded: attempts past the budget stay at the cap, and a
	// negative attempt clamps to the base delay.
	for _, attempt := range []int{autoReconnectMaxAttempts, 10, 100} {
		if got := autoReconnectDelayForAttempt(attempt); got != autoReconnectMaxDelay {
			t.Errorf("attempt %d: delay = %v, want cap %v", attempt, got, autoReconnectMaxDelay)
		}
	}
	if got := autoReconnectDelayForAttempt(-3); got != autoReconnectBaseDelay {
		t.Errorf("negative attempt: delay = %v, want base %v", got, autoReconnectBaseDelay)
	}
}

// flakyTransport wraps a real Local and, once fail is set, fails Stat
// and Run so refreshGit's probe (NotRepo + Stat failure) reads as a
// lost connection.
type flakyTransport struct {
	transport.Transport
	fail atomic.Bool
}

func (f *flakyTransport) Stat(rel string) (transport.Info, error) {
	if f.fail.Load() {
		return transport.Info{}, errors.New("connection lost")
	}
	return f.Transport.Stat(rel)
}

func (f *flakyTransport) Run(ctx context.Context, dirRel, name string, args ...string) ([]byte, error) {
	if f.fail.Load() {
		return nil, errors.New("connection lost")
	}
	return f.Transport.Run(ctx, dirRel, name, args...)
}

func connectForAutoReconnectTest(t *testing.T, a *App, tt *ui.Tester, cfg transport.SSHConfig) *projectBundle {
	t.Helper()
	a.dialPanelSSH(cfg, "rumian")
	waitRemoteState(t, tt, a, remoteStateConnected)
	if a.activeBundle == nil {
		t.Fatal("no active bundle after connect")
	}
	return a.activeBundle
}

func dirtyRemoteDoc(t *testing.T, a *App, text string) {
	t.Helper()
	a.openRel("a.txt", nil, false)
	d, ok := a.bufs.Get("a.txt")
	if !ok {
		t.Fatal("a.txt not open")
	}
	d.Buffer.Set(text)
	if !d.Buffer.Modified() {
		t.Fatal("buffer not modified after Set")
	}
}

func assertDirtyDocKept(t *testing.T, a *App, text string) {
	t.Helper()
	d, ok := a.bufs.Get("a.txt")
	if !ok {
		t.Fatal("a.txt missing after reconnect")
	}
	if got := d.Buffer.String(); got != text || !d.Buffer.Modified() {
		t.Fatalf("unsaved edits lost: text=%q modified=%v, want %q modified", got, d.Buffer.Modified(), text)
	}
}

func fastBackoff(delay time.Duration) func(int) time.Duration {
	return func(int) time.Duration { return delay }
}

// Detected loss through the real refreshGit probe: the chain dials,
// succeeds, and the dirty document survives the rebuild.
func TestAutoReconnectAfterDetectedLossRestoresDirtyDoc(t *testing.T) {
	a, dir := newRemoteTestApp(t)
	a.reconnectBackoff = fastBackoff(5 * time.Millisecond)
	flaky := &flakyTransport{}
	var dials atomic.Int32
	a.dialTransport = func(cfg transport.SSHConfig) (transport.Transport, error) {
		if dials.Add(1) == 1 {
			lt, err := transport.NewLocal(dir)
			if err != nil {
				return nil, err
			}
			flaky.Transport = lt
			return flaky, nil
		}
		return transport.NewLocal(dir)
	}
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(100 * time.Millisecond)
	b := connectForAutoReconnectTest(t, a, tt, transport.SSHConfig{Host: "rumian", User: "wuren", Root: dir})
	dirtyRemoteDoc(t, a, "draft")

	flaky.fail.Store(true)
	a.refreshGit() // probe: git fails NotRepo + Stat fails -> lost
	// The state leaves "connected" only when the probe lands, so
	// poll on the dial + connected pair, not the state alone.
	if !pollUntil(tt, func() bool {
		return dials.Load() >= 2 && a.remoteState.Peek() == remoteStateConnected
	}) {
		t.Fatalf("auto reconnect never landed: dials=%d state=%q", dials.Load(), a.remoteState.Peek())
	}
	if got := dials.Load(); got != 2 {
		t.Fatalf("dials = %d, want 2 (connect + one auto attempt)", got)
	}
	if b.autoLost {
		t.Fatal("autoLost still set after successful auto reconnect")
	}
	assertDirtyDocKept(t, a, "draft")
}

// Exhaustion: every attempt fails, the chain stops after exactly
// autoReconnectMaxAttempts dials, stays disconnected, opens no panel.
func TestAutoReconnectExhaustionStops(t *testing.T) {
	a, dir := newRemoteTestApp(t)
	a.reconnectBackoff = fastBackoff(2 * time.Millisecond)
	var dials atomic.Int32
	a.dialTransport = func(cfg transport.SSHConfig) (transport.Transport, error) {
		if dials.Add(1) == 1 {
			return transport.NewLocal(dir)
		}
		return nil, errors.New("connection refused")
	}
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(100 * time.Millisecond)
	b := connectForAutoReconnectTest(t, a, tt, transport.SSHConfig{Host: "rumian", User: "wuren", Root: dir})
	dirtyRemoteDoc(t, a, "draft")

	a.noteRemoteConnectionLost(b)
	want := int32(1 + autoReconnectMaxAttempts)
	if !pollUntil(tt, func() bool { return dials.Load() >= want && !b.reconnectRunning }) {
		t.Fatalf("chain never exhausted: dials=%d running=%v state=%q", dials.Load(), b.reconnectRunning, a.remoteState.Peek())
	}
	tt.Advance(200 * time.Millisecond)
	time.Sleep(50 * time.Millisecond)
	tt.Advance(50 * time.Millisecond)
	if got := dials.Load(); got != want {
		t.Fatalf("dials after exhaustion = %d, want %d (no further attempts)", got, want)
	}
	if a.remoteState.Peek() != remoteStateDisconnected {
		t.Fatalf("state = %q, want disconnected", a.remoteState.Peek())
	}
	if a.sshOpen.Peek() {
		t.Fatal("SSH panel opened during automatic attempts")
	}
	if !b.autoLost {
		t.Fatal("autoLost cleared on exhaustion; activate should be able to restart a fresh chain")
	}
}

// A manual disconnect cancels a pending chain and clears the loss
// marking: no dial ever happens, not even after park + activate.
func TestManualDisconnectCancelsAutoReconnect(t *testing.T) {
	a, dir := newRemoteTestApp(t)
	a.reconnectBackoff = fastBackoff(80 * time.Millisecond)
	var dials atomic.Int32
	a.dialTransport = func(cfg transport.SSHConfig) (transport.Transport, error) {
		dials.Add(1)
		return transport.NewLocal(dir)
	}
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(100 * time.Millisecond)
	b := connectForAutoReconnectTest(t, a, tt, transport.SSHConfig{Host: "rumian", User: "wuren", Root: dir})

	a.noteRemoteConnectionLost(b) // chain pending (80ms)
	a.remoteDisconnect()          // manual: must cancel + clear
	tt.Advance(300 * time.Millisecond)
	time.Sleep(150 * time.Millisecond)
	tt.Advance(50 * time.Millisecond)
	if got := dials.Load(); got != 1 {
		t.Fatalf("dials = %d, want 1 (manual disconnect dialed)", got)
	}
	if b.autoLost {
		t.Fatal("autoLost set after manual disconnect")
	}

	// Park + activate must not resurrect a manual disconnect.
	other := bundleProjDir(t, "localproj", map[string]string{"b.txt": "b\n"})
	a.openProjectLocal(other)
	a.activateBundle(b)
	tt.Advance(300 * time.Millisecond)
	time.Sleep(150 * time.Millisecond)
	if got := dials.Load(); got != 1 {
		t.Fatalf("dials after activate = %d, want 1 (manual disconnect resurrected)", got)
	}
	if a.remoteState.Peek() != remoteStateDisconnected {
		t.Fatalf("state = %q, want disconnected", a.remoteState.Peek())
	}
}

// A password profile is never auto-redialed (password not persisted).
func TestAutoReconnectSkipsPasswordProfile(t *testing.T) {
	a, dir := newRemoteTestApp(t)
	a.reconnectBackoff = fastBackoff(5 * time.Millisecond)
	var dials atomic.Int32
	a.dialTransport = func(cfg transport.SSHConfig) (transport.Transport, error) {
		dials.Add(1)
		return transport.NewLocal(dir)
	}
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(100 * time.Millisecond)
	b := connectForAutoReconnectTest(t, a, tt, transport.SSHConfig{Host: "rumian", User: "wuren", Password: "secret", Root: dir})
	if !a.remoteHadPassword {
		t.Fatal("remoteHadPassword = false after a password dial")
	}

	a.noteRemoteConnectionLost(b)
	tt.Advance(200 * time.Millisecond)
	time.Sleep(100 * time.Millisecond)
	tt.Advance(50 * time.Millisecond)
	if got := dials.Load(); got != 1 {
		t.Fatalf("dials = %d, want 1 (password profile auto-dialed)", got)
	}
	if b.autoLost || b.reconnectRunning {
		t.Fatalf("chain state after password loss: autoLost=%v running=%v, want both false", b.autoLost, b.reconnectRunning)
	}
	if a.remoteState.Peek() != remoteStateDisconnected {
		t.Fatalf("state = %q, want disconnected", a.remoteState.Peek())
	}
}

// Park cancels the chain (no background dial while parked); activate
// restarts a fresh chain that reconnects and keeps the dirty doc.
func TestAutoReconnectParkCancelsActivateRestarts(t *testing.T) {
	a, dir := newRemoteTestApp(t)
	a.reconnectBackoff = fastBackoff(120 * time.Millisecond)
	var dials atomic.Int32
	a.dialTransport = func(cfg transport.SSHConfig) (transport.Transport, error) {
		dials.Add(1)
		return transport.NewLocal(dir)
	}
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(100 * time.Millisecond)
	b := connectForAutoReconnectTest(t, a, tt, transport.SSHConfig{Host: "rumian", User: "wuren", Root: dir})
	dirtyRemoteDoc(t, a, "draft")

	a.noteRemoteConnectionLost(b)
	other := bundleProjDir(t, "localproj", map[string]string{"b.txt": "b\n"})
	a.openProjectLocal(other) // parks the remote bundle mid-chain
	tt.Advance(400 * time.Millisecond)
	time.Sleep(200 * time.Millisecond) // past the 120ms attempt delay
	if got := dials.Load(); got != 1 {
		t.Fatalf("dials while parked = %d, want 1 (parked bundle dialed)", got)
	}

	a.activateBundle(b) // fresh chain, budget reset
	waitRemoteState(t, tt, a, remoteStateConnected)
	if got := dials.Load(); got != 2 {
		t.Fatalf("dials after activate = %d, want 2", got)
	}
	assertDirtyDocKept(t, a, "draft")
}

// T-0021 T7 (batch-30 W2): a connection that dies while its bundle
// is parked (keepalive paused, no probes) is discovered only on
// activate — activate's git probe fails NotRepo+Stat, feeds
// noteRemoteConnectionLost, and the auto-reconnect chain dials
// exactly once. While parked nothing dials in the background.
func TestAutoReconnectParkedDeadDiscoveredOnActivate(t *testing.T) {
	a, dir := newRemoteTestApp(t)
	a.reconnectBackoff = fastBackoff(5 * time.Millisecond)
	flaky := &flakyTransport{}
	var dials atomic.Int32
	a.dialTransport = func(cfg transport.SSHConfig) (transport.Transport, error) {
		if dials.Add(1) == 1 {
			lt, err := transport.NewLocal(dir)
			if err != nil {
				return nil, err
			}
			flaky.Transport = lt
			return flaky, nil
		}
		return transport.NewLocal(dir)
	}
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(100 * time.Millisecond)
	b := connectForAutoReconnectTest(t, a, tt, transport.SSHConfig{Host: "rumian", User: "wuren", Root: dir})
	dirtyRemoteDoc(t, a, "draft")

	other := bundleProjDir(t, "localproj", map[string]string{"b.txt": "b\n"})
	a.openProjectLocal(other) // parks the remote bundle
	flaky.fail.Store(true)    // server kills the parked connection
	tt.Advance(400 * time.Millisecond)
	time.Sleep(150 * time.Millisecond)
	if got := dials.Load(); got != 1 {
		t.Fatalf("dials while parked = %d, want 1 (parked bundle dialed in background)", got)
	}

	a.activateBundle(b) // git probe discovers the dead connection
	if !pollUntil(tt, func() bool {
		return dials.Load() >= 2 && a.remoteState.Peek() == remoteStateConnected
	}) {
		t.Fatalf("auto reconnect never landed after activate: dials=%d state=%q", dials.Load(), a.remoteState.Peek())
	}
	tt.Advance(200 * time.Millisecond)
	time.Sleep(100 * time.Millisecond)
	if got := dials.Load(); got != 2 {
		t.Fatalf("dials = %d, want exactly 2 (connect + one auto attempt)", got)
	}
	assertDirtyDocKept(t, a, "draft")
}

// Manual remoteReconnect takes over by generation: while its dial is
// blocked in flight, the pending automatic attempt must not dial too.
func TestManualReconnectTakesOverAutoChain(t *testing.T) {
	a, dir := newRemoteTestApp(t)
	a.reconnectBackoff = fastBackoff(80 * time.Millisecond)
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseNow := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseNow()
	var dials atomic.Int32
	a.dialTransport = func(cfg transport.SSHConfig) (transport.Transport, error) {
		if dials.Add(1) == 2 {
			<-release // the manual reconnect dial, held in flight
		}
		return transport.NewLocal(dir)
	}
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(100 * time.Millisecond)
	b := connectForAutoReconnectTest(t, a, tt, transport.SSHConfig{Host: "rumian", User: "wuren", Root: dir})

	a.noteRemoteConnectionLost(b) // auto attempt pending in 80ms
	a.remoteReconnect()           // manual takeover: gen bump cancels it
	waitDialStarted(t, &dials, 2)
	tt.Advance(300 * time.Millisecond)
	time.Sleep(200 * time.Millisecond) // past the auto attempt delay
	if got := dials.Load(); got != 2 {
		t.Fatalf("dials = %d, want 2 (auto chain dialed alongside manual)", got)
	}
	releaseNow()
	waitRemoteState(t, tt, a, remoteStateConnected)
	if got := dials.Load(); got != 2 {
		t.Fatalf("dials after manual reconnect = %d, want 2", got)
	}
}

// A destroyed bundle never dials back, even with a chain pending.
func TestAutoReconnectDestroyedBundleNeverDials(t *testing.T) {
	a, dir := newRemoteTestApp(t)
	a.reconnectBackoff = fastBackoff(80 * time.Millisecond)
	var dials atomic.Int32
	a.dialTransport = func(cfg transport.SSHConfig) (transport.Transport, error) {
		dials.Add(1)
		return transport.NewLocal(dir)
	}
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(100 * time.Millisecond)
	b := connectForAutoReconnectTest(t, a, tt, transport.SSHConfig{Host: "rumian", User: "wuren", Root: dir})

	a.noteRemoteConnectionLost(b)
	other := bundleProjDir(t, "localproj", map[string]string{"b.txt": "b\n"})
	a.openProjectLocal(other) // park (chain cancelled, bundle retained)
	if !a.destroyBundle(b) {
		t.Fatal("destroyBundle refused the parked bundle")
	}
	tt.Advance(300 * time.Millisecond)
	time.Sleep(200 * time.Millisecond)
	tt.Advance(50 * time.Millisecond)
	if got := dials.Load(); got != 1 {
		t.Fatalf("dials = %d, want 1 (destroyed bundle dialed)", got)
	}
}

func waitDialStarted(t *testing.T, dials *atomic.Int32, want int32) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for dials.Load() < want {
		if time.Now().After(deadline) {
			t.Fatalf("dial %d never started (dials=%d)", want, dials.Load())
		}
		time.Sleep(10 * time.Millisecond)
	}
}
