// Package bg runs one-off background work, counts it in Running, and
// notifies the panic handler before a panic re-raises.
package bg

import (
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"
)

var running atomic.Int64

// panicHandler guarded by panicMu; nil means no hook.
var (
	panicMu      sync.RWMutex
	panicHandler func(recovered any, stack []byte)
)

// SetPanicHandler registers the hook run on the panicking goroutine
// before re-panic (nil clears). Handler panics are swallowed.
func SetPanicHandler(fn func(recovered any, stack []byte)) {
	panicMu.Lock()
	panicHandler = fn
	panicMu.Unlock()
}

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

func callGuarded(fn func()) {
	defer func() {
		if r := recover(); r != nil {
			notifyPanic(r)
			panic(r)
		}
	}()
	fn()
}

// Go runs fn on a goroutine, counted in Running until it returns.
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

// AfterFunc runs fn on a goroutine after d, counted in Running.
func AfterFunc(d time.Duration, fn func()) *Timer {
	running.Add(1)
	return &Timer{time.AfterFunc(d, func() {
		defer running.Add(-1)
		callGuarded(fn)
	})}
}

// Stop prevents the call and reports whether it did.
func (t *Timer) Stop() bool {
	if t.t.Stop() {
		running.Add(-1)
		return true
	}
	return false
}

func Running() int64 { return running.Load() }
