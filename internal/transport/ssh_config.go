package transport

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// maxSSHConfigListHosts caps ListSSHConfigHosts against huge configs.
const maxSSHConfigListHosts = 100

// maxSSHIncludeDepth bounds Include nesting (visited set stops cycles).
const maxSSHIncludeDepth = 5

// SSHConfigHost is one alias resolution: first obtained value wins
// per directive. Port 0 = unset (ssh defaults to 22).
type SSHConfigHost struct {
	HostName     string
	User         string
	Port         int
	IdentityFile string
}

func DefaultSSHConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".ssh", "config"), nil
}

type sshConfigBlock struct {
	patterns []string // nil = never matches (e.g. a Match block)
	values   SSHConfigHost
	setHN    bool
	setUser  bool
	setPort  bool
	setIdent bool
}

// SSHConfigHostEntry is one concrete alias with its resolution.
type SSHConfigHostEntry struct {
	Alias string
	Host  SSHConfigHost
}

// ResolveSSHConfig resolves alias (missing file = zero, false, nil;
// Match blocks never match). Apply fields individually: HostName
// may be empty when only global defaults matched.
func ResolveSSHConfig(path string, alias string) (SSHConfigHost, bool, error) {
	alias = strings.TrimSpace(alias)
	if alias == "" || path == "" {
		return SSHConfigHost{}, false, nil
	}
	blocks, err := loadSSHConfigBlocks(path)
	if err != nil {
		return SSHConfigHost{}, false, err
	}
	out, matched := resolveFromBlocks(blocks, alias)
	return out, matched, nil
}

// ListSSHConfigHosts lists concrete aliases in first-appearance
// order, capped at maxSSHConfigListHosts; missing file = empty, nil.
func ListSSHConfigHosts(path string) ([]SSHConfigHostEntry, error) {
	if strings.TrimSpace(path) == "" {
		return nil, nil
	}
	blocks, err := loadSSHConfigBlocks(path)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool)
	var out []SSHConfigHostEntry
	for _, b := range blocks {
		for _, p := range b.patterns {
			if strings.HasPrefix(p, "!") || strings.ContainsAny(p, "*?") {
				continue
			}
			key := strings.ToLower(p)
			if seen[key] {
				continue
			}
			seen[key] = true
			host, _ := resolveFromBlocks(blocks, p)
			out = append(out, SSHConfigHostEntry{Alias: p, Host: host})
			if len(out) == maxSSHConfigListHosts {
				return out, nil
			}
		}
	}
	return out, nil
}

// resolveFromBlocks merges matching blocks in order, first value wins.
func resolveFromBlocks(blocks []*sshConfigBlock, alias string) (SSHConfigHost, bool) {
	var out SSHConfigHost
	var setHN, setUser, setPort, setIdent bool
	matched := false
	for _, b := range blocks {
		if !matchHostPatterns(b.patterns, alias) {
			continue
		}
		matched = true
		if !setHN && b.setHN {
			out.HostName, setHN = b.values.HostName, true
		}
		if !setUser && b.setUser {
			out.User, setUser = b.values.User, true
		}
		if !setPort && b.setPort {
			out.Port, setPort = b.values.Port, true
		}
		if !setIdent && b.setIdent {
			out.IdentityFile, setIdent = b.values.IdentityFile, true
		}
	}
	return out, matched
}

// loadSSHConfigBlocks splices Include targets at their Include line;
// missing top-level file = (nil, nil); bad includes are skipped.
func loadSSHConfigBlocks(path string) ([]*sshConfigBlock, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("ssh: reading ssh_config %s: %w", path, err)
	}
	visited := map[string]bool{canonicalConfigPath(path): true}
	content := expandSSHIncludes(string(data), filepath.Dir(path), 0, visited)
	return parseSSHConfig(content), nil
}

func canonicalConfigPath(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		abs = filepath.Clean(p)
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved
	}
	return abs
}

