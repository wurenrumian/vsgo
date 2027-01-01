package app

import (
	"time"

	"vsgo/internal/bg"
	"vsgo/internal/locales"
)

// Automatic reconnect after a DETECTED connection loss.
const (
	autoReconnectMaxAttempts = 6
	autoReconnectBaseDelay   = 1 * time.Second
	autoReconnectMaxDelay    = 30 * time.Second
)

// autoReconnectDelayForAttempt is the pure backoff ladder:
// attempt 0..5 wait 1s, 2s, 4s, 8s, 16s, 30s (doubling, capped).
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
func (a *App) reconnectDelay(attempt int) time.Duration {
	if a.reconnectBackoff != nil {
		return a.reconnectBackoff(attempt)
	}
	return autoReconnectDelayForAttempt(attempt)
}

// noteRemoteConnectionLost marks b disconnected after a detected transport failure.
func (a *App) noteRemoteConnectionLost(b *projectBundle) {
	a.remoteState.Set(remoteStateDisconnected)
	if b != nil {
		b.disconnected = true
		if !a.remoteHadPassword && a.remoteCfg.hasProfile() {
			b.autoLost = true
		}
	}
	a.toastRateLimited(locales.ToastRemoteConnectionLost())
	a.startAutoReconnect(b)
}

// onRemoteTransportDisconnected is the keepalive-death entry
func (a *App) onRemoteTransportDisconnected(b *projectBundle, err error) {
	if b == nil || b.destroyed {
		return
	}
	if err != nil {
		host := b.remoteLabel
		if host == "" {
			host = a.remoteHost.Peek()
		}
		a.sshLogf("ssh: connection to %s lost: %v", host, err)
	}
	if a.bundleIsActive(b) {
		a.noteRemoteConnectionLost(b)
		return
	}
	b.disconnected = true
	if !b.remoteHadPassword && b.remote.hasProfile() {
		b.autoLost = true
	}
	if b.snap != nil {
		b.snap.remoteState = remoteStateDisconnected
	}
}

// startAutoReconnect starts a bounded exponential-backoff reconnect loop for b.
func (a *App) startAutoReconnect(b *projectBundle) {
	if b == nil || b.destroyed || !b.autoLost || !a.bundleIsActive(b) {
		return
	}
	if a.remoteHadPassword || !a.remoteCfg.hasProfile() || a.remoteHost.Peek() == "" {
		return
	}
	if b.reconnectRunning {
		return
	}
	b.reconnectGen++
	b.reconnectRunning = true
	if a.remoteState.Peek() == remoteStateReconnecting {
		a.remoteState.Set(remoteStateDisconnected)
	}
	a.scheduleAutoReconnectAttempt(b, b.reconnectGen, 0)
}

// scheduleAutoReconnectAttempt arms the timer for one attempt.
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
func (a *App) runAutoReconnectAttempt(b *projectBundle, gen, attempt int) {
	b.reconnectTimer = nil
	if !a.autoReconnectChainLive(b, gen) {
		return
	}
	if st := a.remoteState.Peek(); st == remoteStateConnecting || st == remoteStateReconnecting {
		a.scheduleAutoReconnectAttempt(b, gen, attempt)
		return
	}
	p, label := a.remoteCfg, a.remoteLabel
	a.saveSessionSoon()
	live := func() bool { return a.autoReconnectChainLive(b, gen) }
	a.redialRemoteVariant(p, label, nil, "", true, func(host string) string {
		return locales.ToastRemoteReconnected(host)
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
		a.toastRateLimited(locales.ToastRemoteAutoReconnectFailed())
	})
}

// autoReconnectChainLive re-validates a chain callback: same
func (a *App) autoReconnectChainLive(b *projectBundle, gen int) bool {
	return b != nil && !b.destroyed && gen == b.reconnectGen && b.autoLost &&
		a.bundleIsActive(b) && !a.remoteHadPassword && a.remoteCfg.hasProfile()
}

// cancelAutoReconnect stops b's reconnect loop and optionally clears lost state.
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
