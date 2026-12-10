package buffers

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/transport"
)

// A3/T-0080: the save-time guard verdicts. The buffer is dirtied
// first; the disk then changes underneath it (same-size and
// different-size), is rewritten identically, vanishes, or stays
// put. Chtimes pins the mtime so the same-size case cannot hide
// inside one filesystem tick.
func TestCheckSaveConflictVerdicts(t *testing.T) {
	root := t.TempDir()
	lt, err := transport.NewLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(lt)
	abs := filepath.Join(root, "a.txt")
	if err := os.WriteFile(abs, []byte("alpha\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Pin DiskMod to a known time so later rewrites are detectable
	// even within the same filesystem tick.
	pinned := time.Unix(1_700_000_000, 0)
	if err := os.Chtimes(abs, pinned, pinned); err != nil {
		t.Fatal(err)
	}
	d, err := m.Open("a.txt")
	if err != nil {
		t.Fatal(err)
	}
	d.DiskMod = pinned // Open's Stat may predate the Chtimes on coarse clocks
	end := len(d.Buffer.String())
	d.Buffer.Edit(editor.Edit{Start: end, End: end, Text: "mine\n"})

	if got := m.CheckSaveConflict(d); got != SaveOK {
		t.Fatalf("untouched disk: verdict = %v, want SaveOK", got)
	}

	bump := func(data string) {
		t.Helper()
		if err := os.WriteFile(abs, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
		later := pinned.Add(2 * time.Second)
		if err := os.Chtimes(abs, later, later); err != nil {
			t.Fatal(err)
		}
	}

	// Same size, different content, newer mtime: changed.
	bump("omega\n") // 6 bytes, like "alpha\n"
	if got := m.CheckSaveConflict(d); got != SaveChanged {
		t.Fatalf("same-size external edit: verdict = %v, want SaveChanged", got)
	}

	// Different size: changed.
	bump("omega longer\n")
	if got := m.CheckSaveConflict(d); got != SaveChanged {
		t.Fatalf("different-size external edit: verdict = %v, want SaveChanged", got)
	}

	// Identical rewrite (touch): content confirms, passes.
	bump("alpha\n")
	if got := m.CheckSaveConflict(d); got != SaveOK {
		t.Fatalf("identical rewrite: verdict = %v, want SaveOK", got)
	}

	// Vanished: gone.
	if err := os.Remove(abs); err != nil {
		t.Fatal(err)
	}
	if got := m.CheckSaveConflict(d); got != SaveGone {
		t.Fatalf("deleted file: verdict = %v, want SaveGone", got)
	}
}

// The documented blind spot: a same-size edit stamped back to the
// snapshot's mtime short-circuits to SaveOK (FetchExternal shares
// this口径). Locked in so the limitation is a decision, not a drift.
func TestCheckSaveConflictSameTickBlindSpot(t *testing.T) {
	root := t.TempDir()
	lt, err := transport.NewLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(lt)
	abs := filepath.Join(root, "a.txt")
	if err := os.WriteFile(abs, []byte("alpha\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pinned := time.Unix(1_700_000_000, 0)
	if err := os.Chtimes(abs, pinned, pinned); err != nil {
		t.Fatal(err)
	}
	d, err := m.Open("a.txt")
	if err != nil {
		t.Fatal(err)
	}
	d.DiskMod = pinned
	d.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "x"})

	if err := os.WriteFile(abs, []byte("omega\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(abs, pinned, pinned); err != nil {
		t.Fatal(err)
	}
	if got := m.CheckSaveConflict(d); got != SaveOK {
		t.Fatalf("same-tick same-size edit: verdict = %v, want SaveOK (documented short-circuit)", got)
	}
}

// Reload discards the dirty buffer, adopts the disk version clean,
// and re-baselines so a second check passes.
func TestReloadDiscardsAndRebaselines(t *testing.T) {
	root := t.TempDir()
	lt, err := transport.NewLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(lt)
	abs := filepath.Join(root, "a.txt")
	if err := os.WriteFile(abs, []byte("alpha\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := m.Open("a.txt")
	if err != nil {
		t.Fatal(err)
	}
	end := len(d.Buffer.String())
	d.Buffer.Edit(editor.Edit{Start: end, End: end, Text: "mine\n"})
	if err := os.WriteFile(abs, []byte("omega\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	later := d.DiskMod.Add(2 * time.Second)
	if err := os.Chtimes(abs, later, later); err != nil {
		t.Fatal(err)
	}
	if got := m.CheckSaveConflict(d); got != SaveChanged {
		t.Fatalf("verdict = %v, want SaveChanged", got)
	}
	if err := m.Reload(d); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	if got := d.Buffer.String(); got != "omega\n" {
		t.Errorf("buffer = %q, want disk version", got)
	}
	if d.Buffer.Modified() {
		t.Error("reloaded doc should be clean")
	}
	if d.Conflict {
		t.Error("reloaded doc should not be conflicted")
	}
	if got := m.CheckSaveConflict(d); got != SaveOK {
		t.Errorf("after reload: verdict = %v, want SaveOK", got)
	}
	// Overwrite path baseline: a save after an edit re-baselines,
	// so a following touched-identical rewrite passes.
	d.Buffer.Edit(editor.Edit{Start: len("omega\n"), End: len("omega\n"), Text: "two\n"})
	if err := m.Save(d); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if err := os.WriteFile(abs, []byte("omega\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dfresh, err := m.Open("a.txt") // already open: same doc, sanity only
	if err != nil || dfresh != d {
		t.Fatalf("reopen = %p err=%v", dfresh, err)
	}
	saved, err := os.ReadFile(abs)
	if err != nil || string(saved) != "omega\ntwo\n" {
		t.Fatalf("disk after Save = %q err=%v", saved, err)
	}
}
