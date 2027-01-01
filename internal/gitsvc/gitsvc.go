// Package gitsvc runs git on the project-hosting machine and maps
// repo-relative paths to project-relative via the project prefix.
package gitsvc

import (
	"context"
	"errors"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"vsgo/internal/transport"
)

// Sentinel errors the UI distinguishes from raw git stderr.
var (
	ErrNoRemote   = errors.New("no configured remote")
	ErrNoUpstream = errors.New("the current branch has no upstream")
	// ErrBinaryFile: a commit-diff blob contains a NUL byte.
	ErrBinaryFile = errors.New("binary file: diff not supported")
)

// FileStatus is porcelain v2 XY state: '.' clean, M/A/D/R/C/U/? codes.
type FileStatus struct {
	Staged    byte
	Worktree  byte
	Untracked bool
	Conflict  bool
}

// Dirty: any code other than clean ('.', ' ', 0), untracked, or conflict.
func (f FileStatus) Dirty() bool {
	return f.Untracked || f.Conflict || !cleanCode(f.Staged) || !cleanCode(f.Worktree)
}

func cleanCode(c byte) bool { return c == ' ' || c == '.' || c == 0 }

// Status is one refresh of the repository (project-relative paths).
type Status struct {
	Branch string
	// Head is the HEAD commit oid, "" for an unborn branch. It rides
	// along with status --branch so callers key HEAD-content caches
	// without a second rev-parse subprocess.
	Head   string
	Ahead  int
	Behind int
	Files  map[string]FileStatus
	// Ignored paths (no trailing slash), kept out of Files.
	Ignored map[string]bool
	NotRepo bool
	// Err: transient Refresh failure; NotRepo stays false and callers
	// must keep the previous status instead of publishing this snapshot.
	Err error
	At  time.Time
}

// maxIgnored bounds ignored-path collection per Refresh.
const maxIgnored = 5000

func empty(notRepo bool) *Status {
	return &Status{Files: map[string]FileStatus{}, Ignored: map[string]bool{}, NotRepo: notRepo, At: time.Now()}
}

// Service answers git questions for one project transport.
type Service struct {
	t           transport.Transport
	prefix      string // project root inside the repo, "" at repo root
	prefixMu    sync.Mutex
	prefixKnown bool          // prefix is settled (success or genuine non-repo)
	prefixDone  chan struct{} // non-nil while a probe is in flight
	// cmd serializes index-touching commands against .git/index.lock
	// races; net serializes network-only commands (fetch/push) so long
	// network ops do not block local status refreshes or staging.
	cmd sync.Mutex
	net sync.Mutex
}

func New(t transport.Transport) *Service { return &Service{t: t} }

// safeGitArgs (write/network): fsmonitor/diff.external off, pager=cat.
// hooksPath untouched: writes are Trust-Mode gated, legit hooks run.
func safeGitArgs(args ...string) []string {
	out := []string{
		"-c", "core.fsmonitor=false",
		"-c", "diff.external=",
		"-c", "core.pager=cat",
	}
	return append(out, args...)
}

// safeReadArgs adds core.hooksPath=/dev/null: reads may run on
// untrusted repos, so no .git/config hook script may execute. The
// leading --no-optional-locks keeps read commands (notably status)
// from refreshing the on-disk index, so a background read can never
// collide with the user's own commit/stage over .git/index.lock.
func safeReadArgs(args ...string) []string {
	out := []string{"--no-optional-locks"}
	out = append(out, safeGitArgs("-c", "core.hooksPath=/dev/null")...)
	return append(out, args...)
}

// safeNetworkArgs = safeGitArgs: credential helpers deliberately kept
// (HTTPS remotes rely on them); hooks stay (Trust-Mode gated writes).
func safeNetworkArgs(args ...string) []string {
	return safeGitArgs(args...)
}

// isNotRepoError: genuine non-repo vs transient failure (case-insensitive).
func isNotRepoError(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "not a git repository")
}

// caseFoldPaths: case-insensitive on local Windows and macOS transports.
func (s *Service) caseFoldPaths() bool {
	return transport.CaseInsensitiveTransport(s.t)
}

