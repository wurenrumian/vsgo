package gitsvc

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"vsgo/internal/transport"
)

// failingRunTransport delegates everything locally except Run, which
// can be told to fail selected git invocations with a transport error.
type failingRunTransport struct {
	transport.Transport
	fail func(args []string) error
}

func (f *failingRunTransport) Run(ctx context.Context, dirRel, name string, args ...string) ([]byte, error) {
	if f.fail != nil {
		if err := f.fail(args); err != nil {
			return nil, err
		}
	}
	return f.Transport.Run(ctx, dirRel, name, args...)
}

func hasArg(args []string, want string) bool {
	for _, a := range args {
		if a == want {
			return true
		}
	}
	return false
}

// A transport failure during `git log` must surface instead of being
// reported as an empty repository; only git's unborn-HEAD refusal maps
// to an empty log.
func TestLogTransportErrorSurfaces(t *testing.T) {
	_, dir := newOpsRepo(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	tr := &failingRunTransport{Transport: lt, fail: func(args []string) error {
		if hasArg(args, "log") {
			return errors.New("ssh: connection reset by peer")
		}
		return nil
	}}
	svc := New(tr)
	if _, err := svc.Log(context.Background(), 10, false); err == nil || !strings.Contains(err.Error(), "connection reset") {
		t.Fatalf("Log transport error = %v, want surfaced connection error", err)
	}

	tr.fail = func(args []string) error {
		if hasArg(args, "log") {
			return errors.New("transport: git log: fatal: your current branch 'main' does not have any commits yet")
		}
		return nil
	}
	if commits, err := svc.Log(context.Background(), 10, false); err != nil || len(commits) != 0 {
		t.Fatalf("Log unborn HEAD = (%v, %v), want (empty, nil)", commits, err)
	}

	tr.fail = nil
	svc2 := New(lt)
	if commits, err := svc2.Log(context.Background(), 10, false); err != nil || len(commits) != 1 {
		t.Fatalf("Log real repo = (%d commits, %v), want 1 commit", len(commits), err)
	}
}

// Log on a genuinely empty repository stays (nil, nil).
func TestLogEmptyRepoReturnsEmpty(t *testing.T) {
	dir := t.TempDir()
	gitRun(t, dir, "init", "-q", "-b", "main")
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	svc := New(lt)
	if commits, err := svc.Log(context.Background(), 10, false); err != nil || len(commits) != 0 {
		t.Fatalf("Log empty repo = (%v, %v), want (empty, nil)", commits, err)
	}
}

// blobText transport errors must reach CommitTextPair callers instead
// of pretending the file was added/deleted.
func TestCommitTextPairSurfacesTransportErrors(t *testing.T) {
	svc, dir := newOpsRepo(t)
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n// second\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(t, dir, "add", "main.go")
	gitRun(t, dir, "commit", "-qm", "second")
	ctx := context.Background()
	st := svc.Refresh(ctx)
	if st.Err != nil {
		t.Fatalf("Refresh: %v", st.Err)
	}
	head := st.Head
	if before, after, err := svc.CommitTextPair(ctx, head, "main.go"); err != nil || before == after {
		t.Fatalf("baseline CommitTextPair = (%q, %q, %v), want changed pair", before, after, err)
	}

	lt := svc.t.(*transport.Local)
	tr := &failingRunTransport{Transport: lt, fail: func(args []string) error {
		if hasArg(args, "show") {
			return errors.New("ssh: connection closed")
		}
		return nil
	}}
	svc2 := New(tr)
	svc2.prefix, svc2.prefixKnown = svc.prefix, svc.prefixKnown
	if _, _, err := svc2.CommitTextPair(ctx, head, "main.go"); err == nil || !strings.Contains(err.Error(), "connection closed") {
		t.Fatalf("CommitTextPair transport error = %v, want surfaced", err)
	}

	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := svc.CommitTextPair(cctx, head, "main.go"); !errors.Is(err, context.Canceled) {
		t.Fatalf("CommitTextPair cancelled = %v, want context.Canceled", err)
	}
}
