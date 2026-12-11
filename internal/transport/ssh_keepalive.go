package transport

import (
	"fmt"
	"time"
)

// PauseKeepAlive stops keepalive probes without closing the
// connection (app park). ResumeKeepAlive re-arms them.
func (s *SSH) PauseKeepAlive()  { s.keepAlivePaused.Store(true) }
func (s *SSH) ResumeKeepAlive() { s.keepAlivePaused.Store(false) }

// notifyDisconnect fires the registered hook exactly once (first
// dead-probe wins) and records the error for late subscribers.
// Intentional closes never reach here.
func (s *SSH) notifyDisconnect(err error) {
	if err == nil || s.intentionalClose.Load() {
		return
	}
	s.disconnectOnce.Do(func() {
		s.disconnectMu.Lock()
		s.disconnectErr = err
		fn := s.onDisconnect
		s.disconnectMu.Unlock()
		s.connState.CompareAndSwap(int32(ConnConnected), int32(ConnLost))
		if fn != nil {
			fn(err)
		}
	})
}

// startKeepAlive runs the keepalive loop when the caller asked for it.
// A failed probe closes the client: keepalive only detects a dead
// connection, it never retries here (reconnect is the app's job).
func (s *SSH) startKeepAlive() {
	interval := s.cfg.KeepAliveInterval
	if interval <= 0 && s.cfg.KeepAliveSeconds > 0 {
		interval = time.Duration(s.cfg.KeepAliveSeconds) * time.Second
	}
	if interval <= 0 || s.conn == nil {
		return
	}
	s.keepAliveStop = make(chan struct{})
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-s.keepAliveStop:
				return
			case <-ticker.C:
				if s.keepAlivePaused.Load() || s.closed.Load() {
					continue // parked (app-level pause) or closing
				}
				if err := s.probeKeepAlive(interval); err != nil {
					if s.closed.Load() {
						return // closing: Close owns teardown/logging
					}
					if s.keepAlivePaused.Load() {
						// Parked mid-probe: a parked bundle must
						// not close or report disconnect; the
						// death is re-detected by the next probe
						// after ResumeKeepAlive (or the app's
						// activation git probe).
						continue
					}
					s.cfg.logf("ssh: keepalive failed: %v", err)
					// Full close (not intentional user Close),
					// not just conn.Close: closed must be set
					// so later ops fail cleanly with errClosed
					// instead of hitting the dead SFTP client.
					// Then notify the app exactly once: without
					// this, an idle-dropped connection stays
					// "connected" in the UI forever and every
					// save fails with "transport closed".
					s.closeInternal()
					s.notifyDisconnect(err)
					return
				}
			}
		}
	}()
}

// probeKeepAlive sends one keepalive global request and waits at
// most timeout for the reply. SendRequest itself has no deadline:
// a server that accepts TCP but never answers would otherwise pin
// the loop goroutine (and the whole transport) forever. On timeout
// the caller closes the transport, which unblocks the in-flight
// SendRequest goroutine (its result goes to a buffered channel).
// A nil error from the stop case means "shutting down", not
// "healthy": the caller loops back to the stop select and exits.
func (s *SSH) probeKeepAlive(timeout time.Duration) error {
	done := make(chan error, 1)
	go func() {
		_, _, err := s.conn.SendRequest("keepalive@openssh.com", true, nil)
		done <- err
	}()
	select {
	case err := <-done:
		return err
	case <-s.keepAliveStop:
		return nil
	case <-time.After(timeout):
		return fmt.Errorf("ssh: keepalive timed out after %s waiting for a reply", timeout)
	}
}

// stopKeepAlive ends the probe loop (idempotent: Close may run twice).
func (s *SSH) stopKeepAlive() {
	if s.keepAliveStop == nil {
		return
	}
	s.keepAliveOnce.Do(func() { close(s.keepAliveStop) })
}
