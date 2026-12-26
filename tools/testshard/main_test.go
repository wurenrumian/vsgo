package main

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestSplitRunPatternStaysUnderWindowsLimit(t *testing.T) {
	var names []string
	for i := range 400 {
		names = append(names, "TestVeryLongGeneratedName_"+strings.Repeat("abcdefghij", 2)+"_"+strconv.Itoa(i))
	}
	pats := splitRunPattern(names)
	if len(pats) < 2 {
		t.Fatalf("expected chunking, got %d pattern(s)", len(pats))
	}
	seen := map[string]bool{}
	for _, p := range pats {
		if len(p) > maxRunPatternBytes {
			t.Errorf("pattern length %d exceeds %d", len(p), maxRunPatternBytes)
		}
		re, err := regexp.Compile(p)
		if err != nil {
			t.Fatalf("invalid pattern %q: %v", p, err)
		}
		for _, n := range names {
			if re.MatchString(n) {
				seen[n] = true
			}
		}
	}
	if len(seen) != len(names) {
		t.Fatalf("matched %d names, want %d", len(seen), len(names))
	}
}

func TestTestFlagArgsTranslatesAndDefaultsCount(t *testing.T) {
	got := strings.Join(testFlagArgs([]string{"-short", "-v", "-count=2", "-timeout", "5m"}), " ")
	want := "-test.short -test.v -test.count=2 -test.timeout 5m"
	if got != want {
		t.Fatalf("args = %q, want %q", got, want)
	}
	got = strings.Join(testFlagArgs([]string{"-short"}), " ")
	want = "-test.short -test.count=1"
	if got != want {
		t.Fatalf("default count args = %q, want %q", got, want)
	}
}

func TestEnvWithProcsReplacesCaseInsensitively(t *testing.T) {
	t.Setenv("gomaxprocs", "3")
	var matches []string
	for _, kv := range envWithProcs(2) {
		if len(kv) >= len("GOMAXPROCS=") && strings.EqualFold(kv[:len("GOMAXPROCS=")], "GOMAXPROCS=") {
			matches = append(matches, kv)
		}
	}
	if len(matches) != 1 || matches[0] != "GOMAXPROCS=2" {
		t.Fatalf("GOMAXPROCS entries = %v, want only GOMAXPROCS=2", matches)
	}
}

func TestParseListOutputAndShardNames(t *testing.T) {
	raw := []byte("TestAlpha\nok\tvsgo/internal/app\n  TestBeta  \nTest Gamma\nBenchmarkFoo\nTestDelta\n")
	names := parseListOutput(raw)
	want := []string{"TestAlpha", "TestBeta", "TestDelta"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("parseListOutput = %v, want %v", names, want)
	}
	shards := shardNames(names, 5)
	if len(shards) != 3 {
		t.Fatalf("shardNames(3 items, 5 shards) = %d shards, want 3", len(shards))
	}
	total := 0
	for _, sh := range shards {
		total += len(sh)
	}
	if total != len(names) {
		t.Fatalf("sharded total = %d, want %d", total, len(names))
	}
}
