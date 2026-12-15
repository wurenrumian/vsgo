package gitsvc

import (
	"context"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"vsgo/internal/transport"
)

type stubGitTransport struct {
	*transport.Local
	root        string
	runFn       func(ctx context.Context, dir, cmd string, args ...string) ([]byte, error)
	statFn      func(ctx context.Context, rel string) (transport.Info, error)
	runCount    atomic.Int32
	submodCalls atomic.Int32
}

func (s *stubGitTransport) RootAbs() string { return s.root }
func (s *stubGitTransport) Stat(ctx context.Context, rel string) (transport.Info, error) {
	if s.statFn != nil {
		return s.statFn(ctx, rel)
	}
	return transport.Info{}, os.ErrNotExist
}
func (s *stubGitTransport) Run(ctx context.Context, dir, cmd string, args ...string) ([]byte, error) {
	s.runCount.Add(1)
	if strings.Contains(strings.Join(args, " "), "submodule") {
		s.submodCalls.Add(1)
	}
	if s.runFn != nil {
		return s.runFn(ctx, dir, cmd, args...)
	}
	return nil, nil
}

func TestRefreshNotBlockedByInflightFetch(t *testing.T) {
	lt, err := transport.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fetchStarted := make(chan struct{})
	releaseFetch := make(chan struct{})
	st := &stubGitTransport{
		Local: lt,
		root:  lt.RootAbs(),
		runFn: func(ctx context.Context, dir, cmd string, args ...string) ([]byte, error) {
			joined := strings.Join(args, " ")
			switch {
			case strings.Contains(joined, "remote"):
				return []byte("origin\n"), nil
			case strings.Contains(joined, "fetch"):
				close(fetchStarted)
				<-releaseFetch
				return nil, nil
			case strings.Contains(joined, "rev-parse"):
				return []byte(lt.RootAbs() + "\n"), nil
			case strings.Contains(joined, "status"):
				return []byte("# branch.head main\x00"), nil
			}
			return nil, nil
		},
	}
	svc := New(st)
	fetchDone := make(chan error, 1)
	go func() { fetchDone <- svc.Fetch(context.Background()) }()
	<-fetchStarted

	refDone := make(chan *Status, 1)
	go func() { refDone <- svc.Refresh(context.Background()) }()

	select {
	case got := <-refDone:
		if got == nil || got.Branch != "main" {
			t.Fatalf("Refresh during Fetch = %+v, want branch main", got)
		}
	case <-time.After(2 * time.Second):
		close(releaseFetch)
		t.Fatal("Refresh blocked while Fetch was in flight")
	}
	close(releaseFetch)
	if err := <-fetchDone; err != nil {
		t.Fatalf("Fetch err = %v", err)
	}
}

func TestSubmodulesSkipsWhenNoGitmodules(t *testing.T) {
	lt, err := transport.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	st := &stubGitTransport{
		Local: lt,
		root:  lt.RootAbs(),
		runFn: func(ctx context.Context, dir, cmd string, args ...string) ([]byte, error) {
			if strings.Contains(strings.Join(args, " "), "rev-parse") {
				return []byte(lt.RootAbs() + "\n"), nil
			}
			return nil, nil
		},
	}
	svc := New(st)
	subs, err := svc.Submodules(context.Background())
	if err != nil || len(subs) != 0 {
		t.Fatalf("Submodules = (%v, %v), want (nil, nil)", subs, err)
	}
	if st.submodCalls.Load() != 0 {
		t.Fatalf("submodule subprocess ran %d times when .gitmodules missing", st.submodCalls.Load())
	}
}
