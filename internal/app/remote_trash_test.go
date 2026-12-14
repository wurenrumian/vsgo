package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"vsgo/internal/bg"
	"vsgo/internal/transport"
	"vsgo/internal/workspace"
)

// fakeTrashTransport stands in for a remote SSH transport: the
// embedded Local only backs listing/stat plumbing, while trash
// execution is recorded here and never reaches the OS.
type fakeTrashTransport struct {
	transport.Transport
	tools     map[string]bool
	failTools map[string]bool
	failRels  map[string]bool
	failOut   string

	mu      sync.Mutex
	runs    []fakeTrashRun
	present map[string]bool
	removes int
}

type fakeTrashRun struct {
	dir  string
	name string
	args []string
}

func newFakeTrashTransport(inner transport.Transport) *fakeTrashTransport {
	return &fakeTrashTransport{
		Transport: inner,
		tools:     map[string]bool{},
		failTools: map[string]bool{},
		failRels:  map[string]bool{},
		present:   map[string]bool{},
	}
}

func (f *fakeTrashTransport) RootAbs() string { return "/remote/proj" }

func (f *fakeTrashTransport) RelToAbs(rel string) string {
	if rel == "." || rel == "" {
		return "/remote/proj"
	}
	return "/remote/proj/" + rel
}

func (f *fakeTrashTransport) LookPath(name string) bool { return f.tools[name] }

func (f *fakeTrashTransport) Run(ctx context.Context, dirRel, name string, args ...string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.runs = append(f.runs, fakeTrashRun{dir: dirRel, name: name, args: append([]string{}, args...)})
	rel := ""
	if len(args) > 0 {
		rel = strings.TrimPrefix(args[len(args)-1], "/remote/proj/")
	}
	if f.failTools[name] || f.failRels[rel] {
		out := f.failOut
		if out == "" {
			out = "boom"
		}
		return []byte(out), errors.New("exit status 1")
	}
	delete(f.present, rel)
	return nil, nil
}

func (f *fakeTrashTransport) Remove(ctx context.Context, rel string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removes++
	delete(f.present, rel)
	return nil
}

func (f *fakeTrashTransport) runCalls() []fakeTrashRun {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakeTrashRun{}, f.runs...)
}

func (f *fakeTrashTransport) removeCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.removes
}

func (f *fakeTrashTransport) has(rel string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.present[rel]
}

func localInner(t *testing.T) transport.Transport {
	t.Helper()
	lt, err := transport.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return lt
}

func TestRemoteTrashFallsBackToTrashPut(t *testing.T) {
	f := newFakeTrashTransport(localInner(t))
	f.tools["trash-put"] = true
	f.present["sub/x.txt"] = true

	if err := remoteTrash(context.Background(), f, "sub/x.txt", false); err != nil {
		t.Fatalf("remoteTrash = %v, want nil", err)
	}
	runs := f.runCalls()
	if len(runs) != 1 || runs[0].name != "trash-put" {
		t.Fatalf("runs = %+v, want only trash-put", runs)
	}
	if runs[0].dir != "." {
		t.Fatalf("run dir = %q, want .", runs[0].dir)
	}
	if got := strings.Join(runs[0].args, " "); got != "-- /remote/proj/sub/x.txt" {
		t.Fatalf("trash-put args = %q, want -- /remote/proj/sub/x.txt", got)
	}
	if f.has("sub/x.txt") {
		t.Fatal("trashed file must leave the present set")
	}
}

func TestRemoteTrashUnavailableWithoutTools(t *testing.T) {
	f := newFakeTrashTransport(localInner(t))
	f.present["x.txt"] = true

	err := remoteTrash(context.Background(), f, "x.txt", false)
	if !errors.Is(err, errRemoteTrashUnavailable) {
		t.Fatalf("remoteTrash err = %v, want errRemoteTrashUnavailable", err)
	}
	if len(f.runCalls()) != 0 {
		t.Fatalf("runs = %+v, want none without tools", f.runCalls())
	}
	if !f.has("x.txt") {
		t.Fatal("unavailable trash must keep the file")
	}
}

func TestRemoteTrashToolFailureIsNotUnavailable(t *testing.T) {
	f := newFakeTrashTransport(localInner(t))
	f.tools["gio"] = true
	f.tools["trash-put"] = true
	f.failTools["gio"] = true
	f.failTools["trash-put"] = true
	f.failOut = "no dbus session"
	f.present["x.txt"] = true

	err := remoteTrash(context.Background(), f, "x.txt", false)
	if err == nil {
		t.Fatal("remoteTrash = nil, want joined tool failures")
	}
	if errors.Is(err, errRemoteTrashUnavailable) {
		t.Fatalf("tool failure err = %v, must not wrap unavailable", err)
	}
	for _, want := range []string{"gio", "trash-put", "no dbus session"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("err = %q, want mention of %q", err.Error(), want)
		}
	}
	if len(f.runCalls()) != 2 {
		t.Fatalf("runs = %+v, want gio then trash-put", f.runCalls())
	}
	if !f.has("x.txt") {
		t.Fatal("failed trash must keep the file")
	}
}

