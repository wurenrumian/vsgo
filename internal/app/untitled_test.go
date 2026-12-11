package app

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
	"vsgo/internal/lsp"
)

func TestUntitledCommandCreatesDraft(t *testing.T) {
	a, tt, _ := openBatch20App(t, map[string]string{"a.txt": "a\n"})
	symCalls := 0
	a.symbolSource = func(context.Context, string) ([]lsp.Symbol, error) {
		symCalls++
		return nil, nil
	}
	cmd, ok := a.commandByID("workbench.action.files.newUntitledFile")
	if !ok || cmd.Category != "File" || cmd.Run == nil {
		t.Fatalf("command = %+v ok=%v", cmd, ok)
	}
	a.runCommandByID("workbench.action.files.newUntitledFile")
	tt.Advance(50 * time.Millisecond)
	d := a.activeDoc()
	if d == nil || d.Rel != "untitled:1" {
		t.Fatalf("active doc = %v, want untitled:1", d)
	}
	if d.Name() != "Untitled-1" || d.DisplayPath() != "Untitled-1" || d.URI() != "" {
		t.Fatalf("name=%q display=%q uri=%q", d.Name(), d.DisplayPath(), d.URI())
	}
	if d.Transient || d.State.ReadOnly {
		t.Fatalf("transient=%v readonly=%v, want pinned editable", d.Transient, d.State.ReadOnly)
	}
	if !slices.Contains(a.tabs.Peek(), d) {
		t.Fatal("draft not in tabs")
	}
	if symCalls != 0 {
		t.Fatalf("symbolSource called %d times for untitled, want 0 (not LSP-tracked)", symCalls)
	}
	d.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "draft\n"})
	if !d.Buffer.Modified() {
		t.Fatal("edit did not dirty the draft buffer")
	}
	if a.activeRel.Peek() != d.Rel {
		t.Fatalf("activeRel = %q, want %q", a.activeRel.Peek(), d.Rel)
	}
}

func TestUntitledSaveDocOpensSaveAs(t *testing.T) {
	a, _, dir := openBatch20App(t, map[string]string{"a.txt": "a\n"})
	a.runCommandByID("workbench.action.files.newUntitledFile")
	d := a.activeDoc()
	if d == nil {
		t.Fatal("no draft created")
	}
	d.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "hello untitled\n"})
	calls := 0
	a.saveAsDialog = func(initial string) (string, bool) {
		calls++
		if want := a.proj.T.RelToAbs("untitled.txt"); initial != want {
			t.Errorf("saveAsDialog initial = %q, want %q", initial, want)
		}
		return filepath.Join(dir, "draft.txt"), true
	}
	if a.saveDoc(d) {
		t.Fatal("saveDoc on untitled = true, want false (Save As seam)")
	}
	if calls != 1 {
		t.Fatalf("saveAsDialog calls = %d, want 1", calls)
	}
	if got := diskText(t, dir, "draft.txt"); got != "hello untitled\n" {
		t.Fatalf("draft.txt = %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "untitled:1")); !os.IsNotExist(err) {
		t.Fatalf("synthetic file stat err = %v, want not exist", err)
	}
	if d.Rel != "draft.txt" || d.Buffer.Modified() {
		t.Fatalf("after save rel=%q modified=%v", d.Rel, d.Buffer.Modified())
	}
	if got, ok := a.bufs.Get("draft.txt"); !ok || got != d {
		t.Fatalf("Get(draft.txt) = %v, %v", got, ok)
	}
	if _, ok := a.bufs.Get("untitled:1"); ok {
		t.Fatal("doc still under synthetic key")
	}
	if a.activeRel.Peek() != "draft.txt" {
		t.Fatalf("activeRel = %q, want draft.txt", a.activeRel.Peek())
	}
}

func TestUntitledSessionExcludesDraft(t *testing.T) {
	a, _, _ := openBatch20App(t, map[string]string{"a.txt": "a\n"})
	a.openRel("a.txt", nil, false)
	a.runCommandByID("workbench.action.files.newUntitledFile")
	d := a.activeDoc()
	if d == nil || !d.Untitled() {
		t.Fatalf("active = %v, want untitled draft", d)
	}
	d.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "unsaved\n"})
	if a.langOverrides == nil {
		a.langOverrides = map[string]string{}
	}
	a.langOverrides[d.Rel] = "go"
	a.saveSessionSoon()
	ses, ok := a.settings.Sessions[a.projectKey]
	if !ok {
		t.Fatal("no session snapshot")
	}
	if slices.Contains(ses.OpenFiles, d.Rel) || slices.Contains(ses.Transient, d.Rel) {
		t.Fatalf("session OpenFiles=%v Transient=%v contain draft", ses.OpenFiles, ses.Transient)
	}
	if ses.Active == d.Rel {
		t.Fatalf("session Active = %q (draft)", ses.Active)
	}
	if _, ok := ses.Languages[d.Rel]; ok {
		t.Fatalf("session Languages contain draft override: %v", ses.Languages)
	}
	if _, ok := ses.Cursors[d.Rel]; ok {
		t.Fatalf("session Cursors contain draft: %v", ses.Cursors)
	}
}

