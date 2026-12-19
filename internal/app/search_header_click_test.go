package app

import (
	"testing"
	"time"
)

type fakeHeaderTimer struct {
	delay   time.Duration
	fn      func()
	stopped bool
}

type fakeHeaderClock struct {
	now    time.Time
	timers []*fakeHeaderTimer
}

func newFakeHeaderClock() *fakeHeaderClock {
	return &fakeHeaderClock{now: time.Unix(1000, 0)}
}

func (c *fakeHeaderClock) bind(h *searchHeaderClick) {
	h.nowFn = func() time.Time { return c.now }
	h.afterFn = func(d time.Duration, fn func()) func() {
		ft := &fakeHeaderTimer{delay: d, fn: fn}
		c.timers = append(c.timers, ft)
		return func() { ft.stopped = true }
	}
}

func (c *fakeHeaderClock) firePending() {
	pending := c.timers
	c.timers = nil
	for _, ft := range pending {
		if !ft.stopped {
			ft.fn()
		}
	}
}

func (c *fakeHeaderClock) fireAllEvenStopped() {
	pending := c.timers
	c.timers = nil
	for _, ft := range pending {
		ft.fn()
	}
}

func TestSearchHeaderClickSingleAndDouble(t *testing.T) {
	clk := newFakeHeaderClock()
	var h searchHeaderClick
	clk.bind(&h)

	selected, folded, jumped := 0, 0, 0
	h.onRowPress("a.go", 1,
		func() { selected++ },
		func() { folded++ },
		func() { jumped++ },
	)
	if selected != 1 || folded != 0 || jumped != 0 {
		t.Fatalf("after press: selected=%d folded=%d jumped=%d", selected, folded, jumped)
	}
	if len(clk.timers) != 1 || clk.timers[0].delay != searchHeaderDblClickDelay {
		t.Fatalf("expected 1 timer with delay %v, got %+v", searchHeaderDblClickDelay, clk.timers)
	}

	clk.now = clk.now.Add(40 * time.Millisecond)
	h.onRowPress("a.go", 2,
		func() { selected++ },
		func() { folded++ },
		func() { jumped++ },
	)
	if selected != 1 || folded != 1 || jumped != 0 {
		t.Fatalf("after double press: selected=%d folded=%d jumped=%d", selected, folded, jumped)
	}
	if !clk.timers[0].stopped {
		t.Fatal("double-click did not cancel pending single-click timer")
	}

	// Even a late callback from the cancelled timer must be ignored.
	clk.fireAllEvenStopped()
	if jumped != 0 {
		t.Fatalf("late cancelled timer jumped %d times", jumped)
	}

	// Follow-up activate within suppress window is consumed and suppressed.
	clk.now = clk.now.Add(50 * time.Millisecond)
	h.onActivate("a.go", func() { jumped++ })
	clk.firePending()
	if jumped != 0 {
		t.Fatalf("suppressed activate jumped %d times", jumped)
	}
	if h.suppressRel != "" {
		t.Fatalf("expected suppressRel cleared after activate, got %q", h.suppressRel)
	}
}

func TestSearchHeaderClickChevronSuppressesRowAndActivate(t *testing.T) {
	clk := newFakeHeaderClock()
	var h searchHeaderClick
	clk.bind(&h)

	selected, folded, jumped := 0, 0, 0
	h.onRowPress("a.go", 1,
		func() { selected++ },
		func() { folded++ },
		func() { jumped++ },
	)
	h.onChevronPress("a.go")
	if !clk.timers[0].stopped {
		t.Fatal("chevron press did not cancel pending jump timer")
	}

	// Row press within 150ms is suppressed without clearing suppressRel for activate.
	clk.now = clk.now.Add(20 * time.Millisecond)
	h.onRowPress("a.go", 1,
		func() { selected++ },
		func() { folded++ },
		func() { jumped++ },
	)
	if selected != 1 || h.suppressRel != "a.go" {
		t.Fatalf("row press should be suppressed and preserve suppressRel (selected=%d suppress=%q)", selected, h.suppressRel)
	}

	h.onActivate("a.go", func() { jumped++ })
	if jumped != 0 || h.suppressRel != "" {
		t.Fatalf("activate should be suppressed and clear suppressRel (jumped=%d suppress=%q)", jumped, h.suppressRel)
	}

	// Another header is unaffected by a.go's suppress state.
	h.onChevronPress("a.go")
	h.onActivate("b.go", func() { jumped++ })
	if jumped != 1 {
		t.Fatalf("b.go activate should jump immediately, got %d", jumped)
	}
}

func TestSearchHeaderClickActivateTimingWindows(t *testing.T) {
	clk := newFakeHeaderClock()
	var h searchHeaderClick
	clk.bind(&h)

	jumped := 0
	// Direct activate (e.g. keyboard Enter) jumps immediately.
	h.onActivate("a.go", func() { jumped++ })
	if jumped != 1 {
		t.Fatalf("keyboard activate jumped %d times, want 1", jumped)
	}

	// Activate within 500ms of row press defers and replaces the previous timer.
	h.onRowPress("a.go", 1, nil, nil, func() { jumped++ })
	first := clk.timers[0]
	clk.now = clk.now.Add(100 * time.Millisecond)
	h.onActivate("a.go", func() { jumped++ })
	if !first.stopped {
		t.Fatal("deferred activate should replace previous pending timer")
	}
	if jumped != 1 {
		t.Fatalf("deferred activate jumped immediately (jumped=%d)", jumped)
	}
	clk.firePending()
	if jumped != 2 {
		t.Fatalf("deferred activate should jump once on timer fire, got %d", jumped)
	}

	// Activate >= 500ms after press jumps immediately.
	h.onRowPress("a.go", 1, nil, nil, func() { jumped++ })
	h.cancel()
	clk.now = clk.now.Add(500 * time.Millisecond)
	h.onActivate("a.go", func() { jumped++ })
	if jumped != 3 {
		t.Fatalf("activate after press window should jump immediately, got %d", jumped)
	}

	// Suppress expires at 150ms.
	h.onChevronPress("c.go")
	clk.now = clk.now.Add(150 * time.Millisecond)
	h.onActivate("c.go", func() { jumped++ })
	if jumped != 4 {
		t.Fatalf("activate after suppress window should jump immediately, got %d", jumped)
	}
}
