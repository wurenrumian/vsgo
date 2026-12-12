package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/gitsvc"
	"vsgo/internal/lsp"
	"vsgo/internal/transport"
)

func TestSSHDiagClassifyCategories(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"cancelled", fmt.Errorf("ssh: dial h:22: %w", context.Canceled), "cancelled"},
		{"deadline", context.DeadlineExceeded, "cancelled"},
		{"unknown hostkey", &transport.UnknownHostKeyError{Addr: "h:22", Fingerprint: "SHA256:x"}, "hostkey"},
		{"mismatch hostkey", &transport.HostKeyMismatchError{Addr: "h:22"}, "hostkey"},
		{"hostkey text", errors.New("ssh: unknown host key for h:22: not in known_hosts"), "hostkey"},
		{"auth", errors.New("ssh: dial h:22: ssh: unable to authenticate against any of the methods available"), "auth"},
		{"auth permission", errors.New("ssh: handshake: permission denied"), "auth"},
		{"sftp", errors.New("ssh: sftp: EOF"), "sftp"},
		{"root getwd", errors.New("ssh: getwd: failure"), "root"},
		{"network refused", errors.New("ssh: dial 1.2.3.4:22: dial tcp 1.2.3.4:22: connect: connection refused"), "network"},
		{"network timeout", errors.New("dial tcp 1.2.3.4:22: i/o timeout"), "network"},
		{"fallback", errors.New("unexpected EOF"), "network"},
	}
	for _, c := range cases {
		if got := classifySSHError(c.err); got != c.want {
			t.Errorf("%s: classify = %q, want %q", c.name, got, c.want)
		}
	}
	if got := classifySSHError(nil); got != "" {
		t.Errorf("nil classify = %q, want empty", got)
	}
}

func TestOpDiagFormatSummaryAndCopyDetail(t *testing.T) {
	start := time.Unix(1_700_000_000, 0)
	end := start.Add(12 * time.Millisecond)
	err := errors.New("exit status 1\nfatal: unable to create index.lock\nsecond line")
	summary, detail, cancelled := formatOpError("git status", "exec", start, end, err)
	if cancelled {
		t.Fatal("multiline git error marked cancelled")
	}
	if summary != "git status: exec: exit status 1 (12ms)" {
		t.Fatalf("summary = %q", summary)
	}
	if strings.Contains(summary, "fatal") {
		t.Fatalf("summary leaks detail: %q", summary)
	}
	if !strings.Contains(detail, "fatal: unable to create index.lock") {
		t.Fatalf("detail = %q", detail)
	}

	cs, _, cc := formatOpError("ssh dial", "cancelled", start, end, context.Canceled)
	if !cc || cs != "ssh dial: cancelled: context canceled (12ms)" {
		t.Fatalf("cancelled summary = %q cc=%v", cs, cc)
	}
	cs, _, cc = formatOpError("git fetch", "exec", start, end, context.Canceled)
	if !cc || cs != "git fetch: exec: cancelled: context canceled (12ms)" {
		t.Fatalf("git cancelled summary = %q cc=%v", cs, cc)
	}

	e := errorEntry{At: start, Msg: summary, Detail: detail}
	cp := formatErrorEntry(e)
	wantPrefix := start.Format("15:04:05") + " git status: exec: exit status 1 (12ms)"
	if !strings.HasPrefix(cp, wantPrefix) {
		t.Fatalf("copy = %q, want prefix %q", cp, wantPrefix)
	}
	if !strings.Contains(cp, "\nfatal: unable to create index.lock") {
		t.Fatalf("copy missing detail: %q", cp)
	}
	plain := formatErrorEntry(errorEntry{At: start, Msg: "boom"})
	if plain != start.Format("15:04:05")+" boom" {
		t.Fatalf("plain copy = %q", plain)
	}
}

func TestDiagRecordSuccessAndDedup(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	start := time.Now().Add(-5 * time.Millisecond)
	a.recordOpSuccess("git status", start)
	if a.errorCount() != 0 {
		t.Fatalf("success recorded %d errors", a.errorCount())
	}
	if s, f := a.opDiagCounts(); s != 1 || f != 0 {
		t.Fatalf("counts = %d/%d, want 1/0", s, f)
	}

	if !a.recordOpError("git fetch", "exec", start, context.Canceled) {
		t.Fatal("first cancelled not recorded")
	}
	if a.recordOpError("git fetch", "exec", start, context.Canceled) {
		t.Fatal("duplicate cancelled recorded")
	}
	if a.errorCount() != 1 || !strings.Contains(a.errorEntries.Peek()[0].Msg, "cancelled") {
		t.Fatalf("entries = %+v", a.errorEntries.Peek())
	}

	if !a.recordOpErrorLimited("git status", "exec", start, errors.New("fatal: lock")) {
		t.Fatal("first limited not recorded")
	}
	if a.recordOpErrorLimited("git status", "exec", start, errors.New("fatal: other")) {
		t.Fatal("limited repeat recorded")
	}
	if a.errorCount() != 2 {
		t.Fatalf("errorCount = %d, want 2", a.errorCount())
	}
	if s, f := a.opDiagCounts(); s != 1 || f != 2 {
		t.Fatalf("counts = %d/%d, want 1/2", s, f)
	}
	if rec := a.opDiagRecent(); len(rec) != 3 || rec[0].Stage != "ok" {
		t.Fatalf("recent = %+v", rec)
	}
}

