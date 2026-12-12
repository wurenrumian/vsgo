package main

import (
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"vsgo/internal/app"
)

// openClaimSet deduplicates paths delivered through more than one
// channel in the same process: argv (parsed in main), OnOpenFile
// (framework launch args, macOS open events, Dock drops) and
// OnSecondInstance forwarding, which the framework follows with a
// deliverArgs pass over the same argv. Whoever claims a path first is
// the only channel that opens it.
type openClaimSet struct {
	mu   sync.Mutex
	seen map[string]struct{}
}

func newOpenClaimSet() *openClaimSet {
	return &openClaimSet{seen: map[string]struct{}{}}
}

// openClaims is the process-wide set behind claimOpenPath.
var openClaims = newOpenClaimSet()

// normalizeOpenPath cleans abs for claiming; Windows paths fold case.
func normalizeOpenPath(abs string) string {
	abs = strings.TrimSpace(abs)
	if abs == "" {
		return ""
	}
	abs = filepath.Clean(abs)
	if runtime.GOOS == "windows" {
		abs = strings.ToLower(abs)
	}
	return abs
}

// claimOpenPath records abs and reports whether this caller claimed it
// first; later claims of the same normalized path report false.
func (c *openClaimSet) claimOpenPath(abs string) bool {
	key := normalizeOpenPath(abs)
	if key == "" || key == "." {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, dup := c.seen[key]; dup {
		return false
	}
	c.seen[key] = struct{}{}
	return true
}

// claimLaunchFiles claims every file in t, dropping duplicates (and
// their positions) so an already-claimed file is not opened twice.
func claimLaunchFiles(c *openClaimSet, t launchTarget) launchTarget {
	if len(t.Files) == 0 {
		return t
	}
	kept := t.Files[:0:0]
	keptPos := map[string]launchPos{}
	for _, f := range t.Files {
		if !c.claimOpenPath(f) {
			continue
		}
		kept = append(kept, f)
		if pos, ok := t.Positions[f]; ok {
			keptPos[f] = pos
		}
	}
	t.Files = kept
	if len(keptPos) > 0 {
		t.Positions = keptPos
	} else {
		t.Positions = nil
	}
	t.FileOnly = t.ProjectDir == "" && len(kept) > 0
	return t
}

// prepareOpenFile classifies one OS-delivered file path for opening:
// empty or stat-failing paths are dropped (unclaimed, so a later
// delivery can still succeed); an already-claimed path is dropped.
func prepareOpenFile(path string, c *openClaimSet, cwd string, statFn func(string) (bool, bool)) (launchTarget, bool) {
	if strings.TrimSpace(path) == "" {
		log.Printf("vsgo: ignoring empty open-file path")
		return launchTarget{}, false
	}
	abs := path
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(cwd, abs)
	}
	abs = filepath.Clean(abs)
	t := classifyLaunchPaths(launchFlags{Paths: []string{abs}}, cwd, statFn)
	if len(t.Files) == 0 {
		if len(t.Ignored) > 0 {
			log.Printf("vsgo: ignoring open-file path %q (stat failed)", path)
		}
		return launchTarget{}, false
	}
	if !c.claimOpenPath(t.Files[0]) {
		return launchTarget{}, false
	}
	return t, true
}

// openFileFromOS is the OnOpenFile handler: it opens through the same
// classify + launch branches as argv startup.
func openFileFromOS(a *app.App, path string) {
	cwd, err := os.Getwd()
	if err != nil {
		cwd = "."
	}
	t, ok := prepareOpenFile(path, openClaims, cwd, statPath)
	if !ok {
		return
	}
	if t.FileOnly {
		a.OpenFileOnlyLaunch(t.Files, false)
	} else if len(t.Files) > 0 {
		a.OpenLaunchPaths(t.ProjectDir, t.Files)
	}
}
