package bg

import "sync/atomic"

// Gen is a monotonic generation counter whose Next returns a Ticket
// that remains Current until the next Next or Bump call. Safe for
// concurrent use across UI and background goroutines.
type Gen struct {
	seq atomic.Uint64
}

// Ticket represents one issued generation of a Gen.
type Ticket struct {
	gen *Gen
	seq uint64
}

// Next advances g and returns a Ticket valid until the next Next or Bump.
func (g *Gen) Next() Ticket {
	return Ticket{gen: g, seq: g.seq.Add(1)}
}

// Bump invalidates every previously issued Ticket.
func (g *Gen) Bump() {
	g.seq.Add(1)
}

// Current reports whether t is still the latest ticket issued by its Gen.
func (t Ticket) Current() bool {
	return t.gen != nil && t.gen.seq.Load() == t.seq
}
