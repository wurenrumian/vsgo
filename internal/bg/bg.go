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
// Panics: Go/AfterFunc wrap fn so a registered panic handler
// (SetPanicHandler, set once by main) observes the recovered value
// and stack BEFORE the panic re-raises and crashes the process —
// crash behavior is preserved, but the crash log lands on disk first.
// With no handler, behavior is exactly a bare "go func": the panic
// propagates untouched after the recover/re-raise.
package bg

import (
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"
)

// running counts the functions Go and AfterFunc started that have not
// returned yet (timers stopped before firing aside).
var running atomic.Int64

// panicHandler, guarded by panicMu: the crash-logging hook main
// registers at startup (writes crash-<ts>.log). Nil means no hook.
var (
	panicMu      sync.RWMutex
	panicHandler func(recovered any, stack []byte)
)

// SetPanicHandler registers the hook invoked (on the panicking
// goroutine, before the re-panic) whenever a function run through Go
// or AfterFunc panics. Passing nil clears it. Concurrency-safe. A
// panicking handler is swallowed so the original panic still
// propagates unchanged.
func SetPanicHandler(fn func(recovered any, stack []byte)) {
	panicMu.Lock()
	panicHandler = fn
	panicMu.Unlock()
}

// notifyPanic invokes the registered handler, if any, with r and a
// fresh stack. Handler panics are recovered and dropped: logging a
// crash must never replace the original panic.
func notifyPanic(r any) {
	panicMu.RLock()
	fn := panicHandler
	panicMu.RUnlock()
	if fn == nil {
		return
	}
	func() {
		defer func() { _ = recover() }()
		fn(r, debug.Stack())
	}()
}

// callGuarded runs fn, notifying the panic handler on panic and then
// re-raising the original value unchanged.
func callGuarded(fn func()) {
	defer func() {
		if r := recover(); r != nil {
			notifyPanic(r)
			panic(r)
		}
	}()
	fn()
}

// Go runs fn on a goroutine of its own, counted in Running until fn
// returns. It is a drop-in replacement for "go func() { fn() }()".
func Go(fn func()) {
	running.Add(1)
	go func() {
		defer running.Add(-1)
		callGuarded(fn)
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
		callGuarded(fn)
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
