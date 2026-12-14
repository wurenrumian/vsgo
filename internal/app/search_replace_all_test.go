package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vsgo/internal/buffers"
)

type fakeClosedTransport struct {
	files    map[string][]byte
	readErr  map[string]error
	writeErr map[string]error
	onRead   func(string)
}

func (f *fakeClosedTransport) Read(ctx context.Context, rel string) ([]byte, error) {
	if f.onRead != nil {
		f.onRead(rel)
	}
	if err := f.readErr[rel]; err != nil {
		return nil, err
	}
	data, ok := f.files[rel]
	if !ok {
		return nil, errors.New("no such file")
	}
	return append([]byte(nil), data...), nil
}

func (f *fakeClosedTransport) Write(ctx context.Context, rel string, data []byte) error {
	if err := f.writeErr[rel]; err != nil {
		return err
	}
	f.files[rel] = append([]byte(nil), data...)
	return nil
}

func TestReplaceAllMixedOpenClosedPerFile(t *testing.T) {
	a, tt, dir := openBatch20App(t, map[string]string{
		"a.txt": "foo foo\n",
		"b.txt": "foo\n",
		"c.txt": "foo\r\nfoo\r\n",
	})
	da := a.openRel("a.txt", nil, false)
	db := a.openRel("b.txt", nil, false)
	if da == nil || db == nil {
		t.Fatal("openRel returned nil")
	}
	tt.Advance(100 * time.Millisecond)
	a.search.query.Set("foo")
	a.search.replace.Set("bar")
	a.search.results.Set([]searchHit{
		{Rel: "a.txt", Line: 1, Text: "foo foo"},
		{Rel: "b.txt", Line: 1, Text: "foo"},
		{Rel: "c.txt", Line: 1, Text: "foo"},
		{Rel: "c.txt", Line: 2, Text: "foo"},
	})
	msg := ""
	a.confirmDialog = func(m, _ string) bool { msg = m; return true }
	a.ReplaceAllInSearch()
	if !strings.Contains(msg, "1 closed file will be written to disk directly") {
		t.Fatalf("confirm msg = %q, want closed-file disk warning", msg)
	}
	if got := da.Buffer.String(); got != "bar bar\n" {
		t.Fatalf("a.txt buffer = %q, want bar bar", got)
	}
	if got := db.Buffer.String(); got != "bar\n" {
		t.Fatalf("b.txt buffer = %q, want bar", got)
	}
	if !da.Buffer.Undo() {
		t.Fatal("nothing to undo in a.txt")
	}
	if got := da.Buffer.String(); got != "foo foo\n" {
		t.Fatalf("a.txt after one undo = %q, want pre-replace text", got)
	}
	if !pollUntil(tt, func() bool {
		b, err := os.ReadFile(filepath.Join(dir, "c.txt"))
		return err == nil && string(b) == "bar\r\nbar\r\n"
	}) {
		b, _ := os.ReadFile(filepath.Join(dir, "c.txt"))
		t.Fatalf("closed c.txt = %q, want CRLF-preserved bar/bar", b)
	}
	if !pollUntil(tt, func() bool { return tt.HasText("Replaced 5 matches in 3 files") }) {
		t.Fatalf("summary toast missing; texts=%q", tt.Texts())
	}
	if a.errorCount() != 0 {
		t.Fatalf("errorCount = %d, want 0; entries=%+v", a.errorCount(), a.errorEntries.Peek())
	}
	if a.searchReplaceRunning().Peek() {
		t.Fatal("replace still marked running after finish")
	}
}

func TestReplaceAllClosedSkippedAndFailedDetails(t *testing.T) {
	re, err := compileLiteralReplaceRegex(searchOptions{Query: "foo"})
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeClosedTransport{
		files: map[string][]byte{
			"ok.txt":       []byte("foo foo\n"),
			"big.txt":      make([]byte, buffers.MaxOpenSize+1),
			"bad.txt":      {0xFF, 0xFE, 0x00},
			"writeerr.txt": []byte("foo\n"),
			"nomatch.txt":  []byte("zzz\n"),
			"ok2.txt":      []byte("foo\n"),
		},
		readErr:  map[string]error{"readerr.txt": errors.New("boom read")},
		writeErr: map[string]error{"writeerr.txt": errors.New("boom write")},
	}
	rels := []string{"ok.txt", "big.txt", "bad.txt", "readerr.txt", "writeerr.txt", "nomatch.txt", "ok2.txt"}
	// readerr.txt needs no file entry: Read fails first.
	sum := runReplaceAllClosed(context.Background(), fake, rels, "foo", "bar", re, false, nil)
	if sum.Total != 3 || sum.Files != 2 || sum.Skipped != 3 || sum.Failed != 2 || sum.Cancelled {
		t.Fatalf("summary = %+v results=%+v", sum, sum.Results)
	}
	if got := string(fake.files["ok.txt"]); got != "bar bar\n" {
		t.Fatalf("ok.txt = %q, want bar bar (other failures must not stop it)", got)
	}
	if got := string(fake.files["ok2.txt"]); got != "bar\n" {
		t.Fatalf("ok2.txt = %q, want bar", got)
	}
	if got := string(fake.files["writeerr.txt"]); got != "foo\n" {
		t.Fatalf("writeerr.txt changed despite write failure: %q", got)
	}
	detail := sum.detailText()
	for _, want := range []string{
		"big.txt: skipped: file too large",
		"bad.txt: skipped: cannot decode file encoding",
		"readerr.txt: failed: read failed: boom read",
		"writeerr.txt: failed: write failed: boom write",
		"nomatch.txt: skipped: no matches",
		"ok.txt: replaced 2",
	} {
		if !strings.Contains(detail, want) {
			t.Errorf("detail missing %q\n---\n%s", want, detail)
		}
	}
	if got := sum.toastText(); !strings.Contains(got, "skipped 3") || !strings.Contains(got, "failed 2") {
		t.Fatalf("toastText = %q, want skipped/failed counts", got)
	}
}

