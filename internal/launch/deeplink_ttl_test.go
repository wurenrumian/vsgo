package launch

import (
	"testing"
	"time"
)

func TestDeepLinkClaimSetTTLExpires(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	cs := NewDeepLinkClaimSet()
	cs.now = func() time.Time { return now }

	raw := "vsgo://open?path=/tmp/a.go&line=10"
	if !cs.Claim(raw) {
		t.Fatal("first claim must succeed")
	}
	if cs.Claim(raw) {
		t.Fatal("immediate duplicate must be rejected")
	}
	// Duplicate rejection must not extend TTL.
	now = now.Add(OpenClaimTTL - time.Millisecond)
	if cs.Claim(raw) {
		t.Fatal("duplicate just before TTL expiry must be rejected")
	}
	now = now.Add(time.Millisecond)
	if !cs.Claim(raw) {
		t.Fatal("re-opening same deep link after TTL must succeed")
	}
}
