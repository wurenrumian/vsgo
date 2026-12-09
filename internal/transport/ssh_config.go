package transport

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// SSHConfigHost is the subset of one ~/.ssh/config resolution we use:
// the effective HostName/User/Port/IdentityFile for an alias after
// ssh_config's "first obtained value wins" merging. Port 0 means unset
// (ssh defaults to 22).
type SSHConfigHost struct {
	HostName     string
	User         string
	Port         int
	IdentityFile string
}

// DefaultSSHConfigPath returns ~/.ssh/config.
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

// ResolveSSHConfig parses the ssh_config file at path and resolves
// alias. A missing file resolves to (zero, false, nil): the config is
// optional. found reports whether any block — a matching Host block or
// the pre-Host global section — matched; HostName may still be empty
// (e.g. only global defaults matched), so callers should apply fields
// individually. Directives may use whitespace or '=' separators and
// keys are case-insensitive. Include directives are NOT followed in
// this round (deferred); Match blocks never match.
func ResolveSSHConfig(path string, alias string) (SSHConfigHost, bool, error) {
	alias = strings.TrimSpace(alias)
	if alias == "" || path == "" {
		return SSHConfigHost{}, false, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return SSHConfigHost{}, false, nil
		}
		return SSHConfigHost{}, false, fmt.Errorf("ssh: reading ssh_config %s: %w", path, err)
	}
	blocks := parseSSHConfig(string(data))

	var out SSHConfigHost
	var setHN, setUser, setPort, setIdent bool
	matched := false
	for _, b := range blocks {
		if !matchHostPatterns(b.patterns, alias) {
			continue
		}
		matched = true
		// First obtained value wins, per directive, across blocks
		// in file order (the global section is first).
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
	return out, matched, nil
}

func parseSSHConfig(content string) []*sshConfigBlock {
	var blocks []*sshConfigBlock
	// The global section (everything before the first Host) behaves
	// like a leading `Host *` block. It only joins the block list
	// once it has at least one directive.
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
			// Conditional blocks are unsupported this round: a
			// Match block must never contribute alias values.
			cur = &sshConfigBlock{patterns: nil}
			curIn = false
		case "include":
			// Include is deferred (T-0024 later slice): included
			// files are not read, and an Include line does not
			// otherwise affect the current block.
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
					// An unparsable port is ignored (left
					// unset) rather than failing resolution.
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

// splitSSHConfigDirective splits `Key value`, `Key=value`, and
// `Key = value` forms.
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

// matchHostPatterns implements ssh_config Host matching: a block
// matches when at least one positive pattern matches the (lowercased)
// alias and no negated (!) pattern does.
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

// wildcardMatch matches '*' (any run) and '?' (one rune); every other
// byte is literal. Classic greedy scan with star backtracking.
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
