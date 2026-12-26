package gitsvc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"vsgo/internal/procutil"
	"vsgo/internal/transport"
)

// gitRun runs git in dir with a fixed identity, isolated from the
// user's global config, and returns stdout.
func gitRun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := procutil.NoWindow(exec.Command("git", append([]string{"-C", dir}, args...)...))
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=t@example.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func gitTry(dir string, args ...string) error {
	cmd := procutil.NoWindow(exec.Command("git", append([]string{"-C", dir}, args...)...))
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=t@example.com")
	return cmd.Run()
}

// opsRepoTemplate is built once per test binary: the init/config/
// add/commit exec chain dominated gitsvc fixture setup when every
// test rebuilt its repo from scratch. Each test gets a CopyFS copy,
// so mutations never leak between tests (same pattern as the app
// package's git fixture template).
var opsRepoTemplate = sync.OnceValues(buildOpsRepoTemplate)

// templateDirs records the per-binary fixture template so TestMain can
// remove it when the binary exits instead of leaking temp dirs.
var (
	templateDirsMu sync.Mutex
	templateDirs   []string
)

func registerTemplateDir(dir string) string {
	templateDirsMu.Lock()
	templateDirs = append(templateDirs, dir)
	templateDirsMu.Unlock()
	return dir
}

func TestMain(m *testing.M) {
	code := m.Run()
	templateDirsMu.Lock()
	dirs := templateDirs
	templateDirs = nil
	templateDirsMu.Unlock()
	for _, d := range dirs {
		_ = os.RemoveAll(d)
	}
	os.Exit(code)
}

func buildOpsRepoTemplate() (string, error) {
	dir, err := os.MkdirTemp("", "vsgo-gitsvc-template-*")
	if err != nil {
		return "", err
	}
	registerTemplateDir(dir)
	run := func(args ...string) error {
		cmd := procutil.NoWindow(exec.Command("git", append([]string{"-C", dir}, args...)...))
		cmd.Env = append(os.Environ(),
			"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
			"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=t@example.com",
			"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=t@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("git %v: %w\n%s", args, err, out)
		}
		return nil
	}
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"config", "user.email", "t@example.com"},
		{"config", "user.name", "Test"},
		{"config", "core.autocrlf", "false"},
		// No detached auto-maintenance: its transient lock file
		// vanishes mid-CopyFS and fails the copy (the app fixture
		// hit the same flake). Persisted into every copy.
		{"config", "gc.auto", "0"},
		{"config", "maintenance.auto", "false"},
	} {
		if err := run(args...); err != nil {
			return "", err
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n"), 0o644); err != nil {
		return "", err
	}
	if err := run("add", "."); err != nil {
		return "", err
	}
	if err := run("commit", "-qm", "init"); err != nil {
		return "", err
	}
	return dir, nil
}

// newOpsRepo makes a committed local repository and a Service for it.
func newOpsRepo(t *testing.T) (*Service, string) {
	t.Helper()
	tpl, err := opsRepoTemplate()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(tpl)); err != nil {
		t.Fatal(err)
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	return New(lt), dir
}

func TestBranchesAndCheckout(t *testing.T) {
	svc, dir := newOpsRepo(t)
	gitRun(t, dir, "branch", "feature")
	ctx := context.Background()

	bs, err := svc.Branches(ctx)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]Branch{}
	for _, b := range bs {
		byName[b.Name] = b
	}
	if b, ok := byName["main"]; !ok || !b.Current || b.Remote {
		t.Fatalf("main branch = %+v ok=%v; all=%+v", b, ok, bs)
	}
	if b, ok := byName["feature"]; !ok || b.Current || b.Remote {
		t.Fatalf("feature branch = %+v ok=%v", b, ok)
	}

	if err := svc.Checkout(ctx, "feature"); err != nil {
		t.Fatal(err)
	}
	if st := svc.Refresh(ctx); st.Branch != "feature" {
		t.Fatalf("branch after checkout = %q, want feature", st.Branch)
	}
	if err := svc.Checkout(ctx, "no-such-branch"); err == nil {
		t.Fatal("checkout of a missing branch should fail")
	}
}

