package transport

// Batch 35 W1 (T-0085B): SSH/transport hardening regressions —
// keyboard-interactive auth, multi-default-key fallback, agent
// connection ownership, IPv6 dialing, hashed known_hosts removal,
// symlinked directories, keepalive disconnect notification, and
// resolve() negative-cache poisoning. Internal package so the
// unexported seams (agentDial, resolve, lookCache) are reachable.

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/pem"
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

// --- in-process server harness -------------------------------------------

type s2ExecMode int32

const (
	s2ExecNotFound s2ExecMode = iota
	s2ExecReject
	s2ExecFound
)

type s2Server struct {
	cfg       *ssh.ServerConfig
	execMode  atomic.Int32 // s2ExecMode
	execCount atomic.Int32
	execHook  func(ch ssh.Channel, cmd string) bool

	mu     sync.Mutex
	latest net.Conn
}

func (s *s2Server) killConn() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.latest != nil {
		_ = s.latest.Close()
	}
}

func sendS2Exit(ch ssh.Channel, code uint32) {
	var buf [4]byte
	binary.BigEndian.PutUint32(buf[:], code)
	_, _ = ch.SendRequest("exit-status", false, buf[:])
}

func (s *s2Server) handleSession(ch ssh.Channel, reqs <-chan *ssh.Request) {
	for req := range reqs {
		switch req.Type {
		case "subsystem":
			if string(req.Payload[4:]) == "sftp" {
				req.Reply(true, nil)
				srv, err := sftp.NewServer(ch)
				if err == nil {
					_ = srv.Serve()
				}
				ch.Close()
				return
			}
			req.Reply(false, nil)
		case "exec":
			s.execCount.Add(1)
			if s2ExecMode(s.execMode.Load()) == s2ExecReject {
				req.Reply(false, nil)
				continue
			}
			payload := struct{ Command string }{}
			if err := ssh.Unmarshal(req.Payload, &payload); err != nil {
				req.Reply(false, nil)
				continue
			}
			req.Reply(true, nil)
			if s.execHook != nil && s.execHook(ch, payload.Command) {
				ch.Close()
				return
			}
			if s2ExecMode(s.execMode.Load()) == s2ExecFound && strings.Contains(payload.Command, "command -v") {
				fmt.Fprint(ch, "/usr/bin/foundcmd\n")
				sendS2Exit(ch, 0)
			} else {
				sendS2Exit(ch, 1)
			}
			ch.Close()
			return
		default:
			req.Reply(false, nil)
		}
	}
}

func (s *s2Server) serveConn(nc net.Conn) {
	sconn, chans, reqs, err := ssh.NewServerConn(nc, s.cfg)
	if err != nil {
		return
	}
	defer sconn.Close()
	s.mu.Lock()
	s.latest = nc
	s.mu.Unlock()
	go func() {
		for req := range reqs {
			if req.WantReply {
				_ = req.Reply(true, nil)
			}
		}
	}()
	for ch := range chans {
		if ch.ChannelType() != "session" {
			ch.Reject(ssh.UnknownChannelType, "only session")
			continue
		}
		channel, requests, err := ch.Accept()
		if err != nil {
			continue
		}
		go s.handleSession(channel, requests)
	}
}