func TestReplaceAllClosedCancelledStopsRemaining(t *testing.T) {
	re, err := compileLiteralReplaceRegex(searchOptions{Query: "foo"})
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeClosedTransport{files: map[string][]byte{
		"first.txt":  []byte("foo\n"),
		"second.txt": []byte("foo\n"),
		"third.txt":  []byte("foo\n"),
	}}
	ctx, cancel := context.WithCancel(context.Background())
	sum := runReplaceAllClosed(ctx, fake, []string{"first.txt", "second.txt", "third.txt"}, "foo", "bar", re, false, func(n int) {
		if n == 1 {
			cancel()
		}
	})
	if !sum.Cancelled {
		t.Fatalf("summary not cancelled: %+v", sum)
	}
	if len(sum.Results) != 1 || sum.Total != 1 || sum.Files != 1 {
		t.Fatalf("summary = %+v, want only first file processed", sum)
	}
	if got := sum.toastText(); !strings.Contains(got, "cancelled after 1 files") {
		t.Fatalf("toastText = %q, want cancelled after 1 files", got)
	}
	if got := string(fake.files["first.txt"]); got != "bar\n" {
		t.Fatalf("first.txt = %q, want replaced before cancel", got)
	}
	for _, rel := range []string{"second.txt", "third.txt"} {
		if got := string(fake.files[rel]); got != "foo\n" {
			t.Fatalf("%s = %q after cancel, want untouched foo", rel, got)
		}
	}
}

func TestReplaceAllOpenReadOnlyTruncatedSkipped(t *testing.T) {
	a, tt, _ := openBatch20App(t, map[string]string{
		"a.txt": "foo\n",
		"b.txt": "foo foo\n",
	})
	da := a.openRel("a.txt", nil, false)
	db := a.openRel("b.txt", nil, false)
	if da == nil || db == nil {
		t.Fatal("openRel returned nil")
	}
	tt.Advance(100 * time.Millisecond)
	da.Truncated = true
	if db.State == nil {
		t.Fatal("b.txt State nil")
	}
	db.State.ReadOnly = true
	a.search.query.Set("foo")
	a.search.replace.Set("bar")
	a.search.results.Set([]searchHit{
		{Rel: "a.txt", Line: 1, Text: "foo"},
		{Rel: "b.txt", Line: 1, Text: "foo foo"},
	})
	a.confirmDialog = func(string, string) bool { return true }
	a.ReplaceAllInSearch()
	if got := da.Buffer.String(); got != "foo\n" {
		t.Fatalf("truncated a.txt changed: %q", got)
	}
	if got := db.Buffer.String(); got != "foo foo\n" {
		t.Fatalf("read-only b.txt changed: %q", got)
	}
	if a.errorCount() != 1 {
		t.Fatalf("errorCount = %d, want 1 detail entry; entries=%+v", a.errorCount(), a.errorEntries.Peek())
	}
	detail := a.errorEntries.Peek()[0].Msg
	for _, want := range []string{
		"a.txt: skipped: truncated preview (read-only)",
		"b.txt: skipped: read-only",
		"skipped 2",
	} {
		if !strings.Contains(detail, want) {
			t.Errorf("error detail missing %q\n---\n%s", want, detail)
		}
	}
	if a.searchReplaceRunning().Peek() {
		t.Fatal("replace still marked running after finish")
	}
	// CancelReplaceAll drives the stored cancel func.
	ctx, cancel := context.WithCancel(context.Background())
	a.search.replaceCancel = cancel
	a.CancelReplaceAll()
	if ctx.Err() == nil {
		t.Fatal("CancelReplaceAll did not cancel the stored ctx")
	}
	a.search.replaceCancel = nil
}
