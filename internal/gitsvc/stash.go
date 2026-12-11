package gitsvc

import (
	"context"
	"errors"
	"strconv"
	"strings"
)


// StashEntry is one `git stash list` row (ref, index, message).
type StashEntry struct {
	Ref     string
	Index   int
	Message string
}

// validStashRef accepts only stash@{<num>}: a crafted ref can never
// reach git argv as an option. Checked before any command runs.
func validStashRef(ref string) (int, bool) {
	const open = "stash@{"
	if !strings.HasPrefix(ref, open) || !strings.HasSuffix(ref, "}") {
		return 0, false
	}
	mid := ref[len(open) : len(ref)-1]
	if mid == "" {
		return 0, false
	}
	for _, r := range mid {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(mid)
	if err != nil {
		return 0, false
	}
	return n, true
}

// StashPush stashes tracked changes only (no --include-untracked).
func (s *Service) StashPush(ctx context.Context) error {
	s.cmd.Lock()
	defer s.cmd.Unlock()
	_, err := s.t.Run(ctx, ".", "git", safeGitArgs("stash", "push")...)
	return err
}

// StashList returns entries newest first; empty stash = empty slice.
func (s *Service) StashList(ctx context.Context) ([]StashEntry, error) {
	out, err := s.t.Run(ctx, ".", "git", safeReadArgs("stash", "list")...)
	if err != nil {
		return nil, err
	}
	return parseStashList(out), nil
}

func parseStashList(out []byte) []StashEntry {
	entries := []StashEntry{}
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimRight(line, "\r")
		i := strings.Index(line, ": ")
		if i < 0 {
			continue
		}
		n, ok := validStashRef(line[:i])
		if !ok {
			continue
		}
		entries = append(entries, StashEntry{
			Ref:     line[:i],
			Index:   n,
			Message: strings.TrimSpace(line[i+2:]),
		})
	}
	return entries
}

// StashApply applies ref, keeping the entry; invalid ref refused first.
func (s *Service) StashApply(ctx context.Context, ref string) error {
	if _, ok := validStashRef(ref); !ok {
		return errors.New("invalid stash ref: " + ref)
	}
	s.cmd.Lock()
	defer s.cmd.Unlock()
	_, err := s.t.Run(ctx, ".", "git", safeGitArgs("stash", "apply", ref)...)
	return err
}

func (s *Service) StashPop(ctx context.Context, ref string) error {
	if _, ok := validStashRef(ref); !ok {
		return errors.New("invalid stash ref: " + ref)
	}
	s.cmd.Lock()
	defer s.cmd.Unlock()
	_, err := s.t.Run(ctx, ".", "git", safeGitArgs("stash", "pop", ref)...)
	return err
}

func (s *Service) StashDrop(ctx context.Context, ref string) error {
	if _, ok := validStashRef(ref); !ok {
		return errors.New("invalid stash ref: " + ref)
	}
	s.cmd.Lock()
	defer s.cmd.Unlock()
	_, err := s.t.Run(ctx, ".", "git", safeGitArgs("stash", "drop", ref)...)
	return err
}
