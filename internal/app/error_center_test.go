package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/transport"
)

// failWriteTransport fails every Write; reads etc. delegate locally.
type failWriteTransport struct{ transport.Transport }

func (f *failWriteTransport) Write(ctx context.Context, rel string, data []byte) error {
	return errors.New("boom write")
}

// A save failure is recorded in the Errors history (status-bar count
// and panel), Clear empties it, and an info toast is not recorded.
func TestErrorCenterSaveFailureAndClear(t *testing.T) {
	dir := writeTreeFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(&failWriteTransport{lt})
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)

	a.toastMsg("Committed")
	if a.errorCount() != 0 {
		t.Fatalf("info toast recorded %d errors, want 0", a.errorCount())
	}

	doc := a.openRel("src/top.go", nil, false)
	if doc == nil {
		t.Fatal("openRel returned nil")
	}
	doc.Buffer.Edit(editor.Edit{Start: len(doc.Buffer.String()), End: len(doc.Buffer.String()), Text: "//x\n"})
	a.saveDoc(doc)
	// The wrapper transport is non-Local, so the save runs in the
	// background; pump the UI until the failure lands.
	if !pollUntil(tt, func() bool { return a.errorCount() == 1 }) {
		t.Fatalf("errorCount = %d, want 1 after save failure", a.errorCount())
	}
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("Errors (1)") {
		t.Fatalf("status-bar error count missing; texts=%q", tt.Texts())
	}

	if !a.runCommandByID("workbench.action.showErrors") {
		t.Fatal("showErrors command missing")
	}
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("ERRORS") || !tt.HasText("save: boom write") {
		t.Fatalf("errors panel missing entry; texts=%q", tt.Texts())
	}

	a.clearErrors()
	if a.errorCount() != 0 {
		t.Fatalf("errorCount = %d after Clear, want 0", a.errorCount())
	}
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("No errors recorded") {
		t.Fatalf("empty errors state missing after Clear; texts=%q", tt.Texts())
	}
}

// Error history is capped at 50, oldest dropped.
func TestErrorHistoryCapDropsOldest(t *testing.T) {
	a := New()
	for range maxErrorEntries + 5 {
		a.recordError("e")
	}
	if n := a.errorCount(); n != maxErrorEntries {
		t.Fatalf("errorCount = %d, want cap %d", n, maxErrorEntries)
	}
	if got := a.errorEntries.Peek()[0].seq; got != 6 {
		t.Fatalf("oldest seq = %d, want 6 (5 dropped)", got)
	}
}
