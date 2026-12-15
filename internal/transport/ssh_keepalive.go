package transport

import (
	"errors"
	"fmt"
	"time"
)

const defaultKeepAliveCountMax = 3

var errKeepAliveTimeout = errors.New("keepalive timed out")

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

// startKeepAlive probes periodically; hard transport errors disconnect
// immediately, while reply timeouts tolerate KeepAliveCountMax (default 3)
// consecutive intervals before closing the client. Only one SendRequest is
// kept in flight at a time because x/crypto/ssh serializes global requests.
func (s *SSH) startKeepAlive() {
	interval := s.cfg.KeepAliveInterval
	if interval <= 0 && s.cfg.KeepAliveSeconds > 0 {
		interval = time.Duration(s.cfg.KeepAliveSeconds) * time.Second
	}
	if interval <= 0 || s.conn == nil {
		return
	}
	maxMisses := s.cfg.KeepAliveCountMax
	if maxMisses <= 0 {
		maxMisses = defaultKeepAliveCountMax
	}
	s.keepAliveStop = make(chan struct{})
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		var pending chan error
		consecutiveTimeouts := 0
		for {
			select {
			case <-s.keepAliveStop:
				return
			case <-ticker.C:
				if s.keepAlivePaused.Load() || s.closed.Load() {
					consecutiveTimeouts = 0
					continue // parked (app-level pause) or closing
				}
				if pending == nil {
					ch := make(chan error, 1)
					pending = ch
					go func() {
						_, _, err := s.conn.SendRequest("keepalive@openssh.com", true, nil)
						ch <- err
					}()
				}
				var err error
				select {
				case err = <-pending:
					pending = nil
				case <-s.keepAliveStop:
					return
				case <-time.After(interval):
					err = fmt.Errorf("ssh: %w after %s waiting for a reply", errKeepAliveTimeout, interval)
				}
				if err == nil {
					consecutiveTimeouts = 0
					continue
				}
				if s.closed.Load() {
					return // closing: Close owns teardown/logging
				}
				if s.keepAlivePaused.Load() {
					consecutiveTimeouts = 0
					continue
				}
				if errors.Is(err, errKeepAliveTimeout) {
					consecutiveTimeouts++
					if consecutiveTimeouts < maxMisses {
						s.cfg.logf("ssh: keepalive timeout (%d/%d): %v", consecutiveTimeouts, maxMisses, err)
						continue
					}
				}
				s.cfg.logf("ssh: keepalive failed: %v", err)
				// Full close so later ops fail with errClosed; notify once.
				s.closeInternal()
				s.notifyDisconnect(err)
				return
			}
		}
	}()
}

func (s *SSH) stopKeepAlive() {
	if s.keepAliveStop == nil {
		return
	}
	s.keepAliveOnce.Do(func() { close(s.keepAliveStop) })
}
