package gitsvc

import (
	"context"
	"strings"
)

// Submodule is one `git submodule status` row.
type Submodule struct {
	Path     string // relative, slash-separated
	Hash     string
	Describe string // git describe text without parens, "" when absent
	State    byte   // ' ' clean, '-' uninitialized, '+' different commit, 'U' conflict
}

// ParseSubmoduleStatus parses `git submodule status --recursive` output.
func ParseSubmoduleStatus(out []byte) []Submodule {
	var subs []Submodule
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		state := byte(' ')
		rest := line
		switch line[0] {
		case '-', '+', 'U':
			state = line[0]
			rest = line[1:]
		case ' ':
			rest = line[1:]
		}
		rest = strings.TrimLeft(rest, " ")
		i := strings.IndexByte(rest, ' ')
		if i <= 0 {
			continue
		}
		hash := rest[:i]
		tail := strings.TrimSpace(rest[i+1:])
		if tail == "" {
			continue
		}
		path, describe := tail, ""
		if strings.HasSuffix(tail, ")") {
			if j := strings.LastIndex(tail, " ("); j >= 0 {
				path, describe = tail[:j], tail[j+2:len(tail)-1]
			}
		}
		subs = append(subs, Submodule{Path: path, Hash: hash, Describe: describe, State: state})
	}
	return subs
}

// Submodules lists submodules recursively; no .gitmodules yields (nil, nil).
func (s *Service) Submodules(ctx context.Context) ([]Submodule, error) {
	if s.projectPrefix(ctx) == "" {
		if _, err := s.t.Stat(ctx, ".gitmodules"); err != nil {
			return nil, nil
		}
	}
	out, err := s.t.Run(ctx, ".", "git", safeReadArgs("submodule", "status", "--recursive")...)
	if err != nil {
		return nil, err
	}
	return ParseSubmoduleStatus(out), nil
}

// UpdateSubmodule runs `submodule update --init --recursive`; empty rel updates all.
func (s *Service) UpdateSubmodule(ctx context.Context, rel string) error {
	s.cmd.Lock()
	defer s.cmd.Unlock()
	args := []string{"submodule", "update", "--init", "--recursive"}
	if rel != "" {
		args = append(args, "--", rel)
	}
	_, err := s.t.Run(ctx, ".", "git", safeGitArgs(args...)...)
	return err
}