func TestLSPDiagClassifyCategories(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{context.DeadlineExceeded, "timeout"},
		{fmt.Errorf("call: %w", context.DeadlineExceeded), "timeout"},
		{context.Canceled, "cancelled"},
		{lsp.ErrUnsupportedNavigation, "unsupported"},
		{errors.New("jsonrpc error -32601: method not found"), "unsupported"},
		{errors.New("request timed out"), "timeout"},
		{errors.New("exec: gopls: pipe closed"), "exec"},
	}
	for _, c := range cases {
		if got := classifyLSPError(c.err); got != c.want {
			t.Errorf("classifyLSPError(%v) = %q, want %q", c.err, got, c.want)
		}
	}
	if got := classifyLSPError(nil); got != "" {
		t.Errorf("nil classify = %q, want empty", got)
	}
}

func TestLSPDiagRecordTimeoutSummaryDetailAndLimit(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	start := time.Now().Add(-1500 * time.Millisecond)
	err := fmt.Errorf("textDocument/hover: %w\nserver stack line", context.DeadlineExceeded)
	if !a.recordLSPError("hover", start, err) {
		t.Fatal("first timeout not recorded")
	}
	if a.recordLSPError("hover", start, err) {
		t.Fatal("repeat timeout recorded within suppress window")
	}
	if a.errorCount() != 1 {
		t.Fatalf("errorCount = %d, want 1", a.errorCount())
	}
	e := a.errorEntries.Peek()[0]
	if !strings.HasPrefix(e.Msg, "lsp hover: timeout: textDocument/hover: context deadline exceeded (") || !strings.HasSuffix(e.Msg, ")") {
		t.Fatalf("summary = %q", e.Msg)
	}
	if cp := formatErrorEntry(e); !strings.Contains(cp, "\nserver stack line") {
		t.Fatalf("copy missing detail: %q", cp)
	}
	rec := a.opDiagRecent()
	if len(rec) != 1 || rec[0].Op != "lsp hover" || rec[0].Category != "timeout" || rec[0].Cancelled {
		t.Fatalf("recent = %+v", rec)
	}
}

func TestSearchDiagCancelledLimitedAndSuccessRecent(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	start := time.Now().Add(-5 * time.Millisecond)
	if !a.recordOpErrorLimited("search", "stream", start, context.Canceled) {
		t.Fatal("first cancelled search not recorded")
	}
	if a.recordOpErrorLimited("search", "stream", start, context.Canceled) {
		t.Fatal("repeat cancelled search recorded within suppress window")
	}
	if a.errorCount() != 1 || !strings.HasPrefix(a.errorEntries.Peek()[0].Msg, "search: stream: cancelled:") {
		t.Fatalf("entries = %+v", a.errorEntries.Peek())
	}
	a.recordOpSuccessStage("search", "done", start, 3*time.Millisecond)
	if a.errorCount() != 1 {
		t.Fatalf("success entered error center: %+v", a.errorEntries.Peek())
	}
	rec := a.opDiagRecent()
	last := rec[len(rec)-1]
	if last.Op != "search" || last.Stage != "done" || last.First != 3*time.Millisecond {
		t.Fatalf("recent last = %+v", last)
	}
}

// diagFailTransport fails git runs with a multiline error.
type diagFailTransport struct{ transport.Transport }

func (d *diagFailTransport) Run(ctx context.Context, dirRel, name string, args ...string) ([]byte, error) {
	if name == "git" && strings.Contains(strings.Join(args, " "), "status") {
		return nil, errors.New("exit status 1\nfatal: diag status exploded")
	}
	return d.Transport.Run(ctx, dirRel, name, args...)
}

func TestGitStatusDiagFailureRecordsSummary(t *testing.T) {
	a, tt := openGitFixture(t)
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		return st != nil && !st.NotRepo && st.Branch != ""
	}) {
		t.Fatalf("git status never loaded: %+v", a.gitState.status.Peek())
	}
	a.clearErrors()
	a.git = gitsvc.New(&diagFailTransport{Transport: a.proj.T})
	a.refreshGit()
	if !pollUntil(tt, func() bool { return a.errorCount() == 1 }) {
		t.Fatalf("no diag entry; entries=%+v", a.errorEntries.Peek())
	}
	e := a.errorEntries.Peek()[0]
	if !strings.HasPrefix(e.Msg, "git status: exec: exit status 1 (") || !strings.HasSuffix(e.Msg, ")") {
		t.Fatalf("summary = %q", e.Msg)
	}
	if strings.Contains(e.Msg, "diag status exploded") {
		t.Fatalf("summary leaks stderr: %q", e.Msg)
	}
	cp := formatErrorEntry(e)
	if !strings.Contains(cp, "git status: exec:") || !strings.Contains(cp, "fatal: diag status exploded") {
		t.Fatalf("copy = %q", cp)
	}

	// Repeat poll is rate-limited: still one entry.
	a.refreshGit()
	tt.Advance(300 * time.Millisecond)
	if a.errorCount() != 1 {
		t.Fatalf("repeat refresh recorded %d entries, want 1", a.errorCount())
	}

	// Normal status again: no new entry.
	a.clearErrors()
	a.git = gitsvc.New(a.proj.T)
	a.refreshGit()
	tt.Advance(400 * time.Millisecond)
	if a.errorCount() != 0 {
		t.Fatalf("healthy refresh recorded %+v", a.errorEntries.Peek())
	}
}

