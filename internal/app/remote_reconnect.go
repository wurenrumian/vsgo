package app

import (
	"time"

	"vsgo/internal/bg"
)

// Automatic reconnect after a DETECTED connection loss (T-0021 T6,
// batch 22 W1). Only the active bundle's chain runs, only for a
// passwordless profile (the password is never persisted, sshpanel.go /
// markRemoteConnected), and only via the existing redialRemote
// machinery — there is no parallel dial path and no transport-layer
// retry (the batch-21 spike rejected both).
//
// Trigger separation: refreshGit's probe failure enters through
// noteRemoteConnectionLost, a separate entry from the manual
// remoteDisconnect. Manual disconnect (and manual remoteReconnect /
// folder switch takeovers, Close Remote, markRemoteConnected) cancel
// the chain and clear the detected-loss flag, so a user-initiated
// disconnect is never auto-redialed — not even after a park/activate
// round trip. Parking cancels the chain but keeps the flag, so
// activating the bundle again restarts a fresh chain with a reset
// budget (activateBundle has no competing auto-reconnect of its own:
// hot activation only replays the snapshot and refreshes git).
//
// Single flight is by generation takeover plus the running flag: at
// most one timer/dial chain exists per bundle (reconnectRunning), and
// every takeover/cancel bumps reconnectGen, so a stale timer callback
// or a stale dial landing sees a mismatched generation and does
// nothing (the redial guard also closes a late success transport).
const (
	autoReconnectMaxAttempts = 6
	autoReconnectBaseDelay   = 1 * time.Second
	autoReconnectMaxDelay    = 30 * time.Second
)

// autoReconnectDelayForAttempt is the pure backoff ladder:
// attempt 0..5 wait 1s, 2s, 4s, 8s, 16s, 30s (doubling, capped).
// Attempts past the budget stay at the cap; negative attempts clamp
// to the base delay. Kept pure so the ladder is unit-testable.
func autoReconnectDelayForAttempt(attempt int) time.Duration {
	if attempt < 0 {
		attempt = 0
	}
	d := autoReconnectBaseDelay << uint(attempt)
	if d > autoReconnectMaxDelay || d <= 0 {
		return autoReconnectMaxDelay
	}
	return d
}

// reconnectDelay resolves the per-attempt delay: the test seam
// (App.reconnectBackoff) wins, production uses the pure ladder.
func (a *App) reconnectDelay(attempt int) time.Duration {
	if a.reconnectBackoff != nil {
		return a.reconnectBackoff(attempt)
	}
	return autoReconnectDelayForAttempt(attempt)
}

// noteRemoteConnectionLost is the detected-loss entry (refreshGit's
// probe: git status NotRepo + transport Stat failure while the state
// was connected). It publishes the same disconnected state and toast
// the probe always has, marks the bundle as detected-lost (distinct
// from a manual disconnect's flag-only state), and starts the
// automatic reconnect chain when the profile is passwordless. UI
// thread only.
func (a *App) noteRemoteConnectionLost(b *projectBundle) {
	a.remoteState.Set(remoteStateDisconnected)
	if b != nil {
		b.disconnected = true
		if !a.remoteHadPassword && a.remoteCfg.Host != "" {
			b.autoLost = true
		}
	}
	a.toastRateLimited("SSH connection lost; use Reconnect in the banner.")
	a.startAutoReconnect(b)
}

// onRemoteTransportDisconnected is the keepalive-death entry
// (transport.SSH.SetOnDisconnect, wired in materializeBundle):
// an idle connection drop the git probe never saw because no git
// refresh ran. For the active bundle it publishes the same
// disconnected state + auto-reconnect chain as a detected loss
// (noteRemoteConnectionLost). For an inactive bundle it only
// marks the bundle (snapshot state disconnected, autoLost when
// its profile is passwordless) so activation restarts the chain
// fresh — parked bundles pause keepalive, so this is a race
// safety net, not the normal path. UI thread only (the hook
// hops through postRun).
func (a *App) onRemoteTransportDisconnected(b *projectBundle, err error) {
	if b == nil || b.destroyed {
		return
	}
	if err != nil {
		a.sshLogf("ssh: connection to %s lost: %v", a.remoteHost.Peek(), err)
	}
	if a.bundleIsActive(b) {
		a.noteRemoteConnectionLost(b)
		return
	}
	b.disconnected = true
	if !b.remoteHadPassword && b.remoteCfg.Host != "" {
		b.autoLost = true
	}
	if b.snap != nil {
		b.snap.remoteState = remoteStateDisconnected
	}
}

