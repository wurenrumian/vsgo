package transport_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"vsgo/internal/transport"
)

// keepAliveServer is the in-process SSH server with a recording global
// request handler: unlike startTestSSHServer (which discards global
// requests), it notes and answers keepalive probes so the test can
// assert the client actually sent one.
type keepAliveServer struct {
	port int
	mu   sync.Mutex
	reqs []string
	hit  chan struct{}
	// conn is the latest accepted TCP conn, so a test can kill the
	// live connection mid-session (server-side disconnect).
	conn net.Conn
	// noReply records global requests without answering them.
	noReply bool
}

func (s *keepAliveServer) setConn(nc net.Conn) {
	s.mu.Lock()
	s.conn = nc
	s.mu.Unlock()
}

// killConn closes the latest accepted connection server-side.
func (s *keepAliveServer) killConn() bool {
	s.mu.Lock()
	nc := s.conn
	s.mu.Unlock()
	if nc == nil {
		return false
	}
	_ = nc.Close()
	return true
}

func (s *keepAliveServer) record(reqType string) {
	s.mu.Lock()
	s.reqs = append(s.reqs, reqType)
	s.mu.Unlock()
	select {
	case s.hit <- struct{}{}:
	default:
	}
}

func (s *keepAliveServer) requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.reqs...)
}

func startKeepAliveSSHServer(t *testing.T) *keepAliveServer {
	t.Helper()
	return startKeepAliveSSHServerMode(t, false)
}

// startSilentKeepAliveSSHServer is startKeepAliveSSHServerMode with
// silent=true: global requests are recorded but never replied to,
// simulating a stalled (not RST) server.
func startSilentKeepAliveSSHServer(t *testing.T) *keepAliveServer {
	t.Helper()
	return startKeepAliveSSHServerMode(t, true)
}

func startKeepAliveSSHServerMode(t *testing.T, silent bool) *keepAliveServer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	config := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
			if c.User() == "test" && string(password) == "testpass" {
				return nil, nil
			}
			return nil, fmt.Errorf("bad password")
		},
	}
	config.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	srv := &keepAliveServer{port: ln.Addr().(*net.TCPAddr).Port, hit: make(chan struct{}, 8), noReply: silent}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serveKeepAliveConn(conn, config, srv)
		}
	}()
	return srv
}

func serveKeepAliveConn(nc net.Conn, config *ssh.ServerConfig, srv *keepAliveServer) {
	sconn, chans, reqs, err := ssh.NewServerConn(nc, config)
	if err != nil {
		return
	}
	srv.setConn(nc)
	defer sconn.Close()
	go func() {
		for req := range reqs {
			srv.record(req.Type)
			if req.WantReply && !srv.noReply {
				_ = req.Reply(true, nil)
			}
		}
	}()
	for ch := range chans {
		if ch.ChannelType() != "session" {
			_ = ch.Reject(ssh.UnknownChannelType, "only session")
			continue
		}
		channel, requests, err := ch.Accept()
		if err != nil {
			continue
		}
		go handleSession(channel, requests)
	}
}

// TestSSHKeepAliveProbeReachesServer: with KeepAliveSeconds set (and
// KeepAliveInterval unset, covering the production seconds path), the
// transport sends keepalive@openssh.com global requests on the live
// connection. The test waits on the server's recorded request rather
// than sleeping blindly.
func TestSSHKeepAliveProbeReachesServer(t *testing.T) {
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
		t.Fatal("no keepalive request reached the server within 5s")
	}
	found := false
	for _, r := range srv.requests() {
		if r == "keepalive@openssh.com" {
			found = true
		}
	}
	if !found {
		t.Fatalf("server requests = %v, want keepalive@openssh.com", srv.requests())
	}
}

