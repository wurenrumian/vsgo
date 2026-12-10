package transport_test

import (
	"context"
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
		"List":  func() error { _, err := st.List("."); return err }(),
		"Stat":  func() error { _, err := st.Stat("."); return err }(),
		"Read":  func() error { _, err := st.Read("a.txt"); return err }(),
		"Write": st.Write("a.txt", []byte("x")),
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
		Host:             "127.0.0.1",
		Port:             srv.port,
		User:             "test",
		Password:         "testpass",
		Root:             filepath.ToSlash(t.TempDir()),
		HostKeyCallback:  ssh.InsecureIgnoreHostKey(), // in-process test server only
		KeepAliveSeconds: 1,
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
	time.Sleep(100 * time.Millisecond) // let an in-flight tick land
	before := len(srv.requests())
	time.Sleep(2200 * time.Millisecond) // >2 intervals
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
