package app

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/transport"
)

type slowRemoteTransport struct {
	transport.Transport
	listGate chan struct{}
	execGate chan struct{}
	listOnce sync.Once
	execOnce sync.Once
	listHit  chan struct{}
	execHit  chan struct{}
}

func (s *slowRemoteTransport) List(ctx context.Context, rel string) ([]transport.DirEntry, error) {
	if rel == "." && s.listGate != nil {
		s.listOnce.Do(func() {
			if s.listHit != nil {
				close(s.listHit)
			}
		})
		<-s.listGate
	}
	return s.Transport.List(ctx, rel)
}

func (s *slowRemoteTransport) Run(ctx context.Context, relDir, name string, args ...string) ([]byte, error) {
	if s.execGate != nil {
		s.execOnce.Do(func() {
			if s.execHit != nil {
				close(s.execHit)
			}
		})
		select {
		case <-s.execGate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return s.Transport.Run(ctx, relDir, name, args...)
}

func TestRemotePreparingDialShowsBannerAndChip(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := newPanelTestApp(t)
	release := make(chan struct{})
	started := make(chan struct{})
	var once sync.Once
	a.dialTransport = func(cfg transport.SSHConfig) (transport.Transport, error) {
		once.Do(func() { close(started) })
		<-release
		return transport.NewLocal(dir)
	}
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(100 * time.Millisecond)

	a.openRecentSSH(RecentProject{Kind: "ssh", Host: "devbox", User: "alice", Root: "/srv/app"})
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("dial never started")
	}
	tt.Advance(100 * time.Millisecond)

	if !a.remotePreparingVisible() {
		t.Fatal("preparing banner hidden while dialing recent SSH")
	}
	if !tt.HasText("Connecting to alice@devbox…") {
		t.Fatalf("connecting banner text missing; texts=%q", tt.Texts())
	}
	if !tt.HasText("SSH alice@devbox (connecting…)") {
		t.Fatalf("connecting status chip missing; texts=%q", tt.Texts())
	}

	close(release)
	if !pollUntil(tt, func() bool {
		return a.remoteState.Peek() == remoteStateConnected && !a.remotePreparingVisible()
	}) {
		t.Fatalf("did not settle to connected+ready; state=%q dialTarget=%q treeLoading=%v gitLoading=%v",
			a.remoteState.Peek(), a.remoteDialTarget.Peek(), a.treeLoading.Peek(), a.gitState.loading.Peek())
	}
}

func TestRemotePreparingStubSwitchFromLocalShowsConnecting(t *testing.T) {
	localDir := t.TempDir()
	remoteDir := t.TempDir()
	a := newPanelTestApp(t)
	lt, err := transport.NewLocal(localDir)
	if err != nil {
		t.Fatal(err)
	}
	a.OpenProjectSoon(lt)
	release := make(chan struct{})
	a.dialTransport = func(cfg transport.SSHConfig) (transport.Transport, error) {
		<-release
		return transport.NewLocal(remoteDir)
	}
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(100 * time.Millisecond)

	stub := &projectBundle{
		key:  sshSessionKey("remote-box", 22, "bob", "/work"),
		desc: RecentProject{Kind: "ssh", Host: "remote-box", User: "bob", Port: 22, Root: "/work"},
		name: "/work",
	}
	a.bundles = append(a.bundles, stub)
	a.bumpBundlesVer()
	tt.Advance(50 * time.Millisecond)

	a.activateBundle(stub)
	tt.Advance(100 * time.Millisecond)
	if !tt.HasText("Connecting to bob@remote-box…") {
		t.Fatalf("stub dial did not show connecting banner; texts=%q", tt.Texts())
	}
	if !tt.HasText("SSH bob@remote-box (connecting…)") {
		t.Fatalf("stub dial did not show connecting status chip; texts=%q", tt.Texts())
	}

	close(release)
	if !pollUntil(tt, func() bool { return a.activeBundle == stub && !a.remotePreparingVisible() }) {
		t.Fatalf("stub switch never finished; active=%v", a.activeBundle)
	}
}

func TestRemotePreparingWorkspaceLoadingFilesAndGit(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "hello.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	slow := &slowRemoteTransport{
		Transport: lt,
		listGate:  make(chan struct{}),
		execGate:  make(chan struct{}),
		listHit:   make(chan struct{}),
		execHit:   make(chan struct{}),
	}
	a := newPanelTestApp(t)
	a.dialTransport = func(cfg transport.SSHConfig) (transport.Transport, error) {
		return slow, nil
	}
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(100 * time.Millisecond)

	a.openRecentSSH(RecentProject{Kind: "ssh", Host: "slowbox", User: "dev", Root: dir})
	if !pollUntil(tt, func() bool {
		select {
		case <-slow.listHit:
			select {
			case <-slow.execHit:
				return true
			default:
			}
		default:
		}
		return false
	}) {
		t.Fatal("prefetchTree/refreshGit never hit List/Run gates")
	}
	tt.Advance(100 * time.Millisecond)

	if !tt.HasText("Preparing remote workspace on dev@slowbox…") {
		t.Fatalf("workspace preparing banner missing; texts=%q", tt.Texts())
	}
	if !tt.HasText("Loading files and Git status.") {
		t.Fatalf("combined loading detail missing; texts=%q", tt.Texts())
	}
	if !tt.HasText("Preparing remote files…") {
		t.Fatalf("explorer preparing hint missing; texts=%q", tt.Texts())
	}
	if !tt.HasText("SSH dev@slowbox (preparing…)") {
		t.Fatalf("preparing statusbar chip missing; texts=%q", tt.Texts())
	}
	if !tt.HasText("Loading git…") {
		t.Fatalf("loading git statusbar text missing; texts=%q", tt.Texts())
	}

	close(slow.listGate)
	if !pollUntil(tt, func() bool { return !a.treeLoading.Peek() && tt.HasText("hello.go") }) {
		t.Fatalf("explorer tree did not populate after root list finished; texts=%q", tt.Texts())
	}
	if !tt.HasText("Loading Git status.") {
		t.Fatalf("expected git-only preparing detail after files finished; texts=%q", tt.Texts())
	}

	close(slow.execGate)
	if !pollUntil(tt, func() bool { return !a.gitState.loading.Peek() && !a.remotePreparingVisible() }) {
		t.Fatalf("preparing banner did not clear after git finished; texts=%q", tt.Texts())
	}
	if !tt.HasText("SSH dev@slowbox") || tt.HasText("SSH dev@slowbox (preparing…)") {
		t.Fatalf("status chip did not return to ready state; texts=%q", tt.Texts())
	}
}

func TestStatusBarLSPStartingState(t *testing.T) {
	a, tt := openViewsApp(t, writeViewsFixture(t))
	a.openRel("main.go", nil, false)
	if a.lspm != nil {
		a.lspm.Close()
	}
	tt.Advance(200 * time.Millisecond)

	a.lspStates.Set(map[string]string{"gopls": "starting"})
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("gopls starting…") {
		t.Fatalf("gopls starting status missing; texts=%q", tt.Texts())
	}

	a.lspStates.Set(map[string]string{"gopls": "running"})
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("gopls running") {
		t.Fatalf("gopls running status missing after starting; texts=%q", tt.Texts())
	}
}
