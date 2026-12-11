package gitsvc

import (
	"context"
	"errors"
	"strconv"
	"strings"
)

// --- stash ---

// StashEntry is one row of `git stash list`: the ref a later
// apply/pop/drop names, its numeric index, and the message after
// the colon.
type StashEntry struct {
	Ref     string
	Index   int
	Message string
}

// validStashRef reports whether ref is exactly `stash@{<num>}` and
// returns the number. StashApply/Pop/Drop accept only this form and
// check it before issuing any command, so a crafted ref can never
// reach git's argv as an option. Pure; tested.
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

// StashPush stashes tracked working-tree changes (`git stash push`).
// Deliberately no --include-untracked (batch20 ruling): untracked
// files stay in the worktree, and the UI offers no message prompt.
// With nothing to stash git itself errors, which surfaces verbatim.
func (s *Service) StashPush(ctx context.Context) error {
	s.cmd.Lock()
	defer s.cmd.Unlock()
	_, err := s.t.Run(ctx, ".", "git", safeGitArgs("stash", "push")...)
	return err
}

// StashList returns the stash entries, newest first as git prints
// them. An empty stash is an empty (non-nil) slice, not an error.
func (s *Service) StashList(ctx context.Context) ([]StashEntry, error) {
	out, err := s.t.Run(ctx, ".", "git", safeReadArgs("stash", "list")...)
	if err != nil {
		return nil, err
	}
	return parseStashList(out), nil
}

// parseStashList parses `git stash list` lines (`stash@{n}: <msg>`).
// Lines that do not carry a well-formed ref prefix are skipped,
// never guessed at. Pure, tested.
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

// StashApply applies ref's changes to the worktree, keeping the
// stash entry. An invalid ref is refused before any command runs.
func (s *Service) StashApply(ctx context.Context, ref string) error {
	if _, ok := validStashRef(ref); !ok {
		return errors.New("invalid stash ref: " + ref)
	}
	s.cmd.Lock()
	defer s.cmd.Unlock()
	_, err := s.t.Run(ctx, ".", "git", safeGitArgs("stash", "apply", ref)...)
	return err
}

// StashPop applies ref and drops its entry on success. An invalid
// ref is refused before any command runs.
func (s *Service) StashPop(ctx context.Context, ref string) error {
	if _, ok := validStashRef(ref); !ok {
		return errors.New("invalid stash ref: " + ref)
	}
	s.cmd.Lock()
	defer s.cmd.Unlock()
	_, err := s.t.Run(ctx, ".", "git", safeGitArgs("stash", "pop", ref)...)
	return err
}

// StashDrop drops ref without applying it. An invalid ref is refused
// before any command runs.
func (s *Service) StashDrop(ctx context.Context, ref string) error {
	if _, ok := validStashRef(ref); !ok {
		return errors.New("invalid stash ref: " + ref)
	}
	s.cmd.Lock()
	defer s.cmd.Unlock()
	_, err := s.t.Run(ctx, ".", "git", safeGitArgs("stash", "drop", ref)...)
	return err
}
