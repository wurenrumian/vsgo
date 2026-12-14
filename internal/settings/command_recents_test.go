package settings

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"
)

func TestCommandRecentsNormalizePush(t *testing.T) {
	got := NormalizeCommandRecents([]string{" a ", "", "a", "B", "b", "  "})
	if !slices.Equal(got, []string{"a", "B", "b"}) {
		t.Fatalf("normalize = %v, want [a B b]", got)
	}
	var many []string
	for i := range 15 {
		many = append(many, fmt.Sprintf("cmd%d", i))
	}
	if got := NormalizeCommandRecents(many); len(got) != MaxCommandRecents || got[0] != "cmd0" || got[len(got)-1] != "cmd9" {
		t.Fatalf("cap = %v (len %d), want first 10", got, len(got))
	}
	push := PushCommandRecents([]string{"x", "y"}, "y")
	if !slices.Equal(push, []string{"y", "x"}) {
		t.Fatalf("dedupe push = %v, want [y x]", push)
	}
	if got := PushCommandRecents(push, " "); !slices.Equal(got, push) {
		t.Fatalf("blank push = %v, want unchanged %v", got, push)
	}
}

func TestCommandRecentsRoundTrip(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "settings.json")
	s := Default()
	s.CommandRecents = PushCommandRecents(PushCommandRecents(nil, "cmd.a"), "cmd.b")
	if err := SaveFile(p, s, []string{"searchHistory"}, []string{"commandRecents"}); err != nil {
		t.Fatal(err)
	}
	got := Load(p, []string{"searchHistory"}, []string{"commandRecents"})
	if !slices.Equal(got.CommandRecents, []string{"cmd.b", "cmd.a"}) {
		t.Fatalf("round-trip = %v, want [cmd.b cmd.a]", got.CommandRecents)
	}
	push := PushCommandRecents(got.CommandRecents, "cmd.a")
	if !slices.Equal(push, []string{"cmd.a", "cmd.b"}) {
		t.Fatalf("dedupe push after load = %v, want [cmd.a cmd.b]", push)
	}
}
