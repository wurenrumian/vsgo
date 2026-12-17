package transport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// closeOnTimeout is the guard that bounds jump-host connections whose
// SetDeadline is unsupported: it must close a blocked conn on expiry
// and leave a disarmed conn usable.
func TestCloseOnTimeoutClosesBlockedConn(t *testing.T) {
	c1, c2 := net.Pipe()
	defer c2.Close()
	stop := closeOnTimeout(c1, 30*time.Millisecond)
	if _, err := c1.Read(make([]byte, 1)); err == nil {
		t.Fatal("blocked read returned nil error, want conn closed by timeout")
	}
	if !stop() {
		t.Fatal("stop() = false, want the timeout reported as fired")
	}

	c3, c4 := net.Pipe()
	defer c4.Close()
	stop = closeOnTimeout(c3, 20*time.Millisecond)
	if stop() {
		t.Fatal("stop() = true right after arming, want disarmed before expiry")
	}
	time.Sleep(50 * time.Millisecond)
	go func() { _, _ = c4.Write([]byte("x")) }()
	_ = c3.SetReadDeadline(time.Now().Add(time.Second))
	buf := make([]byte, 1)
	if _, err := io.ReadFull(c3, buf); err != nil || buf[0] != 'x' {
		t.Fatalf("disarmed conn unusable: buf=%q err=%v", buf, err)
	}
}

func cachedResolve(st *SSH, name string) (string, bool) {
	st.lookMu.Lock()
	defer st.lookMu.Unlock()
	v, ok := st.lookCache[name]
	return v, ok
}

// Cancelling during the single path probe must abort Run promptly:
// no exec of the real command and no negative cache.
func TestRunCancelStopsResolveProbes(t *testing.T) {
	srv := s2PasswordServer(t)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	var probes atomic.Int32
	srv.execHook = func(ch ssh.Channel, cmd string) bool {
		if strings.Contains(cmd, "command -v") {
			probes.Add(1)
			<-release
			sendS2Exit(ch, 1)
			return true
		}
		fmt.Fprint(ch, "unexpected-exec\n")
		sendS2Exit(ch, 0)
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
	for probes.Load() == 0 {
		if time.Now().After(deadline) {
			cancel()
			t.Fatal("path probe never arrived")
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
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return within 2s of cancel")
	}
	if got := probes.Load(); got != 1 {
		t.Fatalf("path probes = %d, want exactly 1 round-trip", got)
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
			fmt.Fprint(ch, "rg\n")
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