func (s *s2Server) listen(t *testing.T, network string) (port int, closeFn func()) {
	t.Helper()
	ln, err := net.Listen(network, net.JoinHostPort(s2ListenHost(network), "0"))
	if err != nil {
		t.Skipf("listen %s: %v", network, err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			nc, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serveConn(nc)
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port, func() { ln.Close() }
}

func s2ListenHost(network string) string {
	if strings.Contains(network, "6") {
		return "::1"
	}
	return "127.0.0.1"
}

func s2HostKey(t *testing.T) ssh.Signer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return signer
}

func newS2Server(t *testing.T, mutate func(*ssh.ServerConfig)) *s2Server {
	t.Helper()
	s := &s2Server{}
	cfg := &ssh.ServerConfig{}
	mutate(cfg)
	cfg.AddHostKey(s2HostKey(t))
	s.cfg = cfg
	return s
}

func s2PasswordServer(t *testing.T) *s2Server {
	t.Helper()
	return newS2Server(t, func(cfg *ssh.ServerConfig) {
		cfg.PasswordCallback = func(c ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
			if c.User() == "test" && string(password) == "testpass" {
				return nil, nil
			}
			return nil, fmt.Errorf("bad password")
		}
	})
}

func s2Dial(t *testing.T, port int, mutate func(*SSHConfig)) *SSH {
	t.Helper()
	cfg := SSHConfig{
		Host:            "127.0.0.1",
		Port:            port,
		User:            "test",
		Password:        "testpass",
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
	}
	if mutate != nil {
		mutate(&cfg)
	}
	st, err := NewSSHContext(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

// --- Item 3 Bug 3: keyboard-interactive-only server -----------------------

func TestKeyboardInteractiveOnlyServer(t *testing.T) {
	srv := newS2Server(t, func(cfg *ssh.ServerConfig) {
		cfg.KeyboardInteractiveCallback = func(_ ssh.ConnMetadata, challenge ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
			answers, err := challenge("", "", []string{"Password: ", "OTP: "}, []bool{false, true})
			if err != nil {
				return nil, err
			}
			// Password only on the non-echo prompt; the echo
			// prompt must not receive it.
			if len(answers) == 2 && answers[0] == "testpass" && answers[1] == "" {
				return nil, nil
			}
			return nil, fmt.Errorf("bad answers %q", answers)
		}
	})
	port, _ := srv.listen(t, "tcp")
	st := s2Dial(t, port, nil)
	if st.Closed() {
		t.Fatal("transport closed right after keyboard-interactive dial")
	}
}

// --- Item 3 Bug 4: all default keys collected ------------------------------

func TestSecondDefaultKeyWorks(t *testing.T) {
	home := t.TempDir()
	sshDir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(sshDir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeKey := func(name string) ssh.Signer {
		_, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		block, err := ssh.MarshalPrivateKey(priv, "")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sshDir, name), pem.EncodeToMemory(block), 0o600); err != nil {
			t.Fatal(err)
		}
		signer, err := ssh.NewSignerFromKey(priv)
		if err != nil {
			t.Fatal(err)
		}
		return signer
	}
	// id_ed25519 exists first but for a DIFFERENT host (server
	// rejects it); only id_rsa (second parseable key) is accepted.
	// The old break-after-first-key code never offered it.
	_ = writeKey("id_ed25519")
	accepted := writeKey("id_rsa")

	srv := newS2Server(t, func(cfg *ssh.ServerConfig) {
		cfg.PublicKeyCallback = func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if bytes.Equal(key.Marshal(), accepted.PublicKey().Marshal()) {
				return nil, nil
			}
			return nil, fmt.Errorf("key not authorized")
		}
	})
	port, _ := srv.listen(t, "tcp")

	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	prev := agentDial
	agentDial = func() (io.ReadWriteCloser, error) { return nil, nil }
	t.Cleanup(func() { agentDial = prev })

	st, err := NewSSHContext(t.Context(), SSHConfig{
		Host:            "127.0.0.1",
		Port:            port,
		User:            "test",
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
	})
	if err != nil {
		t.Fatalf("dial offering both default keys failed: %v", err)
	}
	st.Close()
}

// --- Item 3 Bug 1: agent connection ownership ------------------------------

type fakeAgentConn struct{ closed atomic.Bool }

func (f *fakeAgentConn) Read([]byte) (int, error)    { return 0, io.EOF }
func (f *fakeAgentConn) Write(p []byte) (int, error) { return len(p), nil }
func (f *fakeAgentConn) Close() error                { f.closed.Store(true); return nil }

func stubAgent(t *testing.T, conn io.ReadWriteCloser) {
	t.Helper()
	prev := agentDial
	agentDial = func() (io.ReadWriteCloser, error) { return conn, nil }
	t.Cleanup(func() { agentDial = prev })
}

func TestAgentConnClosedOnDialFailure(t *testing.T) {
	// A refused TCP dial must still close the agent connection.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	deadPort := ln.Addr().(*net.TCPAddr).Port
	ln.Close()

	fake := &fakeAgentConn{}
	stubAgent(t, fake)
	_, err = NewSSHContext(t.Context(), SSHConfig{
		Host:            "127.0.0.1",
		Port:            deadPort,
		User:            "test",
		Password:        "testpass",
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
	})
	if err == nil {
		t.Fatal("dial to dead port succeeded")
	}
	if !fake.closed.Load() {
		t.Fatal("agent conn leaked on dial failure")
	}
}

func TestAgentConnOwnedByTransport(t *testing.T) {
	srv := s2PasswordServer(t)
	port, _ := srv.listen(t, "tcp")
	fake := &fakeAgentConn{}
	stubAgent(t, fake)
	st := s2Dial(t, port, nil)
	if fake.closed.Load() {
		t.Fatal("agent conn closed while transport live")
	}
	st.Close()
	if !fake.closed.Load() {
		t.Fatal("agent conn not closed by transport Close")
	}
}

// --- Item 3 Bug 2: IPv6 -----------------------------------------------------

func TestIPv6Dial(t *testing.T) {
	srv := s2PasswordServer(t)
	port, _ := srv.listen(t, "tcp6")
	st := s2Dial(t, port, func(cfg *SSHConfig) { cfg.Host = "::1" })
	if st.Host() != "::1" {
		t.Fatalf("Host = %q, want ::1", st.Host())
	}
}

// --- Item 4: hashed known_hosts ---------------------------------------------

func hashedEntry(hostport string, keyB64 string) string {
	salt := []byte("0123456789abcdef0123") // 20 bytes, fixed for the test
	mac := hmac.New(sha1.New, salt)
	mac.Write([]byte(hostport))
	return "|1|" + base64.StdEncoding.EncodeToString(salt) + "|" +
		base64.StdEncoding.EncodeToString(mac.Sum(nil)) +
		" ssh-ed25519 " + keyB64
}

func TestRemoveKnownHostHashedAndPlaintext(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "known_hosts")
	keyB64 := base64.StdEncoding.EncodeToString([]byte("fakekeymaterial"))
	lines := []string{
		"# a comment",
		hashedEntry("example.com", keyB64),
		hashedEntry("[example.com]:2222", keyB64),
		"example.com ssh-ed25519 " + keyB64,
		"other.org ssh-ed25519 " + keyB64,
		hashedEntry("other.org", keyB64),
	}
	content := strings.Join(lines, "\n") + "\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	// Removing the default-port endpoint drops its plaintext AND
	// hashed lines, but not the :2222 hashed line or other hosts.
	if err := RemoveKnownHost(path, "example.com"); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	s := string(got)
	if strings.Contains(s, "example.com ssh-ed25519") {
		t.Errorf("plaintext example.com line survived:\n%s", s)
	}
	if strings.Contains(s, hashedEntry("example.com", keyB64)) {
		t.Errorf("hashed example.com line survived:\n%s", s)
	}
	if !strings.Contains(s, hashedEntry("[example.com]:2222", keyB64)) {
		t.Errorf("[example.com]:2222 hashed line wrongly removed:\n%s", s)
	}
	if !strings.Contains(s, "other.org ssh-ed25519") || !strings.Contains(s, hashedEntry("other.org", keyB64)) {
		t.Errorf("other.org lines wrongly removed:\n%s", s)
	}
	if !strings.Contains(s, "# a comment") {
		t.Errorf("comment lost:\n%s", s)
	}

	// Removing the :2222 endpoint drops its hashed line.
	if err := RemoveKnownHost(path, "example.com:2222"); err != nil {
		t.Fatal(err)
	}
	got, _ = os.ReadFile(path)
	if strings.Contains(string(got), hashedEntry("[example.com]:2222", keyB64)) {
		t.Errorf("[example.com]:2222 hashed line survived second removal:\n%s", got)
	}

	// Atomic rewrite leaves no temp files behind.
	leftovers, _ := filepath.Glob(filepath.Join(dir, ".known_hosts-*"))
	if len(leftovers) > 0 {
		t.Errorf("atomic rewrite temp leftovers: %v", leftovers)
	}
}

