package transport_test

import (
	"context"
	"net"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"vsgo/internal/transport"
)

// dialLifecycleSSH connects to the in-process fake server.
func dialLifecycleSSH(t *testing.T, keepAlive int) *transport.SSH {
	t.Helper()
	port := startTestSSHServer(t)
	st, err := transport.NewSSH(transport.SSHConfig{
		Host:             "127.0.0.1",
		Port:             port,
		User:             "test",
		Password:         "testpass",
		Root:             filepath.ToSlash(t.TempDir()),
		HostKeyCallback:  ssh.InsecureIgnoreHostKey(), // in-process test server only
		KeepAliveSeconds: keepAlive,
	})
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// T-0072: Close is idempotent, and every operation after Close
// fails cleanly with the closed error instead of touching dead
// SFTP/SSH clients (the old Close raced double-close through
// sftp/conn and later ops surfaced raw protocol errors).
func TestSSHCloseIdempotentAndOpsFailClean(t *testing.T) {
	st := dialLifecycleSSH(t, 0)
	if err := st.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if !st.Closed() {
		t.Fatal("Closed() = false after Close")
	}
	if err := st.Close(); err != nil {
		t.Fatalf("second Close = %v, want nil (idempotent)", err)
	}
	checks := map[string]error{
		"List":  func() error { _, err := st.List(context.Background(), "."); return err }(),
		"Stat":  func() error { _, err := st.Stat(context.Background(), "."); return err }(),
		"Read":  func() error { _, err := st.Read(context.Background(), "a.txt"); return err }(),
		"Write": st.Write(context.Background(), "a.txt", []byte("x")),
		"Run": func() error {
			_, err := st.Run(context.Background(), ".", "echo", "hi")
			return err
		}(),
		"Launch": func() error {
			_, _, _, err := st.Launch(context.Background(), ".", "cat")
			return err
		}(),
	}
	for name, err := range checks {
		if err == nil || !strings.Contains(err.Error(), "transport closed") {
			t.Errorf("%s after Close = %v, want clean closed error", name, err)
		}
	}
	if st.LookPath("git") {
		t.Error("LookPath after Close = true, want false")
	}
}

// T-0072: exec sessions must not leak a goroutine apiece. The old
// newSession spawned `<-ctx.Done()` per session; with a Background
// ctx (Done() == nil) that goroutine blocked for the process life.
// 30 Runs must complete with no net goroutine growth (small slack
// for server-side/test runtime noise, polled settle).
func TestSSHRunDoesNotLeakGoroutines(t *testing.T) {
	st := dialLifecycleSSH(t, 0)
	defer st.Close()
	for range 5 { // warm caches/pools
		if _, err := st.Run(context.Background(), ".", "echo", "warm"); err != nil {
			t.Fatal(err)
		}
	}
	base := runtime.NumGoroutine()
	for range 30 {
		if _, err := st.Run(context.Background(), ".", "echo", "hi"); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		n := runtime.NumGoroutine()
		if n <= base+3 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("goroutines grew %d -> %d after 30 Runs (session leak)", base, n)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// T-0072: PauseKeepAlive stops probes without closing the
// connection (app park); ResumeKeepAlive re-arms them.
func TestSSHKeepAlivePauseResume(t *testing.T) {
	srv := startKeepAliveSSHServer(t)
	st, err := transport.NewSSH(transport.SSHConfig{
		Host:              "127.0.0.1",
		Port:              srv.port,
		User:              "test",
		Password:          "testpass",
		Root:              filepath.ToSlash(t.TempDir()),
		HostKeyCallback:   ssh.InsecureIgnoreHostKey(), // in-process test server only
		KeepAliveInterval: 150 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	select {
	case <-srv.hit:
	case <-time.After(5 * time.Second):
		t.Fatal("no keepalive before pause")
	}
	st.PauseKeepAlive()
	time.Sleep(200 * time.Millisecond) // let an in-flight tick (150ms interval) land
	before := len(srv.requests())
	time.Sleep(500 * time.Millisecond) // >3 intervals (150ms)
	if got := len(srv.requests()); got != before {
		t.Fatalf("probes continued while paused: %d -> %d requests", before, got)
	}
	st.ResumeKeepAlive()
	deadline := time.Now().Add(5 * time.Second)
	for len(srv.requests()) <= before {
		if time.Now().After(deadline) {
			t.Fatal("probes did not resume after ResumeKeepAlive")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// T-0021 dial audit: a server that accepts TCP but never speaks SSH
// must not hang the dial forever. x/crypto/ssh's ClientConfig.Timeout
// covers only the TCP leg, so the handshake carries its own 15s
// hard-timeout timer (closeOnTimeout, because jump-host connections
// ignore SetDeadline) and ctx cancellation closes the raw conn (the
// panel Cancel path). This test exercises the ctx leg in well under
// the deadline; the 15s leg is covered by TestCloseOnTimeoutClosesBlockedConn.
func TestSSHHandshakeStallHonoursContextCancel(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var held []net.Conn
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			nc, err := ln.Accept()
			if err != nil {
				return
			}
			held = append(held, nc) // never read/write: stall
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		<-done
		for _, nc := range held {
			_ = nc.Close()
		}
	})
	port := ln.Addr().(*net.TCPAddr).Port
	ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = transport.NewSSHContext(ctx, transport.SSHConfig{
		Host:            "127.0.0.1",
		Port:            port,
		User:            "test",
		Password:        "testpass",
		Root:            filepath.ToSlash(t.TempDir()),
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
	})
	if err == nil {
		t.Fatal("dial to stalled server succeeded, want context error")
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("dial took %v against 800ms ctx, want prompt abort", elapsed)
	}
	if !strings.Contains(err.Error(), "context deadline exceeded") {
		t.Fatalf("err = %v, want context deadline exceeded", err)
	}
}
