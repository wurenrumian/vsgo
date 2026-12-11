package gitsvc

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"vsgo/internal/transport"
)

// flakyTransport wraps a real transport and fails the first
// failStatus status runs and/or failTop rev-parse --show-toplevel
// runs with a transient lock-style error.
type flakyTransport struct {
	transport.Transport
	failStatus int
	failTop    int
}

func (f *flakyTransport) Run(ctx context.Context, dirRel, name string, args ...string) ([]byte, error) {
	joined := strings.Join(args, " ")
	if f.failStatus > 0 && strings.Contains(joined, "status") {
		f.failStatus--
		return nil, errors.New("fatal: Unable to create '.git/index.lock': File exists")
	}
	if f.failTop > 0 && strings.Contains(joined, "--show-toplevel") {
		f.failTop--
		return nil, errors.New("fatal: Unable to create '.git/index.lock': File exists")
	}
	return f.Transport.Run(ctx, dirRel, name, args...)
}

func flakySvcForDir(t *testing.T, dir string) (*Service, *flakyTransport) {
	t.Helper()
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	ft := &flakyTransport{Transport: lt}
	return New(ft), ft
}

// A transient status failure (index.lock contention) is Err, not
// NotRepo: Refresh must not report a healthy repo as gone.
func TestS2RefreshTransientErrorIsErrNotNotRepo(t *testing.T) {
	_, dir := newOpsRepo(t)
	svc, ft := flakySvcForDir(t, dir)
	ft.failStatus = 1
	ctx := context.Background()

	st := svc.Refresh(ctx)
	if st.Err == nil {
		t.Fatalf("transient failure: Err = nil, want the lock error (status=%+v)", st)
	}
	if st.NotRepo {
		t.Fatal("transient failure reported NotRepo=true")
	}
	if len(st.Files) != 0 {
		t.Fatalf("transient failure Files = %v, want empty", st.Files)
	}

	// The failure is exhausted: the next refresh succeeds normally.
	st = svc.Refresh(ctx)
	if st.Err != nil || st.NotRepo || st.Branch != "main" {
		t.Fatalf("retry refresh = %+v, want clean main status", st)
	}
}

// A genuine non-repository still reports NotRepo with no Err.
func TestS2RefreshGenuineNonRepo(t *testing.T) {
	dir := t.TempDir()
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	st := New(lt).Refresh(context.Background())
	if !st.NotRepo {
		t.Fatalf("non-repo: NotRepo = false (status=%+v), want true", st)
	}
	if st.Err != nil {
		t.Fatalf("non-repo: Err = %v, want nil", st.Err)
	}
}

// isNotRepoError is case-insensitive and matches git's phrasing only.
func TestS2IsNotRepoError(t *testing.T) {
	if !isNotRepoError(errors.New("fatal: NOT A GIT REPOSITORY (or any of the parent directories): .git")) {
		t.Error("uppercase not-a-repo phrasing not matched")
	}
	if isNotRepoError(errors.New("fatal: Unable to create '.git/index.lock': File exists")) {
		t.Error("lock contention misclassified as not-a-repo")
	}
	if isNotRepoError(nil) {
		t.Error("nil error matched")
	}
}

