package main

import (
	"log"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"vsgo/internal/app"
)

// deepLink is a parsed vsgo:// URL. Kind is "path" (a file or a
// directory) or "project" (a directory). Line 0 means no landing;
// Col defaults to 1 when line/col are absent or invalid.
type deepLink struct {
	Kind      string
	Path      string
	Line      int
	Col       int
	NewWindow bool
}

// parseDeepLink parses vsgo://open?path=<abs>[&line=N][&col=N] and
// vsgo://open?project=<abs dir>. Scheme and host are case-insensitive;
// only the "open" host is valid. Path must be absolute and exist per
// statFn; project must be a directory. Invalid line/col values are
// ignored (that parameter only); any other malformation rejects the
// whole link.
func parseDeepLink(raw string, statFn func(string) (isDir, ok bool)) (deepLink, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || statFn == nil {
		return deepLink{}, false
	}
	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Scheme, "vsgo") {
		return deepLink{}, false
	}
	if !strings.EqualFold(u.Host, "open") || u.User != nil {
		return deepLink{}, false
	}
	if u.Path != "" && u.Path != "/" {
		return deepLink{}, false
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return deepLink{}, false
	}
	for k := range q {
		switch k {
		case "path", "project", "line", "col":
		default:
			return deepLink{}, false
		}
		if len(q[k]) > 1 {
			return deepLink{}, false
		}
	}
	_, hasPath := q["path"]
	_, hasProject := q["project"]
	if hasPath == hasProject {
		return deepLink{}, false
	}
	kind, rawPath := "path", q.Get("path")
	if hasProject {
		kind, rawPath = "project", q.Get("project")
	}
	if strings.TrimSpace(rawPath) == "" || !filepath.IsAbs(rawPath) {
		return deepLink{}, false
	}
	clean := filepath.Clean(rawPath)
	isDir, ok := statFn(clean)
	if !ok || (kind == "project" && !isDir) {
		return deepLink{}, false
	}
	dl := deepLink{Kind: kind, Path: clean, Col: 1}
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

// isDeepLinkArg reports whether an argv positional is a vsgo:// URL
// (scheme case-insensitive), to be routed to handleDeepLink instead
// of the file-path classification.
func isDeepLinkArg(s string) bool {
	s = strings.TrimSpace(s)
	return len(s) >= len("vsgo://") && strings.EqualFold(s[:len("vsgo://")], "vsgo://")
}

// partitionDeepLinkPaths splits argv positionals into deep links and
// plain paths, preserving order within each part.
func partitionDeepLinkPaths(paths []string) (urls []string, plain []string) {
	for _, p := range paths {
		if isDeepLinkArg(p) {
			urls = append(urls, p)
		} else {
			plain = append(plain, p)
		}
	}
	return urls, plain
}

// deepLinkClaimSet deduplicates the same raw URL arriving through
// more than one channel (startup argv, OnSecondInstance forwarding,
// OnOpenURL) within one process.
type deepLinkClaimSet struct {
	mu   sync.Mutex
	seen map[string]struct{}
}

func newDeepLinkClaimSet() *deepLinkClaimSet {
	return &deepLinkClaimSet{seen: map[string]struct{}{}}
}

var deepLinkClaims = newDeepLinkClaimSet()

// claim records raw (trimmed) and reports whether this caller claimed
// it first; later claims of the same raw URL report false.
func (c *deepLinkClaimSet) claim(raw string) bool {
	key := strings.TrimSpace(raw)
	if key == "" {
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

// handleDeepLink is the single entry point for every deep-link
// channel: claim the raw URL, parse it, and open through the same
// launch branches as argv startup. Rejected links only log.
func handleDeepLink(a *app.App, raw string) {
	handleDeepLinkNW(a, raw, false)
}

// handleDeepLinkNW is handleDeepLink plus the argv -n flag, so a
// deep-link argv launch keeps the usual new-window semantics.
func handleDeepLinkNW(a *app.App, raw string, newWindow bool) {
	handleDeepLinkWith(a, raw, newWindow, deepLinkClaims, openClaims, statPath)
}

func handleDeepLinkWith(a *app.App, raw string, newWindow bool, claims *deepLinkClaimSet, pathClaims *openClaimSet, statFn func(string) (bool, bool)) {
	if !claims.claim(raw) {
		log.Printf("vsgo: ignoring duplicate deep link %q", raw)
		return
	}
	dl, ok := parseDeepLink(raw, statFn)
	if !ok {
		log.Printf("vsgo: ignoring deep link %q", raw)
		return
	}
	dl.NewWindow = dl.NewWindow || newWindow
	isDir := dl.Kind == "project"
	if dl.Kind == "path" {
		isDir, _ = statFn(dl.Path)
	}
	if isDir {
		if dl.NewWindow {
			a.OpenLaunchPathsNewWindow(dl.Path, nil)
		} else {
			a.OpenLaunchPaths(dl.Path, nil)
		}
		return
	}
	t := launchTarget{Files: []string{dl.Path}, NewWindow: dl.NewWindow}
	if dl.Line >= 1 {
		t.Positions = map[string]launchPos{dl.Path: {Line: dl.Line, Col: dl.Col}}
	}
	// Share the OnOpenFile claim set so framework redelivery of the
	// same file through another channel does not open it twice.
	t = claimLaunchFiles(pathClaims, t)
	if len(t.Files) == 0 {
		return
	}
	if pos := editorPositions(t); pos != nil {
		a.OpenFileOnlyLaunchAt(t.Files, t.NewWindow, pos)
	} else {
		a.OpenFileOnlyLaunch(t.Files, t.NewWindow)
	}
}
