package bg

import (
	"sync"
	"testing"
)

func TestGenTicketLifecycle(t *testing.T) {
	var g Gen
	var zero Ticket
	if zero.Current() {
		t.Fatal("zero Ticket must not be Current")
	}

	t1 := g.Next()
	if !t1.Current() {
		t.Fatal("fresh ticket should be Current")
	}
	t2 := g.Next()
	if t1.Current() {
		t.Fatal("superseded ticket should not be Current")
	}
	if !t2.Current() {
		t.Fatal("latest ticket should be Current")
	}
	g.Bump()
	if t2.Current() {
		t.Fatal("bumped ticket should not be Current")
	}
}

func TestGenConcurrentNextAndCurrent(t *testing.T) {
	var g Gen
	var wg sync.WaitGroup
	tickets := make([]Ticket, 32)
	for i := range tickets {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			tickets[i] = g.Next()
		}(i)
	}
	wg.Wait()
	live := 0
	for _, tk := range tickets {
		if tk.Current() {
			live++
		}
	}
	if live != 1 {
		t.Fatalf("live tickets after concurrent Next = %d, want 1", live)
	}
}