// A transient rev-parse failure must not latch the prefix: the next
// call retries and settles on the real subdir prefix.
func TestS2ProjectPrefixRecoversAfterTransientFailure(t *testing.T) {
	_, dir := newOpsRepo(t)
	sub := filepath.Join(dir, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	svc, ft := flakySvcForDir(t, sub)
	ft.failTop = 1
	ctx := context.Background()

	if got := svc.projectPrefix(ctx); got != "" || svc.prefixKnown {
		t.Fatalf("after transient failure: prefix=%q known=%v, want \"\"/false (retryable)", got, svc.prefixKnown)
	}
	if got := svc.projectPrefix(ctx); got != "sub" {
		t.Fatalf("retry: prefix = %q, want sub", got)
	}
	if !svc.prefixKnown {
		t.Fatal("successful rev-parse did not settle prefixKnown")
	}
	// Settled: no further rev-parse is needed even with failures armed.
	ft.failTop = 5
	if got := svc.projectPrefix(ctx); got != "sub" {
		t.Fatalf("cached: prefix = %q, want sub", got)
	}
}

// StageAll stages modifications and untracked files; UnstageAll
// returns them to the worktree side. Covers the unborn-HEAD edge
// (no commit yet) where restore --staged has no HEAD to use.
func TestS2StageAllUnstageAll(t *testing.T) {
	svc, dir := newOpsRepo(t)
	ctx := context.Background()
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\n// changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "new.txt"), []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := svc.StageAll(ctx); err != nil {
		t.Fatal(err)
	}
	st := svc.Refresh(ctx)
	if st.Files["main.go"].Staged != 'M' {
		t.Fatalf("after StageAll main.go = %+v, want staged M", st.Files["main.go"])
	}
	if st.Files["new.txt"].Staged != 'A' {
		t.Fatalf("after StageAll new.txt = %+v, want staged A", st.Files["new.txt"])
	}
	if err := svc.UnstageAll(ctx); err != nil {
		t.Fatal(err)
	}
	st = svc.Refresh(ctx)
	if f := st.Files["main.go"]; f.Staged == 'M' || f.Worktree != 'M' {
		t.Fatalf("after UnstageAll main.go = %+v, want unstaged/worktree M", f)
	}
	if f := st.Files["new.txt"]; !f.Untracked {
		t.Fatalf("after UnstageAll new.txt = %+v, want untracked again", f)
	}
}

func TestS2StageAllUnstageAllUnbornHead(t *testing.T) {
	dir := t.TempDir()
	gitRun(t, dir, "init", "-q", "-b", "main")
	gitRun(t, dir, "config", "user.email", "t@example.com")
	gitRun(t, dir, "config", "user.name", "Test")
	svc := newSvcForDir(t, dir)
	ctx := context.Background()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := svc.StageAll(ctx); err != nil {
		t.Fatal(err)
	}
	if st := svc.Refresh(ctx); st.Files["a.txt"].Staged != 'A' {
		t.Fatalf("unborn StageAll: %+v, want staged A", st.Files["a.txt"])
	}
	if err := svc.UnstageAll(ctx); err != nil {
		t.Fatal(err)
	}
	if st := svc.Refresh(ctx); !st.Files["a.txt"].Untracked {
		t.Fatalf("unborn UnstageAll: %+v, want untracked", st.Files["a.txt"])
	}
}

// A local hunk apply must not leave vsgo-hunk-*.patch debris in the
// worktree (the temp patch now lives outside the repo), and the
// hunk must actually stage.
func TestS2StageHunkLeavesNoPatchDebris(t *testing.T) {
	svc, dir := newOpsRepo(t)
	ctx := context.Background()
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\n// hunks\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	hs, err := svc.FileHunks(ctx, "main.go")
	if err != nil {
		t.Fatal(err)
	}
	if len(hs) == 0 {
		t.Fatal("no hunks for modified main.go")
	}
	if err := svc.StageHunk(ctx, "main.go", hs[0]); err != nil {
		t.Fatal(err)
	}
	var debris []string
	_ = filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err == nil && strings.HasPrefix(info.Name(), "vsgo-hunk-") {
			debris = append(debris, p)
		}
		return nil
	})
	if len(debris) > 0 {
		t.Fatalf("patch debris left in worktree: %v", debris)
	}
	if st := svc.Refresh(ctx); st.Files["main.go"].Staged != 'M' {
		t.Fatalf("after StageHunk main.go = %+v, want staged M", st.Files["main.go"])
	}
}

// Concurrent prefix readers/writers must not race on s.prefix
// (projectPrefix writes under prefixMu; toProject/toRepo/Refresh
// read via currentPrefix). Meaningful under `go test -race`.
func TestS2ProjectPrefixConcurrentAccess(t *testing.T) {
	_, dir := newOpsRepo(t)
	sub := filepath.Join(dir, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "f.txt"), []byte("f\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	svc := newSvcForDir(t, sub)
	ctx := context.Background()
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 10 {
				_ = svc.projectPrefix(ctx)
				_, _ = svc.toProject("sub/f.txt")
				_ = svc.toRepo("f.txt")
				_ = svc.Refresh(ctx)
			}
		}()
	}
	wg.Wait()
	if got := svc.projectPrefix(ctx); got != "sub" {
		t.Fatalf("prefix = %q, want sub", got)
	}
}
