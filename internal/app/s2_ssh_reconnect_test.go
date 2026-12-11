package app

// Batch 35 W1 (T-0085B): regression tests for the SSH disconnect
// hook, capture-after-dial reconnect, dirty-deleted restore,
// password-prompt state, redial dedup, browser dial cancellation,
// and park/welcome residual clears.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/lsp"
	"vsgo/internal/transport"
)

// Item 1: a keepalive-detected death for the ACTIVE bundle
// publishes disconnected and starts the auto-reconnect chain
// (same entry as the git-probe loss).
func TestS2OnRemoteTransportDisconnectedAutoReconnects(t *testing.T) {
	a, dir := newRemoteTestApp(t)
	a.reconnectBackoff = fastBackoff(5 * time.Millisecond)
	var dials atomic.Int32
	a.dialTransport = func(cfg transport.SSHConfig) (transport.Transport, error) {
		dials.Add(1)
		return transport.NewLocal(dir)
	}
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(100 * time.Millisecond)
	b := connectForAutoReconnectTest(t, a, tt, transport.SSHConfig{Host: "rumian", User: "wuren", Root: dir})
	dirtyRemoteDoc(t, a, "draft")

	a.onRemoteTransportDisconnected(b, errors.New("ssh: keepalive failed: connection reset"))

	if !pollUntil(tt, func() bool {
		return dials.Load() >= 2 && a.remoteState.Peek() == remoteStateConnected
	}) {
		t.Fatalf("disconnect hook never reconnected: dials=%d state=%q", dials.Load(), a.remoteState.Peek())
	}
	assertDirtyDocKept(t, a, "draft")
}

// Item 1 (inactive half): a disconnect reported for a PARKED bundle
// marks the bundle (snapshot disconnected + autoLost) without
// touching the active project's signals; activating it restarts
// the chain.
func TestS2OnRemoteTransportDisconnectedInactiveBundle(t *testing.T) {
	a, dir := newRemoteTestApp(t)
	a.reconnectBackoff = fastBackoff(5 * time.Millisecond)
	var dials atomic.Int32
	a.dialTransport = func(cfg transport.SSHConfig) (transport.Transport, error) {
		dials.Add(1)
		return transport.NewLocal(dir)
	}
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(100 * time.Millisecond)
	b := connectForAutoReconnectTest(t, a, tt, transport.SSHConfig{Host: "rumian", User: "wuren", Root: dir})

	other := bundleProjDir(t, "localproj", map[string]string{"b.txt": "b\n"})
	a.openProjectLocal(other)
	if a.activeBundle == b {
		t.Fatal("remote bundle still active after local open")
	}
	stateBefore := a.remoteState.Peek()

	a.onRemoteTransportDisconnected(b, errors.New("keepalive failed"))
	if !b.disconnected {
		t.Error("inactive bundle not marked disconnected")
	}
	if !b.autoLost {
		t.Error("inactive bundle not marked autoLost (passwordless profile)")
	}
	if b.snap == nil || b.snap.remoteState != remoteStateDisconnected {
		t.Errorf("snapshot remoteState = %+v, want disconnected", b.snap)
	}
	if got := a.remoteState.Peek(); got != stateBefore {
		t.Errorf("active project's remoteState changed by inactive hook: %q -> %q", stateBefore, got)
	}

	dialsBefore := dials.Load()
	a.activateBundle(b)
	if !pollUntil(tt, func() bool {
		return dials.Load() > dialsBefore && a.remoteState.Peek() == remoteStateConnected
	}) {
		t.Fatalf("activation never restarted reconnect chain: dials=%d state=%q", dials.Load(), a.remoteState.Peek())
	}
}

// Item 2: edits typed WHILE the manual reconnect dial is in
// flight survive (docs captured after the dial lands, not before).
func TestS2ManualReconnectKeepsEditsMadeDuringDial(t *testing.T) {
	a, dir := newRemoteTestApp(t)
	gate := make(chan struct{})
	var dials atomic.Int32
	a.dialTransport = func(cfg transport.SSHConfig) (transport.Transport, error) {
		if dials.Add(1) == 1 {
			return transport.NewLocal(dir)
		}
		<-gate // second dial: held until the test edits
		return transport.NewLocal(dir)
	}
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(100 * time.Millisecond)
	connectForAutoReconnectTest(t, a, tt, transport.SSHConfig{Host: "rumian", User: "wuren", Root: dir})
	dirtyRemoteDoc(t, a, "before-dial")
	oldBufs := a.bufs

	a.remoteDisconnect()
	a.remoteReconnect()
	if !pollUntil(tt, func() bool { return dials.Load() >= 2 }) {
		t.Fatal("reconnect dial never started")
	}
	// Edit while the dial is still gated (in flight).
	d, ok := a.bufs.Get("a.txt")
	if !ok {
		t.Fatal("a.txt missing during redial")
	}
	d.Buffer.Set("during-dial")
	close(gate)

	if !pollUntil(tt, func() bool { return a.remoteState.Peek() == remoteStateConnected }) {
		t.Fatalf("reconnect never landed: state=%q", a.remoteState.Peek())
	}
	assertDirtyDocKept(t, a, "during-dial")
	// The landing must have rebuilt the bundle transport (fresh
	// buffers manager) — the dirty text survived via the
	// capture-at-landing snapshot, not by keeping the old bufs.
	if a.bufs == oldBufs {
		t.Fatal("buffers manager not swapped by reconnect landing")
	}
}

