package transport

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

func TestSSHConfigIncludeBlockIsolationAndNewDirectives(t *testing.T) {
	dir := t.TempDir()
	inc := filepath.Join(dir, "extra.conf")
	if err := os.WriteFile(inc, []byte(`
Host other
    HostName 10.0.0.99
    User wrong
`), 0o644); err != nil {
		t.Fatal(err)
	}
	top := filepath.Join(dir, "config")
	if err := os.WriteFile(top, []byte(`
Host prod
    Include extra.conf
    HostName 10.1.2.3
    User deploy
    Port 2222
    IdentityFile ~/.ssh/id_first
    IdentityFile ~/.ssh/id_second
    IdentitiesOnly yes
    IdentityAgent none
    ProxyJump bastion@jump.internal:2200
`), 0o644); err != nil {
		t.Fatal(err)
	}

	got, found, err := ResolveSSHConfig(top, "prod")
	if err != nil || !found {
		t.Fatalf("ResolveSSHConfig(prod) = (%+v, %v, %v)", got, found, err)
	}
	if got.HostName != "10.1.2.3" || got.User != "deploy" || got.Port != 2222 {
		t.Fatalf("prod directives leaked after Include: %+v", got)
	}
	if files := got.IdentityFileList(); len(files) != 2 || files[0] != "~/.ssh/id_first" || files[1] != "~/.ssh/id_second" {
		t.Fatalf("IdentityFileList = %v, want 2 keys in order", files)
	}
	if !got.IdentitiesOnly || got.IdentityAgent != "none" || got.ProxyJump != "bastion@jump.internal:2200" {
		t.Fatalf("new directives = %+v", got)
	}
	// Conditional Include inside Host prod must NOT leak Host other to alias "other".
	other, otherFound, err := ResolveSSHConfig(top, "other")
	if err != nil {
		t.Fatal(err)
	}
	if otherFound || other.HostName != "" {
		t.Fatalf("conditional Include leaked Host other outside Host prod: found=%v %+v", otherFound, other)
	}
}

func TestIdentityAgentNoneAndCustomPath(t *testing.T) {
	defaultCalls := 0
	customCalls := ""
	origDial := agentDial
	origDialAt := agentDialAt
	t.Cleanup(func() {
		agentDial = origDial
		agentDialAt = origDialAt
	})
	agentDial = func() (io.ReadWriteCloser, error) {
		defaultCalls++
		return nil, os.ErrNotExist
	}
	agentDialAt = func(addr string) (io.ReadWriteCloser, error) {
		customCalls = addr
		return nil, os.ErrNotExist
	}

	if _, err := dialAgentForConfig(SSHConfig{IdentityAgent: "none"}); err != nil {
		t.Fatalf("IdentityAgent=none err = %v", err)
	}
	if defaultCalls != 0 {
		t.Fatalf("default agentDial called %d times with IdentityAgent=none", defaultCalls)
	}
	_, _ = dialAgentForConfig(SSHConfig{IdentityAgent: "~/.1password/agent.sock"})
	if customCalls != "~/.1password/agent.sock" {
		t.Fatalf("custom agentDialAt = %q, want ~/.1password/agent.sock", customCalls)
	}
}