// --- Item 5: symlinked directories -------------------------------------------

func makeSymlinks(t *testing.T, dir string) {
	t.Helper()
	if err := os.Mkdir(filepath.Join(dir, "realdir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "realdir"), filepath.Join(dir, "linkdir")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := os.Symlink(filepath.Join(dir, "missing"), filepath.Join(dir, "brokenlink")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
}

func TestLocalListSymlinkedDir(t *testing.T) {
	dir := t.TempDir()
	makeSymlinks(t, dir)
	lt, err := NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	ents, err := lt.List(context.Background(), ".")
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]bool{}
	for _, e := range ents {
		byName[e.Name] = e.IsDir
	}
	if !byName["linkdir"] {
		t.Errorf("symlinked dir listed as file: %v", ents)
	}
	if byName["brokenlink"] {
		t.Errorf("broken symlink listed as dir: %v", ents)
	}
	if !byName["realdir"] {
		t.Errorf("real dir not listed as dir: %v", ents)
	}
}

func TestSSHListSymlinkedDir(t *testing.T) {
	dir := t.TempDir()
	makeSymlinks(t, dir)
	srv := s2PasswordServer(t)
	port, _ := srv.listen(t, "tcp")
	st := s2Dial(t, port, func(cfg *SSHConfig) { cfg.Root = filepath.ToSlash(dir) })
	ents, err := st.List(context.Background(), ".")
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]bool{}
	for _, e := range ents {
		byName[e.Name] = e.IsDir
	}
	if !byName["linkdir"] {
		t.Errorf("remote symlinked dir listed as file: %v", ents)
	}
	if byName["brokenlink"] {
		t.Errorf("remote broken symlink listed as dir: %v", ents)
	}
}

