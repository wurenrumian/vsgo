package gitsvc

import (
	"context"
	"errors"
	"strings"
)

// Stage puts the worktree state of a project-relative path into the
// index (`git add -A`, so deletions and untracked files stage too).
func (s *Service) Stage(ctx context.Context, rel string) error {
	s.cmd.Lock()
	defer s.cmd.Unlock()
	_, err := s.t.Run(ctx, ".", "git", safeGitArgs("add", "-A", "--", rel)...)
	return err
}

// Unstage takes a path's changes out of the index. Before the first
// commit there is no HEAD to restore from, so the path leaves the
// index entirely (the Mayoi approach to the same edge).
func (s *Service) Unstage(ctx context.Context, rel string) error {
	s.cmd.Lock()
	defer s.cmd.Unlock()
	if _, err := s.t.Run(ctx, ".", "git", safeReadArgs("rev-parse", "--verify", "-q", "HEAD")...); err != nil {
		_, err := s.t.Run(ctx, ".", "git", safeGitArgs("rm", "--cached", "-r", "-q", "--", rel)...)
		return err
	}
	_, err := s.t.Run(ctx, ".", "git", safeGitArgs("restore", "--staged", "--", rel)...)
	return err
}

// StageAll stages every change under the project root
// (`git add -A -- .`, so deletions and untracked files stage too,
// scoped to the project when it is a repo subdirectory).
func (s *Service) StageAll(ctx context.Context) error {
	s.cmd.Lock()
	defer s.cmd.Unlock()
	_, err := s.t.Run(ctx, ".", "git", safeGitArgs("add", "-A", "--", ".")...)
	return err
}

// UnstageAll takes every staged change out of the index. Before the
// first commit there is no HEAD to restore from, so everything
// leaves the index entirely (mirrors Unstage).
func (s *Service) UnstageAll(ctx context.Context) error {
	s.cmd.Lock()
	defer s.cmd.Unlock()
	if _, err := s.t.Run(ctx, ".", "git", safeReadArgs("rev-parse", "--verify", "-q", "HEAD")...); err != nil {
		_, err := s.t.Run(ctx, ".", "git", safeGitArgs("rm", "--cached", "-r", "-q", "--", ".")...)
		return err
	}
	_, err := s.t.Run(ctx, ".", "git", safeGitArgs("restore", "--staged", "--", ".")...)
	return err
}

// Discard makes a tracked path's worktree match the index again.
// Untracked paths are the caller's problem (deleting them is a
// separate, confirmed action).
func (s *Service) Discard(ctx context.Context, rel string) error {
	s.cmd.Lock()
	defer s.cmd.Unlock()
	_, err := s.t.Run(ctx, ".", "git", safeGitArgs("restore", "--worktree", "--", rel)...)
	return err
}

// Commit commits the index with message. Errors (nothing staged, no
// author identity…) carry git's stderr via the transport's wrapping.
func (s *Service) Commit(ctx context.Context, message string) error {
	s.cmd.Lock()
	defer s.cmd.Unlock()
	_, err := s.t.Run(ctx, ".", "git", safeGitArgs("commit", "-q", "-m", message)...)
	return err
}

// --- branches and synchronization ---

// Branch is one local or remote-tracking branch, as `git branch -a`
// reports it. Name is the short name ("main", "origin/main"); Remote
// marks the remote-tracking half of the list, so the UI can show it in
// a muted style and never check it out directly as a detached HEAD.
type Branch struct {
	Name     string
	Remote   bool
	Current  bool
	Upstream string // short upstream name, "" when none
}

// branchFormat uses %1f (UNIT SEPARATOR) between fields: it cannot
// occur in a ref name (git refuses control characters), so the one
// separator choice is unambiguous; refname (not just the short name)
// tells local heads and remote-tracking refs apart.
const branchFormat = "%(refname)%1f%(refname:short)%1f%(HEAD)%1f%(upstream:short)"

