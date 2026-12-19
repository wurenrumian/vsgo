package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
	"vsgo/internal/transport"
)

type failingSlowWriteTransport struct {
	transport.Transport
	started chan struct{}
	release chan struct{}
	failErr atomic.Pointer[error]
}

func (f *failingSlowWriteTransport) Write(ctx context.Context, rel string, b []byte) error {
	select {
	case f.started <- struct{}{}:
	default:
	}
	select {
	case <-f.release:
	case <-ctx.Done():
		return ctx.Err()
	}
	if p := f.failErr.Load(); p != nil && *p != nil {
		return *p
	}
	return f.Transport.Write(ctx, rel, b)
}

func newFailingSlowWriteApp(t *testing.T, files map[string]string) (*App, *ui.Tester, string, *failingSlowWriteTransport) {
	t.Helper()
	sw := &failingSlowWriteTransport{
		started: make(chan struct{}, 4),
		release: make(chan struct{}),
	}
	a, tt, dir := setupSaveConflictApp(t, func(dir string) transport.Transport {
		lt, err := transport.NewLocal(dir)
		if err != nil {
			t.Fatal(err)
		}
		sw.Transport = lt
		return sw
	}, files)
	return a, tt, dir, sw
}

func TestRemoteCloseTabSaveCompletesAfterWrite(t *testing.T) {
	a, tt, dir, sw := newFailingSlowWriteApp(t, map[string]string{"a.txt": "alpha\n"})
	d := dirtyDoc(t, a, "a.txt", "mine\n")
	a.closeDialog = func(*buffers.Doc) closeChoice { return closeSave }

	a.CloseDoc("a.txt")
	select {
	case <-sw.started:
	case <-time.After(2 * time.Second):
		t.Fatal("background write never started")
	}
	if _, open := a.bufs.Get("a.txt"); !open {
		t.Fatal("tab closed while remote write is still in flight")
	}
	if a.pendingSaveIntent(d) != saveIntentCloseTab {
		t.Fatalf("pending intent = %v, want close-tab", a.pendingSaveIntent(d))
	}

	close(sw.release)
	if !pollUntil(tt, func() bool {
		_, open := a.bufs.Get("a.txt")
		return !open && !a.saveChainInFlight[d]
	}) {
		t.Fatal("tab did not close after remote write finished")
	}
	if got := diskText(t, dir, "a.txt"); got != "alpha\nmine\n" {
		t.Fatalf("disk = %q, want saved content", got)
	}
	if len(a.closedStack) == 0 || a.closedStack[len(a.closedStack)-1] != "a.txt" {
		t.Fatalf("closedStack = %v, want a.txt on top", a.closedStack)
	}
}

func TestRemoteCloseTabSaveEditMidFlightKeepsOpen(t *testing.T) {
	a, tt, _, sw := newFailingSlowWriteApp(t, map[string]string{"a.txt": "alpha\n"})
	d := dirtyDoc(t, a, "a.txt", "one\n")
	a.closeDialog = func(*buffers.Doc) closeChoice { return closeSave }

	a.CloseDoc("a.txt")
	select {
	case <-sw.started:
	case <-time.After(2 * time.Second):
		t.Fatal("background write never started")
	}
	d.Buffer.Edit(editor.Edit{Start: d.Buffer.Len(), End: d.Buffer.Len(), Text: "two\n"})
	close(sw.release)
	if !pollUntil(tt, func() bool { return !a.saveChainInFlight[d] }) {
		t.Fatal("remote save did not settle")
	}
	if cur, open := a.bufs.Get("a.txt"); !open || cur != d || !d.Buffer.Modified() {
		t.Fatalf("doc closed or marked clean despite mid-flight edit: open=%v modified=%v", open, d.Buffer.Modified())
	}
	if a.pendingSaveIntent(d) != saveIntentNone {
		t.Fatalf("pending intent not cleared: %v", a.pendingSaveIntent(d))
	}
}