// --- Item 1: disconnect hook ---------------------------------------------------

func waitFire(t *testing.T, ch <-chan error, what string) error {
	t.Helper()
	select {
	case err := <-ch:
		return err
	case <-time.After(6 * time.Second):
		t.Fatalf("onDisconnect never fired (%s)", what)
		return nil
	}
}

func TestKeepAliveDeathFiresHookOnce(t *testing.T) {
	srv := s2PasswordServer(t)
	port, _ := srv.listen(t, "tcp")
	st := s2Dial(t, port, func(cfg *SSHConfig) { cfg.KeepAliveSeconds = 1 })
	fired := make(chan error, 4)
	st.SetOnDisconnect(func(err error) { fired <- err })
	srv.killConn()
	err := waitFire(t, fired, "server kill")
	if err == nil {
		t.Fatal("hook fired with nil error")
	}
	if !st.Closed() {
		t.Fatal("transport not closed after keepalive death")
	}
	// At most once: a second wait must time out quickly.
	select {
	case extra := <-fired:
		t.Fatalf("hook fired twice (%v)", extra)
	case <-time.After(300 * time.Millisecond):
	}
}

func TestIntentionalCloseDoesNotFireHook(t *testing.T) {
	srv := s2PasswordServer(t)
	port, _ := srv.listen(t, "tcp")
	st := s2Dial(t, port, func(cfg *SSHConfig) { cfg.KeepAliveSeconds = 1 })
	fired := make(chan error, 1)
	st.SetOnDisconnect(func(err error) { fired <- err })
	st.Close()
	select {
	case err := <-fired:
		t.Fatalf("intentional Close fired hook: %v", err)
	case <-time.After(500 * time.Millisecond):
	}
}

func TestPausedKeepAliveDoesNotFireUntilResumed(t *testing.T) {
	srv := s2PasswordServer(t)
	port, _ := srv.listen(t, "tcp")
	st := s2Dial(t, port, func(cfg *SSHConfig) { cfg.KeepAliveSeconds = 1 })
	fired := make(chan error, 1)
	st.SetOnDisconnect(func(err error) { fired <- err })
	st.PauseKeepAlive()
	srv.killConn()
	select {
	case err := <-fired:
		t.Fatalf("parked (paused) transport fired hook: %v", err)
	case <-time.After(1600 * time.Millisecond):
	}
	if st.Closed() {
		t.Fatal("parked transport closed while paused")
	}
	st.ResumeKeepAlive()
	waitFire(t, fired, "resume after park")
	if !st.Closed() {
		t.Fatal("transport not closed after resumed probe failed")
	}
}

// --- Item 3 Bug 5: resolve negative cache ---------------------------------------

func TestResolveTransientErrorNotCachedButCleanMissIs(t *testing.T) {
	srv := s2PasswordServer(t)
	port, _ := srv.listen(t, "tcp")
	st := s2Dial(t, port, nil)

	// Exec sessions rejected (session-open failure): transient —
	// must NOT poison the cache with "".
	srv.execMode.Store(int32(s2ExecReject))
	if got := st.resolve("boguscmd"); got != "" {
		t.Fatalf("resolve under reject = %q, want empty", got)
	}
	st.lookMu.Lock()
	_, cached := st.lookCache["boguscmd"]
	st.lookMu.Unlock()
	if cached {
		t.Fatal("transient session-open failure was negative-cached")
	}

	// Clean "not found" (session ran, exit 1): cacheable.
	srv.execMode.Store(int32(s2ExecNotFound))
	if got := st.resolve("boguscmd"); got != "" {
		t.Fatalf("resolve clean miss = %q, want empty", got)
	}
	st.lookMu.Lock()
	v, cached := st.lookCache["boguscmd"]
	st.lookMu.Unlock()
	if !cached || v != "" {
		t.Fatalf("clean miss not cached: (%q, %v)", v, cached)
	}
}
