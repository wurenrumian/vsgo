package transport_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/lsp"
	"vsgo/internal/transport"
)

// --- in-process SSH test server -------------------------------------------
// Password auth, one SFTP subsystem, and an exec handler that understands
// just enough of `cd -- 'dir' && cmd ...` to run real commands (git, gopls,
// cat) on this machine. It stands in for a remote Linux host for protocol
// purposes: the client under test speaks real SSH + SFTP throughout.

func startTestSSHServer(t *testing.T) (port int) {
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
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go handleSSHConn(conn, config)
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port
}

func handleSSHConn(nc net.Conn, config *ssh.ServerConfig) {
	sconn, chans, reqs, err := ssh.NewServerConn(nc, config)
	if err != nil {
		return
	}
	defer sconn.Close()
	go ssh.DiscardRequests(reqs)
	for ch := range chans {
		if ch.ChannelType() != "session" {
			ch.Reject(ssh.UnknownChannelType, "only session")
			continue
		}
		channel, requests, err := ch.Accept()
		if err != nil {
			continue
		}
		go handleSession(channel, requests)
	}
}

func handleSession(ch ssh.Channel, requests <-chan *ssh.Request) {
	for req := range requests {
		switch req.Type {
		case "subsystem":
			if string(req.Payload[4:]) == "sftp" {
				req.Reply(true, nil)
				server, err := sftp.NewServer(ch)
				if err == nil {
					_ = server.Serve()
				}
				ch.Close()
				return
			}
			req.Reply(false, nil)
		case "exec":
			payload := struct{ Command string }{}
			if err := ssh.Unmarshal(req.Payload, &payload); err != nil {
				req.Reply(false, nil)
				continue
			}
			req.Reply(true, nil)
			runExec(ch, payload.Command)
			ch.Close() // EOF for the client's stdout pipe / Wait
			return
		default:
			req.Reply(false, nil)
		}
	}
}

