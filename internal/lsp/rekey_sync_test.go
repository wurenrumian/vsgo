package lsp

import (
	"strings"
	"testing"
)

// The app's rename rekey sequence (Untrack old URI -> move the doc to
// its new URI -> Track) must emit didClose for the old URI and didOpen
// for the new one, leaving nothing tracked under the old URI.
func TestRekeySequenceDidCloseOldDidOpenNew(t *testing.T) {
	mgr, ft, doc := s2NewManager(t, s2Script{})
	defer mgr.Close()
	oldURI := doc.uri
	newURI := "file:///proj/renamed.go"

	mgr.syncOnce() // start + didOpen(old)
	s2WaitFor(t, "didOpen old", func() bool { return ft.lastProc() != nil && ft.lastProc().count("textDocument/didOpen") == 1 })

	mgr.Untrack(oldURI)
	doc.uri = newURI
	mgr.Track(doc)
	mgr.syncOnce()

	proc := ft.lastProc()
	s2WaitFor(t, "didOpen new", func() bool { return proc.count("textDocument/didOpen") == 2 })
	recs := proc.methods()
	closeIdx, openNewIdx := -1, -1
	for i, r := range recs {
		params := string(r.Params)
		switch {
		case r.Method == "textDocument/didClose" && strings.Contains(params, oldURI):
			closeIdx = i
		case r.Method == "textDocument/didOpen" && strings.Contains(params, newURI):
			openNewIdx = i
		}
	}
	if closeIdx < 0 {
		t.Fatalf("no didClose for old URI %q in %v", oldURI, recs)
	}
	if openNewIdx < 0 {
		t.Fatalf("no didOpen for new URI %q in %v", newURI, recs)
	}
	if closeIdx > openNewIdx {
		t.Fatalf("didClose(%d) must precede didOpen-new(%d): %v", closeIdx, openNewIdx, recs)
	}
	if mgr.doc(oldURI) != nil {
		t.Fatal("old URI still tracked after rekey")
	}
	if mgr.doc(newURI) == nil {
		t.Fatal("new URI not tracked after rekey")
	}
}
