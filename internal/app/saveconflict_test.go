package app

import (
	"context"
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

// A3/T-0080: a dirty doc whose file changed on disk since its
// snapshot is intercepted at save time with the
// Overwrite/Reload/Save As/Cancel confirm. The dialog seam records
// the disk bytes at prompt time (proving nothing was written yet)
// and returns the chosen branch.

// trFor builds the project transport rooted at the fixture dir;
// nil means a plain Local. The remote case passes a factory that
// wraps Local in a non-Local type (the saveAsFor remote branch and
// every Stat/Read then flow through the wrapper).
func setupSaveConflictApp(t *testing.T, trFor func(dir string) transport.Transport, files map[string]string) (*App, *ui.Tester, string) {
	t.Helper()
	dir := tempDirRetry(t)
	for rel, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var tr transport.Transport
	if trFor != nil {
		tr = trFor(dir)
	} else {
		lt, err := transport.NewLocal(dir)
		if err != nil {
			t.Fatal(err)
		}
		tr = lt
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(tr)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)
	return a, tt, dir
}

func dirtyDoc(t *testing.T, a *App, rel, appendText string) *buffers.Doc {
	t.Helper()
	d := a.openRel(rel, nil, false)
	if d == nil {
		t.Fatalf("openRel %s returned nil", rel)
	}
	end := len(d.Buffer.String())
	d.Buffer.Edit(editor.Edit{Start: end, End: end, Text: appendText})
	if !d.Buffer.Modified() {
		t.Fatal("doc not dirty after edit")
	}
	return d
}

// externalRewrite simulates another program (or a second vsgo)
// writing the file: new bytes plus an mtime past the doc snapshot.
func externalRewrite(t *testing.T, dir string, d *buffers.Doc, data string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(d.Rel))
	if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	mt := d.DiskMod.Add(2 * time.Second)
	if err := os.Chtimes(p, mt, mt); err != nil {
		t.Fatal(err)
	}
}