func TestRemoteCloseTabSaveWriteErrorKeepsOpen(t *testing.T) {
	a, tt, _, sw := newFailingSlowWriteApp(t, map[string]string{"a.txt": "alpha\n"})
	d := dirtyDoc(t, a, "a.txt", "one\n")
	a.closeDialog = func(*buffers.Doc) closeChoice { return closeSave }
	boom := errors.New("disk full")
	sw.failErr.Store(&boom)

	a.CloseDoc("a.txt")
	select {
	case <-sw.started:
	case <-time.After(2 * time.Second):
		t.Fatal("background write never started")
	}
	close(sw.release)
	if !pollUntil(tt, func() bool { return !a.saveChainInFlight[d] }) {
		t.Fatal("remote save did not settle")
	}
	if cur, open := a.bufs.Get("a.txt"); !open || cur != d || !d.Buffer.Modified() {
		t.Fatalf("doc closed or marked clean on write failure: open=%v modified=%v", open, d.Buffer.Modified())
	}
	if a.pendingSaveIntent(d) != saveIntentNone {
		t.Fatalf("pending intent not cleared: %v", a.pendingSaveIntent(d))
	}
}

func TestRemoteCloseTabSaveConflictCancelKeepsOpenAndClearsPending(t *testing.T) {
	a, tt, dir, sw := newFailingSlowWriteApp(t, map[string]string{"a.txt": "alpha\n"})
	d := dirtyDoc(t, a, "a.txt", "mine\n")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("external\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.closeDialog = func(*buffers.Doc) closeChoice { return closeSave }
	a.saveConflictDialog = func(msg string) int { return saveConflictCancel }
	close(sw.release)

	a.CloseDoc("a.txt")
	if !pollUntil(tt, func() bool { return !a.saveChainInFlight[d] }) {
		t.Fatal("remote save did not settle")
	}
	if _, open := a.bufs.Get("a.txt"); !open || !d.Buffer.Modified() {
		t.Fatalf("doc closed on conflict cancel: open=%v modified=%v", open, d.Buffer.Modified())
	}
	if a.pendingSaveIntent(d) != saveIntentNone {
		t.Fatalf("pending intent not cleared: %v", a.pendingSaveIntent(d))
	}
	if got := diskText(t, dir, "a.txt"); got != "external\n" {
		t.Fatalf("disk overwritten on cancel: %q", got)
	}
}

func TestRemoteQuitSaveCompletesMultiDoc(t *testing.T) {
	a, tt, dir, sw := newFailingSlowWriteApp(t, map[string]string{
		"a.txt": "alpha\n",
		"b.txt": "beta\n",
	})
	da := dirtyDoc(t, a, "a.txt", "1\n")
	db := dirtyDoc(t, a, "b.txt", "2\n")
	a.closeDialog = func(*buffers.Doc) closeChoice { return closeSave }
	var quits atomic.Int32
	a.quitTriggerFn = func() { quits.Add(1) }

	if a.confirmQuit() {
		t.Fatal("confirmQuit = true while remote write is pending")
	}
	if !a.pendingQuit {
		t.Fatal("pendingQuit = false after accepting remote quit save")
	}
	select {
	case <-sw.started:
	case <-time.After(2 * time.Second):
		t.Fatal("first background write never started")
	}
	if quits.Load() != 0 {
		t.Fatalf("quits = %d while write still blocked", quits.Load())
	}

	close(sw.release)
	if !pollUntil(tt, func() bool {
		return quits.Load() == 1 && !da.Buffer.Modified() && !db.Buffer.Modified()
	}) {
		t.Fatalf("multi-doc quit did not complete: quits=%d modA=%v modB=%v pendingQuit=%v",
			quits.Load(), da.Buffer.Modified(), db.Buffer.Modified(), a.pendingQuit)
	}
	if got := diskText(t, dir, "a.txt"); got != "alpha\n1\n" {
		t.Fatalf("a.txt = %q", got)
	}
	if got := diskText(t, dir, "b.txt"); got != "beta\n2\n" {
		t.Fatalf("b.txt = %q", got)
	}
}

func TestRemoteQuitSaveAbortedByEditOrFailure(t *testing.T) {
	t.Run("edit_mid_flight", func(t *testing.T) {
		a, tt, _, sw := newFailingSlowWriteApp(t, map[string]string{"a.txt": "alpha\n"})
		d := dirtyDoc(t, a, "a.txt", "1\n")
		a.closeDialog = func(*buffers.Doc) closeChoice { return closeSave }
		var quits atomic.Int32
		a.quitTriggerFn = func() { quits.Add(1) }

		if a.confirmQuit() {
			t.Fatal("confirmQuit = true while pending")
		}
		<-sw.started
		d.Buffer.Edit(editor.Edit{Start: d.Buffer.Len(), End: d.Buffer.Len(), Text: "2\n"})
		close(sw.release)
		if !pollUntil(tt, func() bool { return !a.saveChainInFlight[d] }) {
			t.Fatal("save did not settle")
		}
		if quits.Load() != 0 || a.pendingQuit {
			t.Fatalf("quit should have been aborted: quits=%d pendingQuit=%v", quits.Load(), a.pendingQuit)
		}
	})

	t.Run("write_error", func(t *testing.T) {
		a, tt, _, sw := newFailingSlowWriteApp(t, map[string]string{"a.txt": "alpha\n"})
		d := dirtyDoc(t, a, "a.txt", "1\n")
		a.closeDialog = func(*buffers.Doc) closeChoice { return closeSave }
		var quits atomic.Int32
		a.quitTriggerFn = func() { quits.Add(1) }
		boom := errors.New("broken pipe")
		sw.failErr.Store(&boom)

		if a.confirmQuit() {
			t.Fatal("confirmQuit = true while pending")
		}
		<-sw.started
		close(sw.release)
		if !pollUntil(tt, func() bool { return !a.saveChainInFlight[d] }) {
			t.Fatal("save did not settle")
		}
		if quits.Load() != 0 || a.pendingQuit {
			t.Fatalf("quit should have been aborted: quits=%d pendingQuit=%v", quits.Load(), a.pendingQuit)
		}
	})
}

func TestRemoteToggleEOLCleanDocAsyncAndRollback(t *testing.T) {
	t.Run("async_writes_crlf", func(t *testing.T) {
		a, tt, dir, sw := newFailingSlowWriteApp(t, map[string]string{"a.txt": "hello\nworld\n"})
		d := a.openRel("a.txt", nil, false)
		if d == nil {
			t.Fatal("openRel returned nil")
		}
		tt.Advance(50 * time.Millisecond)

		start := time.Now()
		a.toggleActiveEOL()
		if took := time.Since(start); took > time.Second {
			t.Fatalf("toggleActiveEOL blocked UI caller for %v", took)
		}
		select {
		case <-sw.started:
		case <-time.After(2 * time.Second):
			t.Fatal("background EOL write never started")
		}
		close(sw.release)
		if !pollUntil(tt, func() bool { return !a.saveChainInFlight[d] }) {
			t.Fatal("EOL write did not finish")
		}
		if d.EOL() != buffers.EOLCRLF {
			t.Fatalf("EOL = %v, want CRLF", d.EOL())
		}
		if got := diskText(t, dir, "a.txt"); got != "hello\r\nworld\r\n" {
			t.Fatalf("disk = %q, want CRLF", got)
		}
	})

	t.Run("write_error_rolls_back", func(t *testing.T) {
		a, tt, _, sw := newFailingSlowWriteApp(t, map[string]string{"a.txt": "hello\nworld\n"})
		d := a.openRel("a.txt", nil, false)
		if d == nil {
			t.Fatal("openRel returned nil")
		}
		tt.Advance(50 * time.Millisecond)
		boom := errors.New("read-only")
		sw.failErr.Store(&boom)

		a.toggleActiveEOL()
		<-sw.started
		close(sw.release)
		if !pollUntil(tt, func() bool { return !a.saveChainInFlight[d] }) {
			t.Fatal("EOL write did not finish")
		}
		if d.EOL() != buffers.EOLLF {
			t.Fatalf("EOL = %v after error, want rolled back LF", d.EOL())
		}
	})
}

func TestToggleEOLCleanDocConflictChecksAndRollsBack(t *testing.T) {
	a, tt, dir := openEOLApp(t)
	d := a.openRel("a.txt", nil, false)
	if d == nil {
		t.Fatal("openRel returned nil")
	}
	tt.Advance(50 * time.Millisecond)
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("external\nline\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	asked := 0
	a.saveConflictDialog = func(msg string) int {
		asked++
		return saveConflictCancel
	}
	a.toggleActiveEOL()
	if asked != 1 {
		t.Fatalf("conflict dialog asked %d times, want 1", asked)
	}
	if d.EOL() != buffers.EOLLF {
		t.Fatalf("EOL = %v after cancel, want rolled back LF", d.EOL())
	}
	if got := diskText(t, dir, "a.txt"); got != "external\nline\n" {
		t.Fatalf("disk overwritten on cancel: %q", got)
	}
}

func hasLabel(tt *ui.Tester, label string) bool {
	_, ok := tt.Find(label)
	return ok
}

func TestDirtyDotAppearsAndClearsAcrossSavePaths(t *testing.T) {
	t.Run("local_save", func(t *testing.T) {
		a, tt, _ := openEOLApp(t)
		d := a.openRel("a.txt", nil, false)
		if d == nil {
			t.Fatal("openRel returned nil")
		}
		tt.Advance(50 * time.Millisecond)
		if hasLabel(tt, "Unsaved a.txt") {
			t.Fatal("dirty dot visible on clean doc")
		}
		d.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "x"})
		tt.Advance(100 * time.Millisecond)
		if !hasLabel(tt, "Unsaved a.txt") {
			t.Fatal("dirty dot missing after edit")
		}
		if !a.saveDoc(d) {
			t.Fatal("saveDoc failed")
		}
		tt.Advance(300 * time.Millisecond)
		if hasLabel(tt, "Unsaved a.txt") {
			t.Fatal("dirty dot stuck visible after local save")
		}
	})

	t.Run("remote_slow_save", func(t *testing.T) {
		a, tt, _, sw := newFailingSlowWriteApp(t, map[string]string{"a.txt": "alpha\n"})
		d := dirtyDoc(t, a, "a.txt", "mine\n")
		tt.Advance(100 * time.Millisecond)
		if !hasLabel(tt, "Unsaved a.txt") {
			t.Fatal("dirty dot missing before remote save")
		}
		if !a.saveDoc(d) {
			t.Fatal("saveDoc not accepted")
		}
		<-sw.started
		tt.Advance(300 * time.Millisecond)
		if !hasLabel(tt, "Unsaved a.txt") {
			t.Fatal("dirty dot disappeared while remote write still in flight")
		}
		close(sw.release)
		if !pollUntil(tt, func() bool { return !d.Buffer.Modified() && !a.saveChainInFlight[d] }) {
			t.Fatal("remote save did not settle")
		}
		tt.Advance(300 * time.Millisecond)
		if hasLabel(tt, "Unsaved a.txt") {
			t.Fatal("dirty dot stuck visible after remote save finished")
		}
	})

	t.Run("satellite_editor_window", func(t *testing.T) {
		a, _, _ := openEOLApp(t)
		d := a.openRel("a.txt", nil, false)
		if d == nil {
			t.Fatal("openRel returned nil")
		}
		g := a.focusedGroupPeek()
		if !a.detachTabToEditorWindow(g, fileGroupTab("a.txt")) {
			t.Fatal("detachTabToEditorWindow failed")
		}
		ew := a.editorWindowFor("a.txt")
		if ew == nil {
			t.Fatal("editor window missing")
		}
		ewtt := ui.NewTester(func() { a.editorWindowView(ew) }, 900, 600)
		ewtt.Advance(100 * time.Millisecond)
		if hasLabel(ewtt, "Unsaved a.txt") {
			t.Fatal("satellite dirty dot visible on clean doc")
		}
		d.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "z"})
		ewtt.Advance(100 * time.Millisecond)
		if !hasLabel(ewtt, "Unsaved a.txt") {
			t.Fatal("satellite dirty dot missing after edit")
		}
		if !a.saveDoc(d) {
			t.Fatal("saveDoc failed")
		}
		ewtt.Advance(300 * time.Millisecond)
		if hasLabel(ewtt, "Unsaved a.txt") {
			t.Fatal("satellite dirty dot stuck visible after save")
		}
	})
}
