package gitsvc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
)

// ErrConflictTooLarge: a conflict stage exceeds maxConflictStageSize.
var ErrConflictTooLarge = errors.New("conflict stage too large")

// maxConflictStageSize mirrors buffers.MaxOpenSize (kept local: gitsvc
// must not import buffers). A var only so tests can shrink it.
var maxConflictStageSize = 16 << 20

// ConflictStages is the index content of a conflicted path: :1: base,
// :2: ours (HEAD), :3: theirs (MERGE_HEAD). A stage absent in an
// add/delete conflict has Has=false and nil content.
type ConflictStages struct {
	Base   []byte
	Ours   []byte
	Theirs []byte

	HasBase   bool
	HasOurs   bool
	HasTheirs bool
}

// Any reports whether at least one stage exists.
func (c ConflictStages) Any() bool { return c.HasBase || c.HasOurs || c.HasTheirs }

// ConflictStages reads the three stages of rel via `git show :N:<rel>`.
// A missing stage (add/delete conflict) is not an error; a binary or
// oversized stage fails the whole read with ErrBinaryFile /
// ErrConflictTooLarge so huge blobs never reach the UI.
func (s *Service) ConflictStages(ctx context.Context, rel string) (ConflictStages, error) {
	if err := validateConflictRel(rel); err != nil {
		return ConflictStages{}, err
	}
	_ = s.projectPrefix(ctx)
	repoRel := s.toRepo(rel)
	var out ConflictStages
	stages := []struct {
		n     int
		dst   *[]byte
		has   *bool
		label string
	}{
		{1, &out.Base, &out.HasBase, "base"},
		{2, &out.Ours, &out.HasOurs, "ours"},
		{3, &out.Theirs, &out.HasTheirs, "theirs"},
	}
	for _, st := range stages {
		// Stage ref is one argument starting with ':', never an option.
		spec := fmt.Sprintf(":%d:%s", st.n, repoRel)
		data, err := s.t.Run(ctx, ".", "git", safeReadArgs("show", "--no-ext-diff", "--no-textconv", spec)...)
		if err != nil {
			if ctx.Err() != nil {
				return ConflictStages{}, ctx.Err()
			}
			if missingObjectError(err) {
				continue // stage absent (add/delete conflict)
			}
			return ConflictStages{}, err
		}
		if len(data) > maxConflictStageSize {
			return ConflictStages{}, fmt.Errorf("%w: %s stage of %s is %d bytes (limit %d)", ErrConflictTooLarge, st.label, rel, len(data), maxConflictStageSize)
		}
		if bytes.IndexByte(data, 0) >= 0 {
			return ConflictStages{}, fmt.Errorf("%w: %s stage of %s", ErrBinaryFile, st.label, rel)
		}
		*st.dst = data
		*st.has = true
	}
	return out, nil
}

func validateConflictRel(rel string) error {
	if rel == "" {
		return errors.New("conflict path is empty")
	}
	if strings.HasPrefix(rel, "-") || strings.HasPrefix(rel, "/") || strings.ContainsRune(rel, 0) {
		return fmt.Errorf("invalid conflict path %q", rel)
	}
	for seg := range strings.SplitSeq(rel, "/") {
		if seg == "." || seg == ".." {
			return fmt.Errorf("invalid conflict path %q", rel)
		}
	}
	return nil
}
