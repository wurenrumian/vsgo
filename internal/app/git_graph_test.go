package app

import (
	"testing"

	"vsgo/internal/gitsvc"
)

func TestGitGraphRowsLinear(t *testing.T) {
	rows := gitGraphRows([]gitsvc.LogCommit{
		{Hash: "c", Parents: []string{"b"}},
		{Hash: "b", Parents: []string{"a"}},
		{Hash: "a"},
	})
	if len(rows) != 3 {
		t.Fatalf("rows = %d, want 3", len(rows))
	}
	for i, r := range rows {
		if r.Lane != 0 || r.Lanes != 1 {
			t.Fatalf("row %d = lane %d lanes %d, want 0/1", i, r.Lane, r.Lanes)
		}
	}
	for i := 0; i < 2; i++ {
		if len(rows[i].Parents) != 1 || rows[i].Parents[0] != 0 {
			t.Fatalf("row %d parents = %v, want [0]", i, rows[i].Parents)
		}
	}
	if len(rows[2].Parents) != 0 {
		t.Fatalf("root parents = %v, want none", rows[2].Parents)
	}
	if rows[0].Before[0] {
		t.Error("HEAD should not expect a line from above")
	}
	if !rows[1].Before[0] || !rows[1].After[0] {
		t.Errorf("middle row occupancy = before %v after %v, want both", rows[1].Before, rows[1].After)
	}
}

func TestGitGraphRowsMergeAndJoin(t *testing.T) {
	rows := gitGraphRows([]gitsvc.LogCommit{
		{Hash: "m", Parents: []string{"a", "b"}},
		{Hash: "a", Parents: []string{"base"}},
		{Hash: "b", Parents: []string{"base"}},
		{Hash: "base"},
	})
	if len(rows) != 4 {
		t.Fatalf("rows = %d, want 4", len(rows))
	}
	if rows[0].Lane != 0 || len(rows[0].Parents) != 2 || rows[0].Parents[0] != 0 || rows[0].Parents[1] != 1 {
		t.Fatalf("merge row = lane %d parents %v, want lane 0 parents [0 1]", rows[0].Lane, rows[0].Parents)
	}
	if rows[1].Lane != 0 {
		t.Fatalf("first parent lane = %d, want 0", rows[1].Lane)
	}
	if rows[2].Lane != 1 || len(rows[2].Parents) != 1 || rows[2].Parents[0] != 0 {
		t.Fatalf("side branch row = lane %d parents %v, want lane 1 parent 0", rows[2].Lane, rows[2].Parents)
	}
	if rows[3].Lane != 0 {
		t.Fatalf("base lane = %d, want 0", rows[3].Lane)
	}
}

func TestSameLogCommitsParents(t *testing.T) {
	a := []gitsvc.LogCommit{{Hash: "a", Parents: []string{"b"}}}
	b := []gitsvc.LogCommit{{Hash: "a", Parents: []string{"b"}}}
	if !sameLogCommits(a, b) {
		t.Fatal("identical logs compare unequal")
	}
	b[0].Parents[0] = "c"
	if sameLogCommits(a, b) {
		t.Fatal("parent change was not seen")
	}
}

// A parent outside the fetched window keeps its lane open (history
// continues below the list) and a root with no parent closes its own.
func TestGitGraphRowsTruncatedParent(t *testing.T) {
	rows := gitGraphRows([]gitsvc.LogCommit{
		{Hash: "tip", Parents: []string{"outside"}},
	})
	if len(rows) != 1 || rows[0].Lane != 0 || rows[0].Parents[0] != 0 {
		t.Fatalf("rows = %+v", rows)
	}
	if rows[0].Before[0] {
		t.Error("tip should not expect a line from above")
	}
	if !rows[0].After[0] {
		t.Error("truncated parent should keep the lane open below the tip")
	}
}