// Branches lists local and remote-tracking branches (git branch -a),
// skipping the remote's HEAD symref alias ("origin/HEAD").
func (s *Service) Branches(ctx context.Context) ([]Branch, error) {
	out, err := s.t.Run(ctx, ".", "git", safeReadArgs("branch", "-a", "--no-color", "--format="+branchFormat)...)
	if err != nil {
		return nil, err
	}
	return parseBranches(out), nil
}

// parseBranches splits `git branch -a --format` output. Pure, tested.
func parseBranches(out []byte) []Branch {
	var branches []Branch
	for _, line := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
		if line == "" {
			continue
		}
		f := strings.SplitN(line, "\x1f", 4)
		if len(f) < 4 {
			continue
		}
		b := Branch{Name: f[1], Current: f[2] == "*"}
		switch {
		case strings.HasPrefix(f[0], "refs/heads/"):
			// local branch
		case strings.HasPrefix(f[0], "refs/remotes/"):
			b.Remote = true
			if strings.HasSuffix(f[0], "/HEAD") {
				continue // the remote's default-branch symref, not a branch
			}
		default:
			continue
		}
		if f[3] != "" && f[3] != "(null)" {
			b.Upstream = f[3]
		}
		branches = append(branches, b)
	}
	return branches
}

// Checkout switches to branch (`git checkout <branch>`). Conflicts and
// a dirty worktree surface as git's own stderr through the transport;
// nothing is guessed (no auto-branching, no stash).
func (s *Service) Checkout(ctx context.Context, branch string) error {
	if branch == "" || strings.HasPrefix(branch, "-") {
		return errors.New("invalid branch name")
	}
	s.cmd.Lock()
	defer s.cmd.Unlock()
	_, err := s.t.Run(ctx, ".", "git", safeGitArgs("checkout", branch)...)
	return err
}

// remotes returns the configured remote names (`git remote`).
func (s *Service) remotes(ctx context.Context) ([]string, error) {
	out, err := s.t.Run(ctx, ".", "git", safeReadArgs("remote")...)
	if err != nil {
		return nil, err
	}
	return strings.Fields(string(out)), nil
}

// hasUpstream reports whether the current branch has an upstream.
func (s *Service) hasUpstream(ctx context.Context) bool {
	_, err := s.t.Run(ctx, ".", "git", safeReadArgs("rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{u}")...)
	return err == nil
}

// Fetch fetches every remote and prunes deleted refs. It fails with
// ErrNoRemote when none is configured.
func (s *Service) Fetch(ctx context.Context) error {
	s.cmd.Lock()
	defer s.cmd.Unlock()
	remotes, err := s.remotes(ctx)
	if err != nil {
		return err
	}
	if len(remotes) == 0 {
		return ErrNoRemote
	}
	_, err = s.t.Run(ctx, ".", "git", safeNetworkArgs("fetch", "--all", "--prune", "-q")...)
	return err
}

// Pull fast-forwards the current branch from its upstream. A diverged
// branch is an error, not a merge: the UI shows git's message and the
// user decides. ErrNoUpstream names the missing configuration.
func (s *Service) Pull(ctx context.Context) error {
	s.cmd.Lock()
	defer s.cmd.Unlock()
	remotes, err := s.remotes(ctx)
	if err != nil {
		return err
	}
	if len(remotes) == 0 {
		return ErrNoRemote
	}
	if !s.hasUpstream(ctx) {
		return ErrNoUpstream
	}
	_, err = s.t.Run(ctx, ".", "git", safeNetworkArgs("pull", "--ff-only", "-q")...)
	return err
}

// Push pushes the current branch to its upstream. It never guesses one
// with --set-upstream: a branch without an upstream is ErrNoUpstream,
// and a repository without a remote is ErrNoRemote.
func (s *Service) Push(ctx context.Context) error {
	s.cmd.Lock()
	defer s.cmd.Unlock()
	remotes, err := s.remotes(ctx)
	if err != nil {
		return err
	}
	if len(remotes) == 0 {
		return ErrNoRemote
	}
	if !s.hasUpstream(ctx) {
		return ErrNoUpstream
	}
	_, err = s.t.Run(ctx, ".", "git", safeNetworkArgs("push", "-q")...)
	return err
}