func TestUntitledCloseCancelStaysOpen(t *testing.T) {
	a, _, _ := openBatch20App(t, map[string]string{"a.txt": "a\n"})
	a.runCommandByID("workbench.action.files.newUntitledFile")
	d := a.activeDoc()
	d.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "keep me\n"})
	a.closeDialog = func(*buffers.Doc) closeChoice { return closeCancel }
	a.CloseDoc(d.Rel)
	got, ok := a.bufs.Get(d.Rel)
	if !ok || got != d || !got.Buffer.Modified() {
		t.Fatalf("after Cancel draft open=%v modified=%v", ok, got != nil && got.Buffer.Modified())
	}
}

func TestUntitledCloseSaveGoesThroughSaveAsAndStaysOpen(t *testing.T) {
	a, _, dir := openBatch20App(t, map[string]string{"a.txt": "a\n"})
	a.runCommandByID("workbench.action.files.newUntitledFile")
	d := a.activeDoc()
	d.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "save me\n"})
	a.closeDialog = func(*buffers.Doc) closeChoice { return closeSave }
	a.saveAsDialog = func(string) (string, bool) {
		return filepath.Join(dir, "saved.txt"), true
	}
	a.CloseDoc(d.Rel)
	// Residual (spec): Save on untitled routes to Save As and the
	// (now re-keyed) tab stays open instead of closing.
	if _, ok := a.bufs.Get("untitled:1"); ok {
		t.Fatal("doc still under synthetic key after close-save")
	}
	got, ok := a.bufs.Get("saved.txt")
	if !ok || got != d {
		t.Fatalf("Get(saved.txt) = %v, %v; want re-keyed tab still open", got, ok)
	}
	if d.Buffer.Modified() {
		t.Fatal("buffer still dirty after Save As")
	}
	if text := diskText(t, dir, "saved.txt"); text != "save me\n" {
		t.Fatalf("saved.txt = %q", text)
	}
}

func TestUntitledSearchSkipsDraft(t *testing.T) {
	a, _, _ := openBatch20App(t, map[string]string{"a.txt": "a\n"})
	a.runCommandByID("workbench.action.files.newUntitledFile")
	d := a.activeDoc()
	d.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "needle\n"})
	rels, hits := a.dirtySearchData(searchOptions{}, nil)
	if slices.Contains(rels, d.Rel) || len(hits) != 0 {
		t.Fatalf("dirtySearchData rels=%v hits=%v, want draft skipped", rels, hits)
	}
}

func TestUntitledSaveAllTriggersSaveAsOnce(t *testing.T) {
	a, _, dir := openBatch20App(t, map[string]string{"a.txt": "a\n"})
	real := dirtyDoc(t, a, "a.txt", "edit\n")
	a.runCommandByID("workbench.action.files.newUntitledFile")
	d := a.activeDoc()
	d.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "draft body\n"})
	calls := 0
	a.saveAsDialog = func(string) (string, bool) {
		calls++
		return filepath.Join(dir, "draft.txt"), true
	}
	a.saveAllDocs()
	if got := diskText(t, dir, "a.txt"); got != "a\nedit\n" {
		t.Fatalf("a.txt = %q, want saved", got)
	}
	if calls != 1 {
		t.Fatalf("saveAsDialog calls = %d, want 1", calls)
	}
	if got := diskText(t, dir, "draft.txt"); got != "draft body\n" {
		t.Fatalf("draft.txt = %q", got)
	}
	if real.Buffer.Modified() || d.Buffer.Modified() {
		t.Fatal("a doc is still modified after Save All")
	}
}

// LSP-only actions must not reach for a server or a URI for a draft.
func TestUntitledLSPActionsNoOp(t *testing.T) {
	a, _, _ := openBatch20App(t, map[string]string{"a.txt": "a\n"})
	a.runCommandByID("workbench.action.files.newUntitledFile")
	d := a.activeDoc()
	if d == nil || !d.Untitled() {
		t.Fatal("no untitled draft")
	}
	a.runCommandByID("editor.action.formatDocument")
	a.runCommandByID("editor.action.rename")
	if a.renameOpen.Peek() {
		t.Fatal("rename panel opened for an untitled draft")
	}
	a.gotoDefinition(d, 0)
	a.findReferences(d, 0)
	a.gotoTypeDefinition(d, 0)
}
