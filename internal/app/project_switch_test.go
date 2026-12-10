package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/transport"
)

// T-0059: switching projects settles the outgoing project first —
// a refused discard confirm aborts the switch untouched, an accepted
// one lets it proceed. Covers the local dialog entry
// (openProjectLocal, settleBeforeProjectSwitch); the confirm seam is
// the same confirmDialog the CloseDoc/quit/Close Remote tests drive.

// dirtyREADME opens README.md in the tree fixture and edits it.
func dirtyREADME(t *testing.T, a *App) string {
	t.Helper()
	d := a.openRel("README.md", nil, false)
	if d == nil {
		t.Fatal("README.md did not open")
	}
	d.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "x"})
	if !d.Buffer.Modified() {
		t.Fatal("buffer not modified after edit")
	}
	return d.Buffer.String()
}

func TestProjectSwitchDirtyConfirmRejectThenAccept(t *testing.T) {
	a, _ := openTreeApp(t)
	oldRoot := a.projectName.Peek()
	text := dirtyREADME(t, a)
	oldBufs := a.bufs

	other := tempDirRetry(t)
	if err := os.WriteFile(filepath.Join(other, "other.txt"), []byte("other\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Refusal: still in the old project, text and manager untouched,
	// exactly one per-document confirm naming the dirty file.
	var calls []string
	allow := false
	a.confirmDialog = func(msg, label string) bool {
		calls = append(calls, msg+"|"+label)
		return allow
	}
	a.openProjectLocal(other)
	if len(calls) != 1 || !strings.Contains(calls[0], "README.md") || !strings.Contains(calls[0], "Close without saving") {
		t.Fatalf("confirm calls = %v, want one discard confirm for README.md", calls)
	}
	if a.projectName.Peek() != oldRoot {
		t.Fatalf("project switched despite refusal: root = %q, want %q", a.projectName.Peek(), oldRoot)
	}
	if a.bufs != oldBufs {
		t.Fatal("buffers manager replaced despite refused switch")
	}
	d, ok := a.bufs.Get("README.md")
	if !ok || d.Buffer.String() != text || !d.Buffer.Modified() {
		t.Fatalf("dirty doc disturbed by refused switch: ok=%v text=%q", ok, d.Buffer.String())
	}

	// Acceptance: the switch proceeds and the old project is gone.
	allow = true
	a.openProjectLocal(other)
	if got, want := a.projectName.Peek(), filepath.Clean(other); got != want {
		t.Fatalf("root after accepted switch = %q, want %q", got, want)
	}
	if _, ok := a.bufs.Get("README.md"); ok {
		t.Fatal("old project's README.md still open after switch")
	}
}

// The forced snapshot inside openProject (the missed-entry fallback)
// must capture a pure cursor move: no edit action calls
// saveSessionSoon on this path, so only openProject's own snapshot
// can land the new caret in the old project's session.
func TestOpenProjectForcesSessionSnapshot(t *testing.T) {
	a, tt := openTreeApp(t)
	oldKey := a.projectKey
	d := a.openRel("README.md", nil, false)
	if d == nil || d.State == nil {
		t.Fatalf("README.md did not open with an editor State: %+v", d)
	}
	tt.Advance(100 * time.Millisecond)
	d.State.GoTo(editor.Pos{Line: 0, Col: 3})
	tt.Advance(50 * time.Millisecond)
	// Deliberately no saveSessionSoon() here.

	lt, err := transport.NewLocal(tempDirRetry(t))
	if err != nil {
		t.Fatal(err)
	}
	a.openProject(lt) // direct: bypasses the entry-level settle

	ses, ok := a.settings.Sessions[oldKey]
	if !ok {
		t.Fatalf("no session snapshot under old key %q", oldKey)
	}
	if got := ses.Cursors["README.md"]; got != (FileCursor{Line: 0, Col: 3}) {
		t.Fatalf("snapshot cursor = %+v, want {0 3} (forced snapshot missed the cursor move)", got)
	}
	if ses.Active != "README.md" {
		t.Fatalf("snapshot active = %q, want README.md", ses.Active)
	}
	found := false
	for _, f := range ses.OpenFiles {
		if f == "README.md" {
			found = true
		}
	}
	if !found {
		t.Fatalf("snapshot open files = %v, want README.md", ses.OpenFiles)
	}
}

// Residual spot-check (T-0059): the standalone commit-diff pair is
// the easiest damaging leftover — the main view renders it whenever
// commitDiff != "" && diffState != nil, flashing the old project's
// diff over the new project — so assert that pair plus the cheap
// signal leftovers in the same switch. A clean switch must also ask
// no confirm at all.
func TestProjectSwitchClearsResidualState(t *testing.T) {
	a, _ := openTreeApp(t)
	a.commitDiff.Set("src/top.go")
	a.diffState = &editor.DiffState{}
	a.diagCount.Set(9)
	a.treeSel.Set("src")
	a.previewRel = "README.md"
	a.searchQuery.Set("hello")
	a.searchResults.Set([]searchHit{{Rel: "README.md", Line: 1}})
	a.searchSel.Set("x")
	a.gitSel.Set("README.md")
	a.branches.Set(nil)
	a.blameRel.Set("README.md")
	genBefore := a.searchGen

	confirms := 0
	a.confirmDialog = func(string, string) bool { confirms++; return true }
	a.openProjectLocal(tempDirRetry(t))

	if confirms != 0 {
		t.Fatalf("clean switch asked %d confirms, want 0", confirms)
	}
	if got := a.commitDiff.Peek(); got != "" {
		t.Errorf("commitDiff = %q after switch, want empty", got)
	}
	if a.diffState != nil {
		t.Error("diffState survived the switch, want nil")
	}
	if got := a.diagCount.Peek(); got != 0 {
		t.Errorf("diagCount = %d after switch, want 0", got)
	}
	if got := a.treeSel.Peek(); got != "" {
		t.Errorf("treeSel = %q after switch, want empty", got)
	}
	if a.previewRel != "" {
		t.Errorf("previewRel = %q after switch, want empty", a.previewRel)
	}
	if got := a.searchResults.Peek(); len(got) != 0 {
		t.Errorf("searchResults = %v after switch, want empty", got)
	}
	if a.searchGen <= genBefore {
		t.Errorf("searchGen = %d, want > %d (in-flight results invalidated)", a.searchGen, genBefore)
	}
	if got := a.gitSel.Peek(); got != "" {
		t.Errorf("gitSel = %q after switch, want empty", got)
	}
	if got := a.blameRel.Peek(); got != "" {
		t.Errorf("blameRel = %q after switch, want empty", got)
	}
}