func diskText(t *testing.T, dir, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSaveConflictBranches(t *testing.T) {
	cases := []struct {
		name     string
		external string // "" = no external change; "DELETE" = remove
		choice   int
		assert   func(t *testing.T, a *App, dir string, d *buffers.Doc, lastMsg string)
	}{
		{
			name:     "overwrite different-size",
			external: "external version\n",
			choice:   saveConflictOverwrite,
			assert: func(t *testing.T, a *App, dir string, d *buffers.Doc, _ string) {
				if got := diskText(t, dir, "a.txt"); got != d.Buffer.String() {
					t.Errorf("disk = %q, want buffer %q", got, d.Buffer.String())
				}
				if d.Buffer.Modified() {
					t.Error("doc still dirty after overwrite save")
				}
			},
		},
		{
			name:     "reload",
			external: "external version\n",
			choice:   saveConflictReload,
			assert: func(t *testing.T, a *App, dir string, d *buffers.Doc, _ string) {
				if got := d.Buffer.String(); got != "external version\n" {
					t.Errorf("buffer = %q, want disk version", got)
				}
				if d.Buffer.Modified() {
					t.Error("reloaded doc should be clean")
				}
				if got := diskText(t, dir, "a.txt"); got != "external version\n" {
					t.Errorf("disk = %q, want untouched", got)
				}
			},
		},
		{
			name:     "cancel keeps dirty and disk",
			external: "external version\n",
			choice:   saveConflictCancel,
			assert: func(t *testing.T, a *App, dir string, d *buffers.Doc, _ string) {
				if !d.Buffer.Modified() {
					t.Error("cancel must keep the doc dirty")
				}
				if got := diskText(t, dir, "a.txt"); got != "external version\n" {
					t.Errorf("disk = %q, want external version untouched", got)
				}
			},
		},
		{
			name:     "save as keeps original, writes copy",
			external: "external version\n",
			choice:   saveConflictSaveAs,
			assert: func(t *testing.T, a *App, dir string, d *buffers.Doc, _ string) {
				if got := diskText(t, dir, "a.txt"); got != "external version\n" {
					t.Errorf("original disk = %q, want external version", got)
				}
				if got := diskText(t, dir, "copy.txt"); got != "alpha\nmine\n" {
					t.Errorf("copy.txt = %q, want buffer content", got)
				}
				if d.Rel != "copy.txt" {
					t.Errorf("doc rel = %q, want copy.txt", d.Rel)
				}
				if d.Buffer.Modified() {
					t.Error("saved-as doc should be clean")
				}
			},
		},
		{
			name:     "overwrite same-size",
			external: "omega\n", // same length as "alpha\n"
			choice:   saveConflictOverwrite,
			assert: func(t *testing.T, a *App, dir string, d *buffers.Doc, _ string) {
				if got := diskText(t, dir, "a.txt"); got != "alpha\nmine\n" {
					t.Errorf("disk = %q, want buffer overwrite", got)
				}
			},
		},
		{
			name:     "deleted then overwrite recreates",
			external: "DELETE",
			choice:   saveConflictOverwrite,
			assert: func(t *testing.T, a *App, dir string, d *buffers.Doc, _ string) {
				if got := diskText(t, dir, "a.txt"); got != "alpha\nmine\n" {
					t.Errorf("disk = %q, want recreated buffer", got)
				}
				if d.Buffer.Modified() {
					t.Error("doc still dirty after recreate")
				}
			},
		},
		{
			name:     "deleted then reload closes tab",
			external: "DELETE",
			choice:   saveConflictReload,
			assert: func(t *testing.T, a *App, dir string, d *buffers.Doc, _ string) {
				if _, ok := a.bufs.Get("a.txt"); ok {
					t.Error("doc should be closed after reload of a deleted file")
				}
			},
		},
		{
			name:     "no external change passes straight through",
			external: "",
			choice:   saveConflictCancel,
			assert: func(t *testing.T, a *App, dir string, d *buffers.Doc, _ string) {
				if got := diskText(t, dir, "a.txt"); got != "alpha\nmine\n" {
					t.Errorf("disk = %q, want saved buffer", got)
				}
				if d.Buffer.Modified() {
					t.Error("doc still dirty")
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, _, dir := setupSaveConflictApp(t, nil, map[string]string{"a.txt": "alpha\n"})
			d := dirtyDoc(t, a, "a.txt", "mine\n")
			switch {
			case tc.external == "DELETE":
				if err := os.Remove(filepath.Join(dir, "a.txt")); err != nil {
					t.Fatal(err)
				}
			case tc.external != "":
				externalRewrite(t, dir, d, tc.external)
			}
			calls := 0
			var diskAtPrompt string
			a.saveConflictDialog = func(string) int {
				calls++
				b, _ := os.ReadFile(filepath.Join(dir, "a.txt"))
				diskAtPrompt = string(b)
				return tc.choice
			}
			if tc.name == "save as keeps original, writes copy" {
				a.saveAsDialog = func(string) (string, bool) {
					return filepath.Join(dir, "copy.txt"), true
				}
			}
			a.saveDoc(d)

			wantCalls := 1
			if tc.external == "" {
				wantCalls = 0
			}
			if calls != wantCalls {
				t.Fatalf("dialog calls = %d, want %d", calls, wantCalls)
			}
			if wantCalls == 1 && tc.external != "DELETE" && diskAtPrompt != tc.external {
				t.Errorf("disk at prompt = %q, want %q (nothing written before the choice)", diskAtPrompt, tc.external)
			}
			tc.assert(t, a, dir, d, "")
		})
	}
}

// Save All walks docs in open order through the same guard,
// sequentially: overwrite a, cancel b → batch aborts, c unsaved.
func TestSaveAllConflictCancelAbortsBatch(t *testing.T) {
	a, _, dir := setupSaveConflictApp(t, nil, map[string]string{
		"a.txt": "alpha\n", "b.txt": "bravo\n", "c.txt": "charlie\n",
	})
	da := dirtyDoc(t, a, "a.txt", "mine-a\n")
	db := dirtyDoc(t, a, "b.txt", "mine-b\n")
	dc := dirtyDoc(t, a, "c.txt", "mine-c\n")
	externalRewrite(t, dir, da, "external a\n")
	externalRewrite(t, dir, db, "external b\n")

	choices := []int{saveConflictOverwrite, saveConflictCancel}
	calls := 0
	a.saveConflictDialog = func(string) int {
		c := choices[calls]
		calls++
		return c
	}
	a.saveAllDocs()

	if calls != 2 {
		t.Fatalf("dialog calls = %d, want 2 (a overwrite, b cancel)", calls)
	}
	if da.Buffer.Modified() {
		t.Error("a should be saved (overwrite)")
	}
	if got := diskText(t, dir, "a.txt"); got != "alpha\nmine-a\n" {
		t.Errorf("a.txt = %q, want buffer", got)
	}
	if !db.Buffer.Modified() {
		t.Error("b should stay dirty after cancel")
	}
	if got := diskText(t, dir, "b.txt"); got != "external b\n" {
		t.Errorf("b.txt = %q, want external untouched", got)
	}
	if !dc.Buffer.Modified() {
		t.Error("c should stay dirty: batch aborted at b")
	}
	if got := diskText(t, dir, "c.txt"); got != "charlie\n" {
		t.Errorf("c.txt = %q, want original (never reached)", got)
	}
}

// A clean doc never dialogs: the guard is dirty-only by design
// (clean docs keep their existing poller/watcher auto-reload).
// A clean save writes the snapshot content back — a user-visible
// no-op (bytes identical) when the disk still matches.
func TestSaveConflictCleanDocNoDialog(t *testing.T) {
	a, _, dir := setupSaveConflictApp(t, nil, map[string]string{"a.txt": "alpha\n"})
	d := a.openRel("a.txt", nil, false)
	if d == nil {
		t.Fatal("openRel returned nil")
	}
	a.saveConflictDialog = func(string) int {
		t.Error("clean doc save must not prompt")
		return saveConflictCancel
	}
	if !a.saveDoc(d) {
		t.Fatal("clean saveDoc = false")
	}
	if got := diskText(t, dir, "a.txt"); got != "alpha\n" {
		t.Errorf("disk = %q, want snapshot content", got)
	}
	if d.Buffer.Modified() {
		t.Error("clean doc should stay clean")
	}
}

// Remote seam: a non-Local transport (wrapper) over the same bytes —
// the guard runs through Transport Stat/Read/Write, and Overwrite
// lands through the wrapper.
type guardCountingTransport struct {
	transport.Transport
	stats atomic.Int32
	reads atomic.Int32
}

func (g *guardCountingTransport) Stat(ctx context.Context, rel string) (transport.Info, error) {
	g.stats.Add(1)
	return g.Transport.Stat(ctx, rel)
}

func (g *guardCountingTransport) Read(ctx context.Context, rel string) ([]byte, error) {
	g.reads.Add(1)
	return g.Transport.Read(ctx, rel)
}

func TestSaveConflictRemoteTransportOverwrite(t *testing.T) {
	var gt *guardCountingTransport
	a, tt, dir := setupSaveConflictApp(t, func(dir string) transport.Transport {
		lt, err := transport.NewLocal(dir)
		if err != nil {
			t.Fatal(err)
		}
		gt = &guardCountingTransport{Transport: lt}
		return gt
	}, map[string]string{"a.txt": "alpha\n"})
	if _, isLocal := a.proj.T.(*transport.Local); isLocal {
		t.Fatal("wrapper must not be a *transport.Local (remote branch)")
	}
	d := dirtyDoc(t, a, "a.txt", "mine\n")
	externalRewrite(t, dir, d, "external version\n")
	gt.stats.Store(0)
	gt.reads.Store(0)
	var calls atomic.Int32
	a.saveConflictDialog = func(string) int {
		calls.Add(1)
		return saveConflictOverwrite
	}
	if !a.saveDoc(d) {
		t.Fatal("saveDoc = false, want overwrite proceeded")
	}
	if !pollUntil(tt, func() bool {
		return calls.Load() == 1 && !d.Buffer.Modified() && !a.saveChainInFlight[d]
	}) {
		t.Fatalf("remote save did not settle: calls=%d modified=%v inFlight=%v", calls.Load(), d.Buffer.Modified(), a.saveChainInFlight[d])
	}
	if got := calls.Load(); got != 1 {
		t.Errorf("dialog calls = %d, want 1", got)
	}
	if gt.stats.Load() == 0 || gt.reads.Load() == 0 {
		t.Errorf("guard must Stat+Read through the transport: stats=%d reads=%d", gt.stats.Load(), gt.reads.Load())
	}
	if got := diskText(t, dir, "a.txt"); got != "alpha\nmine\n" {
		t.Errorf("disk = %q, want buffer overwrite via remote transport", got)
	}
	if d.Buffer.Modified() {
		t.Error("doc still dirty after remote overwrite")
	}
}

// slowWriteTransport blocks every Write until released, standing in for
// a weak SSH link.
type slowWriteTransport struct {
	transport.Transport
	started chan struct{}
	release chan struct{}
}

func (s *slowWriteTransport) Write(ctx context.Context, rel string, b []byte) error {
	select {
	case s.started <- struct{}{}:
	default:
	}
	select {
	case <-s.release:
	case <-ctx.Done():
		return ctx.Err()
	}
	return s.Transport.Write(ctx, rel, b)
}

func TestRemoteSaveDoesNotBlockUICaller(t *testing.T) {
	st := &slowWriteTransport{started: make(chan struct{}, 1), release: make(chan struct{})}
	a, tt, dir := setupSaveConflictApp(t, func(dir string) transport.Transport {
		lt, err := transport.NewLocal(dir)
		if err != nil {
			t.Fatal(err)
		}
		st.Transport = lt
		return st
	}, map[string]string{"a.txt": "alpha\n"})
	d := dirtyDoc(t, a, "a.txt", "mine\n")
	start := time.Now()
	if !a.saveDoc(d) {
		t.Fatal("saveDoc = false, want accepted")
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("saveDoc blocked the UI caller for %v", took)
	}
	select {
	case <-st.started:
	case <-time.After(2 * time.Second):
		t.Fatal("background write never started")
	}
	if !d.Buffer.Modified() {
		t.Fatal("doc marked clean while the write is still in flight")
	}
	close(st.release)
	if !pollUntil(tt, func() bool {
		return !d.Buffer.Modified() && !a.saveChainInFlight[d]
	}) {
		t.Fatal("remote save did not finish after the write was released")
	}
	if got := diskText(t, dir, "a.txt"); got != "alpha\nmine\n" {
		t.Fatalf("disk = %q, want buffer content", got)
	}
}