func TestKeepAliveToleratesTransientTimeoutsBeforeDisconnect(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	var probes atomic.Int32
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
			if c.User() == "u" && string(pw) == "p" {
				return nil, nil
			}
			return nil, fmt.Errorf("bad")
		},
	}
	cfg.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			nc, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				sc, chans, reqs, err := ssh.NewServerConn(c, cfg)
				if err != nil {
					return
				}
				defer sc.Close()
				go func() {
					for req := range reqs {
						if req.Type == "keepalive@openssh.com" {
							n := probes.Add(1)
							// Stall the first probe for 1.5 intervals (1 missed timeout
							// window, well below KeepAliveCountMax=3) before replying.
							if n == 1 {
								time.Sleep(160 * time.Millisecond)
							}
							if req.WantReply {
								_ = req.Reply(true, nil)
							}
						} else if req.WantReply {
							_ = req.Reply(false, nil)
						}
					}
				}()
				for ch := range chans {
					channel, creqs, err := ch.Accept()
					if err != nil {
						continue
					}
					go func(c ssh.Channel, rs <-chan *ssh.Request) {
						for req := range rs {
							ok := req.Type == "subsystem" && len(req.Payload) >= 4 && string(req.Payload[4:]) == "sftp"
							if req.WantReply {
								_ = req.Reply(ok, nil)
							}
							if ok {
								if srv, serr := sftp.NewServer(c); serr == nil {
									_ = srv.Serve()
								}
								return
							}
						}
					}(channel, creqs)
				}
			}(nc)
		}
	}()

	port := ln.Addr().(*net.TCPAddr).Port
	st, err := NewSSH(SSHConfig{
		Host:              "127.0.0.1",
		Port:              port,
		User:              "u",
		Password:          "p",
		Root:              filepath.ToSlash(t.TempDir()),
		HostKeyCallback:   ssh.InsecureIgnoreHostKey(),
		KeepAliveInterval: 100 * time.Millisecond,
		KeepAliveCountMax: 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	deadline := time.Now().Add(3 * time.Second)
	for probes.Load() < 3 {
		if time.Now().After(deadline) {
			t.Fatalf("only %d probes arrived, want >=3", probes.Load())
		}
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(150 * time.Millisecond)
	if st.Closed() {
		t.Fatal("transport closed after 2 transient keepalive timeouts despite KeepAliveCountMax=3")
	}
}

func TestResolveContextRunsConcurrentlyAcrossCommands(t *testing.T) {
	srv := s2PasswordServer(t)
	inProbe := make(chan string, 4)
	release := make(chan struct{})
	var bothIn sync.Once
	var count atomic.Int32
	srv.execHook = func(ch ssh.Channel, cmd string) bool {
		if strings.Contains(cmd, "command -v") {
			if count.Add(1) == 2 {
				bothIn.Do(func() { close(release) })
			}
			inProbe <- cmd
			select {
			case <-release:
			case <-time.After(2 * time.Second):
			}
			fmt.Fprint(ch, "/usr/bin/ok\n")
			sendS2Exit(ch, 0)
			return true
		}
		sendS2Exit(ch, 0)
		return true
	}
	port, _ := srv.listen(t, "tcp")
	st := s2Dial(t, port, nil)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		st.resolveContext(context.Background(), "git")
	}()
	go func() {
		defer wg.Done()
		st.resolveContext(context.Background(), "rg")
	}()

	select {
	case <-release:
	case <-time.After(2 * time.Second):
		bothIn.Do(func() { close(release) })
		t.Fatal("concurrent resolveContext for different commands serialized on a global lock")
	}
	wg.Wait()
}

func TestProxyJumpEndToEnd(t *testing.T) {
	// Target SSH server.
	targetSrv := s2PasswordServer(t)
	targetPort, _ := targetSrv.listen(t, "tcp")

	// Bastion SSH server supporting direct-tcpip forwarding.
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	bastionCfg := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
			if c.User() == "test" && string(pw) == "testpass" {
				return nil, nil
			}
			return nil, fmt.Errorf("bad")
		},
	}
	bastionCfg.AddHostKey(signer)
	bln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bln.Close() })
	var forwarded atomic.Int32
	go func() {
		for {
			nc, err := bln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				sc, chans, reqs, err := ssh.NewServerConn(c, bastionCfg)
				if err != nil {
					return
				}
				defer sc.Close()
				go ssh.DiscardRequests(reqs)
				for newCh := range chans {
					if newCh.ChannelType() != "direct-tcpip" {
						_ = newCh.Reject(ssh.UnknownChannelType, "only direct-tcpip")
						continue
					}
					var payload struct {
						Host string
						Port uint32
						Orig string
						OP   uint32
					}
					if err := ssh.Unmarshal(newCh.ExtraData(), &payload); err != nil {
						_ = newCh.Reject(ssh.Prohibited, err.Error())
						continue
					}
					dst, derr := net.Dial("tcp", net.JoinHostPort(payload.Host, fmt.Sprintf("%d", payload.Port)))
					if derr != nil {
						_ = newCh.Reject(ssh.ConnectionFailed, derr.Error())
						continue
					}
					ch, reqs, err := newCh.Accept()
					if err != nil {
						dst.Close()
						continue
					}
					forwarded.Add(1)
					go ssh.DiscardRequests(reqs)
					go func() {
						defer ch.Close()
						defer dst.Close()
						go func() { _, _ = io.Copy(dst, ch); _ = dst.Close() }()
						_, _ = io.Copy(ch, dst)
					}()
				}
			}(nc)
		}
	}()

	bastionPort := bln.Addr().(*net.TCPAddr).Port
	rootDir := t.TempDir()
	st, err := NewSSH(SSHConfig{
		Host:            "127.0.0.1",
		Port:            targetPort,
		User:            "test",
		Password:        "testpass",
		Root:            filepath.ToSlash(rootDir),
		ProxyJump:       fmt.Sprintf("test@127.0.0.1:%d", bastionPort),
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
	})
	if err != nil {
		t.Fatalf("NewSSH with ProxyJump: %v", err)
	}
	defer st.Close()
	if forwarded.Load() == 0 {
		t.Fatal("connection did not traverse bastion ProxyJump")
	}
	if _, err := st.List(context.Background(), "."); err != nil {
		t.Fatalf("List over ProxyJump: %v", err)
	}
}

func TestCaseInsensitiveOSAndTransport(t *testing.T) {
	for goos, want := range map[string]bool{
		"windows": true,
		"darwin":  true,
		"linux":   false,
		"freebsd": false,
	} {
		if got := CaseInsensitiveOS(goos); got != want {
			t.Errorf("CaseInsensitiveOS(%q) = %v, want %v", goos, got, want)
		}
	}
	if CaseInsensitiveTransport(&SSH{}) {
		t.Fatal("SSH transport must never report case-insensitive")
	}
}