// TestSSHKeepAliveDisabledByZero: the zero value stays disabled (the
// app layer, not the transport, picks the production interval).
func TestSSHKeepAliveDisabledByZero(t *testing.T) {
	srv := startKeepAliveSSHServer(t)
	st, err := transport.NewSSH(transport.SSHConfig{
		Host:            "127.0.0.1",
		Port:            srv.port,
		User:            "test",
		Password:        "testpass",
		Root:            filepath.ToSlash(t.TempDir()),
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	select {
	case req := <-srv.hit:
		t.Fatalf("unexpected request %q with KeepAliveSeconds=0", req)
	case <-time.After(500 * time.Millisecond):
	}
}

// dialKeepAliveTestSSH connects to srv with a 150ms keepalive
// (KeepAliveInterval, so tests do not wait whole seconds) and a
// capturing Logf.
func dialKeepAliveTestSSH(t *testing.T, srv *keepAliveServer, logs *[]string, mu *sync.Mutex) *transport.SSH {
	t.Helper()
	st, err := transport.NewSSH(transport.SSHConfig{
		Host:              "127.0.0.1",
		Port:              srv.port,
		User:              "test",
		Password:          "testpass",
		Root:              filepath.ToSlash(t.TempDir()),
		HostKeyCallback:   ssh.InsecureIgnoreHostKey(), // in-process test server only
		KeepAliveInterval: 150 * time.Millisecond,
		Logf: func(format string, args ...any) {
			mu.Lock()
			*logs = append(*logs, fmt.Sprintf(format, args...))
			mu.Unlock()
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func waitClosed(t *testing.T, st *transport.SSH, what string) {
	t.Helper()
	deadline := time.Now().Add(6 * time.Second)
	for !st.Closed() {
		if time.Now().After(deadline) {
			t.Fatalf("transport never closed (%s)", what)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func assertCleanClosedOps(t *testing.T, st *transport.SSH) {
	t.Helper()
	ops := map[string]func() error{
		"Stat": func() error { _, err := st.Stat(context.Background(), "."); return err },
		"Read": func() error { _, err := st.Read(context.Background(), "a.txt"); return err },
		"List": func() error { _, err := st.List(context.Background(), "."); return err },
	}
	for name, op := range ops {
		if err := op(); err == nil || !strings.Contains(err.Error(), "transport closed") {
			t.Errorf("%s after server kill = %v, want clean closed error", name, err)
		}
	}
	// Probe-initiated close is the first Close; a later Close is the
	// idempotent no-op and must return nil.
	if err := st.Close(); err != nil {
		t.Errorf("second Close = %v, want nil (idempotent)", err)
	}
}

// T-0021 T7: server kills the live connection mid-session; the next
// keepalive probe fails, the transport performs a full Close
// (closed=true), and later ops fail with the clean closed error
// instead of raw dead-SFTP errors. Before the fix the probe only
// closed the underlying conn, leaving closed=false forever.
func TestSSHServerKillActiveKeepAliveClosesClient(t *testing.T) {
	srv := startKeepAliveSSHServer(t)
	var logs []string
	var mu sync.Mutex
	st := dialKeepAliveTestSSH(t, srv, &logs, &mu)
	defer st.Close()

	select {
	case <-srv.hit:
	case <-time.After(5 * time.Second):
		t.Fatal("no keepalive before kill")
	}
	if !srv.killConn() {
		t.Fatal("no server connection to kill")
	}
	waitClosed(t, st, "active kill")
	assertCleanClosedOps(t, st)
	mu.Lock()
	joined := strings.Join(logs, "\n")
	mu.Unlock()
	if !strings.Contains(joined, "keepalive failed") {
		t.Fatalf("logs = %q, want a keepalive failure line", joined)
	}
}

// T-0021 T7 / batch-25 H5 end-to-end: while parked (keepalive
// paused) the server kills the connection and nothing notices —
// no probes run, the transport stays open. On resume (app
// activate) the next probe fails and closes the transport, the
// same path activation's git probe relies on.
func TestSSHServerKillWhileParkedDiscoveredOnResume(t *testing.T) {
	srv := startKeepAliveSSHServer(t)
	var logs []string
	var mu sync.Mutex
	st := dialKeepAliveTestSSH(t, srv, &logs, &mu)
	defer st.Close()

	select {
	case <-srv.hit:
	case <-time.After(5 * time.Second):
		t.Fatal("no keepalive before park")
	}
	st.PauseKeepAlive()
	time.Sleep(200 * time.Millisecond) // let an in-flight tick (150ms interval) land
	if !srv.killConn() {
		t.Fatal("no server connection to kill")
	}
	time.Sleep(500 * time.Millisecond) // >3 intervals (150ms), still parked
	if st.Closed() {
		t.Fatal("transport closed while parked; paused probes must not run")
	}
	st.ResumeKeepAlive()
	waitClosed(t, st, "parked kill discovered on resume")
	assertCleanClosedOps(t, st)
}

// T-0021 T7 (stall half): a server that accepts the connection but
// never replies to keepalive requests must not pin the probe
// goroutine forever. The reply wait is bounded by one interval;
// on timeout the transport closes with a timed-out log line.
func TestSSHKeepAliveStallTimesOutAndCloses(t *testing.T) {
	srv := startSilentKeepAliveSSHServer(t)
	var logs []string
	var mu sync.Mutex
	st := dialKeepAliveTestSSH(t, srv, &logs, &mu)
	defer st.Close()
	waitClosed(t, st, "stalled keepalive")
	assertCleanClosedOps(t, st)
	mu.Lock()
	joined := strings.Join(logs, "\n")
	mu.Unlock()
	if !strings.Contains(joined, "keepalive failed") || !strings.Contains(joined, "timed out") {
		t.Fatalf("logs = %q, want keepalive timed-out failure line", joined)
	}
}
