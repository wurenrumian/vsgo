package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/lsp"
	"vsgo/internal/transport"
)

type remoteIOTestGate struct {
	rel     string
	blocked atomic.Bool
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (g *remoteIOTestGate) arm() {
	if g.entered == nil {
		g.entered = make(chan struct{})
		g.release = make(chan struct{})
	}
	g.blocked.Store(true)
}

func (g *remoteIOTestGate) block(ctx context.Context, rel string) error {
	if !g.blocked.Load() || rel != g.rel {
		return nil
	}
	g.once.Do(func() { close(g.entered) })
	select {
	case <-g.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

type remoteIOTestTransport struct {
	transport.Transport
	gate *remoteIOTestGate
}

func (t *remoteIOTestTransport) Read(ctx context.Context, rel string) ([]byte, error) {
	if t.gate != nil {
		if err := t.gate.block(ctx, rel); err != nil {
			return nil, err
		}
	}
	return t.Transport.Read(ctx, rel)
}

func waitEntered(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

func TestRemoteFolderPrefWriteDoesNotBlockUI(t *testing.T) {
	dir := tempDirRetry(t)
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	gate := &remoteIOTestGate{rel: folderSettingsRel}
	wrapped := &remoteIOTestTransport{Transport: lt, gate: gate}
	_ = tempSettingsFile(t)
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(wrapped)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)
	if !pollUntil(tt, func() bool { return a.bufs != nil }) {
		t.Fatal("project never opened")
	}

	gate.arm()
	done := make(chan error, 1)
	go func() { done <- a.setFolderPref("columnGuides", json.RawMessage(`[80]`)) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("setFolderPref returned early error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("setFolderPref blocked the UI thread on folder settings Read")
	}
	waitEntered(t, gate.entered, "background folder settings read")
	if a.folderHas("columnGuides") {
		t.Fatal("folder pref applied before its disk write finished")
	}
	close(gate.release)
	if !pollUntil(tt, func() bool { return a.folderHas("columnGuides") }) {
		t.Fatal("folder pref never landed after the write finished")
	}
	data, err := os.ReadFile(filepath.Join(dir, ".vsgo", "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	if _, ok := m["columnGuides"]; !ok {
		t.Fatalf("columnGuides missing from folder settings: %s", data)
	}
}

func TestSCMOpenDiffPreviewDoesNotBlockUI(t *testing.T) {
	dir := writeGitFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	gate := &remoteIOTestGate{rel: "main.go"}
	gate.arm()
	wrapped := &remoteIOTestTransport{Transport: lt, gate: gate}
	_ = tempSettingsFile(t)
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(wrapped)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)
	if !pollUntil(tt, func() bool { return a.bufs != nil }) {
		t.Fatal("project never opened")
	}

	called := make(chan struct{})
	go func() {
		a.openDiffPreview("main.go")
		close(called)
	}()
	select {
	case <-called:
	case <-time.After(2 * time.Second):
		t.Fatal("openDiffPreview blocked the UI thread on remote file Read")
	}
	waitEntered(t, gate.entered, "background main.go read")
	if _, ok := a.bufs.Get("main.go"); ok {
		t.Fatal("main.go opened synchronously before the background read finished")
	}
	close(gate.release)
	if !pollUntilFor(tt, 10*time.Second, func() bool {
		if _, ok := a.bufs.Get("main.go"); !ok {
			return false
		}
		g := a.focusedGroupPeek()
		return g != nil && g.hasTab(diffGroupTab("main.go").ID)
	}) {
		t.Fatalf("main.go/diff never landed after release: previewRel=%q", a.previewRel)
	}
}

func TestRemoteReconnectPrefetchDoesNotBlockUI(t *testing.T) {
	dir := tempDirRetry(t)
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	gate := &remoteIOTestGate{rel: "a.txt"}
	a, _ := newRemoteTestApp(t)
	a.reconnectBackoff = fastBackoff(5 * time.Millisecond)
	a.dialTransport = func(cfg transport.SSHConfig) (transport.Transport, error) {
		lt, err := transport.NewLocal(cfg.Root)
		if err != nil {
			return nil, err
		}
		return &remoteIOTestTransport{Transport: lt, gate: gate}, nil
	}
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(100 * time.Millisecond)
	connectForAutoReconnectTest(t, a, tt, transport.SSHConfig{Host: "rumian", User: "wuren", Root: dir})
	a.openRel("a.txt", nil, false)
	d, ok := a.bufs.Get("a.txt")
	if !ok {
		t.Fatal("a.txt not open")
	}
	d.Buffer.Set("draft")
	oldBufs := a.bufs

	gate.arm()
	a.remoteDisconnect()
	a.remoteReconnect()

	stop := make(chan struct{})
	pumped := make(chan struct{})
	go func() {
		defer close(pumped)
		for {
			select {
			case <-stop:
				return
			default:
			}
			tt.Advance(30 * time.Millisecond)
			time.Sleep(10 * time.Millisecond)
		}
	}()
	waitEntered(t, gate.entered, "reconnect document prefetch")
	close(stop)
	select {
	case <-pumped:
	case <-time.After(2 * time.Second):
		close(gate.release)
		<-pumped
		t.Fatal("UI thread blocked while reconnect document prefetch waited on Read")
	}
	if got := a.remoteState.Peek(); got == remoteStateConnected {
		t.Fatalf("remoteState = %q before prefetch finished, want reconnecting", got)
	}
	close(gate.release)
	if !pollUntilFor(tt, 10*time.Second, func() bool {
		if a.remoteState.Peek() != remoteStateConnected || a.bufs == oldBufs {
			return false
		}
		got, ok := a.bufs.Get("a.txt")
		return ok && got.Buffer.String() == "draft" && got.Buffer.Modified()
	}) {
		t.Fatalf("reconnect restore never settled: state=%q bufsSwapped=%v", a.remoteState.Peek(), a.bufs != oldBufs)
	}
}

func TestPrefetchRemoteRestoreRecreatesDeletedDirty(t *testing.T) {
	dir := tempDirRetry(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	docs := []remoteDocSnapshot{{Rel: "a.txt", Text: "precious", Modified: true}}
	fetches := prefetchRemoteRestore(context.Background(), lt, docs)
	if len(fetches) != 1 || !fetches[0].have || !fetches[0].recreated || fetches[0].errMsg != "" {
		t.Fatalf("fetches = %+v, want recreated doc", fetches)
	}
	data, err := os.ReadFile(filepath.Join(dir, "a.txt"))
	if err != nil || string(data) != "precious" {
		t.Fatalf("recreated file = %q err=%v, want precious", data, err)
	}
}

func TestApplyEditsPreloadsRemoteTargetOffUI(t *testing.T) {
	dir := tempDirRetry(t)
	if err := os.WriteFile(filepath.Join(dir, "b.txt"), []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	gate := &remoteIOTestGate{rel: "b.txt"}
	gate.arm()
	wrapped := &remoteIOTestTransport{Transport: lt, gate: gate}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(wrapped)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)
	if !pollUntil(tt, func() bool { return a.bufs != nil }) {
		t.Fatal("project never opened")
	}
	edits := []lsp.Edit{{
		URI: wrapped.RelURI("b.txt"), StartLine: 0, StartChar: 0, EndLine: 0, EndChar: 3, NewText: "new",
	}}
	applied := make(chan struct{})
	callDone := make(chan struct{})
	go func() {
		a.applyEditsThen(edits, func() { close(applied) })
		close(callDone)
	}()
	select {
	case <-callDone:
	case <-time.After(2 * time.Second):
		t.Fatal("applyEditsThen blocked on remote Read")
	}
	waitEntered(t, gate.entered, "background applyEdits read")
	select {
	case <-applied:
		t.Fatal("edits applied before remote target read finished")
	default:
	}
	if _, open := a.bufs.Get("b.txt"); open {
		t.Fatal("b.txt opened synchronously before its read finished")
	}
	close(gate.release)
	if !pollUntil(tt, func() bool {
		select {
		case <-applied:
			return true
		default:
			return false
		}
	}) {
		t.Fatal("applyEditsThen never applied after release")
	}
	d, ok := a.bufs.Get("b.txt")
	if !ok || d.Buffer.String() != "new\n" {
		t.Fatalf("b.txt = %#v, want edited text new\\n", d)
	}
}

func TestWriteFolderPrefsReturnsParseError(t *testing.T) {
	dir := tempDirRetry(t)
	if err := os.MkdirAll(filepath.Join(dir, ".vsgo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".vsgo", "settings.json"), []byte(`{"editorTabSize":"four","themeMode":"dark"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writeFolderPrefs(context.Background(), lt, "editorSoftWrap", json.RawMessage("true"), false); err == nil {
		t.Fatal("writeFolderPrefs returned nil error for malformed typed field")
	}
}

type remoteWriteGateTransport struct {
	transport.Transport
	gate *remoteIOTestGate
}

func (t *remoteWriteGateTransport) Write(ctx context.Context, rel string, data []byte) error {
	if err := t.gate.block(ctx, rel); err != nil {
		return err
	}
	return t.Transport.Write(ctx, rel, data)
}

func TestRemoteSaveAsDoesNotBlockUI(t *testing.T) {
	dir := tempDirRetry(t)
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("orig\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	gate := &remoteIOTestGate{rel: "sub/copy.txt"}
	gate.arm()
	wrapped := &remoteWriteGateTransport{Transport: lt, gate: gate}
	_ = tempSettingsFile(t)
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(wrapped)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)
	if !pollUntil(tt, func() bool { return a.bufs != nil }) {
		t.Fatal("project never opened")
	}
	d := a.openRel("a.txt", nil, false)
	if d == nil {
		t.Fatal("openRel a.txt returned nil")
	}
	d.Buffer.Edit(editor.Edit{Start: len("orig\n"), End: len("orig\n"), Text: "extra\n"})

	done := make(chan struct{})
	go func() {
		a.saveAsToDoc(d, "sub/copy.txt")
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("saveAsToDoc blocked the UI caller on remote Stat")
	}
	if !pollUntil(tt, func() bool {
		select {
		case <-gate.entered:
			return true
		default:
			return false
		}
	}) {
		t.Fatal("remote Save As write never started")
	}
	if d.Rel != "a.txt" {
		t.Fatalf("doc re-keyed to %q while write still blocked", d.Rel)
	}
	if _, open := a.bufs.Get("sub/copy.txt"); open {
		t.Fatal("Save As target opened before the remote write finished")
	}
	if !d.Buffer.Modified() {
		t.Fatal("doc marked clean while remote Save As write is in flight")
	}
	close(gate.release)
	if !pollUntil(tt, func() bool {
		cur, ok := a.bufs.Get("sub/copy.txt")
		return ok && cur == d && d.Rel == "sub/copy.txt" && !d.Buffer.Modified()
	}) {
		t.Fatalf("remote Save As did not settle: rel=%q modified=%v", d.Rel, d.Buffer.Modified())
	}
	if _, open := a.bufs.Get("a.txt"); open {
		t.Fatal("old rel still open after Save As re-key")
	}
	data, err := os.ReadFile(filepath.Join(dir, "sub", "copy.txt"))
	if err != nil || string(data) != "orig\nextra\n" {
		t.Fatalf("saved target = %q err=%v, want orig+extra", data, err)
	}
}

func TestApplyEditsThenGuardSkipsStaleEdits(t *testing.T) {
	dir := tempDirRetry(t)
	if err := os.WriteFile(filepath.Join(dir, "b.txt"), []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	gate := &remoteIOTestGate{rel: "b.txt"}
	gate.arm()
	wrapped := &remoteIOTestTransport{Transport: lt, gate: gate}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(wrapped)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)
	if !pollUntil(tt, func() bool { return a.bufs != nil }) {
		t.Fatal("project never opened")
	}
	var valid atomic.Bool
	valid.Store(true)
	edits := []lsp.Edit{{
		URI: wrapped.RelURI("b.txt"), StartLine: 0, StartChar: 0, EndLine: 0, EndChar: 3, NewText: "new",
	}}
	done := make(chan struct{})
	a.applyEditsThenGuard(edits, valid.Load, func() { close(done) })
	waitEntered(t, gate.entered, "background guarded applyEdits read")
	valid.Store(false)
	close(gate.release)
	if !pollUntil(tt, func() bool {
		select {
		case <-done:
			return true
		default:
			return false
		}
	}) {
		t.Fatal("applyEditsThenGuard never completed")
	}
	if _, open := a.bufs.Get("b.txt"); open {
		t.Fatal("stale guarded edits opened and mutated b.txt after invalidation")
	}
}
