package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/transport"
)

// Project switching is a replacement: the outgoing bundle is settled
// (dirty docs confirm) and destroyed, and its session snapshot carries
// the layout to the next open.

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
	a.gitState.commitDiff.Set("src/top.go")
	a.diffState = &editor.DiffState{}
	a.diagCount.Set(9)
	a.treeSel.Set("src")
	a.previewRel = "README.md"
	a.search.query.Set("hello")
	a.search.results.Set([]searchHit{{Rel: "README.md", Line: 1}})
	a.search.sel.Set("x")
	a.gitState.sel.Set("README.md")
	a.gitState.branches.Set(nil)
	a.gitState.blameRel.Set("README.md")
	genBefore := a.search.gen

	confirms := 0
	a.confirmDialog = func(string, string) bool { confirms++; return true }
	a.openProjectLocal(tempDirRetry(t))

	if confirms != 0 {
		t.Fatalf("clean switch asked %d confirms, want 0", confirms)
	}
	if got := a.gitState.commitDiff.Peek(); got != "" {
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
	if got := a.search.results.Peek(); len(got) != 0 {
		t.Errorf("searchResults = %v after switch, want empty", got)
	}
	if a.search.gen <= genBefore {
		t.Errorf("searchGen = %d, want > %d (in-flight results invalidated)", a.search.gen, genBefore)
	}
	if got := a.gitState.sel.Peek(); got != "" {
		t.Errorf("gitSel = %q after switch, want empty", got)
	}
	if got := a.gitState.blameRel.Peek(); got != "" {
		t.Errorf("blameRel = %q after switch, want empty", got)
	}
}
