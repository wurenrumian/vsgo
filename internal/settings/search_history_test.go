package settings

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"
)

func TestNormalizeSearchHistory(t *testing.T) {
	got := NormalizeSearchHistory([]string{" a ", "", "a", "B", "b", "  "})
	if !slices.Equal(got, []string{"a", "B", "b"}) {
		t.Fatalf("normalize = %v, want [a B b]", got)
	}
	var many []string
	for i := range 25 {
		many = append(many, fmt.Sprintf("q%d", i))
	}
	if got := NormalizeSearchHistory(many); len(got) != MaxSearchHistory || got[0] != "q0" || got[len(got)-1] != "q19" {
		t.Fatalf("cap = %v (len %d), want first 20", got, len(got))
	}
}

func TestSearchHistoryRoundTrip(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "settings.json")
	s := Default()
	s.SearchHistory = PushSearchHistory(PushSearchHistory(nil, "deep"), "package")
	if err := SaveFile(p, s, []string{"searchHistory"}, nil); err != nil {
		t.Fatal(err)
	}
	got := Load(p, []string{"searchHistory"}, nil)
	if !slices.Equal(got.SearchHistory, []string{"package", "deep"}) {
		t.Fatalf("round-trip = %v, want [package deep]", got.SearchHistory)
	}
	push := PushSearchHistory(got.SearchHistory, "deep")
	if !slices.Equal(push, []string{"deep", "package"}) {
		t.Fatalf("dedupe push = %v, want [deep package]", push)
	}
	if got := PushSearchHistory(push, " "); !slices.Equal(got, push) {
		t.Fatalf("blank push = %v, want unchanged %v", got, push)
	}
}
