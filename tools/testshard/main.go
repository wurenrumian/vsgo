// Command testshard runs one Go package's tests in N concurrent processes.
//
// Test names are listed by a once-compiled test binary and split
// round-robin. Each shard is a separate process, so process-wide state such
// as t.Setenv stays isolated; t.Parallel cannot do that for tests using env.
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
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// maxRunPatternBytes keeps each -run pattern well below the Windows
// 32KB command-line limit; a shard with very long names runs in chunks.
const maxRunPatternBytes = 12000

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
		fmt.Fprintf(flag.CommandLine.Output(), "remaining arguments are passed to every test process.\n\n")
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

	dir, err := packageDir(pkg)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	tmp, err := os.MkdirTemp("", "testshard-*")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer os.RemoveAll(tmp)
	bin := filepath.Join(tmp, "pkg.test")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if err := compileTests(pkg, bin); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	names, err := listTests(bin, dir, *listPat)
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
			out, err := runShard(bin, dir, group, args, *procs)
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

func packageDir(pkg string) (string, error) {
	out, err := exec.Command("go", "list", "-f", "{{.Dir}}", pkg).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("testshard: resolve package dir: %w\n%s", err, out)
	}
	return strings.TrimSpace(string(out)), nil
}

func compileTests(pkg, out string) error {
	cmd := exec.Command("go", "test", "-c", "-o", out, pkg)
	if buf, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("testshard: compile tests: %w\n%s", err, buf)
	}
	return nil
}

func listTests(bin, dir, pattern string) ([]string, error) {
	cmd := exec.Command(bin, "-test.list", pattern)
	cmd.Dir = dir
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

// splitRunPattern chunks names so each -run regexp stays within the OS
// command-line budget.
func splitRunPattern(names []string) []string {
	var patterns []string
	var cur []string
	curLen := len("^()$")
	for _, name := range names {
		quoted := regexp.QuoteMeta(name)
		extra := len(quoted)
		if len(cur) > 0 {
			extra++ // '|'
		}
		if len(cur) > 0 && curLen+extra > maxRunPatternBytes {
			patterns = append(patterns, runPattern(cur))
			cur, curLen = nil, len("^()$")
			extra = len(quoted)
		}
		cur = append(cur, name)
		curLen += extra
	}
	if len(cur) > 0 {
		patterns = append(patterns, runPattern(cur))
	}
	return patterns
}

func testFlagArgs(args []string) []string {
	out := make([]string, 0, len(args)+1)
	for _, arg := range args {
		if strings.HasPrefix(arg, "-test.") || !strings.HasPrefix(arg, "-") || arg == "-" {
			out = append(out, arg)
			continue
		}
		if arg == "--" {
			break
		}
		out = append(out, "-test."+arg[1:])
	}
	return withCount(out)
}

func runShard(bin, dir string, names []string, args []string, procs int) ([]byte, error) {
	var combined []byte
	var firstErr error
	for _, pat := range splitRunPattern(names) {
		cmdArgs := append([]string{"-test.run=" + pat, "-test.paniconexit0"}, testFlagArgs(args)...)
		cmd := exec.Command(bin, cmdArgs...)
		cmd.Dir = dir
		if procs > 0 {
			cmd.Env = envWithProcs(procs)
		}
		out, err := cmd.CombinedOutput()
		combined = append(combined, out...)
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return combined, firstErr
}

func withCount(args []string) []string {
	for _, arg := range args {
		if arg == "-test.count" || strings.HasPrefix(arg, "-test.count=") {
			return args
		}
	}
	return append(args, "-test.count=1")
}

func envWithProcs(procs int) []string {
	env := os.Environ()
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if len(kv) >= len("GOMAXPROCS=") && strings.EqualFold(kv[:len("GOMAXPROCS=")], "GOMAXPROCS=") {
			continue
		}
		out = append(out, kv)
	}
	return append(out, fmt.Sprintf("GOMAXPROCS=%d", procs))
}
