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
// per directive (extra IdentityFile entries are exposed via IdentityFileList).
// Port 0 = unset (22). All fields are comparable.
type SSHConfigHost struct {
	HostName           string
	User               string
	Port               int
	IdentityFile       string
	extraIdentityFiles string // NUL-separated 2nd..Nth IdentityFile values
	IdentitiesOnly     bool
	IdentityAgent      string
	ProxyJump          string
}

// IdentityFileList returns all matching IdentityFile directives in order.
func (h SSHConfigHost) IdentityFileList() []string {
	if h.IdentityFile == "" {
		return nil
	}
	if h.extraIdentityFiles == "" {
		return []string{h.IdentityFile}
	}
	extras := strings.Split(h.extraIdentityFiles, "\x00")
	out := make([]string, 0, 1+len(extras))
	out = append(out, h.IdentityFile)
	out = append(out, extras...)
	return out
}

func DefaultSSHConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".ssh", "config"), nil
}

type sshConfigBlock struct {
	// conds holds parent Host pattern lists (from enclosing Host blocks of Include)
	// followed by this block's own patterns. A nil entry means Match (never matches).
	conds         [][]string
	ownPatterns   []string // this block's own Host patterns (for ListSSHConfigHosts)
	values        SSHConfigHost
	identFiles    []string
	setHN         bool
	setUser       bool
	setPort       bool
	setIdentOnly  bool
	setIdentAgent bool
	setProxyJump  bool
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
		for _, p := range b.ownPatterns {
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

func blockMatchesAlias(b *sshConfigBlock, alias string) bool {
	if len(b.conds) == 0 {
		return false
	}
	for _, pats := range b.conds {
		if !matchHostPatterns(pats, alias) {
			return false
		}
	}
	return true
}

// resolveFromBlocks merges matching blocks in order, first value wins
// (IdentityFiles accumulates all matching files in order, deduped).
func resolveFromBlocks(blocks []*sshConfigBlock, alias string) (SSHConfigHost, bool) {
	var out SSHConfigHost
	var setHN, setUser, setPort, setIdentOnly, setIdentAgent, setProxyJump bool
	seenIdent := map[string]bool{}
	var extras []string
	matched := false
	for _, b := range blocks {
		if !blockMatchesAlias(b, alias) {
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
		for _, id := range b.identFiles {
			if id != "" && !seenIdent[id] {
				seenIdent[id] = true
				if out.IdentityFile == "" {
					out.IdentityFile = id
				} else {
					extras = append(extras, id)
				}
			}
		}
		if !setIdentOnly && b.setIdentOnly {
			out.IdentitiesOnly, setIdentOnly = b.values.IdentitiesOnly, true
		}
		if !setIdentAgent && b.setIdentAgent {
			out.IdentityAgent, setIdentAgent = b.values.IdentityAgent, true
		}
		if !setProxyJump && b.setProxyJump {
			out.ProxyJump, setProxyJump = b.values.ProxyJump, true
		}
	}
	if len(extras) > 0 {
		out.extraIdentityFiles = strings.Join(extras, "\x00")
	}
	return out, matched
}

// loadSSHConfigBlocks parses path and expands Include directives in-place
// without leaking included Host blocks back into the parent file.
func loadSSHConfigBlocks(path string) ([]*sshConfigBlock, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("ssh: reading ssh_config %s: %w", path, err)
	}
	visited := map[string]bool{canonicalConfigPath(path): true}
	return parseSSHConfigBlocks(string(data), filepath.Dir(path), 0, visited, nil), nil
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

func unquoteSSHValue(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		return v[1 : len(v)-1]
	}
	return v
}

func parseSSHBool(v string) (bool, bool) {
	switch strings.ToLower(firstField(v)) {
	case "yes", "true":
		return true, true
	case "no", "false":
		return false, true
	default:
		return false, false
	}
}

func cloneConds(parent [][]string, own []string) [][]string {
	out := make([][]string, 0, len(parent)+1)
	out = append(out, parent...)
	out = append(out, own)
	return out
}

func parseSSHConfigBlocks(content, dir string, depth int, visited map[string]bool, parentConds [][]string) []*sshConfigBlock {
	var blocks []*sshConfigBlock
	newBlock := func(own []string) *sshConfigBlock {
		if own == nil {
			return &sshConfigBlock{conds: nil, ownPatterns: nil}
		}
		return &sshConfigBlock{conds: cloneConds(parentConds, own), ownPatterns: own}
	}
	// Pre-Host section behaves as a leading Host * block.
	curOwn := []string{"*"}
	cur := newBlock(curOwn)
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
			curOwn = splitHostPatterns(value)
			cur = newBlock(curOwn)
			curIn = false
		case "match":
			// Match blocks never contribute alias values.
			curOwn = nil
			cur = newBlock(nil)
			curIn = false
		case "include":
			if depth >= maxSSHIncludeDepth || curOwn == nil {
				continue
			}
			// Scope included blocks under the enclosing Host patterns when conditional.
			incParent := parentConds
			if !(len(curOwn) == 1 && curOwn[0] == "*") {
				incParent = cloneConds(parentConds, curOwn)
			}
			for _, pattern := range strings.Fields(value) {
				if strings.HasPrefix(pattern, "~\\") {
					pattern = "~/" + pattern[2:]
				}
				pat := filepath.FromSlash(expandHome(pattern))
				if !filepath.IsAbs(pat) {
					pat = filepath.Join(dir, pat)
				}
				matches, err := filepath.Glob(pat)
				if err != nil {
					continue
				}
				sort.Strings(matches)
				for _, m := range matches {
					canon := canonicalConfigPath(m)
					if visited[canon] {
						continue
					}
					data, err := os.ReadFile(m)
					if err != nil {
						continue
					}
					visited[canon] = true
					subBlocks := parseSSHConfigBlocks(string(data), filepath.Dir(m), depth+1, visited, incParent)
					blocks = append(blocks, subBlocks...)
					delete(visited, canon)
				}
			}
			// Start a fresh continuation block with the parent's Host patterns so
			// directives after Include stay scoped to the parent block and respect order.
			cur = newBlock(curOwn)
			curIn = false
		default:
			if curOwn == nil {
				continue
			}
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
				v := unquoteSSHValue(value)
				if v != "" {
					cur.identFiles = append(cur.identFiles, v)
					if cur.values.IdentityFile == "" {
						cur.values.IdentityFile = v
					}
				}
			case "identitiesonly":
				if !cur.setIdentOnly {
					if b, ok := parseSSHBool(value); ok {
						cur.values.IdentitiesOnly, cur.setIdentOnly = b, true
					}
				}
			case "identityagent":
				if !cur.setIdentAgent {
					cur.values.IdentityAgent, cur.setIdentAgent = unquoteSSHValue(value), true
				}
			case "proxyjump":
				if !cur.setProxyJump {
					cur.values.ProxyJump, cur.setProxyJump = strings.TrimSpace(value), true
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
