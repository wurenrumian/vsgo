package app

import (
	"strings"
	"testing"
	"time"

	"vsgo/internal/gitsvc"
)

func TestSubmoduleSectionRenders(t *testing.T) {
	skipIfShort(t)
	a, tt := openGitFixture(t)
	a.gitState.submodules.Set([]gitsvc.Submodule{
		{Path: "vendor/lib", Hash: "abcdef1234567890", State: '-'},
	})
	if err := tt.Click("Source Control"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(150 * time.Millisecond)
	joined := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"SUBMODULES (1)", "vendor/lib", "abcdef1"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("SCM view missing %q; texts=%q", want, tt.Texts())
		}
	}
	if got := submoduleStateText('-'); got != "-" {
		t.Errorf("submoduleStateText('-') = %q, want -", got)
	}
	if got := submoduleStateText(' '); strings.TrimSpace(got) != "" {
		t.Errorf("submoduleStateText(' ') = %q, want blank", got)
	}
	if got := submoduleShortHash("abcdef1234567890"); got != "abcdef1" {
		t.Errorf("submoduleShortHash = %q, want abcdef1", got)
	}
	if err := tt.Click("Update Submodule vendor/lib"); err != nil {
		t.Fatalf("update button: %v (texts=%q)", err, tt.Texts())
	}
	if !pollUntil(tt, func() bool { return a.gitState.busy.Peek() == "" }) {
		t.Fatalf("busy stuck at %q after submodule update attempt", a.gitState.busy.Peek())
	}
}

func TestSubmoduleRowRevealsInExplorer(t *testing.T) {
	skipIfShort(t)
	a, tt := openGitFixture(t)
	a.gitState.submodules.Set([]gitsvc.Submodule{
		{Path: "vendor/lib", Hash: "abcdef1234567890", State: '-'},
	})
	if err := tt.Click("Source Control"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(150 * time.Millisecond)
	// First click selects the row; the reclick activates it.
	for i := range 2 {
		if err := tt.Click("vendor/lib"); err != nil {
			t.Fatalf("submodule row click %d: %v (texts=%q)", i, err, tt.Texts())
		}
		tt.Advance(50 * time.Millisecond)
	}
	if !pollUntil(tt, func() bool { return a.activity.Peek() == "explorer" }) {
		t.Fatalf("row clicks did not reveal in Explorer (activity=%q, treeSel=%q)", a.activity.Peek(), a.treeSel.Peek())
	}
}

func TestUpdateAllSubmodulesCommand(t *testing.T) {
	skipIfShort(t)
	a, tt := openGitFixture(t)
	if !a.runCommandByID("git.updateSubmodules") {
		t.Fatal("runCommandByID(git.updateSubmodules) = false, want true")
	}
	// The fixture repo has no submodules: update-all is a no-op that
	// must clear busy once it lands.
	if !pollUntil(tt, func() bool { return a.gitState.busy.Peek() == "" }) {
		t.Fatalf("busy stuck at %q after no-op submodule update", a.gitState.busy.Peek())
	}
}
