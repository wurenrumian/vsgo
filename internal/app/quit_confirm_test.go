package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui/editor"
)

func TestQuitNeedsExtraConfirm(t *testing.T) {
	cases := []struct {
		setting bool
		dirty   int
		want    bool
	}{
		{false, 0, false},
		{false, 2, false}, // dirty flow handles it, never an extra confirm
		{true, 0, true},
		{true, 3, false},
	}
	for _, c := range cases {
		if got := quitNeedsExtraConfirm(c.setting, c.dirty); got != c.want {
			t.Errorf("quitNeedsExtraConfirm(%v, %d) = %v, want %v", c.setting, c.dirty, got, c.want)
		}
	}
}

// confirmQuit wiring through the confirmDialog seam (no native
// dialog under test): clean tree + setting on asks once; setting
// off never asks; dirty docs ask per document (existing flow) and
// a cancel aborts.
func TestConfirmQuitPaths(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	var calls []string
	a.confirmDialog = func(msg, ok string) bool {
		calls = append(calls, msg)
		return false
	}
	if !a.confirmQuit() {
		t.Error("setting off, clean: confirmQuit = false, want true (no dialog, quit allowed)")
	}
	if len(calls) != 0 {
		t.Fatalf("setting off asked %v, want no dialogs", calls)
	}
	a.settings.ConfirmBeforeQuit = true
	if a.confirmQuit() {
		t.Error("setting on, clean, user cancels: confirmQuit = true, want false")
	}
	if len(calls) != 1 || !strings.Contains(calls[0], "Quit") {
		t.Fatalf("dialogs = %v, want one Quit confirm", calls)
	}
	a.confirmDialog = func(msg, ok string) bool { return true }
	if !a.confirmQuit() {
		t.Error("setting on, clean, user confirms: confirmQuit = false, want true")
	}

	// Dirty document: per-doc existing flow, cancel aborts.
	b, _ := openTreeApp(t)
	d := b.openRel("README.md", nil, false)
	if d == nil {
		t.Fatal("README.md did not open")
	}
	d.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "x"})
	b.settings.ConfirmBeforeQuit = true
	var dirtyCalls []string
	b.confirmDialog = func(msg, ok string) bool {
		dirtyCalls = append(dirtyCalls, msg)
		return false
	}
	if b.confirmQuit() {
		t.Error("dirty doc, user cancels discard: confirmQuit = true, want false")
	}
	if len(dirtyCalls) != 1 || !strings.Contains(dirtyCalls[0], "README.md") {
		t.Fatalf("dirty dialogs = %v, want one per-document confirm naming the file", dirtyCalls)
	}
	b.confirmDialog = func(msg, ok string) bool { return true }
	if !b.confirmQuit() {
		t.Error("dirty doc, user discards: confirmQuit = false, want true")
	}
}
