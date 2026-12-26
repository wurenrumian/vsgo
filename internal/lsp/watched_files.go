package lsp

import (
	"encoding/json"
	"fmt"
	"net/url"
	gopath "path"
	"runtime"
	"strings"
)

const didChangeWatchedFilesMethod = "workspace/didChangeWatchedFiles"

// watchedRegistration is one FileSystemWatcher from a dynamic
// registration. pattern/baseURI are stored normalized (see
// normalizeURIPath); kind 0 means all events.
type watchedRegistration struct {
	id      string
	pattern string
	baseURI string
	kind    int
}

func (s *server) addWatchedRegistrations(id string, regs []watchedRegistration) {
	if s == nil || len(regs) == 0 {
		return
	}
	s.watchMu.Lock()
	defer s.watchMu.Unlock()
	if s.watchers == nil {
		s.watchers = map[string][]watchedRegistration{}
	}
	s.watchers[id] = append([]watchedRegistration(nil), regs...)
}

func (s *server) removeWatchedRegistration(id string) {
	if s == nil {
		return
	}
	s.watchMu.Lock()
	defer s.watchMu.Unlock()
	if id == "" {
		s.watchers = nil
		return
	}
	delete(s.watchers, id)
}

func (s *server) clearWatchedRegistrations() {
	if s == nil {
		return
	}
	s.watchMu.Lock()
	s.watchers = nil
	s.watchMu.Unlock()
}

func (s *server) watchedRegistrations() []watchedRegistration {
	if s == nil {
		return nil
	}
	s.watchMu.RLock()
	defer s.watchMu.RUnlock()
	var out []watchedRegistration
	for _, regs := range s.watchers {
		out = append(out, regs...)
	}
	return out
}

// filterWatchedChanges keeps only changes matched by some registration
// of this server (union, each change once, input order preserved).
func (s *server) filterWatchedChanges(changes []WatchedFile) []WatchedFile {
	regs := s.watchedRegistrations()
	if len(regs) == 0 {
		return nil
	}
	rootPath := normalizeURIPathFold(s.rootURI, s.foldCase)
	var out []WatchedFile
	for _, ch := range changes {
		uriPath := normalizeURIPathFold(ch.URI, s.foldCase)
		for _, r := range regs {
			if kindMatches(r.kind, ch.Type) && r.matches(uriPath, rootPath) {
				out = append(out, ch)
				break
			}
		}
	}
	return out
}

// kindMatches: LSP WatchKind bitmask Create=1, Change=2, Delete=4.
// (FileChangeType in notifications uses Deleted=3; do not conflate.)
func kindMatches(kind, typ int) bool {
	if kind == 0 {
		return true
	}
	switch typ {
	case WatchedCreated:
		return kind&1 != 0
	case WatchedChanged:
		return kind&2 != 0
	case WatchedDeleted:
		return kind&4 != 0
	}
	return false
}

func (r watchedRegistration) matches(uriPath, rootPath string) bool {
	if r.baseURI != "" {
		if isAbsPattern(r.pattern) {
			return matchGlob(r.pattern, uriPath)
		}
		rel, ok := relToBase(r.baseURI, uriPath)
		return ok && matchGlob(r.pattern, rel)
	}
	if rel, ok := relToBase(rootPath, uriPath); ok && matchGlob(r.pattern, rel) {
		return true
	}
	return matchGlob(r.pattern, uriPath)
}

func isAbsPattern(p string) bool {
	if strings.HasPrefix(p, "/") {
		return true
	}
	return len(p) >= 3 && isASCIILetter(p[0]) && p[1] == ':' && p[2] == '/'
}

func isASCIILetter(b byte) bool {
	return ('a' <= b && b <= 'z') || ('A' <= b && b <= 'Z')
}

func relToBase(base, target string) (string, bool) {
	base = strings.TrimSuffix(base, "/")
	if base == "" || target == "" {
		return "", false
	}
	if target == base {
		return ".", true
	}
	if strings.HasPrefix(target, base+"/") {
		return target[len(base)+1:], true
	}
	return "", false
}

// normalizeURIPath folds a URI or absolute path into a plain slash-separated
// path for glob comparison, folding case on case-insensitive local OSes.
func normalizeURIPath(s string) string {
	return normalizeURIPathFold(s, runtime.GOOS == "windows" || runtime.GOOS == "darwin")
}

// normalizeURIPathFold is normalizeURIPath with explicit transport-side case folding
// so a Windows client over SSH to Linux keeps remote paths case-sensitive.
func normalizeURIPathFold(s string, foldCase bool) string {
	s = strings.TrimSpace(s)
	if i := strings.Index(s, "://"); i >= 0 {
		rest := s[i+3:]
		if j := strings.IndexByte(rest, '/'); j >= 0 {
			s = rest[j:]
		} else {
			s = "/"
		}
	} else if strings.HasPrefix(strings.ToLower(s), "file:") {
		s = s[len("file:"):]
	}
	if u, err := url.PathUnescape(s); err == nil {
		s = u
	}
	s = strings.ReplaceAll(s, "\\", "/")
	if len(s) >= 3 && s[0] == '/' && isASCIILetter(s[1]) && s[2] == ':' {
		s = s[1:]
	}
	if foldCase {
		s = strings.ToLower(s)
	}
	return s
}