// Item 2: a dirty doc whose file was deleted on the host while
// offline is recreated (saveable) instead of silently dropped; a
// clean deleted doc is skipped.
func TestS2RestoreRecreatesDirtyDeletedDoc(t *testing.T) {
	a, dir := newRemoteTestApp(t)
	a.dialTransport = func(cfg transport.SSHConfig) (transport.Transport, error) {
		return transport.NewLocal(dir)
	}
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(100 * time.Millisecond)
	connectForAutoReconnectTest(t, a, tt, transport.SSHConfig{Host: "rumian", User: "wuren", Root: dir})

	if err := os.WriteFile(filepath.Join(dir, "b.txt"), []byte("bee"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.openRel("a.txt", nil, false)
	a.openRel("b.txt", nil, false)
	d, _ := a.bufs.Get("a.txt")
	d.Buffer.Set("precious")
	docs := a.captureRemoteDocs()

	// Host deletes both files while "offline"; fresh buffers (as
	// after a transport rebuild) hold neither doc.
	os.Remove(filepath.Join(dir, "a.txt"))
	os.Remove(filepath.Join(dir, "b.txt"))
	a.bufs.Close("a.txt")
	a.bufs.Close("b.txt")

	a.restoreRemoteDocs(docs, "a.txt")

	got, ok := a.bufs.Get("a.txt")
	if !ok {
		t.Fatal("dirty deleted doc was dropped by restore")
	}
	// The recreated file holds exactly the captured text, so the
	// reopened doc is clean against it (Modified is a content
	// comparison) — the unsaved work is preserved on the host and
	// the doc stays saveable through bufs.
	if got.Buffer.String() != "precious" {
		t.Fatalf("restored doc text = %q, want precious", got.Buffer.String())
	}
	got.Buffer.Set("precious!")
	if err := a.bufs.Save(got); err != nil {
		t.Fatalf("restored doc not saveable via bufs: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "a.txt"))
	if err != nil || string(data) != "precious!" {
		t.Fatalf("saved file = %q err=%v, want precious!", data, err)
	}
	if _, ok := a.bufs.Get("b.txt"); ok {
		t.Fatal("clean deleted doc resurrected (should be skipped)")
	}
}

// Item 6 Bug 2: opening the password prompt over a LIVE session
// (folder switch / reconnect click) must not falsely publish
// disconnected; Cancel leaves the live session "connected".
func TestS2PasswordPromptKeepsLiveConnectedState(t *testing.T) {
	a, dir := newRemoteTestApp(t)
	a.dialTransport = func(cfg transport.SSHConfig) (transport.Transport, error) {
		return transport.NewLocal(dir)
	}
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(100 * time.Millisecond)
	connectForAutoReconnectTest(t, a, tt, transport.SSHConfig{
		Host: "rumian", User: "wuren", Root: dir, Password: "secret",
	})
	if !a.remoteHadPassword {
		t.Fatal("connect did not record password session")
	}

	other := t.TempDir()
	a.switchRemoteFolder(filepath.ToSlash(other))
	if !a.sshOpen.Peek() {
		t.Fatal("password prompt (SSH panel) did not open")
	}
	if got := a.remoteState.Peek(); got != remoteStateConnected {
		t.Fatalf("live session marked %q by folder-switch password prompt, want connected", got)
	}

	a.remoteReconnect()
	if got := a.remoteState.Peek(); got != remoteStateConnected {
		t.Fatalf("live session marked %q by reconnect password prompt, want connected", got)
	}
}

// Item 6 Bug 3: switching the root back to an already-resident
// bundle activates THAT bundle (fresh transport swapped in) — no
// duplicate bundle for the same session key.
func TestS2RedialToResidentRootReusesBundle(t *testing.T) {
	a, dirA := newRemoteTestApp(t)
	dirB := t.TempDir()
	if err := os.WriteFile(filepath.Join(dirB, "a.txt"), []byte("B"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.dialTransport = func(cfg transport.SSHConfig) (transport.Transport, error) {
		return transport.NewLocal(cfg.Root)
	}
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(100 * time.Millisecond)

	connectForAutoReconnectTest(t, a, tt, transport.SSHConfig{Host: "rumian", User: "wuren", Root: dirA})
	bundleA := a.activeBundle

	// Panel-connect root B (bundle A stays resident, parked).
	a.dialPanelSSH(transport.SSHConfig{Host: "rumian", User: "wuren", Root: dirB}, "rumian")
	waitRemoteState(t, tt, a, remoteStateConnected)
	if a.activeBundle == bundleA {
		t.Fatal("root B connect did not activate a new bundle")
	}
	if len(a.bundles) != 2 {
		t.Fatalf("bundles = %d, want 2 after B connect", len(a.bundles))
	}

	// Switch back to A: must reuse bundleA, not build a duplicate.
	a.switchRemoteFolder(filepath.ToSlash(dirA))
	if !pollUntil(tt, func() bool { return a.activeBundle == bundleA }) {
		t.Fatalf("switch to resident root A did not activate its bundle (active=%p want %p, bundles=%d)",
			a.activeBundle, bundleA, len(a.bundles))
	}
	waitRemoteState(t, tt, a, remoteStateConnected)
	// B (the settled outgoing root) is destroyed; A is the only
	// resident bundle — no duplicate A was built.
	if len(a.bundles) != 1 {
		t.Fatalf("bundles = %d after switch-back, want 1 (dedup + old root destroyed)", len(a.bundles))
	}
	if a.bundles[0] != bundleA {
		t.Fatal("resident bundle after switch-back is not the original A bundle")
	}
}

// Item 6 Bug 1: the SSH browser dial is cancellable and closing
// the browser cancels it.
func TestS2SSHBrowserDialCancelWired(t *testing.T) {
	a, _ := newRemoteTestApp(t)
	a.sshHost.Set("example.com")
	a.sshUser.Set("wuren")
	started := make(chan struct{}, 1)
	a.dialTransportCtx = func(ctx context.Context, cfg transport.SSHConfig) (transport.Transport, error) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(100 * time.Millisecond)

	a.openSSHBrowser()
	if a.sshBrowse.dialCancel == nil {
		t.Fatal("openSSHBrowser did not store a dial cancel func")
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("browser dial never started")
	}
	a.closeSSHBrowser()
	if a.sshBrowse.dialCancel != nil {
		t.Fatal("closeSSHBrowser did not clear the dial cancel func")
	}
	// The cancelled dial's landing is gen-dropped: no transport,
	// browser closed.
	tt.Advance(100 * time.Millisecond)
	time.Sleep(50 * time.Millisecond)
	tt.Advance(50 * time.Millisecond)
	if a.sshBrowseTransport != nil {
		t.Fatal("cancelled browser dial landed a transport")
	}
	if a.sshBrowse.open.Peek() {
		t.Fatal("browser still open after close")
	}
}

// Item 7: parkBundle clears picker caches; resetToWelcome clears
// those plus docSyms/langOverrides/warnedLarge/closedStack.
func TestS2ParkAndWelcomeClearResidualState(t *testing.T) {
	a, dir := newRemoteTestApp(t)
	a.dialTransport = func(cfg transport.SSHConfig) (transport.Transport, error) {
		return transport.NewLocal(dir)
	}
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(100 * time.Millisecond)
	b := connectForAutoReconnectTest(t, a, tt, transport.SSHConfig{Host: "rumian", User: "wuren", Root: dir})

	seedResiduals := func() {
		a.fileCands = []string{"x.go"}
		a.locItems = []pickItem{{}}
		a.symItems = []pickItem{{}}
		a.gitState.stashItems = []pickItem{{}}
		a.docSyms = map[string][]lsp.Symbol{"a.txt": nil}
		a.docSymsRequested = map[string]bool{"a.txt": true}
		a.langOverrides = map[string]string{"a.txt": "go"}
		a.warnedLarge = map[string]bool{"a.txt": true}
		a.closedStack = []string{"a.txt"}
	}
	seedResiduals()
	a.parkBundle(b)
	if a.fileCands != nil || a.locItems != nil || a.symItems != nil || a.gitState.stashItems != nil {
		t.Errorf("parkBundle left picker caches: fileCands=%v loc=%v sym=%v stash=%v",
			a.fileCands, a.locItems, a.symItems, a.gitState.stashItems)
	}

	seedResiduals()
	a.resetToWelcome()
	if a.fileCands != nil || a.locItems != nil || a.symItems != nil || a.gitState.stashItems != nil {
		t.Errorf("resetToWelcome left picker caches")
	}
	if a.docSyms != nil || len(a.docSymsRequested) != 0 || a.langOverrides != nil || a.warnedLarge != nil || a.closedStack != nil {
		t.Errorf("resetToWelcome left per-project residuals: docSyms=%v req=%v lang=%v warned=%v closed=%v",
			a.docSyms, a.docSymsRequested, a.langOverrides, a.warnedLarge, a.closedStack)
	}
}
