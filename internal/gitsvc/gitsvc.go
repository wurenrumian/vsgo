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
	"errors"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"vsgo/internal/transport"
)

// Errors the UI can tell apart from git's own stderr text: a missing
// remote or a branch without an upstream is a configuration problem,
// not a failed transfer, and gets a different hint.
var (
	ErrNoRemote   = errors.New("no configured remote")
	ErrNoUpstream = errors.New("the current branch has no upstream")
	// ErrBinaryFile marks a commit-diff request for a binary blob (a
	// NUL byte in either side). The UI names it instead of feeding
	// garbage text to the diff view.
	ErrBinaryFile = errors.New("binary file: diff not supported")
)

// FileStatus is the worktree/staged state of one path, from
// `git status --porcelain=v2`. Codes are git's XY letters:
//
//	staged/worktree: '.' unmodified (porcelain v2; v1 used ' '),
//	                 M modified, A added, D deleted,
//	                 R renamed, C copied, U updated-but-unmerged, ? untracked
type FileStatus struct {
	Staged    byte
	Worktree  byte
	Untracked bool
	Conflict  bool
}

// Dirty reports whether the file differs from HEAD in any way worth
// decorating the tree with. Unmodified codes are '.' (porcelain v2),
// ' ' (v1 spellings in hand-built values) and 0 (the zero value), so
// a clean or zero FileStatus is never dirty.
func (f FileStatus) Dirty() bool {
	return f.Untracked || f.Conflict || !cleanCode(f.Staged) || !cleanCode(f.Worktree)
}

func cleanCode(c byte) bool { return c == ' ' || c == '.' || c == 0 }

// Status is one refresh of the repository (project-relative paths).
type Status struct {
	Branch string
	Ahead  int
	Behind int
	Files  map[string]FileStatus
	// Ignored is the set of ignored paths (porcelain v2 "!" records),
	// normalized without a trailing slash; a directory listed here is
	// ignored with everything under it. It is kept out of Files so the
	// SCM groups never show ignored files; the Explorer only dims them.
	Ignored map[string]bool
	NotRepo bool
	// Err is set when Refresh's git status failed for a transient
	// reason (index.lock contention, context cancellation, SSH
	// session limits, timeout…) rather than a genuine non-repository.
	// NotRepo stays false then, and callers must keep the previous
	// status instead of publishing this empty snapshot (which would
	// flash "Not a git repository" and wipe tree badges).
	Err error
	At  time.Time
}

// maxIgnored caps what Refresh collects for the Explorer's dimming. A
// repository whose .gitignore matches node_modules or build can list
// tens of thousands of entries; the tree only ever shows the paths a
// user expands, and 5000 is far past that (the collection layer, not
// git, is what this bounds).
const maxIgnored = 5000

func empty(notRepo bool) *Status {
	return &Status{Files: map[string]FileStatus{}, Ignored: map[string]bool{}, NotRepo: notRepo, At: time.Now()}
}

// Service answers git questions for one project transport.
type Service struct {
	t           transport.Transport
	prefix      string // project root inside the repo, "" at repo root
	prefixMu    sync.Mutex
	prefixKnown bool // prefix is settled (success or genuine non-repo)
	// cmd serializes the commands that read or write the index
	// (status, add, restore, commit, checkout, pull, push, fetch)
	// against each other: the UI refreshes status in the background
	// while the user stages or switches branches, and two of those in
	// one repository race on .git/index.lock. Read-only queries (log,
	// branches, show, ls-files) do not take it.
	cmd sync.Mutex
}

// New creates a Service for a project hosted by t.
func New(t transport.Transport) *Service { return &Service{t: t} }

