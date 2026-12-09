package transport_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"net"
	"path/filepath"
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
	srv := &keepAliveServer{port: ln.Addr().(*net.TCPAddr).Port, hit: make(chan struct{}, 8)}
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
	defer sconn.Close()
	go func() {
		for req := range reqs {
			srv.record(req.Type)
			if req.WantReply {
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

// TestSSHKeepAliveProbeReachesServer: with KeepAliveSeconds set, the
// transport sends keepalive@openssh.com global requests on the live
// connection. The interval comes from the config (1s here); the test
// waits on the server's recorded request rather than sleeping blindly.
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
	case <-time.After(1200 * time.Millisecond):
	}
}
