// Command testshard runs one Go package's tests in N concurrent processes.
//
// Test names are listed with `go test -list` and split round-robin. Each
// shard is a separate `go test` process, so process-wide state such as
// t.Setenv stays isolated; t.Parallel cannot do that for tests using env.
//
// Usage:
//
//	go run ./tools/testshard -n 4 ./internal/app -short
//	go run ./tools/testshard -n 4 -procs 2 ./internal/app -count=1
package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

func main() {
	var (
		shards  = flag.Int("n", 4, "number of parallel test processes")
		procs   = flag.Int("procs", 2, "GOMAXPROCS for each shard (0 = inherit)")
		listPat = flag.String("list", "^Test", "test name pattern used for listing")
	)
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "usage: testshard [flags] [package] [go test flags...]\n\n")
		fmt.Fprintf(flag.CommandLine.Output(), "Runs one package's tests in parallel processes. The first\n")
		fmt.Fprintf(flag.CommandLine.Output(), "non-flag argument is the package (default ./internal/app);\n")
		fmt.Fprintf(flag.CommandLine.Output(), "remaining arguments are passed to every `go test` shard.\n\n")
		flag.PrintDefaults()
	}
	flag.Parse()

	pkg := "./internal/app"
	args := flag.Args()
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		pkg = args[0]
		args = args[1:]
	}
	if *shards < 1 {
		fmt.Fprintln(os.Stderr, "testshard: -n must be at least 1")
		os.Exit(2)
	}
	if *procs < 0 {
		fmt.Fprintln(os.Stderr, "testshard: -procs must be 0 or greater")
		os.Exit(2)
	}
	for _, arg := range args {
		if arg == "-run" || strings.HasPrefix(arg, "-run=") {
			fmt.Fprintln(os.Stderr, "testshard: do not pass -run; testshard owns the shard pattern")
			os.Exit(2)
		}
	}

	names, err := listTests(pkg, *listPat)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if len(names) == 0 {
		fmt.Fprintf(os.Stderr, "testshard: no tests matched %q in %s\n", *listPat, pkg)
		os.Exit(1)
	}

	groups := shardNames(names, *shards)
	fmt.Fprintf(os.Stderr, "testshard: %d tests in %d shards (%s)\n", len(names), len(groups), pkg)
	for i, group := range groups {
		fmt.Fprintf(os.Stderr, "  shard %d: %d tests\n", i+1, len(group))
	}

	type result struct {
		index  int
		took   time.Duration
		output []byte
		err    error
	}
	results := make(chan result, len(groups))
	var wg sync.WaitGroup
	start := time.Now()
	for i, group := range groups {
		wg.Add(1)
		go func(i int, group []string) {
			defer wg.Done()
			t0 := time.Now()
			out, err := runShard(pkg, group, args, *procs)
			results <- result{index: i, took: time.Since(t0), output: out, err: err}
		}(i, group)
	}
	go func() {
		wg.Wait()
		close(results)
	}()

	failed := false
	for r := range results {
		fmt.Printf("\n=== shard %d/%d (%.1fs) ===\n", r.index+1, len(groups), r.took.Seconds())
		fmt.Print(string(r.output))
		if r.err != nil {
			failed = true
			fmt.Printf("shard %d failed: %v\n", r.index+1, r.err)
		}
	}
	fmt.Printf("\ntestshard: %d shards in %.1fs wall\n", len(groups), time.Since(start).Seconds())
	if failed {
		os.Exit(1)
	}
}

func listTests(pkg, pattern string) ([]string, error) {
	cmd := exec.Command("go", "test", pkg, "-list", pattern)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("testshard: list tests: %w\n%s", err, out)
	}
	return parseListOutput(out), nil
}

func parseListOutput(out []byte) []string {
	var names []string
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "Test") || strings.ContainsAny(line, " \t") {
			continue
		}
		names = append(names, line)
	}
	sort.Strings(names)
	return names
}

func shardNames(names []string, n int) [][]string {
	if n > len(names) {
		n = len(names)
	}
	groups := make([][]string, n)
	for i, name := range names {
		groups[i%n] = append(groups[i%n], name)
	}
	return groups
}

func runPattern(names []string) string {
	parts := make([]string, len(names))
	for i, name := range names {
		parts[i] = regexp.QuoteMeta(name)
	}
	return "^(" + strings.Join(parts, "|") + ")$"
}

func runShard(pkg string, names []string, args []string, procs int) ([]byte, error) {
	cmdArgs := []string{"test", pkg, "-run", runPattern(names)}
	cmdArgs = append(cmdArgs, withCount(args)...)
	cmd := exec.Command("go", cmdArgs...)
	if procs > 0 {
		cmd.Env = envWithProcs(procs)
	}
	return cmd.CombinedOutput()
}

func withCount(args []string) []string {
	for _, arg := range args {
		if arg == "-count" || strings.HasPrefix(arg, "-count=") {
			return args
		}
	}
	return append(args, "-count=1")
}

func envWithProcs(procs int) []string {
	env := os.Environ()
	out := env[:0]
	for _, kv := range env {
		if !strings.HasPrefix(kv, "GOMAXPROCS=") {
			out = append(out, kv)
		}
	}
	return append(out, fmt.Sprintf("GOMAXPROCS=%d", procs))
}
