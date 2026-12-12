package gitsvc

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
)

// Worktree is one `git worktree list --porcelain` block.
type Worktree struct {
	Path     string
	Head     string
	Branch   string // short branch name, "" when detached/bare
	Detached bool
	Bare     bool
	Locked   bool
	Main     bool // first block from git worktree list
}

// ParseWorktreeList parses `git worktree list --porcelain` output.
func ParseWorktreeList(out []byte) []Worktree {
	var list []Worktree
	var cur *Worktree
	flush := func() {
		if cur != nil {
			list = append(list, *cur)
			cur = nil
		}
	}
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			flush()
			continue
		}
		key, val, _ := strings.Cut(line, " ")
		switch key {
		case "worktree":
			flush()
			cur = &Worktree{Path: filepath.ToSlash(val), Main: len(list) == 0}
		case "HEAD":
			if cur != nil {
				cur.Head = val
			}
		case "branch":
			if cur != nil {
				cur.Branch = strings.TrimPrefix(val, "refs/heads/")
			}
		case "detached":
			if cur != nil {
				cur.Detached = true
			}
		case "bare":
			if cur != nil {
				cur.Bare = true
			}
		case "locked":
			if cur != nil {
				cur.Locked = true
			}
		}
	}
	flush()
	return list
}

// Worktrees lists worktrees on the project-hosting machine.
func (s *Service) Worktrees(ctx context.Context) ([]Worktree, error) {
	out, err := s.t.Run(ctx, ".", "git", safeReadArgs("worktree", "list", "--porcelain")...)
	if err != nil {
		return nil, err
	}
	return ParseWorktreeList(out), nil
}

// AddWorktree creates a worktree at path, optionally on a new branch.
func (s *Service) AddWorktree(ctx context.Context, path, branch string) error {
	if path == "" || strings.HasPrefix(path, "-") {
		return errors.New("invalid worktree path")
	}
	if strings.HasPrefix(branch, "-") {
		return errors.New("invalid branch name")
	}
	s.cmd.Lock()
	defer s.cmd.Unlock()
	args := []string{"worktree", "add"}
	if branch != "" {
		args = append(args, "-b", branch)
	}
	args = append(args, path)
	_, err := s.t.Run(ctx, ".", "git", safeGitArgs(args...)...)
	return err
}

// RemoveWorktree removes the worktree at path.
func (s *Service) RemoveWorktree(ctx context.Context, path string, force bool) error {
	if path == "" {
		return errors.New("invalid worktree path")
	}
	s.cmd.Lock()
	defer s.cmd.Unlock()
	args := []string{"worktree", "remove"}
	if force {
		args = append(args, "--force")
	}
	args = append(args, "--", path)
	_, err := s.t.Run(ctx, ".", "git", safeGitArgs(args...)...)
	return err
}