// projectPrefix: project root relative to repo root ("" at root).
// Cached only when settled; transient failures retry next call. The
// probe runs outside prefixMu with a singleflight so one slow
// rev-parse never blocks every other git operation behind the lock.
func (s *Service) projectPrefix(ctx context.Context) string {
	for {
		s.prefixMu.Lock()
		if s.prefixKnown {
			prefix := s.prefix
			s.prefixMu.Unlock()
			return prefix
		}
		if done := s.prefixDone; done != nil {
			s.prefixMu.Unlock()
			select {
			case <-done:
				continue // re-read the settled cache
			case <-ctx.Done():
				return ""
			}
		}
		done := make(chan struct{})
		s.prefixDone = done
		s.prefixMu.Unlock()

		prefix, known := s.probeProjectPrefix(ctx)

		s.prefixMu.Lock()
		if known && !s.prefixKnown {
			s.prefix, s.prefixKnown = prefix, true
		}
		s.prefixDone = nil
		close(done)
		res := s.prefix
		s.prefixMu.Unlock()
		return res
	}
}

// probeProjectPrefix resolves the project prefix off-lock; known is
// false on transient failures so the next call retries.
func (s *Service) probeProjectPrefix(ctx context.Context) (string, bool) {
	out, err := s.t.Run(ctx, ".", "git", safeReadArgs("rev-parse", "--show-toplevel")...)
	if err != nil {
		return "", isNotRepoError(err)
	}
	topRaw := strings.TrimSpace(string(out))
	rootRaw := s.t.RootAbs()
	if _, isLocal := s.t.(*transport.Local); isLocal {
		// Canonicalize symlinks/8.3 paths so prefixes compare equal.
		if p, err := filepath.EvalSymlinks(filepath.FromSlash(topRaw)); err == nil {
			topRaw = p
		}
		if p, err := filepath.EvalSymlinks(filepath.FromSlash(rootRaw)); err == nil {
			rootRaw = p
		}
	}
	top := slashPath(topRaw)
	root := slashPath(rootRaw)
	rel := relSlash(top, root, s.caseFoldPaths())
	if rel == "." {
		rel = ""
	}
	// Only a clean descendant prefix is usable.
	if rel == ".." || strings.HasPrefix(rel, "../") {
		rel = ""
	}
	return rel, true
}

