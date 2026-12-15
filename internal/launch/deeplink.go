package launch

import (
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DeepLink is a parsed vsgo:// URL. Kind is "path" (a file or directory)
// or "project" (a directory). Line 0 means no landing; Col defaults to 1.
type DeepLink struct {
	Kind      string
	Path      string
	Line      int
	Col       int
	NewWindow bool
}

// ParseDeepLink parses vsgo://open?path=<abs>[&line=N][&col=N] and
// vsgo://open?project=<abs dir>. Invalid line/col values are ignored;
// any other malformation rejects the whole link.
func ParseDeepLink(raw string, statFn func(string) (isDir, ok bool)) (DeepLink, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || statFn == nil {
		return DeepLink{}, false
	}
	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Scheme, "vsgo") {
		return DeepLink{}, false
	}
	if !strings.EqualFold(u.Host, "open") || u.User != nil {
		return DeepLink{}, false
	}
	if u.Path != "" && u.Path != "/" {
		return DeepLink{}, false
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return DeepLink{}, false
	}
	for k := range q {
		switch k {
		case "path", "project", "line", "col":
		default:
			return DeepLink{}, false
		}
		if len(q[k]) > 1 {
			return DeepLink{}, false
		}
	}
	_, hasPath := q["path"]
	_, hasProject := q["project"]
	if hasPath == hasProject {
		return DeepLink{}, false
	}
	kind, rawPath := "path", q.Get("path")
	if hasProject {
		kind, rawPath = "project", q.Get("project")
	}
	if strings.TrimSpace(rawPath) == "" || !filepath.IsAbs(rawPath) {
		return DeepLink{}, false
	}
	clean := filepath.Clean(rawPath)
	isDir, ok := statFn(clean)
	if !ok || (kind == "project" && !isDir) {
		return DeepLink{}, false
	}
	dl := DeepLink{Kind: kind, Path: clean, Col: 1}
	if s, present := q["line"]; present {
		if n, err := strconv.Atoi(s[0]); err == nil && n >= 1 {
			dl.Line = n
		}
	}
	if s, present := q["col"]; present {
		if n, err := strconv.Atoi(s[0]); err == nil && n >= 1 {
			dl.Col = n
		}
	}
	return dl, true
}

// IsDeepLinkArg reports whether an argv positional is a vsgo:// URL.
func IsDeepLinkArg(s string) bool {
	s = strings.TrimSpace(s)
	return len(s) >= len("vsgo://") && strings.EqualFold(s[:len("vsgo://")], "vsgo://")
}

// PartitionDeepLinkPaths splits argv positionals into deep links and
// plain paths, preserving order within each part.
func PartitionDeepLinkPaths(paths []string) (urls []string, plain []string) {
	for _, p := range paths {
		if IsDeepLinkArg(p) {
			urls = append(urls, p)
		} else {
			plain = append(plain, p)
		}
	}
	return urls, plain
}

// DeepLinkClaimSet deduplicates identical raw URLs arriving across launch
// channels within OpenClaimTTL.
type DeepLinkClaimSet struct {
	mu   sync.Mutex
	seen map[string]time.Time
	now  func() time.Time
}

// NewDeepLinkClaimSet returns an empty DeepLinkClaimSet using time.Now.
func NewDeepLinkClaimSet() *DeepLinkClaimSet {
	return &DeepLinkClaimSet{seen: map[string]time.Time{}, now: time.Now}
}

// Claim records raw (trimmed) and reports whether this caller claimed it first.
// Expired entries are pruned; rejected duplicates never extend expiry.
func (c *DeepLinkClaimSet) Claim(raw string) bool {
	key := strings.TrimSpace(raw)
	if key == "" {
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