func stubRemoteConfirm(t *testing.T, answer *bool) (*string, *atomic.Int32) {
	t.Helper()
	orig := confirmPermanentDelete
	t.Cleanup(func() { confirmPermanentDelete = orig })
	msg := new(string)
	calls := new(atomic.Int32)
	confirmPermanentDelete = func(a *App, message string) bool {
		calls.Add(1)
		*msg = message
		return *answer
	}
	return msg, calls
}

func TestRemoteTrashSingleDeleteSuccess(t *testing.T) {
	a, tt := newBundleTesterApp(t, 1200)
	dir := bundleProjDir(t, "alpha", map[string]string{"victim.txt": "x\n"})
	openBundleDir(t, a, dir)

	f := newFakeTrashTransport(a.proj.T)
	f.tools["gio"] = true
	f.present["victim.txt"] = true
	answer := false
	_, confirmCalls := stubRemoteConfirm(t, &answer)
	var restores atomic.Int32

	a.performDeleteCaptured(context.Background(), f, a.activeBundle, "victim.txt", false, false, false, func() { restores.Add(1) })
	tt.Advance(100 * time.Millisecond)

	runs := f.runCalls()
	if len(runs) != 1 || runs[0].name != "gio" {
		t.Fatalf("runs = %+v, want one gio call", runs)
	}
	if got := strings.Join(runs[0].args, " "); got != "trash -- /remote/proj/victim.txt" {
		t.Fatalf("gio args = %q, want trash -- /remote/proj/victim.txt", got)
	}
	if f.removeCount() != 0 {
		t.Fatalf("Remove called %d times, want 0 on trash success", f.removeCount())
	}
	if confirmCalls.Load() != 0 {
		t.Fatalf("confirmPermanentDelete called %d times, want 0", confirmCalls.Load())
	}
	if f.has("victim.txt") {
		t.Fatal("file must leave the present set after successful trash")
	}
	if restores.Load() != 0 {
		t.Fatalf("restore called %d times on success, want 0", restores.Load())
	}
}

func TestRemoteTrashSingleDeleteFailureDeclineAndConfirm(t *testing.T) {
	a, tt := newBundleTesterApp(t, 1200)
	dir := bundleProjDir(t, "alpha", map[string]string{"victim.txt": "x\n"})
	openBundleDir(t, a, dir)

	f := newFakeTrashTransport(a.proj.T)
	f.tools["gio"] = true
	f.failTools["gio"] = true
	f.failOut = "dbus unavailable"
	f.present["victim.txt"] = true

	answer := false
	confirmMsg, _ := stubRemoteConfirm(t, &answer)
	var toasts []string
	a.toast = func(msg string) { toasts = append(toasts, msg) }
	var restores atomic.Int32
	restore := func() { restores.Add(1) }

	a.performDeleteCaptured(context.Background(), f, a.activeBundle, "victim.txt", false, false, false, restore)
	tt.Advance(100 * time.Millisecond)

	if *confirmMsg != "Could not move victim.txt to the trash.\nDelete it permanently?" {
		t.Fatalf("confirm = %q, want trash-failure permanent prompt", *confirmMsg)
	}
	foundToast := false
	for _, m := range toasts {
		if strings.Contains(m, "Could not move victim.txt to the trash:") && strings.Contains(m, "dbus unavailable") {
			foundToast = true
		}
	}
	if !foundToast {
		t.Fatalf("toasts = %v, want trash-failure toast with tool output", toasts)
	}
	if f.removeCount() != 0 || !f.has("victim.txt") {
		t.Fatalf("declined fallback must keep the file (removes=%d has=%v)", f.removeCount(), f.has("victim.txt"))
	}
	if restores.Load() == 0 {
		t.Fatal("declined fallback must restore watches")
	}

	answer = true
	a.performDeleteCaptured(context.Background(), f, a.activeBundle, "victim.txt", false, false, false, restore)
	if !pollUntil(tt, func() bool { return f.removeCount() == 1 }) {
		t.Fatal("confirmed permanent delete should Remove once")
	}
	if f.has("victim.txt") {
		t.Fatal("confirmed permanent delete must drop the file")
	}
}

