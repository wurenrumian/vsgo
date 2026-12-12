package transport

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func cachedResolve(st *SSH, name string) (string, bool) {
	st.lookMu.Lock()
	defer st.lookMu.Unlock()
	v, ok := st.lookCache[name]
	return v, ok
}

// Cancelling during the candidate probes must abort Run promptly:
// no further probes, no exec of the real command, no negative cache.
func TestRunCancelStopsResolveProbes(t *testing.T) {
	srv := s2PasswordServer(t)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	var testX atomic.Int32
	srv.execHook = func(ch ssh.Channel, cmd string) bool {
		switch {
		case strings.Contains(cmd, "command -v"):
			sendS2Exit(ch, 1)
		case strings.Contains(cmd, "test") && strings.Contains(cmd, "-x"):
			testX.Add(1)
			<-release
			sendS2Exit(ch, 1)
		default:
			fmt.Fprint(ch, "unexpected-exec\n")
			sendS2Exit(ch, 0)
		}
		return true
	}
	port, _ := srv.listen(t, "tcp")
	st := s2Dial(t, port, nil)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := st.Run(ctx, ".", "rg", "--version")
		done <- err
	}()

	deadline := time.Now().Add(3 * time.Second)
	for testX.Load() == 0 {
		if time.Now().After(deadline) {
			cancel()
			t.Fatal("first test -x probe never arrived")
		}
		time.Sleep(5 * time.Millisecond)
	}

	start := time.Now()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Run err = %v, want context.Canceled", err)
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("Run returned %v after cancel, want prompt abort", elapsed)
		} else {
			t.Logf("Run returned %v after cancel", elapsed)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return within 2s of cancel")
	}

	n := testX.Load()
	time.Sleep(200 * time.Millisecond)
	if got := testX.Load(); got != n {
		t.Fatalf("test -x probes continued after cancel: %d -> %d", n, got)
	}
	if _, ok := cachedResolve(st, "rg"); ok {
		t.Fatal("cancelled resolve was cached (transient must not cache)")
	}
}

func TestResolveContextAlreadyCanceled(t *testing.T) {
	srv := s2PasswordServer(t)
	port, _ := srv.listen(t, "tcp")
	st := s2Dial(t, port, nil)

	before := srv.execCount.Load()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := st.resolveContext(ctx, "rg"); got != "" {
		t.Fatalf("resolveContext(pre-cancelled) = %q, want empty", got)
	}
	if got := srv.execCount.Load(); got != before {
		t.Fatalf("exec requests after pre-cancelled resolve: %d -> %d, want none", before, got)
	}
	if _, ok := cachedResolve(st, "rg"); ok {
		t.Fatal("pre-cancelled resolve was cached")
	}
}

func TestResolveCachedLookPathAndRunUnaffected(t *testing.T) {
	srv := s2PasswordServer(t)
	srv.execHook = func(ch ssh.Channel, cmd string) bool {
		if strings.Contains(cmd, "command -v") {
			fmt.Fprint(ch, "/usr/bin/rg\n")
		} else {
			fmt.Fprint(ch, "rg-ok\n")
		}
		sendS2Exit(ch, 0)
		return true
	}
	port, _ := srv.listen(t, "tcp")
	st := s2Dial(t, port, nil)

	out, err := st.Run(context.Background(), ".", "rg", "--version")
	if err != nil {
		t.Fatalf("normal Run: %v", err)
	}
	if string(out) != "rg-ok\n" {
		t.Fatalf("normal Run out = %q, want rg-ok", out)
	}
	if v, ok := cachedResolve(st, "rg"); !ok || v != "rg" {
		t.Fatalf("cache after Run = (%q, %v), want (rg, true)", v, ok)
	}

	before := srv.execCount.Load()
	if !st.LookPath("rg") {
		t.Fatal("cached LookPath(rg) = false, want true")
	}
	if got := srv.execCount.Load(); got != before {
		t.Fatalf("cached LookPath issued execs: %d -> %d", before, got)
	}
}
