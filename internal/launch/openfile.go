package launch

import (
	"log"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// OpenClaimTTL bounds duplicate suppression to one launch's redelivery.
const OpenClaimTTL = 2 * time.Second

// OpenClaimSet deduplicates paths delivered through multiple launch channels
// within OpenClaimTTL.
type OpenClaimSet struct {
	mu   sync.Mutex
	seen map[string]time.Time // normalized path -> claim expiry
	now  func() time.Time
}

// NewOpenClaimSet returns an OpenClaimSet using time.Now.
func NewOpenClaimSet() *OpenClaimSet {
	return &OpenClaimSet{seen: map[string]time.Time{}, now: time.Now}
}

func caseInsensitiveLocalOS(goos string) bool {
	return goos == "windows" || goos == "darwin"
}

// NormalizeOpenPath cleans abs for claiming; Windows and macOS paths fold case.
func NormalizeOpenPath(abs string) string {
	abs = strings.TrimSpace(abs)
	if abs == "" {
		return ""
	}
	abs = filepath.Clean(abs)
	if caseInsensitiveLocalOS(runtime.GOOS) {
		abs = strings.ToLower(abs)
	}
	return abs
}

// ClaimPath records abs and reports whether this caller claimed it first.
// Expired entries are pruned; rejected duplicates never extend expiry.
func (c *OpenClaimSet) ClaimPath(abs string) bool {
	key := NormalizeOpenPath(abs)
	if key == "" || key == "." {
		return false
	}
	nowFn := c.now
	if nowFn == nil {
		nowFn = time.Now
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := nowFn()
	if c.seen == nil {
		c.seen = map[string]time.Time{}
	}
	for k, expiry := range c.seen {
		if !now.Before(expiry) {
			delete(c.seen, k)
		}
	}
	if _, dup := c.seen[key]; dup {
		return false
	}
	c.seen[key] = now.Add(OpenClaimTTL)
	return true
}

// ClaimTarget claims every file in t, dropping duplicates and their positions.
func ClaimTarget(c *OpenClaimSet, t Target) Target {
	if len(t.Files) == 0 {
		return t
	}
	kept := t.Files[:0:0]
	keptPos := map[string]Pos{}
	for _, f := range t.Files {
		if !c.ClaimPath(f) {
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

// PrepareOpenFile classifies one OS-delivered file path for opening.
func PrepareOpenFile(path string, c *OpenClaimSet, cwd string, statFn func(string) (bool, bool)) (Target, bool) {
	if strings.TrimSpace(path) == "" {
		log.Printf("vsgo: ignoring empty open-file path")
		return Target{}, false
	}
	abs := path
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(cwd, abs)
	}
	abs = filepath.Clean(abs)
	t := ClassifyPaths(Flags{Paths: []string{abs}}, cwd, statFn)
	if len(t.Files) == 0 {
		if len(t.Ignored) > 0 {
			log.Printf("vsgo: ignoring open-file path %q (stat failed)", path)
		}
		return Target{}, false
	}
	if !c.ClaimPath(t.Files[0]) {
		return Target{}, false
	}
	return t, true
}