// safeGitArgs prepends `-c` overrides for write/network commands:
// core.fsmonitor=false and diff.external= neutralise code-execution
// hooks a repository's .git/config could arm, and core.pager=cat
// keeps output off any configured pager. Write commands are already
// gated behind Trust Mode at the app layer (gitWriteBlocked), so
// legitimate hooks (pre-commit, commit-msg, pre-push) must keep
// working in trusted repos — core.hooksPath is NOT touched here.
// Credential configuration is likewise left alone (see
// safeNetworkArgs). quotePath is untouched: paths are handled
// unquoted via -z where it matters. Pure; tested.
func safeGitArgs(args ...string) []string {
	out := []string{
		"-c", "core.fsmonitor=false",
		"-c", "diff.external=",
		"-c", "core.pager=cat",
	}
	return append(out, args...)
}

// safeReadArgs is safeGitArgs plus core.hooksPath=/dev/null. Read
// commands can run on untrusted repositories (before/independent of
// Trust Mode), so no hooksPath script from .git/config may execute.
func safeReadArgs(args ...string) []string {
	out := safeGitArgs("-c", "core.hooksPath=/dev/null")
	return append(out, args...)
}

// safeNetworkArgs covers fetch/pull/push. It is safeGitArgs
// unchanged: credential.helper and core.askPass are deliberately NOT
// cleared, because real HTTPS remotes rely on the user's configured
// helpers (Git Credential Manager, osxkeychain, libsecret); hooks
// stay enabled because network writes are Trust-Mode gated like
// other write commands.
func safeNetworkArgs(args ...string) []string {
	return safeGitArgs(args...)
}

// isNotRepoError reports whether err is git's genuine
// "not a git repository" failure (case-insensitive), as opposed to a
// transient failure (lock contention, cancellation, SSH limits).
func isNotRepoError(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "not a git repository")
}

// caseFoldPaths reports whether path segments may be compared
// case-insensitively: only on a local Windows transport (including
// test wrappers around Local). Linux/macOS and SSH remotes are
// case-sensitive, so an unconditional EqualFold would conflate
// distinct directories there.
func (s *Service) caseFoldPaths() bool {
	if runtime.GOOS != "windows" {
		return false
	}
	_, isSSH := s.t.(*transport.SSH)
	return !isSSH
}