// currentPrefix reads the cache under prefixMu (direct s.prefix reads race).
func (s *Service) currentPrefix() string {
	s.prefixMu.Lock()
	defer s.prefixMu.Unlock()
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

// relSlash: segment-wise relative path; fold enables case-insensitive compare.
func relSlash(from, to string, fold bool) string {
	fromParts := strings.Split(strings.Trim(from, "/"), "/")
	toParts := strings.Split(strings.Trim(to, "/"), "/")
	segEq := func(a, b string) bool {
		if fold {
			return strings.EqualFold(a, b)
		}
		return a == b
	}
	i := 0
	for i < len(fromParts) && i < len(toParts) && segEq(fromParts[i], toParts[i]) {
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

// toProject maps repo-relative to project-relative; ok=false outside root.
func (s *Service) toProject(repoRel string) (string, bool) {
	prefix := s.currentPrefix()
	if prefix == "" {
		return repoRel, true
	}
	if repoRel == prefix {
		return ".", true
	}
	if after, ok := strings.CutPrefix(repoRel, prefix+"/"); ok {
		return after, true
	}
	return "", false
}

func (s *Service) toRepo(projectRel string) string {
	prefix := s.currentPrefix()
	if prefix == "" || projectRel == "." {
		return projectRel
	}
	return prefix + "/" + projectRel
}

// Refresh parses porcelain v2 with --untracked-files=all (per-file rows).
// Genuine non-repo: NotRepo. Other failures: Err set, NotRepo false.
// Uses --no-optional-locks so it never takes .git/index.lock and can run
// concurrently with long-running fetch/push commands.
func (s *Service) Refresh(ctx context.Context) *Status {
	out, err := s.t.Run(ctx, ".", "git", safeReadArgs("status", "--porcelain=v2", "-z", "--branch",
		"--untracked-files=all", "--ignored=matching")...)
	if err != nil {
		if isNotRepoError(err) {
			return empty(true)
		}
		st := empty(false)
		st.Err = err
		return st
	}
	prefix := s.projectPrefix(ctx)
	st := ParseStatus(out)
	if prefix != "" {
		remapped := make(map[string]FileStatus, len(st.Files))
		for rel, fs := range st.Files {
			if sub, ok := s.toProject(rel); ok {
				remapped[sub] = fs
			}
		}
		st.Files = remapped
		ignored := make(map[string]bool, len(st.Ignored))
		for rel := range st.Ignored {
			if sub, ok := s.toProject(rel); ok {
				ignored[sub] = true
			}
		}
		st.Ignored = ignored
	}
	return st
}

// ParseStatus parses porcelain v2 -z output. Pure.
func ParseStatus(out []byte) *Status {
	st := &Status{Files: map[string]FileStatus{}, Ignored: map[string]bool{}, At: time.Now()}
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
			if len(fields) >= 3 && fields[1] == "branch.oid" && fields[2] != "(initial)" {
				st.Head = fields[2]
			}
			if len(fields) >= 4 && fields[1] == "branch.ab" {
				st.Ahead, _ = strconv.Atoi(strings.TrimPrefix(fields[2], "+"))
				st.Behind, _ = strconv.Atoi(strings.TrimPrefix(fields[3], "-"))
			}
		case '1':
			parts := strings.SplitN(rec, " ", 9)
			if len(parts) == 9 {
				xy := parts[1]
				st.Files[parts[8]] = FileStatus{Staged: xyCode(xy, 0), Worktree: xyCode(xy, 1)}
			}
		case '2':
			// -z: original path is the next record.
			parts := strings.SplitN(rec, " ", 10)
			if len(parts) == 10 {
				xy := parts[1]
				st.Files[parts[9]] = FileStatus{Staged: xyCode(xy, 0), Worktree: xyCode(xy, 1)}
			}
			i++ // consume the origPath record
		case 'u':
			parts := strings.SplitN(rec, " ", 11)
			if len(parts) == 11 {
				xy := parts[1]
				st.Files[parts[10]] = FileStatus{Staged: xyCode(xy, 0), Worktree: xyCode(xy, 1), Conflict: true}
			}
		case '?':
			// rec[2:] verbatim: TrimSpace would eat filename spaces.
			if len(rec) > 2 && rec[1] == ' ' {
				st.Files[rec[2:]] = FileStatus{Staged: '?', Worktree: '?', Untracked: true}
			}
		case '!':
			// Ignored: strip trailing slash; bounded by maxIgnored.
			if len(st.Ignored) < maxIgnored && len(rec) > 2 && rec[1] == ' ' {
				p := strings.TrimSuffix(rec[2:], "/")
				if p != "" {
					st.Ignored[p] = true
				}
			}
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

// BaseText returns the HEAD version of rel; ok=false if none exists.
func (s *Service) BaseText(ctx context.Context, rel string) (string, bool) {
	_ = s.projectPrefix(ctx)
	out, err := s.t.Run(ctx, ".", "git", safeReadArgs("show", "--no-ext-diff", "--no-textconv", "HEAD:"+s.toRepo(rel))...)
	if err != nil {
		return "", false
	}
	return string(out), true
}

// IndexText returns the staged (index stage 0) version of rel; ok=false if absent.
func (s *Service) IndexText(ctx context.Context, rel string) (string, bool) {
	_ = s.projectPrefix(ctx)
	out, err := s.t.Run(ctx, ".", "git", safeReadArgs("show", "--no-ext-diff", "--no-textconv", ":0:"+s.toRepo(rel))...)
	if err != nil {
		return "", false
	}
	return string(out), true
}

// HeadRev returns HEAD hash; ok=false if none/unanswerable.
func (s *Service) HeadRev(ctx context.Context) (string, bool) {
	_ = s.projectPrefix(ctx)
	out, err := s.t.Run(ctx, ".", "git", safeReadArgs("rev-parse", "--verify", "-q", "HEAD")...)
	if err != nil {
		return "", false
	}
	rev := strings.TrimSpace(string(out))
	if rev == "" {
		return "", false
	}
	return rev, true
}

func (s *Service) DiffText(ctx context.Context, rel string) (string, error) {
	_ = s.projectPrefix(ctx)
	out, err := s.t.Run(ctx, ".", "git", safeReadArgs("diff", "--no-ext-diff", "--no-textconv", "HEAD", "--no-color", "--", rel)...)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// FileList returns tracked + untracked (not ignored) rel files.
func (s *Service) FileList(ctx context.Context) ([]string, bool) {
	out, err := s.t.Run(ctx, ".", "git", safeReadArgs("ls-files", "-z", "--full-name", "--cached", "--others", "--exclude-standard")...)
	if err != nil {
		return nil, false
	}
	_ = s.projectPrefix(ctx)
	var files []string
	for f := range strings.SplitSeq(string(out), "\x00") {
		if f == "" {
			continue
		}
		if sub, ok := s.toProject(f); ok {
			files = append(files, sub)
		}
	}
	return files, true
}
