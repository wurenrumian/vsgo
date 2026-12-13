package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestClaimOpenPathOnceWithCleanNormalization(t *testing.T) {
	c := newOpenClaimSet()
	now := time.Unix(1_700_000_000, 0)
	c.now = func() time.Time { return now }
	p := filepath.Join(t.TempDir(), "sub", "..", "a.go")
	if !c.claimOpenPath(p) {
		t.Fatal("first claim = false, want true")
	}
	if c.claimOpenPath(p) {
		t.Error("second claim inside TTL = true, want false")
	}
	clean := filepath.Clean(p)
	if c.claimOpenPath(clean) {
		t.Error("claim of Clean-equivalent path inside TTL = true, want false")
	}
	unclean := filepath.Join(filepath.Dir(clean), ".", "a.go")
	if c.claimOpenPath(unclean) {
		t.Error("claim of dot-segment path inside TTL = true, want false")
	}
	if c.claimOpenPath("") {
		t.Error("claim of empty path = true, want false")
	}
	if c.claimOpenPath(".") {
		t.Error("claim of \".\" = true, want false")
	}
	// A distinct path is independent of the claim above.
	other := filepath.Join(filepath.Dir(clean), "b.go")
	if !c.claimOpenPath(other) {
		t.Error("claim of distinct path inside TTL = false, want true")
	}
	// After the TTL the same file may be claimed (and opened) again;
	// the in-TTL duplicate attempts above must not have extended it.
	now = now.Add(openClaimTTL)
	if !c.claimOpenPath(p) {
		t.Error("claim after TTL = false, want true")
	}
	if c.claimOpenPath(p) {
		t.Error("re-claim inside renewed TTL = true, want false")
	}
}

func TestClaimOpenPathWindowsCaseFolding(t *testing.T) {
	c := newOpenClaimSet()
	base := filepath.Join(t.TempDir(), "ReadMe.md")
	if !c.claimOpenPath(base) {
		t.Fatal("first claim = false, want true")
	}
	upper := strings.ToUpper(base)
	switch runtime.GOOS {
	case "windows":
		if c.claimOpenPath(upper) {
			t.Error("windows case-variant claim = true, want false")
		}
	default:
		// Case-sensitive filesystems keep the two paths distinct.
		if upper != base && !c.claimOpenPath(upper) {
			t.Error("non-windows case-variant claim = false, want true")
		}
	}
}

func TestClaimOpenPathConcurrentSingleWinner(t *testing.T) {
	c := newOpenClaimSet()
	p := filepath.Join(t.TempDir(), "a.go")
	const n = 32
	var wg sync.WaitGroup
	wins := make(chan bool, n)
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			wins <- c.claimOpenPath(p)
		}()
	}
	wg.Wait()
	close(wins)
	got := 0
	for w := range wins {
		if w {
			got++
		}
	}
	if got != 1 {
		t.Errorf("concurrent claims won = %d, want exactly 1", got)
	}
}

func TestClaimLaunchFilesDropsDuplicatesAndPositions(t *testing.T) {
	c := newOpenClaimSet()
	dir := t.TempDir()
	a := filepath.Join(dir, "a.go")
	b := filepath.Join(dir, "b.go")
	tgt := launchTarget{
		Files:     []string{a, a, b},
		Positions: map[string]launchPos{a: {Line: 3}},
	}
	out := claimLaunchFiles(c, tgt)
	if len(out.Files) != 2 || out.Files[0] != a || out.Files[1] != b {
		t.Errorf("Files = %v, want [%s %s]", out.Files, a, b)
	}
	if !out.FileOnly {
		t.Error("FileOnly = false, want true for pure-file launch")
	}
	if out.Positions[a].Line != 3 {
		t.Errorf("Positions[a] = %+v, want line 3 kept", out.Positions[a])
	}
	// Everything already claimed now: second pass drops all files.
	out2 := claimLaunchFiles(c, out)
	if len(out2.Files) != 0 || out2.FileOnly {
		t.Errorf("second pass Files=%v FileOnly=%v, want empty/false", out2.Files, out2.FileOnly)
	}
}

func TestOpenFileAssociatedClassifyMatchesCLI(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "notes.md")
	if err := os.WriteFile(file, []byte("# hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	// Associated file via launch flags: same FileOnly result as CLI argv.
	tgt := classifyLaunchPaths(launchFlags{Paths: []string{file}}, ".", statPath)
	if !tgt.FileOnly || len(tgt.Files) != 1 || tgt.Files[0] != filepath.Clean(file) {
		t.Errorf("file classify = %+v, want FileOnly with [%s]", tgt, filepath.Clean(file))
	}
	// Directory still becomes the project, never FileOnly.
	tgt = classifyLaunchPaths(launchFlags{Paths: []string{sub}}, ".", statPath)
	if tgt.FileOnly || tgt.ProjectDir != filepath.Clean(sub) {
		t.Errorf("dir classify = %+v, want ProjectDir=%s FileOnly=false", tgt, sub)
	}
	// Explicit -project wins and is unaffected by the file path.
	tgt = classifyLaunchPaths(launchFlags{Project: dir, Paths: []string{file}}, ".", statPath)
	if tgt.FileOnly || tgt.ProjectDir != filepath.Clean(dir) || len(tgt.Files) != 1 {
		t.Errorf("-project classify = %+v, want project %s + 1 file", tgt, dir)
	}
	// Nonexistent path is Ignored, never opened.
	missing := filepath.Join(dir, "nope.md")
	tgt = classifyLaunchPaths(launchFlags{Paths: []string{missing}}, ".", statPath)
	if len(tgt.Files) != 0 || len(tgt.Ignored) != 1 {
		t.Errorf("missing classify = %+v, want 0 files / 1 ignored", tgt)
	}
}

func TestOpenFilePrepareClaimsOnceAndSkipsMissing(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "x.go")
	if err := os.WriteFile(file, []byte("package x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := newOpenClaimSet()
	tgt, ok := prepareOpenFile(file, c, dir, statPath)
	if !ok || !tgt.FileOnly || len(tgt.Files) != 1 {
		t.Fatalf("prepare(file) = (%+v, %v), want FileOnly ok", tgt, ok)
	}
	if _, ok := prepareOpenFile(file, c, dir, statPath); ok {
		t.Error("prepare(already claimed) ok = true, want false")
	}
	if _, ok := prepareOpenFile("", c, dir, statPath); ok {
		t.Error("prepare(empty) ok = true, want false")
	}
	// Stat-failing path is dropped without claiming it.
	missing := filepath.Join(dir, "later.go")
	if _, ok := prepareOpenFile(missing, c, dir, statPath); ok {
		t.Fatal("prepare(missing) ok = true, want false")
	}
	if err := os.WriteFile(missing, []byte("package later\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := prepareOpenFile(missing, c, dir, statPath); !ok {
		t.Error("prepare(created-after-stat-fail) ok = false, want true (not claimed earlier)")
	}
}
