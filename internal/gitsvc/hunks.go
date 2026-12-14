package gitsvc

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"vsgo/internal/transport"
)

// Hunk is one @@ block with full patch text for `git apply`.
type Hunk struct {
	Header   string // "@@ -a,b +c,d @@ ..."
	OldStart int
	OldLines int
	NewStart int
	NewLines int
	Patch    string
}

// FileHunks parses the unstaged diff; untracked/binary yield none.
func (s *Service) FileHunks(ctx context.Context, rel string) ([]Hunk, error) {
	_ = s.projectPrefix(ctx)
	out, err := s.t.Run(ctx, ".", "git", safeReadArgs("diff", "--no-ext-diff", "--no-textconv", "--unified=3", "--no-color", "--", rel)...)
	if err != nil {
		return nil, err
	}
	return parseHunks(string(out)), nil
}

func parseHunks(diff string) []Hunk {
	if diff == "" {
		return nil
	}
	lines := strings.SplitAfter(diff, "\n")
	var preamble []string
	i := 0
	for i < len(lines) && !strings.HasPrefix(lines[i], "@@ ") && !strings.HasPrefix(lines[i], "@@@") {
		preamble = append(preamble, lines[i])
		i++
	}
	head := strings.Join(preamble, "")
	var hunks []Hunk
	for i < len(lines) {
		if !strings.HasPrefix(lines[i], "@@ ") && !strings.HasPrefix(lines[i], "@@@") {
			i++
			continue
		}
		header := strings.TrimRight(lines[i], "\n")
		h := Hunk{Header: header}
		parseHunkHeader(header, &h)
		body := []string{head, lines[i]}
		i++
		for i < len(lines) && !strings.HasPrefix(lines[i], "@@ ") && !strings.HasPrefix(lines[i], "@@@") && !strings.HasPrefix(lines[i], "diff --git ") {
			body = append(body, lines[i])
			i++
		}
		h.Patch = strings.Join(body, "")
		if !strings.HasSuffix(h.Patch, "\n") && h.Patch != "" {
			h.Patch += "\n"
		}
		hunks = append(hunks, h)
	}
	return hunks
}

func parseHunkHeader(header string, h *Hunk) {
	// Only fields between the @@ markers are ranges.
	fields := strings.Fields(header)
	end := len(fields)
	for i, f := range fields {
		if i > 0 && strings.HasPrefix(f, "@@") {
			end = i
			break
		}
	}
	for _, f := range fields[:end] {
		switch {
		case strings.HasPrefix(f, "-"):
			h.OldStart, h.OldLines = parseRange(f[1:])
		case strings.HasPrefix(f, "+"):
			h.NewStart, h.NewLines = parseRange(f[1:])
		}
	}
}

func parseRange(s string) (start, lines int) {
	lines = 1
	if a, b, ok := strings.Cut(s, ","); ok {
		start, _ = strconv.Atoi(a)
		lines, _ = strconv.Atoi(b)
		return start, lines
	}
	start, _ = strconv.Atoi(s)
	return start, lines
}

// StageHunk (--cached) / RevertHunk (--reverse) apply via temp file
// (Transport Run has no stdin), under the cmd lock.
func (s *Service) StageHunk(ctx context.Context, rel string, h Hunk) error {
	return s.applyHunkPatch(ctx, h, "--cached")
}

func (s *Service) RevertHunk(ctx context.Context, rel string, h Hunk) error {
	return s.applyHunkPatch(ctx, h, "--reverse")
}

func (s *Service) applyHunkPatch(ctx context.Context, h Hunk, mode string) error {
	if strings.TrimSpace(h.Patch) == "" {
		return errors.New("empty hunk patch")
	}
	s.cmd.Lock()
	defer s.cmd.Unlock()
	_ = s.projectPrefix(ctx)
	if _, isLocal := s.t.(*transport.Local); isLocal {
		f, err := os.CreateTemp("", "vsgo-hunk-*.patch")
		if err != nil {
			return err
		}
		tmp := f.Name()
		defer func() { _ = os.Remove(tmp) }()
		if _, err := f.WriteString(h.Patch); err != nil {
			_ = f.Close()
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
		_, err = s.t.Run(ctx, ".", "git", safeGitArgs("apply", mode, filepath.ToSlash(tmp))...)
		return err
	}
	relPath := s.hunkPatchRel(ctx)
	if err := s.t.Write(ctx, relPath, []byte(h.Patch)); err != nil {
		return err
	}
	defer func() { _ = s.t.Remove(context.Background(), relPath) }()
	_, err := s.t.Run(ctx, ".", "git", safeGitArgs("apply", mode, relPath)...)
	return err
}

// hunkPatchRel picks a temp patch path visible from the project root.
func (s *Service) hunkPatchRel(ctx context.Context) string {
	suffix := randSuffix()
	name := ".git/vsgo-hunk-" + suffix + ".patch"
	out, err := s.t.Run(ctx, ".", "git", safeReadArgs("rev-parse", "--git-dir")...)
	if err != nil {
		return name
	}
	gd := slashPath(strings.TrimSpace(string(out)))
	if strings.HasPrefix(gd, "/") || (len(gd) > 1 && gd[1] == ':') {
		root := slashPath(s.t.RootAbs())
		rel := relSlash(root, gd, s.caseFoldPaths())
		if rel == ".." || strings.HasPrefix(rel, "../") {
			return "vsgo-hunk-" + suffix + ".patch"
		}
		if rel == "." {
			return "vsgo-hunk-" + suffix + ".patch"
		}
		return rel + "/vsgo-hunk-" + suffix + ".patch"
	}
	// Only the in-project git-dir form is writable via Transport.
	clean := path.Clean(gd)
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "vsgo-hunk-" + suffix + ".patch"
	}
	if clean == "." {
		return "vsgo-hunk-" + suffix + ".patch"
	}
	return clean + "/vsgo-hunk-" + suffix + ".patch"
}

func randSuffix() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return hex.EncodeToString(b[:])
}
