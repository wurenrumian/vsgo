package main

import (
	"reflect"
	"testing"
)

func TestParseListOutput(t *testing.T) {
	got := parseListOutput([]byte("TestB\nTestA\nBenchmarkC\nok  \tvsgo/internal/app\t0.1s\n"))
	want := []string{"TestA", "TestB"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseListOutput = %v, want %v", got, want)
	}
}

func TestShardNamesCoversAll(t *testing.T) {
	names := []string{"T0", "T1", "T2", "T3", "T4", "T5", "T6", "T7", "T8", "T9"}
	groups := shardNames(names, 3)
	if len(groups) != 3 {
		t.Fatalf("groups = %d, want 3", len(groups))
	}
	seen := map[string]int{}
	for _, group := range groups {
		for _, name := range group {
			seen[name]++
		}
	}
	for _, name := range names {
		if seen[name] != 1 {
			t.Fatalf("%s appears %d times, want 1", name, seen[name])
		}
	}
	if len(groups[0]) != 4 || len(groups[1]) != 3 || len(groups[2]) != 3 {
		t.Fatalf("unbalanced shards: %d/%d/%d, want 4/3/3", len(groups[0]), len(groups[1]), len(groups[2]))
	}
}

func TestShardNamesCapsAtTestCount(t *testing.T) {
	groups := shardNames([]string{"TestA", "TestB"}, 8)
	if len(groups) != 2 {
		t.Fatalf("groups = %d, want 2", len(groups))
	}
}

func TestRunPattern(t *testing.T) {
	got := runPattern([]string{"TestA", "TestB"})
	if want := "^(TestA|TestB)$"; got != want {
		t.Fatalf("runPattern = %q, want %q", got, want)
	}
}

func TestWithCount(t *testing.T) {
	if got, want := withCount([]string{"-short"}), []string{"-short", "-count=1"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("withCount = %v, want %v", got, want)
	}
	if got, want := withCount([]string{"-count=5"}), []string{"-count=5"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("withCount existing = %v, want %v", got, want)
	}
	if got, want := withCount([]string{"-count", "5"}), []string{"-count", "5"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("withCount separate = %v, want %v", got, want)
	}
}
