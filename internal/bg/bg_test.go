package bg

import (
	"sync/atomic"
	"testing"
	"time"
)

// waitRunning polls Running until it equals want or the deadline runs
// out. Synchronization is by channel in the tests below; this only
// observes the counter a bounded number of times instead of sleeping a
// guessed fixed duration.
func waitRunning(t *testing.T, want int64) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for Running() != want {
		if time.Now().After(deadline) {
			t.Fatalf("Running() = %d, want %d (after 5s)", Running(), want)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestGoRunsAndCountingReturnsToZero(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{})
	Go(func() {
		close(started)
		<-release
	})
	<-started
	if got := Running(); got != 1 {
		t.Fatalf("Running() while job blocked = %d, want 1", got)
	}
	close(release)
	waitRunning(t, 0)
}

func TestGoConcurrentJobsCounted(t *testing.T) {
	const n = 32
	release := make(chan struct{})
	var ran atomic.Int64
	for range n {
		Go(func() {
			<-release
			ran.Add(1)
		})
	}
	waitRunning(t, n)
	close(release)
	waitRunning(t, 0)
	if got := ran.Load(); got != n {
		t.Fatalf("jobs that ran = %d, want %d", got, n)
	}
}

func TestAfterFuncFiresAndCountingReturnsToZero(t *testing.T) {
	fired := make(chan struct{})
	AfterFunc(20*time.Millisecond, func() { close(fired) })
	select {
	case <-fired:
	case <-time.After(5 * time.Second):
		t.Fatal("AfterFunc callback never ran")
	}
	waitRunning(t, 0)
}

func TestAfterFuncStopPreventsRunWithoutDoubleDecrement(t *testing.T) {
	var ran atomic.Bool
	timer := AfterFunc(time.Hour, func() { ran.Store(true) })
	if got := Running(); got != 1 {
		t.Fatalf("Running() after AfterFunc = %d, want 1", got)
	}
	if !timer.Stop() {
		t.Fatal("Stop() on a pending timer = false, want true")
	}
	if got := Running(); got != 0 {
		t.Fatalf("Running() after Stop = %d, want 0", got)
	}
	if timer.Stop() {
		t.Fatal("second Stop() = true, want false (already stopped)")
	}
	if got := Running(); got != 0 {
		t.Fatalf("Running() after second Stop = %d, want 0 (no double decrement)", got)
	}
	if ran.Load() {
		t.Fatal("stopped timer's function ran")
	}
}

func TestAfterFuncStopAfterFiringDoesNotDecrement(t *testing.T) {
	fired := make(chan struct{})
	timer := AfterFunc(10*time.Millisecond, func() { close(fired) })
	<-fired
	waitRunning(t, 0)
	if timer.Stop() {
		t.Fatal("Stop() after firing = true, want false")
	}
	if got := Running(); got != 0 {
		t.Fatalf("Running() after late Stop = %d, want 0", got)
	}
}

// Panic-handler contract (Fix 8): the handler registered via
// SetPanicHandler fires with the recovered value and a stack when a
// guarded function panics, and the original panic still propagates
// (Go/AfterFunc use callGuarded, so a production panic crashes the
// process only AFTER the handler — main's crash log — has run).
// A panicking handler is swallowed and the original value wins.
// callGuarded is exercised directly because a real Go panic would
// crash the test process by design.
func TestPanicHandlerFiresAndRepanics(t *testing.T) {
	var calls int
	var got any
	var stack []byte
	SetPanicHandler(func(r any, s []byte) {
		calls++
		got = r
		stack = s
	})
	t.Cleanup(func() { SetPanicHandler(nil) })

	var recovered any
	func() {
		defer func() { recovered = recover() }()
		callGuarded(func() { panic("boom") })
	}()
	if recovered != "boom" {
		t.Fatalf("re-panicked value = %v, want the original boom", recovered)
	}
	if calls != 1 || got != "boom" {
		t.Fatalf("handler calls=%d got=%v, want 1/boom", calls, got)
	}
	if len(stack) == 0 {
		t.Fatal("handler stack empty, want a goroutine stack")
	}

	// Non-panicking functions never touch the handler.
	calls = 0
	callGuarded(func() {})
	if calls != 0 {
		t.Fatalf("handler fired %d times for a clean run, want 0", calls)
	}

	// A panicking handler must not replace the original panic.
	SetPanicHandler(func(any, []byte) { panic("handler boom") })
	recovered = nil
	func() {
		defer func() { recovered = recover() }()
		callGuarded(func() { panic("orig") })
	}()
	if recovered != "orig" {
		t.Fatalf("recovered = %v, want orig (handler panic swallowed)", recovered)
	}

	// Clearing the handler restores bare panic propagation.
	SetPanicHandler(nil)
	recovered = nil
	func() {
		defer func() { recovered = recover() }()
		callGuarded(func() { panic("bare") })
	}()
	if recovered != "bare" {
		t.Fatalf("recovered = %v, want bare", recovered)
	}
}