// projectPrefix is the slash path of the project root relative to the repo
// root ("" when equal, or when not a repo — then git paths are unusable
// anyway and every query fails soft). The result is cached only once
// settled: a successful rev-parse, or a genuine not-a-repo answer. A
// transient failure leaves prefixKnown false so the next call retries
// instead of latching "" forever (the old sync.Once bug).
func (s *Service) projectPrefix(ctx context.Context) string {
	s.prefixMu.Lock()
	defer s.prefixMu.Unlock()
	if s.prefixKnown {
		return s.prefix
	}
	out, err := s.t.Run(ctx, ".", "git", safeReadArgs("rev-parse", "--show-toplevel")...)
	if err != nil {
		if isNotRepoError(err) {
			s.prefix, s.prefixKnown = "", true
		}
		return s.prefix
	}
	topRaw := strings.TrimSpace(string(out))
	rootRaw := s.t.RootAbs()
	if _, isSSH := s.t.(*transport.SSH); !isSSH {
		// Canonicalize local symlinks and Windows 8.3 short paths
		// (e.g. RUNNER~1 vs runneradmin) so relSlash compares matching
		// prefixes; synthetic test paths that do not exist fall back untouched.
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
	// rel can also come back like "../x" if the spellings disagree
	// (symlinks, 8.3 names); only a clean descendant prefix is usable.
	if rel == ".." || strings.HasPrefix(rel, "../") {
		rel = ""
	}
	s.prefix, s.prefixKnown = rel, true
	return s.prefix
}

// currentPrefix returns the cached prefix under prefixMu. Readers
// (toProject/toRepo/Refresh) must use it rather than s.prefix
// directly: projectPrefix writes s.prefix under the same lock, and
// concurrent BaseText/Blame/Refresh calls would otherwise race.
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

// relSlash returns to relative to from, both slash paths in the same
// hosting-machine form. Best-effort: segment-wise common prefix.
// Segments compare case-insensitively only when fold is true (see
// caseFoldPaths); otherwise the comparison is exact.
func relSlash(from, to string, fold bool) string {
	fromParts := strings.Split(strings.Trim(from, "/"), "/")
	toParts := strings.Split(strings.Trim(to, "/"), "/")
	// A Windows drive ("C:") is just another first segment here.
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

// toProject maps a repo-relative path to project-relative, ok=false when
// the path is outside the project root.
func (s *Service) toProject(repoRel string) (string, bool) {
	prefix := s.currentPrefix()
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
	prefix := s.currentPrefix()
	if prefix == "" || projectRel == "." {
		return projectRel
	}
	return prefix + "/" + projectRel
}

// Refresh runs git status in the project root and parses porcelain v2.
// --untracked-files=all lists every file inside untracked directories
// individually: the SCM panel stages/discards per file and existing
// SCM tests assert deep untracked files (e.g. a/b/c/deep.txt) as
// individual rows, so =normal (collapsing a directory to one row
// like "newdir/") would break that contract. The cost on huge
// untracked trees (node_modules & friends) is bounded by the caller:
// app refresh passes the project-lifecycle ctx (gitCtx, cancellable
// on project switch), and ignored directories never reach Files.
// A genuine non-repo returns NotRepo; any other failure returns an
// empty Status with Err set and NotRepo false, so callers keep the
// previous snapshot instead of flashing "Not a git repository".
func (s *Service) Refresh(ctx context.Context) *Status {
	s.cmd.Lock()
	defer s.cmd.Unlock()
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

// ParseStatus parses `git status --porcelain=v2 -z --branch
// --untracked-files=all --ignored=matching` output. Pure function,
// golden-tested.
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
			// "? <path>": rec[2:] verbatim — TrimSpace would eat
			// legitimate leading/trailing spaces in filenames.
			if len(rec) > 2 && rec[1] == ' ' {
				st.Files[rec[2:]] = FileStatus{Staged: '?', Worktree: '?', Untracked: true}
			}
		case '!':
			// Ignored (--ignored=matching). A directory comes with a
			// trailing slash; store it without so callers can use the
			// key as an exact path or a directory prefix. Bounded so a
			// huge ignored tree cannot bloat every refresh.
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

// BaseText returns the HEAD version of a project-relative path for the
// editor's diff gutter. ok=false means there is no HEAD version (new or
// untracked file).
func (s *Service) BaseText(ctx context.Context, rel string) (string, bool) {
	_ = s.projectPrefix(ctx)
	out, err := s.t.Run(ctx, ".", "git", safeReadArgs("show", "--no-ext-diff", "--no-textconv", "HEAD:"+s.toRepo(rel))...)
	if err != nil {
		return "", false
	}
	return string(out), true
}

// HeadRev returns the current HEAD commit hash. ok=false when there
// is no HEAD (fresh repo) or git cannot answer (not a repo, dead
// transport). One transport Run — the per-bundle DiffBase cache
// (app layer) keys entries by this rev so a commit anywhere
// invalidates them.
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

// DiffText returns `git diff HEAD -- <rel>` (unified format) for DiffView.
func (s *Service) DiffText(ctx context.Context, rel string) (string, error) {
	_ = s.projectPrefix(ctx)
	out, err := s.t.Run(ctx, ".", "git", safeReadArgs("diff", "--no-ext-diff", "--no-textconv", "HEAD", "--no-color", "--", rel)...)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// FileList returns tracked + untracked (not ignored) project-relative
// files. Used as the Ctrl+P candidate source.
func (s *Service) FileList(ctx context.Context) ([]string, bool) {
	out, err := s.t.Run(ctx, ".", "git", safeReadArgs("ls-files", "-z", "--cached", "--others", "--exclude-standard")...)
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
