package gitsvc

import (
	"context"
	"errors"
	"strings"
)

// Stage (`git add -A`): deletions and untracked files stage too.
func (s *Service) Stage(ctx context.Context, rel string) error {
	s.cmd.Lock()
	defer s.cmd.Unlock()
	_, err := s.t.Run(ctx, ".", "git", safeGitArgs("add", "-A", "--", rel)...)
	return err
}

// Unstage; before first commit (no HEAD) the path leaves the index.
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

func (s *Service) StageAll(ctx context.Context) error {
	s.cmd.Lock()
	defer s.cmd.Unlock()
	_, err := s.t.Run(ctx, ".", "git", safeGitArgs("add", "-A", "--", ".")...)
	return err
}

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

// Discard restores a tracked path from the index; untracked is caller's.
func (s *Service) Discard(ctx context.Context, rel string) error {
	s.cmd.Lock()
	defer s.cmd.Unlock()
	_, err := s.t.Run(ctx, ".", "git", safeGitArgs("restore", "--worktree", "--", rel)...)
	return err
}

func (s *Service) Commit(ctx context.Context, message string) error {
	s.cmd.Lock()
	defer s.cmd.Unlock()
	_, err := s.t.Run(ctx, ".", "git", safeGitArgs("commit", "-q", "-m", message)...)
	return err
}

// CommitAmend replaces HEAD with the staged changes under message.
func (s *Service) CommitAmend(ctx context.Context, message string) error {
	if strings.TrimSpace(message) == "" {
		return errors.New("empty commit message")
	}
	s.cmd.Lock()
	defer s.cmd.Unlock()
	_, err := s.t.Run(ctx, ".", "git", safeGitArgs("commit", "-q", "--amend", "-m", message)...)
	return err
}

// UndoLastCommit moves HEAD back one commit, keeping its changes staged.
func (s *Service) UndoLastCommit(ctx context.Context) error {
	s.cmd.Lock()
	defer s.cmd.Unlock()
	_, err := s.t.Run(ctx, ".", "git", safeGitArgs("reset", "--soft", "HEAD~1")...)
	return err
}

// Branch is one `git branch -a` row; Remote marks remote-tracking refs.
type Branch struct {
	Name     string
	Remote   bool
	Current  bool
	Upstream string // short upstream name, "" when none
}

// branchFormat: %1f cannot occur in a refname, so fields split unambiguously.
const branchFormat = "%(refname)%1f%(refname:short)%1f%(HEAD)%1f%(upstream:short)"

// Branches lists local + remote-tracking branches, skipping origin/HEAD.
func (s *Service) Branches(ctx context.Context) ([]Branch, error) {
	out, err := s.t.Run(ctx, ".", "git", safeReadArgs("branch", "-a", "--no-color", "--format="+branchFormat)...)
	if err != nil {
		return nil, err
	}
	return parseBranches(out), nil
}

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

// Checkout switches branch; conflicts surface as git stderr verbatim.
func (s *Service) Checkout(ctx context.Context, branch string) error {
	if branch == "" || strings.HasPrefix(branch, "-") {
		return errors.New("invalid branch name")
	}
	s.cmd.Lock()
	defer s.cmd.Unlock()
	_, err := s.t.Run(ctx, ".", "git", safeGitArgs("checkout", branch)...)
	return err
}

func (s *Service) remotes(ctx context.Context) ([]string, error) {
	out, err := s.t.Run(ctx, ".", "git", safeReadArgs("remote")...)
	if err != nil {
		return nil, err
	}
	return strings.Fields(string(out)), nil
}

func (s *Service) hasUpstream(ctx context.Context) bool {
	_, err := s.t.Run(ctx, ".", "git", safeReadArgs("rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{u}")...)
	return err == nil
}

// Fetch fetches all remotes with pruning; ErrNoRemote if none configured.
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

// Pull fast-forwards only; divergence is an error, never a merge.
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

// Push pushes to upstream; never guesses one (--set-upstream refused).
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