// matchGlob reports whether path (slash-separated) matches pattern:
// "*" and "?" via path.Match per segment, a "**" segment spans zero
// or more segments, "{a,b}" alternation (nesting supported, capped).
func matchGlob(pattern, path string) bool {
	if pattern == "" {
		return false
	}
	for _, p := range expandBraces(pattern) {
		if matchSegments(strings.Split(p, "/"), strings.Split(path, "/")) {
			return true
		}
	}
	return false
}

func matchSegments(pat, path []string) bool {
	if len(pat) == 0 {
		return len(path) == 0
	}
	if pat[0] == "**" {
		for k := 0; k <= len(path); k++ {
			if matchSegments(pat[1:], path[k:]) {
				return true
			}
		}
		return false
	}
	if len(path) == 0 {
		return false
	}
	ok, err := gopath.Match(pat[0], path[0])
	if err != nil {
		ok = pat[0] == path[0]
	}
	if !ok {
		return false
	}
	return matchSegments(pat[1:], path[1:])
}

func expandBraces(p string) []string {
	open := -1
	depth := 0
	closeIdx := -1
	for i := range len(p) {
		switch p[i] {
		case '{':
			if depth == 0 {
				open = i
			}
			depth++
		case '}':
			if depth > 0 {
				depth--
				if depth == 0 {
					closeIdx = i
				}
			}
		}
		if closeIdx >= 0 {
			break
		}
	}
	if open < 0 || closeIdx < 0 {
		return []string{p}
	}
	inner := p[open+1 : closeIdx]
	var alts []string
	depth = 0
	start := 0
	for i := range len(inner) {
		switch inner[i] {
		case '{':
			depth++
		case '}':
			depth--
		case ',':
			if depth == 0 {
				alts = append(alts, inner[start:i])
				start = i + 1
			}
		}
	}
	alts = append(alts, inner[start:])
	var out []string
	for _, alt := range alts {
		for _, expanded := range expandBraces(p[:open] + alt + p[closeIdx+1:]) {
			out = append(out, expanded)
			if len(out) >= 64 {
				return out
			}
		}
	}
	return out
}

type capabilityRegistration struct {
	ID              string          `json:"id"`
	Method          string          `json:"method"`
	RegisterOptions json.RawMessage `json:"registerOptions"`
}

type watchedFileWatcher struct {
	GlobPattern json.RawMessage `json:"globPattern"`
	Kind        *int            `json:"kind"`
}

// parseGlobPatternFold accepts a string or a {baseUri, pattern}
// RelativePattern (documentUri tolerated as the older field name).
func parseGlobPatternFold(raw json.RawMessage, foldCase bool) (pattern, baseURI string, err error) {
	if len(raw) == 0 {
		return "", "", fmt.Errorf("missing globPattern")
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if s == "" {
			return "", "", fmt.Errorf("empty globPattern")
		}
		return normalizeURIPathFold(s, foldCase), "", nil
	}
	var rel struct {
		BaseURI     json.RawMessage `json:"baseUri"`
		DocumentURI string          `json:"documentUri"`
		Pattern     string          `json:"pattern"`
	}
	if err := json.Unmarshal(raw, &rel); err != nil {
		return "", "", err
	}
	if rel.Pattern == "" {
		return "", "", fmt.Errorf("empty globPattern.pattern")
	}
	var base string
	if len(rel.BaseURI) > 0 && string(rel.BaseURI) != "null" {
		if json.Unmarshal(rel.BaseURI, &base) != nil {
			var wf struct {
				URI string `json:"uri"`
			}
			if err := json.Unmarshal(rel.BaseURI, &wf); err != nil {
				return "", "", err
			}
			base = wf.URI
		}
	}
	if base == "" {
		base = rel.DocumentURI
	}
	if base != "" {
		base = normalizeURIPathFold(base, foldCase)
	}
	return normalizeURIPathFold(rel.Pattern, foldCase), base, nil
}

// parseRegisterWatchedFilesFor extracts didChangeWatchedFiles watchers
// grouped by registration id; other methods are ignored.
func parseRegisterWatchedFilesFor(params json.RawMessage, foldCase bool) (map[string][]watchedRegistration, error) {
	var p struct {
		Registrations []capabilityRegistration `json:"registrations"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, err
	}
	out := map[string][]watchedRegistration{}
	for i, reg := range p.Registrations {
		if reg.Method != didChangeWatchedFilesMethod {
			continue
		}
		var opts struct {
			Watchers []watchedFileWatcher `json:"watchers"`
		}
		if len(reg.RegisterOptions) == 0 {
			continue
		}
		if err := json.Unmarshal(reg.RegisterOptions, &opts); err != nil {
			return out, fmt.Errorf("registration %q: %w", reg.ID, err)
		}
		id := reg.ID
		if id == "" {
			id = fmt.Sprintf("\x00anon-%d", i)
		}
		for _, w := range opts.Watchers {
			pattern, baseURI, err := parseGlobPatternFold(w.GlobPattern, foldCase)
			if err != nil {
				continue
			}
			kind := 0
			if w.Kind != nil {
				kind = *w.Kind
			}
			out[id] = append(out[id], watchedRegistration{id: id, pattern: pattern, baseURI: baseURI, kind: kind})
		}
	}
	return out, nil
}

func parseUnregisterWatchedFiles(params json.RawMessage) ([]string, error) {
	var p struct {
		Unregistrations []capabilityRegistration `json:"unregistrations"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, err
	}
	var ids []string
	for _, u := range p.Unregistrations {
		if u.Method != "" && u.Method != didChangeWatchedFilesMethod {
			continue
		}
		if u.ID == "" {
			continue
		}
		ids = append(ids, u.ID)
	}
	return ids, nil
}