// splitExec parses `cd -- 'dir' && rest...` and tokenizes rest honoring
// single quotes (the client's shellQuote inverse for simple tokens).
func splitExec(cmd string) (dir string, tokens []string) {
	rest := cmd
	if strings.HasPrefix(rest, "cd -- ") {
		rest = strings.TrimPrefix(rest, "cd -- ")
		// shellQuote leaves safe paths unquoted, so split on " && "
		// rather than assuming quotes.
		if idx := strings.Index(rest, " && "); idx >= 0 {
			dir = strings.Trim(rest[:idx], "'")
			rest = strings.TrimSpace(rest[idx+4:])
		}
	}
	rest = strings.TrimPrefix(rest, "exec ")
	var toks []string
	var cur strings.Builder
	inQuote := false
	for _, r := range rest {
		switch {
		case r == '\'':
			inQuote = !inQuote
		case r == ' ' && !inQuote:
			if cur.Len() > 0 {
				toks = append(toks, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteRune(r)
		}
	}
	if cur.Len() > 0 {
		toks = append(toks, cur.String())
	}
	return dir, toks
}

func sendExit(ch ssh.Channel, code uint32) {
	var buf [4]byte
	binary.BigEndian.PutUint32(buf[:], code)
	_, _ = ch.SendRequest("exit-status", false, buf[:])
}

func runExec(ch ssh.Channel, cmdline string) {
	dir, tokens := splitExec(cmdline)
	if len(tokens) == 0 {
		sendExit(ch, 1)
		return
	}
	switch tokens[0] {
	case "sh":
		// Path-probe round-trip: `sh -c <probeCommandScript>`.
		if len(tokens) == 3 && tokens[1] == "-c" && strings.Contains(tokens[2], "command -v") {
			script := tokens[2]
			name := ""
			if i := strings.Index(script, "command -v "); i >= 0 {
				rest := script[i+len("command -v "):]
				if sp := strings.IndexAny(rest, " >"); sp > 0 {
					name = strings.Trim(rest[:sp], "'")
				}
			}
			switch name {
			case "gopls", "git", "rg":
				fmt.Fprintf(ch, "%s\n", name)
			}
			sendExit(ch, 0)
			return
		}
	case "command": // legacy emulation (unused by the client now)
		name := tokens[len(tokens)-1]
		switch name {
		case "gopls", "git", "rg":
			fmt.Fprintf(ch, "/usr/bin/%s\n", name)
			sendExit(ch, 0)
		default:
			sendExit(ch, 1)
		}
		return
	case "cat":
		_, _ = io.Copy(ch, ch)
		sendExit(ch, 0)
		return
	}
	cmd := exec.CommandContext(context.Background(), tokens[0], tokens[1:]...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Stdout = ch
	cmd.Stderr = ch
	cmd.Stdin = ch
	code := uint32(0)
	if err := cmd.Run(); err != nil {
		code = 1
	}
	sendExit(ch, code)
}

// --- tests -----------------------------------------------------------------

func testSSHTransport(t *testing.T, port int, root string) *transport.SSH {
	t.Helper()
	st, err := transport.NewSSH(transport.SSHConfig{
		Host:            "127.0.0.1",
		Port:            port,
		User:            "test",
		Password:        "testpass",
		Root:            root,
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), // test server only
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestSSHTransportOps(t *testing.T) {
	dir := t.TempDir()
	port := startTestSSHServer(t)
	st := testSSHTransport(t, port, filepath.ToSlash(dir))

	if got, want := st.RootAbs(), filepath.ToSlash(dir); got != want {
		t.Errorf("RootAbs = %q, want %q", got, want)
	}
	if err := st.MkdirAll("sub dir"); err != nil {
		t.Fatal(err)
	}
	if err := st.Write(context.Background(), "sub dir/hello world.txt", []byte("hi remote")); err != nil {
		t.Fatal(err)
	}
	data, err := st.Read(context.Background(), "sub dir/hello world.txt")
	if err != nil || string(data) != "hi remote" {
		t.Fatalf("Read = %q err=%v", data, err)
	}
	// Atomic write leaves no temp file behind.
	entries, err := st.List(context.Background(), "sub dir")
	if err != nil || len(entries) != 1 {
		t.Fatalf("List = %v err=%v", entries, err)
	}
	uri := st.RelURI("sub dir/hello world.txt")
	if rel, ok := st.URIToRel(uri); !ok || rel != "sub dir/hello world.txt" {
		t.Errorf("URI round trip: %q -> %q ok=%v", uri, rel, ok)
	}

	// Short-lived exec: real git in the temp dir.
	if _, err := st.Run(context.Background(), ".", "git", "init"); err != nil {
		t.Fatalf("git init over ssh: %v", err)
	}
	if !st.LookPath("gopls") {
		t.Error("LookPath(gopls) = false, want true (fake)")
	}
	if st.LookPath("definitely-missing-binary") {
		t.Error("LookPath(missing) = true")
	}

	// Long-lived stdio session (the LSP shape): cat echoes back.
	stdin, stdout, wait, err := st.Launch(context.Background(), ".", "cat")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(stdin, "ping\n"); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 5)
	readCh := make(chan error, 1)
	go func() {
		_, err := io.ReadFull(stdout, buf)
		readCh <- err
	}()
	select {
	case err := <-readCh:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("cat echo timed out")
	}
	if string(buf) != "ping\n" {
		t.Errorf("cat echoed %q", buf)
	}
	_ = stdin.Close()
	done := make(chan error, 1)
	go func() { done <- wait() }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("cat did not exit after stdin close")
	}
}

// TestSSHRemoteLSPDiagnostics proves the whole remote stack: SFTP-backed
// root probing, a gopls process launched over an SSH exec session, and
// diagnostics flowing back — the exact path a real remote host takes.
func TestSSHRemoteLSPDiagnostics(t *testing.T) {
	if _, err := exec.LookPath("gopls"); err != nil {
		t.Skip("gopls not on PATH")
	}
	dir := t.TempDir()
	src := "package main\n\nfunc main() { _ = undefinedViaSSH }\n"
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module sshspike\n\ngo 1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	port := startTestSSHServer(t)
	st := testSSHTransport(t, port, filepath.ToSlash(dir))

	buf := editor.NewBuffer(src)
	buf.SetLanguage(editor.LanguageFor("main.go"))
	doc := &fakeDoc{uri: st.RelURI("main.go"), buf: buf}

	mgr := lsp.NewManager(st)
	defer mgr.Close()
	diagCh := make(chan []editor.Diagnostic, 4)
	mgr.OnDiagnostics = func(u string, diags []editor.Diagnostic, codes []string) {
		select {
		case diagCh <- diags:
		default:
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mgr.Track(doc)
	go mgr.SyncLoop(ctx)

	deadline := time.After(30 * time.Second)
	for {
		select {
		case diags := <-diagCh:
			found := false
			for _, d := range diags {
				if strings.Contains(d.Message, "undefinedViaSSH") {
					found = true
				}
			}
			if found {
				return // pass
			}
		case <-deadline:
			t.Fatal("no diagnostics over SSH within 30s")
		}
	}
}

type fakeDoc struct {
	uri string
	buf *editor.Buffer
}

func (d *fakeDoc) URI() string               { return d.uri }
func (d *fakeDoc) LanguageID() string        { return "go" }
func (d *fakeDoc) Snapshot() editor.Snapshot { return d.buf.Snapshot() }

// T-0032③: ReadAbs reads an absolute remote path outside the root,
// and AbsFromURI accepts this connection's URIs (host-less — our
// AbsURI never emits a host — or naming the dial host) while
// refusing a foreign host segment.
func TestSSHReadAbsAndAbsFromURI(t *testing.T) {
	root := t.TempDir()
	port := startTestSSHServer(t)
	st := testSSHTransport(t, port, filepath.ToSlash(root))

	outside := t.TempDir()
	file := filepath.Join(outside, "remote std.go")
	if err := os.WriteFile(file, []byte("package std\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	absSlash := filepath.ToSlash(file)

	data, err := st.ReadAbs(absSlash)
	if err != nil || string(data) != "package std\n" {
		t.Fatalf("ReadAbs = %q err=%v", data, err)
	}
	if _, err := st.ReadAbs(filepath.ToSlash(filepath.Join(outside, "missing.go"))); err == nil {
		t.Error("ReadAbs(missing) err = nil, want error")
	}

	uri := st.AbsURI(absSlash)
	got, ok := st.AbsFromURI(uri)
	if !ok || got != absSlash {
		t.Errorf("AbsFromURI(%q) = %q ok=%v, want %q", uri, got, ok, absSlash)
	}
	// Dial-host segment ("127.0.0.1" is this fixture's cfg.Host) is
	// still this connection; a foreign host is not.
	if _, ok := st.AbsFromURI("file://127.0.0.1/" + absSlash); !ok {
		t.Error("AbsFromURI(dial-host URI) ok = false, want true")
	}
	// absSlash has no leading slash in Windows form; give the
	// foreign-host URI a path of its own either way.
	foreign := "file://otherhost" + absSlash
	if !strings.HasPrefix(absSlash, "/") {
		foreign = "file://otherhost/" + absSlash
	}
	if _, ok := st.AbsFromURI(foreign); ok {
		t.Errorf("AbsFromURI(%q) ok = true, want false (foreign host)", foreign)
	}
	if _, ok := st.AbsFromURI("https://127.0.0.1/x.go"); ok {
		t.Error("AbsFromURI(https) ok = true, want false")
	}
}

// Remove must never delete the remote project root: empty, root,
// escaping and absolute rels are refused before any SFTP call, and
// the tree stays intact. A real child still removes normally.
func TestSSHRemoveRefusesRootAndEscapes(t *testing.T) {
	dir := t.TempDir()
	port := startTestSSHServer(t)
	st := testSSHTransport(t, port, filepath.ToSlash(dir))
	if err := st.Write(context.Background(), "keep.txt", []byte("keep")); err != nil {
		t.Fatal(err)
	}
	if err := st.MkdirAll("sub"); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"", ".", "../escape", "/abs"} {
		if err := st.Remove(context.Background(), rel); err == nil {
			t.Errorf("Remove(%q) = nil, want refusal error", rel)
		}
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("project root gone after refused removes: %v", err)
	}
	data, err := st.Read(context.Background(), "keep.txt")
	if err != nil || string(data) != "keep" {
		t.Fatalf("keep.txt = %q err=%v, want intact", data, err)
	}
	if err := st.Remove(context.Background(), "keep.txt"); err != nil {
		t.Fatalf("Remove(keep.txt): %v", err)
	}
	if err := st.Remove(context.Background(), "sub"); err != nil {
		t.Fatalf("Remove(sub): %v", err)
	}
}

// renameOver (via the public Rename/Write surface): overwriting an
// existing destination succeeds and leaves no backup behind, and a
// rename whose source is missing fails WITHOUT deleting the
// destination — the old remove-then-rename fallback lost it here.
func TestSSHRenameOverPreservesDestinationOnFailure(t *testing.T) {
	dir := t.TempDir()
	port := startTestSSHServer(t)
	st := testSSHTransport(t, port, filepath.ToSlash(dir))

	if err := st.Write(context.Background(), "dest.txt", []byte("original")); err != nil {
		t.Fatal(err)
	}
	if err := st.Write(context.Background(), "src.txt", []byte("replacement")); err != nil {
		t.Fatal(err)
	}
	if err := st.Rename("src.txt", "dest.txt"); err != nil {
		t.Fatalf("Rename over existing dest: %v", err)
	}
	data, err := st.Read(context.Background(), "dest.txt")
	if err != nil || string(data) != "replacement" {
		t.Fatalf("dest.txt = %q err=%v, want replacement (overwrite)", data, err)
	}
	// Atomic Write over the same path also overwrites cleanly.
	if err := st.Write(context.Background(), "dest.txt", []byte("written over")); err != nil {
		t.Fatalf("Write over existing: %v", err)
	}
	// Failing rename (missing source) must preserve the destination.
	if err := st.Rename("missing.txt", "dest.txt"); err == nil {
		t.Fatal("Rename(missing -> dest) = nil, want error")
	}
	data, err = st.Read(context.Background(), "dest.txt")
	if err != nil || string(data) != "written over" {
		t.Fatalf("dest.txt after failed rename = %q err=%v, want preserved %q", data, err, "written over")
	}
	// No backup siblings leaked on either path.
	leftovers, _ := filepath.Glob(filepath.Join(dir, "dest.txt.vsgo-backup-*"))
	if len(leftovers) > 0 {
		t.Errorf("backup leftovers %v", leftovers)
	}
}
