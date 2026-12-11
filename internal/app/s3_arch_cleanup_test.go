package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// Unified notice channel: toastWithAction prefers ToastAction and
// falls back to plain toast when toastAction is nil (headless tests).
func TestToastWithActionDispatchAndFallback(t *testing.T) {
	a := New()
	var actions []string
	var plain []string
	a.toast = func(m string) { plain = append(plain, m) }
	a.toastAction = func(msg, label string, fn func()) {
		actions = append(actions, msg+"|"+label)
		fn()
	}
	ran := false
	a.toastWithAction("deleted", "Undo", func() { ran = true })
	if len(actions) != 1 || actions[0] != "deleted|Undo" {
		t.Fatalf("toastAction calls = %q, want one Undo action", actions)
	}
	if !ran {
		t.Fatal("toast action fn was not invoked by the capture")
	}
	if len(plain) != 0 {
		t.Fatalf("plain toast used despite toastAction: %q", plain)
	}

	a.toastAction = nil
	a.toastWithAction("deleted again", "Undo", func() { ran = false })
	if len(plain) != 1 || plain[0] != "deleted again" {
		t.Fatalf("fallback plain toasts = %q", plain)
	}

	// Suppressed rate-limited repeats are neither toasted nor recorded.
	a.toastRateLimited("boom")
	a.toastRateLimited("boom")
	if a.errorCount() != 1 {
		t.Fatalf("errorCount = %d, want 1 (shown once, recorded once)", a.errorCount())
	}
}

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

// Crash notice offers Open Crash Log and still marks the log seen.
func TestCrashNoticeOffersOpenCrashLog(t *testing.T) {
	dir := t.TempDir()
	crash := filepath.Join(dir, "crash-x.log")
	if err := os.WriteFile(crash, []byte("panic: boom\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := New()
	var label string
	a.toastAction = func(msg, l string, fn func()) { label = l }
	a.NotifyCrashLogSoon(crash)
	a.consumeCrashNotice() // postRun inline (a.post nil)
	if label != "Open Crash Log" {
		t.Fatalf("crash notice action = %q, want Open Crash Log", label)
	}
	if _, err := os.Stat(crash + ".seen"); err != nil {
		t.Fatalf(".seen marker missing: %v", err)
	}
}

// commandByID agrees with commandList and the cache is built once.
func TestCommandByIDCacheConsistency(t *testing.T) {
	a := New()
	list := a.commandList()
	if len(list) == 0 {
		t.Fatal("empty command list")
	}
	if a.cmdCache == nil || len(a.cmdByID) != len(list) {
		t.Fatalf("cache not built: cache=%v byID=%d list=%d", a.cmdCache != nil, len(a.cmdByID), len(list))
	}
	again := a.commandList()
	if &list[0] != &again[0] {
		t.Fatal("commandList rebuilt instead of returning the cache")
	}
	for _, want := range list {
		got, ok := a.commandByID(want.ID)
		if !ok || got.ID != want.ID || got.Title != want.Title || got.DefaultKey != want.DefaultKey {
			t.Errorf("commandByID(%q) = %+v, %v; want %+v", want.ID, got, ok, want)
		}
	}
	if _, ok := a.commandByID("workbench.action.doesNotExist"); ok {
		t.Fatal("unknown ID reported found")
	}
}

// Picker cancel and problem filter live on App, not package sync.Maps.
func TestPickerCancelAndProblemFilterOnApp(t *testing.T) {
	a := New()
	cancelled := false
	ctx, cancel := context.WithCancel(context.Background())
	_ = ctx
	a.setPickerFilesCancel(func() { cancelled = true; cancel() })
	if a.pickerFilesCancel == nil {
		t.Fatal("pickerFilesCancel not stored on App")
	}
	a.cancelPickerFilesLoad()
	if !cancelled || a.pickerFilesCancel != nil {
		t.Fatalf("after cancel: cancelled=%v field=%v", cancelled, a.pickerFilesCancel)
	}
	if a.problemFilter == nil || a.problemFilterMemo == nil {
		t.Fatal("New did not init problemFilter/problemFilterMemo on App")
	}

	// Bare literals bypassing New lazy-init on first use.
	bare := &App{}
	st := bare.problemFilterState()
	if st.sig != bare.problemFilter || bare.problemFilter == nil || bare.problemFilterMemo == nil {
		t.Fatal("bare App problem filter not lazily stored on App")
	}
	if got := bare.problemFilter.Peek(); got != problemFilterAll {
		t.Fatalf("bare problemFilter = %q, want %q", got, problemFilterAll)
	}
}
