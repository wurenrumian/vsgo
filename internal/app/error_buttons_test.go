package app

import (
	"strings"
	"testing"
	"time"
)

// --- 3a. Errors copy ---
func TestErrorsCopyButtons(t *testing.T) {
	a, tt := openTreeApp(t)
	a.recordError("first boom")
	a.recordError("second boom")
	a.showErrors.Set(true)
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("Copy All") {
		t.Fatalf("Copy All missing; texts=%q", tt.Texts())
	}
	if err := tt.Click("Copy All"); err != nil {
		t.Fatalf("click Copy All: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(100 * time.Millisecond)
	clip := tt.Clipboard()
	entries := a.errorEntries.Peek()
	if len(entries) != 2 {
		t.Fatalf("entries = %d, want 2", len(entries))
	}
	wantAll := formatErrorEntry(entries[0]) + "\n" + formatErrorEntry(entries[1])
	if clip != wantAll {
		t.Fatalf("clipboard after Copy All = %q, want %q", clip, wantAll)
	}
	// Per-row Copy: a single formatted entry.
	if err := tt.Click("Copy"); err != nil {
		t.Fatalf("click Copy: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(100 * time.Millisecond)
	clip = tt.Clipboard()
	if clip != formatErrorEntry(entries[0]) && clip != formatErrorEntry(entries[1]) {
		t.Fatalf("clipboard after row Copy = %q, want one formatted entry", clip)
	}
	if !strings.Contains(formatErrorEntry(entries[0]), entries[0].Msg) {
		t.Fatalf("formatted entry %q lacks message", formatErrorEntry(entries[0]))
	}
	// HH:MM:SS shape.
	ts := formatErrorEntry(entries[0])[:8]
	if len(ts) != 8 || ts[2] != ':' || ts[5] != ':' {
		t.Fatalf("timestamp prefix = %q, want HH:MM:SS", ts)
	}
}
