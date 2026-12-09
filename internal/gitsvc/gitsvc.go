// Package gitsvc reads git state by running git on the machine that hosts
// the project (locally or over SSH — same commands, same parser).
//
// git reports paths relative to the repository root, while the editor
// works with project-relative paths. When the project root is a subdirectory
// of the repo, Service maps between the two via the prefix of the project
// root inside the repo ("" when the project root is the repo root).
package gitsvc

import (
	"context"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"vsgo/internal/transport"
)

// FileStatus is the worktree/staged state of one path, from
// `git status --porcelain=v2`. Codes are git's XY letters:
//
//	staged/worktree: ' ' unmodified, M modified, A added, D deleted,
//	                 R renamed, C copied, U updated-but-unmerged, ? untracked
type FileStatus struct {
	Staged    byte
	Worktree  byte
	Untracked bool
	Conflict  bool
}

// Dirty reports whether the file differs from HEAD in any way worth
// decorating the tree with.
func (f FileStatus) Dirty() bool {
	return f.Untracked || f.Conflict || f.Staged != ' ' || f.Worktree != ' '
}

// Status is one refresh of the repository (project-relative paths).
type Status struct {
	Branch  string
	Ahead   int
	Behind  int
	Files   map[string]FileStatus
	NotRepo bool
	At      time.Time
}

func empty(notRepo bool) *Status {
	return &Status{Files: map[string]FileStatus{}, NotRepo: notRepo, At: time.Now()}
}

// Service answers git questions for one project transport.
type Service struct {
	t          transport.Transport
	prefix     string // project root inside the repo, "" at repo root
	prefixOnce sync.Once
}

// New creates a Service for a project hosted by t.
func New(t transport.Transport) *Service { return &Service{t: t} }

// projectPrefix is the slash path of the project root relative to the repo
// root ("" when equal, or when not a repo — then git paths are unusable
// anyway and every query fails soft).
func (s *Service) projectPrefix(ctx context.Context) string {
	s.prefixOnce.Do(func() {
		out, err := s.t.Run(ctx, ".", "git", "rev-parse", "--show-toplevel")
		if err != nil {
			return
		}
		top := slashPath(strings.TrimSpace(string(out)))
		root := slashPath(s.t.RootAbs())
		rel := relSlash(top, root)
		if rel == "." {
			rel = ""
		}
		// rel can also come back like "../x" if the spellings disagree
		// (symlinks, 8.3 names); only a clean descendant prefix is usable.
		if rel == ".." || strings.HasPrefix(rel, "../") {
			rel = ""
		}
		s.prefix = rel
	})
	return s.prefix
}

func slashPath(p string) string {
	p = strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	p = strings.TrimSuffix(p, "/")
	if p == "" {
		return "/"
	}
	return p
}

// relSlash returns to relative to from, both slash paths in the same
// hosting-machine form. Best-effort: segment-wise common prefix.
func relSlash(from, to string) string {
	fromParts := strings.Split(strings.Trim(from, "/"), "/")
	toParts := strings.Split(strings.Trim(to, "/"), "/")
	// A Windows drive ("C:") is just another first segment here.
	i := 0
	for i < len(fromParts) && i < len(toParts) && strings.EqualFold(fromParts[i], toParts[i]) {
		i++
	}
	var out []string
	for j := i; j < len(fromParts); j++ {
		out = append(out, "..")
	}
	out = append(out, toParts[i:]...)
	if len(out) == 0 {
		return "."
	}
	return path.Join(out...)
}

// toProject maps a repo-relative path to project-relative, ok=false when
// the path is outside the project root.
func (s *Service) toProject(repoRel string) (string, bool) {
	prefix := s.prefix
	if prefix == "" {
		return repoRel, true
	}
	if repoRel == prefix {
		return ".", true
	}
	if strings.HasPrefix(repoRel, prefix+"/") {
		return strings.TrimPrefix(repoRel, prefix+"/"), true
	}
	return "", false
}

func (s *Service) toRepo(projectRel string) string {
	if s.prefix == "" || projectRel == "." {
		return projectRel
	}
	return s.prefix + "/" + projectRel
}

// Refresh runs git status in the project root and parses porcelain v2.
func (s *Service) Refresh(ctx context.Context) *Status {
	out, err := s.t.Run(ctx, ".", "git", "status", "--porcelain=v2", "-z", "--branch", "--untracked-files=all")
	if err != nil {
		return empty(true)
	}
	_ = s.projectPrefix(ctx)
	st := ParseStatus(out)
	if s.prefix != "" {
		remapped := make(map[string]FileStatus, len(st.Files))
		for rel, fs := range st.Files {
			if sub, ok := s.toProject(rel); ok {
				remapped[sub] = fs
			}
		}
		st.Files = remapped
	}
	return st
}

