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

func TestRefresherZeroStartInvalidateDone(t *testing.T) {
	var r Refresher[string]
	if r.Stale() || r.Running() {
		t.Fatal("zero Refresher is neither stale nor running")
	}
	if r.Start("a") {
		t.Fatal("Start on a fresh Refresher = true, want false")
	}
	r.Invalidate()
	if !r.Stale() {
		t.Fatal("Stale() after Invalidate = false, want true")
	}
	if !r.Start("a") {
		t.Fatal("Start when stale = false, want true")
	}
	if r.Stale() || !r.Running() {
		t.Fatalf("after Start: stale=%v running=%v, want false/true", r.Stale(), r.Running())
	}
	if r.Start("a") {
		t.Fatal("second Start for the running key = true, want false")
	}
	if r.Done("b") {
		t.Fatal("Done for another key = true, want false")
	}
	if !r.Running() {
		t.Fatal("Done for another key ended the run")
	}
	if !r.Done("a") {
		t.Fatal("Done for the running key = false, want true")
	}
	if r.Running() {
		t.Fatal("Running() after Done = true, want false")
	}
}

func TestRefresherInvalidateDuringRunRestartsAfterDone(t *testing.T) {
	var r Refresher[string]
	r.Invalidate()
	if !r.Start("a") {
		t.Fatal("first Start = false, want true")
	}
	r.Invalidate()
	if r.Start("a") {
		t.Fatal("Start while the same key runs = true, want false")
	}
	if !r.Done("a") {
		t.Fatal("Done = false, want true")
	}
	if !r.Start("a") {
		t.Fatal("Start after Done with a pending invalidate = false, want true")
	}
}
