// Package bg runs the app's one-off background work — git reads and
// commands, LSP requests, searches, dials — whose results are posted
// back to the UI thread, and the short debounce pauses before it, and
// counts them.
//
// The count exists so tests can wait until no counted work is running
// (and, through the frame that drains the post queue, nothing it posted
// is left either) instead of sleeping a guessed duration. Long-lived
// loops that run until a context is cancelled (the external-change
// poller, the fsnotify watchers, the LSP sync loop) are NOT counted:
// they would keep the count above zero for the life of a project and
// make any such wait hang. They stay on plain goroutines.
//
// There is deliberately no recover: a panic in fn behaves exactly as
// it would in a bare "go func", crashing the process the same way.
package bg

import (
	"sync/atomic"
	"time"
)

// running counts the functions Go and AfterFunc started that have not
// returned yet (timers stopped before firing aside).
var running atomic.Int64

// Go runs fn on a goroutine of its own, counted in Running until fn
// returns. It is a drop-in replacement for "go func() { fn() }()".
func Go(fn func()) {
	running.Add(1)
	go func() {
		defer running.Add(-1)
		fn()
	}()
}

// Timer is a pause AfterFunc started. It counts as running from its
// creation until it has called its function or is stopped.
type Timer struct{ t *time.Timer }

// AfterFunc calls fn on a goroutine of its own after d, as
// time.AfterFunc does, counted in Running until fn returns or the
// timer is stopped.
func AfterFunc(d time.Duration, fn func()) *Timer {
	running.Add(1)
	return &Timer{time.AfterFunc(d, func() {
		defer running.Add(-1)
		fn()
	})}
}

// Stop keeps the timer from calling its function, and reports whether
// it did, as time.Timer's Stop does. A timer that already fired (or
// was already stopped) reports false and is not counted twice.
func (t *Timer) Stop() bool {
	if t.t.Stop() {
		running.Add(-1)
		return true
	}
	return false
}

// Running reports how many of the functions Go and AfterFunc started
// have not returned, the timers stopped aside.
func Running() int64 { return running.Load() }