// ParseStatus parses `git status --porcelain=v2 -z --branch
// --untracked-files=all` output. Pure function, golden-tested.
func ParseStatus(out []byte) *Status {
	st := &Status{Files: map[string]FileStatus{}, At: time.Now()}
	records := strings.Split(string(out), "\x00")
	for i := 0; i < len(records); i++ {
		rec := records[i]
		if rec == "" {
			continue
		}
		switch rec[0] {
		case '#':
			fields := strings.Fields(rec)
			if len(fields) >= 3 && fields[1] == "branch.head" {
				st.Branch = fields[2]
			}
			if len(fields) >= 4 && fields[1] == "branch.ab" {
				st.Ahead, _ = strconv.Atoi(strings.TrimPrefix(fields[2], "+"))
				st.Behind, _ = strconv.Atoi(strings.TrimPrefix(fields[3], "-"))
			}
		case '1':
			// 1 <XY> <sub> <mH> <mI> <mW> <hH> <hI> <path>
			parts := strings.SplitN(rec, " ", 9)
			if len(parts) == 9 {
				xy := parts[1]
				st.Files[parts[8]] = FileStatus{Staged: xyCode(xy, 0), Worktree: xyCode(xy, 1)}
			}
		case '2':
			// 2 <XY> <sub> <mH> <mI> <mW> <hH> <hI> <X><score> <path>
			// With -z, the original path follows as its own record.
			parts := strings.SplitN(rec, " ", 10)
			if len(parts) == 10 {
				xy := parts[1]
				st.Files[parts[9]] = FileStatus{Staged: xyCode(xy, 0), Worktree: xyCode(xy, 1)}
			}
			i++ // consume the origPath record
		case 'u':
			// u <XY> <sub> <m1> <m2> <m3> <mW> <h1> <h2> <h3> <path>
			parts := strings.SplitN(rec, " ", 11)
			if len(parts) == 11 {
				xy := parts[1]
				st.Files[parts[10]] = FileStatus{Staged: xyCode(xy, 0), Worktree: xyCode(xy, 1), Conflict: true}
			}
		case '?':
			p := strings.TrimSpace(rec[1:])
			st.Files[p] = FileStatus{Staged: '?', Worktree: '?', Untracked: true}
		}
	}
	return st
}

func xyCode(xy string, idx int) byte {
	if idx < len(xy) {
		return xy[idx]
	}
	return ' '
}

// BaseText returns the HEAD version of a project-relative path for the
// editor's diff gutter. ok=false means there is no HEAD version (new or
// untracked file).
func (s *Service) BaseText(ctx context.Context, rel string) (string, bool) {
	_ = s.projectPrefix(ctx)
	out, err := s.t.Run(ctx, ".", "git", "show", "HEAD:"+s.toRepo(rel))
	if err != nil {
		return "", false
	}
	return string(out), true
}

// Stage puts the worktree state of a project-relative path into the
// index (`git add -A`, so deletions and untracked files stage too).
func (s *Service) Stage(ctx context.Context, rel string) error {
	_, err := s.t.Run(ctx, ".", "git", "add", "-A", "--", rel)
	return err
}

// Unstage takes a path's changes out of the index. Before the first
// commit there is no HEAD to restore from, so the path leaves the
// index entirely (the Mayoi approach to the same edge).
func (s *Service) Unstage(ctx context.Context, rel string) error {
	if _, err := s.t.Run(ctx, ".", "git", "rev-parse", "--verify", "-q", "HEAD"); err != nil {
		_, err := s.t.Run(ctx, ".", "git", "rm", "--cached", "-r", "-q", "--", rel)
		return err
	}
	_, err := s.t.Run(ctx, ".", "git", "restore", "--staged", "--", rel)
	return err
}

// Discard makes a tracked path's worktree match the index again.
// Untracked paths are the caller's problem (deleting them is a
// separate, confirmed action).
func (s *Service) Discard(ctx context.Context, rel string) error {
	_, err := s.t.Run(ctx, ".", "git", "restore", "--worktree", "--", rel)
	return err
}

// Commit commits the index with message. Errors (nothing staged, no
// author identity…) carry git's stderr via the transport's wrapping.
func (s *Service) Commit(ctx context.Context, message string) error {
	_, err := s.t.Run(ctx, ".", "git", "commit", "-q", "-m", message)
	return err
}

// DiffText returns `git diff HEAD -- <rel>` (unified format) for DiffView.
func (s *Service) DiffText(ctx context.Context, rel string) (string, error) {
	_ = s.projectPrefix(ctx)
	out, err := s.t.Run(ctx, ".", "git", "diff", "HEAD", "--no-color", "--", rel)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// FileList returns tracked + untracked (not ignored) project-relative
// files. Used as the Ctrl+P candidate source.
func (s *Service) FileList(ctx context.Context) ([]string, bool) {
	out, err := s.t.Run(ctx, ".", "git", "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	if err != nil {
		return nil, false
	}
	_ = s.projectPrefix(ctx)
	var files []string
	for _, f := range strings.Split(string(out), "\x00") {
		if f == "" {
			continue
		}
		if sub, ok := s.toProject(f); ok {
			files = append(files, sub)
		}
	}
	return files, true
}