func TestLogParsesRealHistory(t *testing.T) {
	svc, dir := newOpsRepo(t)
	for _, name := range []string{"second", "third"} {
		if err := os.WriteFile(filepath.Join(dir, name+".txt"), []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
		gitRun(t, dir, "add", ".")
		gitRun(t, dir, "commit", "-qm", name+" commit")
	}
	cs, err := svc.Log(context.Background(), 2, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 2 {
		t.Fatalf("log = %+v, want 2", cs)
	}
	if cs[0].Subject != "third commit" || cs[1].Subject != "second commit" {
		t.Fatalf("order = %q, %q", cs[0].Subject, cs[1].Subject)
	}
	if len(cs[0].Date) != 10 || !strings.HasPrefix(cs[0].Hash, cs[0].Short) {
		t.Fatalf("commit fields = %+v", cs[0])
	}
	if cs[0].Author != "Test" {
		t.Errorf("author = %q", cs[0].Author)
	}
	stat, err := svc.ShowStat(context.Background(), cs[0].Hash)
	if err != nil {
		t.Fatalf("show --stat: %v", err)
	}
	for _, want := range []string{"third commit", "third.txt"} {
		if !strings.Contains(stat, want) {
			t.Errorf("show --stat missing %q:\n%s", want, stat)
		}
	}
}

func TestIgnoredPathsStayOutOfFiles(t *testing.T) {
	svc, dir := newOpsRepo(t)
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("build/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(t, dir, "add", ".gitignore")
	gitRun(t, dir, "commit", "-qm", "ignore build")
	if err := os.MkdirAll(filepath.Join(dir, "build"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "build", "out.bin"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	st := svc.Refresh(context.Background())
	if st.NotRepo {
		t.Fatal("repo not recognized")
	}
	if !st.Ignored["build"] {
		t.Errorf("Ignored = %v, want build", st.Ignored)
	}
	for p := range st.Files {
		if p == "build" || strings.HasPrefix(p, "build/") {
			t.Errorf("ignored path %q leaked into Files", p)
		}
	}
}

// syncFixture makes a repository with a bare origin and its main
// pushed with an upstream.
func syncFixture(t *testing.T) (*Service, string, string) {
	t.Helper()
	svc, dir := newOpsRepo(t)
	remote := t.TempDir()
	gitRun(t, remote, "init", "-q", "--bare", "-b", "main")
	gitRun(t, dir, "remote", "add", "origin", filepath.ToSlash(remote))
	gitRun(t, dir, "push", "-q", "-u", "origin", "main")
	return svc, dir, remote
}

func TestFetchPushPull(t *testing.T) {
	svc, dir, remote := syncFixture(t)
	ctx := context.Background()

	if err := svc.Fetch(ctx); err != nil {
		t.Fatalf("fetch: %v", err)
	}
	// A local commit reaches the remote with Push.
	if err := os.WriteFile(filepath.Join(dir, "local.txt"), []byte("l"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(t, dir, "add", ".")
	gitRun(t, dir, "commit", "-qm", "local")
	if err := svc.Push(ctx); err != nil {
		t.Fatalf("push: %v", err)
	}
	local := gitRun(t, dir, "rev-parse", "HEAD")
	if got := gitRun(t, remote, "rev-parse", "main"); got != local {
		t.Fatalf("remote main = %s, want %s", got, local)
	}

	// Another clone advances the remote; Pull fast-forwards us to it.
	other := t.TempDir()
	gitRun(t, other, "clone", "-q", filepath.ToSlash(remote), ".")
	gitRun(t, other, "config", "user.email", "t@example.com")
	gitRun(t, other, "config", "user.name", "Test")
	gitRun(t, other, "commit", "-q", "--allow-empty", "-m", "remote")
	gitRun(t, other, "push", "-q")
	remoteHead := gitRun(t, other, "rev-parse", "HEAD")
	if err := svc.Pull(ctx); err != nil {
		t.Fatalf("pull: %v", err)
	}
	if got := gitRun(t, dir, "rev-parse", "HEAD"); got != remoteHead {
		t.Fatalf("after pull HEAD = %s, want %s", got, remoteHead)
	}
}

func TestSyncErrorsAreDistinguishable(t *testing.T) {
	svc, dir := newOpsRepo(t)
	ctx := context.Background()
	if err := svc.Fetch(ctx); !errors.Is(err, ErrNoRemote) {
		t.Fatalf("fetch without remote = %v, want ErrNoRemote", err)
	}
	if err := svc.Push(ctx); !errors.Is(err, ErrNoRemote) {
		t.Fatalf("push without remote = %v, want ErrNoRemote", err)
	}
	if err := svc.Pull(ctx); !errors.Is(err, ErrNoRemote) {
		t.Fatalf("pull without remote = %v, want ErrNoRemote", err)
	}

	// A remote without an upstream: Fetch works, Push/Pull name the
	// missing upstream instead of guessing one.
	remote := t.TempDir()
	gitRun(t, remote, "init", "-q", "--bare", "-b", "main")
	gitRun(t, dir, "remote", "add", "origin", filepath.ToSlash(remote))
	if err := svc.Fetch(ctx); err != nil {
		t.Fatalf("fetch with remote: %v", err)
	}
	if err := svc.Push(ctx); !errors.Is(err, ErrNoUpstream) {
		t.Fatalf("push without upstream = %v, want ErrNoUpstream", err)
	}
	if err := svc.Pull(ctx); !errors.Is(err, ErrNoUpstream) {
		t.Fatalf("pull without upstream = %v, want ErrNoUpstream", err)
	}
	// Nothing was pushed behind the user's back.
	if err := gitTry(remote, "rev-parse", "--verify", "-q", "main"); err == nil {
		t.Fatal("push created main on the remote without an upstream")
	}
}

func TestCommitAmendReplacesHead(t *testing.T) {
	svc, dir := newOpsRepo(t)
	ctx := context.Background()
	if err := svc.CommitAmend(ctx, "  "); err == nil {
		t.Fatal("CommitAmend with blank message succeeded")
	}
	if err := os.WriteFile(filepath.Join(dir, "extra.txt"), []byte("extra"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := svc.Stage(ctx, "extra.txt"); err != nil {
		t.Fatalf("Stage: %v", err)
	}
	if err := svc.CommitAmend(ctx, "amended"); err != nil {
		t.Fatalf("CommitAmend: %v", err)
	}
	cs, err := svc.Log(ctx, 5, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 1 || cs[0].Subject != "amended" {
		t.Fatalf("log = %+v, want one amended commit", cs)
	}
}

func TestUndoLastCommitKeepsChangesStaged(t *testing.T) {
	svc, dir := newOpsRepo(t)
	ctx := context.Background()
	if err := os.WriteFile(filepath.Join(dir, "second.txt"), []byte("second"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := svc.Stage(ctx, "second.txt"); err != nil {
		t.Fatalf("Stage: %v", err)
	}
	if err := svc.Commit(ctx, "second"); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	if err := svc.UndoLastCommit(ctx); err != nil {
		t.Fatalf("UndoLastCommit: %v", err)
	}
	cs, err := svc.Log(ctx, 5, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 1 || cs[0].Subject != "init" {
		t.Fatalf("log = %+v, want only init", cs)
	}
	st := svc.Refresh(ctx)
	f, ok := st.Files["second.txt"]
	if !ok || f.Staged == ' ' || f.Staged == '.' || f.Staged == 0 {
		t.Fatalf("second.txt status = %+v ok=%v, want staged", f, ok)
	}
	body, err := os.ReadFile(filepath.Join(dir, "second.txt"))
	if err != nil || string(body) != "second" {
		t.Fatalf("worktree second.txt = %q, %v", body, err)
	}

	svc1, _ := newOpsRepo(t)
	if err := svc1.UndoLastCommit(ctx); err == nil {
		t.Fatal("UndoLastCommit on single-commit repo succeeded")
	}
}