// startAutoReconnect begins a fresh backoff chain for b (budget
// reset). It is a no-op unless b is the live, active, detected-lost
// bundle with a passwordless profile and no chain already running
// (single flight). UI thread only.
func (a *App) startAutoReconnect(b *projectBundle) {
	if b == nil || b.destroyed || !b.autoLost || !a.bundleIsActive(b) {
		return
	}
	if a.remoteHadPassword || a.remoteCfg.Host == "" || a.remoteHost.Peek() == "" {
		return
	}
	if b.reconnectRunning {
		return
	}
	b.reconnectGen++
	b.reconnectRunning = true
	// A chain cancelled mid-dial by a park left the snapshot state at
	// "reconnecting"; the fresh chain owns the state again from its
	// first attempt, so show disconnected until then.
	if a.remoteState.Peek() == remoteStateReconnecting {
		a.remoteState.Set(remoteStateDisconnected)
	}
	a.scheduleAutoReconnectAttempt(b, b.reconnectGen, 0)
}

// scheduleAutoReconnectAttempt arms the timer for one attempt. The
// timer fires off the UI thread (bg.AfterFunc, the settings.go
// debounce precedent), so the callback hops back through postRun and
// re-validates generation + liveness before dialing.
func (a *App) scheduleAutoReconnectAttempt(b *projectBundle, gen, attempt int) {
	if b.reconnectTimer != nil {
		b.reconnectTimer.Stop()
		b.reconnectTimer = nil
	}
	b.reconnectTimer = bg.AfterFunc(a.reconnectDelay(attempt), func() {
		a.postRun(func() {
			a.runAutoReconnectAttempt(b, gen, attempt)
		})
	})
}

// runAutoReconnectAttempt performs one dial through redialRemote's
// existing preserveDirty machinery (dirty documents survive via the
// same capture/restore the manual reconnect uses). Intermediate
// failures are silent and advance the ladder; exhaustion stops the
// chain (single rate-limited toast) with the bundle still marked
// detected-lost, so a later activate restarts a fresh chain. A
// success lands through markRemoteConnected, which cancels the
// chain. UI thread only.
func (a *App) runAutoReconnectAttempt(b *projectBundle, gen, attempt int) {
	b.reconnectTimer = nil
	if !a.autoReconnectChainLive(b, gen) {
		return
	}
	if st := a.remoteState.Peek(); st == remoteStateConnecting || st == remoteStateReconnecting {
		// Another dial (panel connect, stub activation) owns the
		// state right now; defer this attempt without consuming
		// budget. Its landing either cancels this chain
		// (markRemoteConnected bumps the generation) or frees the
		// state for the retry.
		a.scheduleAutoReconnectAttempt(b, gen, attempt)
		return
	}
	cfg, label := a.remoteCfg, a.remoteLabel
	a.saveSessionSoon()
	// docs=nil + preserveDirty: captured at landing after the dial
	// succeeds (edits typed while redialing survive).
	live := func() bool { return a.autoReconnectChainLive(b, gen) }
	a.redialRemoteVariant(cfg, label, nil, "", true, func(host string) string {
		return "Reconnected to " + host
	}, "", live, func(err error) {
		if !live() {
			return
		}
		a.remoteState.Set(remoteStateDisconnected)
		if attempt+1 < autoReconnectMaxAttempts {
			a.scheduleAutoReconnectAttempt(b, gen, attempt+1)
			return
		}
		b.reconnectRunning = false
		a.toastRateLimited("SSH automatic reconnect failed; use Reconnect in the banner.")
	})
}

// autoReconnectChainLive re-validates a chain callback: same
// generation, bundle alive and active, still detected-lost, still a
// passwordless profile.
func (a *App) autoReconnectChainLive(b *projectBundle, gen int) bool {
	return b != nil && !b.destroyed && gen == b.reconnectGen && b.autoLost &&
		a.bundleIsActive(b) && !a.remoteHadPassword && a.remoteCfg.Host != ""
}

// cancelAutoReconnect invalidates b's chain: generation bump (stale
// timer callbacks and in-flight dial landings become no-ops), timer
// stop, running flag cleared. clearLost additionally forgets the
// detected-loss marking — the manual-disconnect / manual-takeover /
// connected paths pass true so activate never resurrects a chain the
// user ended; park/destroy pass false (park restarts on activate,
// destroy is guarded by the destroyed flag).
func (a *App) cancelAutoReconnect(b *projectBundle, clearLost bool) {
	if b == nil {
		return
	}
	b.reconnectGen++
	if b.reconnectTimer != nil {
		b.reconnectTimer.Stop()
		b.reconnectTimer = nil
	}
	b.reconnectRunning = false
	if clearLost {
		b.autoLost = false
	}
}
