package transport

import (
	"fmt"
	"time"
)

// PauseKeepAlive stops probes without closing; ResumeKeepAlive re-arms.
func (s *SSH) PauseKeepAlive()  { s.keepAlivePaused.Store(true) }
func (s *SSH) ResumeKeepAlive() { s.keepAlivePaused.Store(false) }

// notifyDisconnect fires once and records err for late subscribers.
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

// startKeepAlive: a failed probe closes the client; never retries here.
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
						// Parked mid-probe: do not close/report; re-detected after resume.
						continue
					}
					s.cfg.logf("ssh: keepalive failed: %v", err)
					// Full close so later ops fail with errClosed; notify once.
					s.closeInternal()
					s.notifyDisconnect(err)
					return
				}
			}
		}
	}()
}

// probeKeepAlive bounds SendRequest (which has no deadline) by timeout;
// a nil error from the stop case means shutting down, not healthy.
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

func (s *SSH) stopKeepAlive() {
	if s.keepAliveStop == nil {
		return
	}
	s.keepAliveOnce.Do(func() { close(s.keepAliveStop) })
}