// diagBlockTransport blocks git status until ctx is done.
type diagBlockTransport struct {
	transport.Transport
	entered chan struct{}
}

func (d *diagBlockTransport) Run(ctx context.Context, dirRel, name string, args ...string) ([]byte, error) {
	if name == "git" && strings.Contains(strings.Join(args, " "), "status") {
		select {
		case d.entered <- struct{}{}:
		default:
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return d.Transport.Run(ctx, dirRel, name, args...)
}

func TestGitStatusDiagCancelledRecordedOnce(t *testing.T) {
	a, tt := openGitFixture(t)
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		return st != nil && !st.NotRepo && st.Branch != ""
	}) {
		t.Fatalf("git status never loaded: %+v", a.gitState.status.Peek())
	}
	a.clearErrors()
	bt := &diagBlockTransport{Transport: a.proj.T, entered: make(chan struct{}, 1)}
	a.git = gitsvc.New(bt)
	a.refreshGit()
	select {
	case <-bt.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("blocking status never entered")
	}
	a.cancelRoot()
	if !pollUntil(tt, func() bool { return a.errorCount() >= 1 }) {
		t.Fatalf("cancelled refresh not recorded; entries=%+v", a.errorEntries.Peek())
	}
	e := a.errorEntries.Peek()[0]
	if !strings.HasPrefix(e.Msg, "git status: exec: cancelled: context canceled (") && !strings.HasPrefix(e.Msg, "git status: cancelled:") {
		t.Fatalf("cancelled summary = %q", e.Msg)
	}
	tt.Advance(200 * time.Millisecond)
	if a.errorCount() != 1 {
		t.Fatalf("cancelled refresh spam: %d entries", a.errorCount())
	}
}

func TestSSHDiagDialCancelledRecorded(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(100 * time.Millisecond)

	started := make(chan struct{}, 1)
	a.dialTransportCtx = func(ctx context.Context, cfg transport.SSHConfig) (transport.Transport, error) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	errCh := make(chan error, 1)
	a.dialSSHHandled(transport.SSHConfig{Host: "example.com", User: "wuren"},
		func(tr transport.Transport) { _ = tr.Close() },
		func(err error) { errCh <- err })
	if !pollUntil(tt, func() bool {
		select {
		case <-started:
			return true
		default:
			return false
		}
	}) {
		t.Fatal("dial never started")
	}
	a.cancelRoot()
	var dialErr error
	if !pollUntil(tt, func() bool {
		select {
		case dialErr = <-errCh:
			return true
		default:
			return false
		}
	}) {
		t.Fatal("onError never fired")
	}
	if !errors.Is(dialErr, context.Canceled) {
		t.Fatalf("dial err = %v, want context.Canceled", dialErr)
	}
	if !pollUntil(tt, func() bool { return a.errorCount() >= 1 }) {
		t.Fatalf("cancelled dial not recorded; entries=%+v", a.errorEntries.Peek())
	}
	e := a.errorEntries.Peek()[0]
	if !strings.HasPrefix(e.Msg, "ssh dial: cancelled: context canceled (") {
		t.Fatalf("ssh cancelled summary = %q", e.Msg)
	}
	cp := formatErrorEntry(e)
	if !strings.Contains(cp, "ssh dial: cancelled:") || !strings.Contains(cp, "context canceled") {
		t.Fatalf("ssh copy = %q", cp)
	}
}

func TestSSHDiagDialSuccessNoEntry(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(100 * time.Millisecond)
	lt, err := transport.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a.dialTransportCtx = func(ctx context.Context, cfg transport.SSHConfig) (transport.Transport, error) {
		return lt, nil
	}
	okCh := make(chan transport.Transport, 1)
	a.dialSSHHandled(transport.SSHConfig{Host: "example.com", User: "wuren"},
		func(tr transport.Transport) { okCh <- tr },
		func(err error) { t.Errorf("unexpected dial error: %v", err) })
	var got transport.Transport
	if !pollUntil(tt, func() bool {
		select {
		case got = <-okCh:
			return true
		default:
			return false
		}
	}) {
		t.Fatal("onSuccess never fired")
	}
	_ = got.Close()
	tt.Advance(200 * time.Millisecond)
	if a.errorCount() != 0 {
		t.Fatalf("successful dial recorded %+v", a.errorEntries.Peek())
	}
	if s, _ := a.opDiagCounts(); s != 1 {
		t.Fatalf("successes = %d, want 1", s)
	}
}
