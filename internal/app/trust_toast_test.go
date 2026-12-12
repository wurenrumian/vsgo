package app

import (
	"testing"
)

// Trust-blocked toasts carry a Trust Project action that trusts the
// active bundle.
func TestTrustBlockedToastsOfferTrustAction(t *testing.T) {
	for _, tc := range []struct {
		name string
		call func(*App) bool
	}{
		{"lspBlocked", (*App).lspBlocked},
		{"gitWriteBlocked", (*App).gitWriteBlocked},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := trustFixtureApp(t, trustIntentRestore)
			if a.activeBundle == nil || a.activeBundle.trusted {
				t.Fatal("precondition: want a restricted active bundle")
			}
			var label string
			var act func()
			a.toastAction = func(msg, l string, fn func()) { label, act = l, fn }
			if !tc.call(a) {
				t.Fatalf("%s did not report blocked", tc.name)
			}
			if label != "Trust Project" || act == nil {
				t.Fatalf("action = %q/%v, want Trust Project", label, act == nil)
			}
			act()
			if !a.activeBundle.trusted {
				t.Fatal("Trust Project action did not trust the bundle")
			}
		})
	}
}