func TestRemoteTrashSingleDeleteUnavailableDeclineAndConfirm(t *testing.T) {
	a, tt := newBundleTesterApp(t, 1200)
	dir := bundleProjDir(t, "alpha", map[string]string{"victim.txt": "x\n"})
	openBundleDir(t, a, dir)

	f := newFakeTrashTransport(a.proj.T)
	f.present["victim.txt"] = true

	answer := false
	confirmMsg, _ := stubRemoteConfirm(t, &answer)
	var toasts []string
	a.toast = func(msg string) { toasts = append(toasts, msg) }
	var restores atomic.Int32
	restore := func() { restores.Add(1) }

	a.performDeleteCaptured(context.Background(), f, a.activeBundle, "victim.txt", false, false, false, restore)
	tt.Advance(100 * time.Millisecond)

	if *confirmMsg != "Remote trash is unavailable.\nDelete victim.txt permanently?" {
		t.Fatalf("confirm = %q, want unavailable permanent prompt", *confirmMsg)
	}
	for _, m := range toasts {
		if strings.Contains(m, "Could not move") {
			t.Fatalf("unavailable path must not toast a move failure: %v", toasts)
		}
	}
	if f.removeCount() != 0 || !f.has("victim.txt") {
		t.Fatalf("declined fallback must keep the file (removes=%d has=%v)", f.removeCount(), f.has("victim.txt"))
	}
	if restores.Load() == 0 {
		t.Fatal("declined fallback must restore watches")
	}

	answer = true
	a.performDeleteCaptured(context.Background(), f, a.activeBundle, "victim.txt", false, false, false, restore)
	if !pollUntil(tt, func() bool { return f.removeCount() == 1 }) {
		t.Fatal("confirmed permanent delete should Remove once")
	}
}

func TestRemoteTrashBatchFailureSummary(t *testing.T) {
	a, tt := newBundleTesterApp(t, 1200)
	dir := bundleProjDir(t, "alpha", map[string]string{"a.txt": "a\n", "b.txt": "b\n", "c.txt": "c\n"})
	base := bg.Running()
	openBundleDir(t, a, dir)
	if !pollUntil(tt, func() bool { return bg.Running() <= base }) {
		t.Fatalf("background prefetch still running before transport swap: %d > %d", bg.Running(), base)
	}

	f := newFakeTrashTransport(a.proj.T)
	f.tools["gio"] = true
	f.failRels["b.txt"] = true
	f.present["a.txt"] = true
	f.present["b.txt"] = true
	f.present["c.txt"] = true
	a.proj.T = f

	origDialog := a.confirmDialog
	t.Cleanup(func() { a.confirmDialog = origDialog })
	a.confirmDialog = func(string, string) bool { return true }
	var toasts []string
	a.toast = func(msg string) { toasts = append(toasts, msg) }

	a.deleteNodes([]workspace.Node{
		{Rel: "a.txt", Name: "a.txt"},
		{Rel: "b.txt", Name: "b.txt"},
		{Rel: "c.txt", Name: "c.txt"},
	})
	if !pollUntil(tt, func() bool {
		return strings.Contains(strings.Join(toasts, "\n"), "Deleted 2 of 3 items")
	}) {
		t.Fatalf("toasts = %v, want Deleted 2 of 3 summary", toasts)
	}
	summary := ""
	for _, m := range toasts {
		if strings.Contains(m, "Deleted 2 of 3 items") {
			summary = m
		}
	}
	if !strings.Contains(summary, "b.txt") {
		t.Fatalf("summary = %q, want failed item named", summary)
	}
	if f.has("a.txt") || f.has("c.txt") {
		t.Fatal("successful items must be trashed")
	}
	if !f.has("b.txt") {
		t.Fatal("failed item must stay put")
	}
	if f.removeCount() != 0 {
		t.Fatalf("Remove called %d times, want 0 in remote batch trash", f.removeCount())
	}
}

func TestRemoteTrashBatchUnavailableFallsBackToRemove(t *testing.T) {
	f := newFakeTrashTransport(localInner(t))
	f.present["x.txt"] = true

	if err := removeForDelete(context.Background(), f, "x.txt", false, false); err != nil {
		t.Fatalf("removeForDelete = %v, want nil via permanent fallback", err)
	}
	if f.removeCount() != 1 {
		t.Fatalf("Remove calls = %d, want 1 fallback", f.removeCount())
	}
	if f.has("x.txt") {
		t.Fatal("fallback remove must drop the file")
	}
}

func TestRemoteTrashBatchSuccessAndLocalRemove(t *testing.T) {
	f := newFakeTrashTransport(localInner(t))
	f.tools["gio"] = true
	f.present["x.txt"] = true
	if err := removeForDelete(context.Background(), f, "x.txt", false, false); err != nil {
		t.Fatalf("remote removeForDelete = %v, want nil", err)
	}
	if f.removeCount() != 0 || f.has("x.txt") {
		t.Fatalf("remote batch must trash, not remove (removes=%d has=%v)", f.removeCount(), f.has("x.txt"))
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "f.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := removeForDelete(context.Background(), lt, "f.txt", false, false); err != nil {
		t.Fatalf("local removeForDelete = %v, want nil", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "f.txt")); !os.IsNotExist(err) {
		t.Fatalf("local batch delete stat err = %v, want gone", err)
	}
}