// expandSSHIncludes inlines Include targets (globbed, ~ expanded,
// relative to the including file); visited/depth-capped.
func expandSSHIncludes(content, dir string, depth int, visited map[string]bool) string {
	var out []string
	for _, raw := range strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(raw)
		key, value, ok := splitSSHConfigDirective(trimmed)
		if !ok || !strings.EqualFold(key, "include") {
			out = append(out, raw)
			continue
		}
		if depth >= maxSSHIncludeDepth {
			continue
		}
		for _, pattern := range strings.Fields(value) {
			// Normalize Windows-style ~\ to ~/ for expandHome.
			if strings.HasPrefix(pattern, "~\\") {
				pattern = "~/" + pattern[2:]
			}
			pat := filepath.FromSlash(expandHome(pattern))
			if !filepath.IsAbs(pat) {
				pat = filepath.Join(dir, pat)
			}
			matches, err := filepath.Glob(pat)
			if err != nil {
				continue // bad pattern: silently skip
			}
			sort.Strings(matches)
			for _, m := range matches {
				canon := canonicalConfigPath(m)
				if visited[canon] {
					continue
				}
				data, err := os.ReadFile(m)
				if err != nil {
					continue // missing/unreadable/directory: skip
				}
				visited[canon] = true
				sub := expandSSHIncludes(string(data), filepath.Dir(m), depth+1, visited)
				out = append(out, strings.Split(sub, "\n")...)
			}
		}
	}
	return strings.Join(out, "\n")
}

func parseSSHConfig(content string) []*sshConfigBlock {
	var blocks []*sshConfigBlock
	// Pre-Host section behaves as a leading Host * block.
	cur := &sshConfigBlock{patterns: []string{"*"}}
	curIn := false
	ensure := func() {
		if !curIn {
			blocks = append(blocks, cur)
			curIn = true
		}
	}
	for _, raw := range strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := splitSSHConfigDirective(line)
		if !ok {
			continue
		}
		switch strings.ToLower(key) {
		case "host":
			cur = &sshConfigBlock{patterns: splitHostPatterns(value)}
			curIn = false
		case "match":
			// Match blocks never contribute alias values.
			cur = &sshConfigBlock{patterns: nil}
			curIn = false
		case "include":
			// Includes past the depth cap are ignored here.
			continue
		default:
			ensure()
			switch strings.ToLower(key) {
			case "hostname":
				if !cur.setHN {
					cur.values.HostName, cur.setHN = firstField(value), true
				}
			case "user":
				if !cur.setUser {
					cur.values.User, cur.setUser = firstField(value), true
				}
			case "port":
				if !cur.setPort {
					if n, err := strconv.Atoi(firstField(value)); err == nil && n >= 1 && n <= 65535 {
						cur.values.Port, cur.setPort = n, true
					}
				}
			case "identityfile":
				if !cur.setIdent {
					v := strings.TrimSpace(value)
					if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
						v = v[1 : len(v)-1]
					}
					cur.values.IdentityFile, cur.setIdent = v, true
				}
			}
		}
	}
	return blocks
}

func splitSSHConfigDirective(line string) (key, value string, ok bool) {
	idx := strings.IndexFunc(line, func(r rune) bool {
		return r == '=' || r == ' ' || r == '\t'
	})
	if idx < 0 {
		return "", "", false
	}
	key = line[:idx]
	value = strings.TrimSpace(line[idx:])
	value = strings.TrimSpace(strings.TrimPrefix(value, "="))
	if key == "" || value == "" {
		return "", "", false
	}
	return key, value, true
}

func firstField(s string) string {
	if f := strings.Fields(s); len(f) > 0 {
		return f[0]
	}
	return ""
}

func splitHostPatterns(value string) []string {
	var out []string
	for _, f := range strings.Fields(value) {
		for _, p := range strings.Split(f, ",") {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
	}
	return out
}

// matchHostPatterns: some positive pattern matches and no negated does.
func matchHostPatterns(patterns []string, alias string) bool {
	if len(patterns) == 0 {
		return false
	}
	lower := strings.ToLower(alias)
	matched := false
	for _, p := range patterns {
		negated := strings.HasPrefix(p, "!")
		pat := strings.TrimPrefix(p, "!")
		if wildcardMatch(strings.ToLower(pat), lower) {
			if negated {
				return false
			}
			matched = true
		}
	}
	return matched
}

// wildcardMatch matches '*' (any run) and '?' (one rune); rest literal.
func wildcardMatch(pattern, s string) bool {
	p, str := []rune(pattern), []rune(s)
	pi, si := 0, 0
	star, mark := -1, 0
	for si < len(str) {
		switch {
		case pi < len(p) && (p[pi] == '?' || p[pi] == str[si]):
			pi++
			si++
		case pi < len(p) && p[pi] == '*':
			star, mark = pi, si
			pi++
		case star >= 0:
			pi = star + 1
			mark++
			si = mark
		default:
			return false
		}
	}
	for pi < len(p) && p[pi] == '*' {
		pi++
	}
	return pi == len(p)
}
