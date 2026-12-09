package app

import "testing"

// The same toast message must not repeat within the rate-limit
// window (bottom prompts flashing constantly was the complaint).
func TestToastRateLimited(t *testing.T) {
	a := New()
	var got []string
	a.toast = func(m string) { got = append(got, m) }

	a.toastRateLimited("gopls failed")
	a.toastRateLimited("gopls failed")
	a.toastRateLimited("gopls failed")
	if len(got) != 1 {
		t.Fatalf("same message shown %d times, want 1: %q", len(got), got)
	}
	a.toastRateLimited("search failed")
	if len(got) != 2 {
		t.Fatalf("distinct message suppressed: %q", got)
	}
	// Plain toasts are unaffected.
	a.toastMsg("Committed")
	if len(got) != 3 {
		t.Fatalf("plain toast lost: %q", got)
	}
}
