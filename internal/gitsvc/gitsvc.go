// Package gitsvc reads git state by running git on the machine that hosts
// the project (locally or over SSH — same commands, same parser).
//
// git reports paths relative to the repository root, while the editor
// works with project-relative paths. When the project root is a subdirectory
// of the repo, Service maps between the two via the prefix of the project
// root inside the repo ("" when the project root is the repo root).
package gitsvc

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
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
// case-insensitively: only on a local Windows transport. Linux/macOS
// and SSH remotes are case-sensitive, so an unconditional EqualFold
// would conflate distinct directories there.
func (s *Service) caseFoldPaths() bool {
	if runtime.GOOS != "windows" {
		return false
	}
	_, isLocal := s.t.(*transport.Local)
	return isLocal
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
	top := slashPath(strings.TrimSpace(string(out)))
	root := slashPath(s.t.RootAbs())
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

// --- history ---

// LogCommit is one row of the Source Control COMMITS list.
type LogCommit struct {
	Hash    string // full hash
	Short   string // git's abbreviated hash
	Author  string
	Date    string // %ad with --date=short: YYYY-MM-DD
	Subject string
}

// logFormat terminates each commit with NUL (-z) and separates fields
// with %1f. Both are chosen as unlikely delimiters: NUL cannot appear
// in a commit message at all, and a literal UNIT SEPARATOR in a subject
// is vanishingly rare; if one does appear, SplitN below keeps it in
// Subject (the last field) rather than dropping the commit.
const logFormat = "%H%x1f%h%x1f%an%x1f%ad%x1f%s"

// Log returns the newest n commits of HEAD (allBranches=false), or
// of every ref (true adds --all, so commits unique to other branches
// appear), or an empty list before the first commit (an unborn HEAD
// is not an error).
func (s *Service) Log(ctx context.Context, n int, allBranches bool) ([]LogCommit, error) {
	if n <= 0 {
		n = 20
	}
	args := []string{"log", "-z", "-n", strconv.Itoa(n),
		"--no-color", "--date=short", "--format=" + logFormat}
	if allBranches {
		args = append(args, "--all")
	}
	out, err := s.t.Run(ctx, ".", "git", safeReadArgs(args...)...)
	if err != nil {
		if _, headErr := s.t.Run(ctx, ".", "git", safeReadArgs("rev-parse", "--verify", "-q", "HEAD")...); headErr != nil {
			return nil, nil // no commits yet
		}
		return nil, err
	}
	return parseLog(out), nil
}

// parseLog splits `git log -z --format=...` output. Pure, tested.
func parseLog(out []byte) []LogCommit {
	var commits []LogCommit
	for _, rec := range strings.Split(string(out), "\x00") {
		if rec == "" {
			continue
		}
		f := strings.SplitN(rec, "\x1f", 5)
		if len(f) < 5 || f[0] == "" {
			continue
		}
		commits = append(commits, LogCommit{
			Hash: f[0], Short: f[1], Author: f[2], Date: f[3], Subject: f[4],
		})
	}
	return commits
}

// ShowStat returns `git show --stat` for rev: the commit header plus the
// per-file line counts, for the SCM history click's summary card.
func (s *Service) ShowStat(ctx context.Context, rev string) (string, error) {
	if rev == "" || strings.HasPrefix(rev, "-") {
		return "", errors.New("invalid revision")
	}
	out, err := s.t.Run(ctx, ".", "git", safeReadArgs("show", "--no-ext-diff", "--no-textconv", "--stat", "--no-color", "--date=short",
		"--format=%h %s%nAuthor: %an%nDate:   %ad%n", rev)...)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// --- blame ---

// BlameLine is one line of `git blame --porcelain`: who last changed
// the line in the committed version, and that change's subject.
type BlameLine struct {
	Line    int       // final-file line number, 1-based
	Author  string    // author name (author-time's author, not committer)
	Time    time.Time // author-time, seconds since the epoch (UTC)
	Summary string    // commit subject
	Commit  string    // abbreviated commit hash
}

// Blame returns the per-line blame of rel (a project-relative path,
// read as a pathspec from the project root ".", like DiffText) in the
// committed version: unsaved worktree edits are not blamed. Untracked
// files, files outside the repository and a missing HEAD surface git's
// own error text through the transport.
//
// Blame does not take the cmd lock: it only reads committed objects
// and never touches the index or worktree, the same read-only class
// as Log, Branches and ShowStat (see the lock's comment on Service).
func (s *Service) Blame(ctx context.Context, rel string) ([]BlameLine, error) {
	if rel == "" || strings.HasPrefix(rel, "-") {
		return nil, errors.New("invalid path")
	}
	_ = s.projectPrefix(ctx)
	out, err := s.t.Run(ctx, ".", "git", safeReadArgs("blame", "--porcelain", "HEAD", "--", rel)...)
	if err != nil {
		return nil, err
	}
	return parseBlame(out), nil
}

// parseBlame is the porcelain line state machine. Each content line
// (\t-prefixed) belongs to the preceding entry header
// ("<sha> <orig> <final> <count>"); the key/value headers between the
// entry header and the filename line describe that sha. Git prints
// the full headers only for a commit's first appearance in the file:
// later lines of an already-seen commit arrive as a bare entry header
// plus content, so author/time/summary are carried per sha. A group
// whose lines share one entry header (count > 1, no per-line header)
// falls back to incrementing the final line.
func parseBlame(out []byte) []BlameLine {
	bySHA := map[string]*BlameLine{}
	var lines []BlameLine
	var cur *BlameLine // entry being described (points into bySHA)
	curFinal := 0
	haveHeader := false // entry header seen since the last content line
	for _, raw := range strings.Split(string(out), "\n") {
		switch {
		case strings.HasPrefix(raw, "\t"):
			var bl BlameLine
			switch {
			case haveHeader && cur != nil:
				bl = *cur
				bl.Line = curFinal
			case len(lines) > 0:
				bl = lines[len(lines)-1]
				bl.Line++
			default:
				continue
			}
			lines = append(lines, bl)
			haveHeader = false
		case isBlameEntryHeader(raw):
			f := strings.Fields(raw)
			sha := f[0]
			curFinal, _ = strconv.Atoi(f[2])
			cur = bySHA[sha]
			if cur == nil {
				short := sha
				if len(short) > 7 {
					short = short[:7]
				}
				cur = &BlameLine{Commit: short}
				bySHA[sha] = cur
			}
			haveHeader = true
		default:
			if cur == nil {
				continue
			}
			key, val, _ := strings.Cut(raw, " ")
			switch key {
			case "author":
				cur.Author = val
			case "author-time":
				if sec, err := strconv.ParseInt(val, 10, 64); err == nil {
					cur.Time = time.Unix(sec, 0).UTC()
				}
			case "summary":
				cur.Summary = val
			}
			// boundary (no value), previous, committer-*, filename:
			// the filename line is followed by the content line,
			// which the \t case above handles; the rest is not
			// shown in the panel.
		}
	}
	return lines
}

// isBlameEntryHeader reports whether line is a porcelain entry
// header: a hex sha followed by three decimal line numbers.
func isBlameEntryHeader(line string) bool {
	f := strings.Fields(line)
	if len(f) != 4 {
		return false
	}
	for _, r := range f[0] {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	for _, n := range f[1:] {
		if _, err := strconv.Atoi(n); err != nil {
			return false
		}
	}
	return true
}

// --- commit diff ---

// CommitFile is one path a commit touched (diff-tree name-status).
type CommitFile struct {
	Path   string // project-relative
	Status byte   // A/M/D/R/C/T from --name-status
}

// CommitFiles lists the files changed by rev, including the root
// commit (--root). Rename/copy rows report the new path.
func (s *Service) CommitFiles(ctx context.Context, rev string) ([]CommitFile, error) {
	if rev == "" || strings.HasPrefix(rev, "-") {
		return nil, errors.New("invalid revision")
	}
	out, err := s.t.Run(ctx, ".", "git", safeReadArgs("diff-tree", "--no-commit-id", "--name-status", "-r", "-z", "--root", rev)...)
	if err != nil {
		return nil, err
	}
	_ = s.projectPrefix(ctx)
	return parseCommitFiles(out, s.toProject), nil
}

func parseCommitFiles(out []byte, toProject func(string) (string, bool)) []CommitFile {
	fields := strings.Split(string(out), "\x00")
	var files []CommitFile
	for i := 0; i < len(fields); i++ {
		st := fields[i]
		if st == "" {
			continue
		}
		code := byte('M')
		if len(st) > 0 {
			code = st[0]
		}
		var p string
		if code == 'R' || code == 'C' {
			// status, oldPath, newPath
			if i+2 >= len(fields) {
				break
			}
			p = fields[i+2]
			i += 2
		} else {
			if i+1 >= len(fields) {
				break
			}
			p = fields[i+1]
			i++
		}
		if proj, ok := toProject(p); ok {
			files = append(files, CommitFile{Path: proj, Status: code})
		}
	}
	return files
}

// CommitTextPair returns (parentText, commitText) for rev+rel. The
// parent is "" for a root commit or a file added by rev; the commit
// text is "" when rev deletes the file. Binary blobs (NUL byte on
// either side) fail with ErrBinaryFile.
func (s *Service) CommitTextPair(ctx context.Context, rev, rel string) (string, string, error) {
	if rev == "" || strings.HasPrefix(rev, "-") {
		return "", "", errors.New("invalid revision")
	}
	_ = s.projectPrefix(ctx)
	repoRel := s.toRepo(rel)
	cur, curOK, err := s.blobText(ctx, rev, repoRel)
	if err != nil {
		return "", "", err
	}
	parentRev := rev + "^"
	par, parOK, perr := s.blobText(ctx, parentRev, repoRel)
	if perr != nil {
		// No parent (root commit): blobText("rev^") already reports
		// absence as ok=false without error only when rev exists;
		// distinguish an invalid rev above via curOK/existence.
		par, parOK = "", false
	}
	if !parOK {
		// Root commit has no parent rev at all; verify cheaply so a
		// mid-history delete still maps to "" (parOK=false) while a
		// bogus rev was already rejected by the cur lookup failure
		// path below when neither side exists.
		par = ""
	}
	if !curOK && !parOK {
		return "", "", fmt.Errorf("path %s not in commit %s", rel, rev)
	}
	if (curOK && bytes.IndexByte([]byte(cur), 0) >= 0) || (parOK && bytes.IndexByte([]byte(par), 0) >= 0) {
		return "", "", ErrBinaryFile
	}
	if !curOK {
		cur = ""
	}
	if !parOK {
		par = ""
	}
	return par, cur, nil
}

func (s *Service) blobText(ctx context.Context, rev, repoRel string) (string, bool, error) {
	out, err := s.t.Run(ctx, ".", "git", safeReadArgs("show", "--no-ext-diff", "--no-textconv", rev+":"+repoRel)...)
	if err != nil {
		return "", false, nil
	}
	return string(out), true, nil
}

// --- hunks ---

// Hunk is one @@ block of `git diff -- <rel>` (worktree vs index),
// carrying its full patch text (diff --git header included) so it can
// be fed straight to `git apply`.
type Hunk struct {
	Header   string // "@@ -a,b +c,d @@ ..."
	OldStart int
	OldLines int
	NewStart int
	NewLines int
	Patch    string
}

// FileHunks parses the unstaged diff of rel into hunks. Untracked and
// binary files yield no hunks (git diff prints nothing / a binary
// notice without @@ blocks).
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
	// "@@ -a[,b] +c[,d] @@ ...": only the fields between the opening
	// and closing @@ are ranges. Trailing function context may itself
	// contain -foo/+bar tokens that must not overwrite the ranges.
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

// StageHunk applies hunk's patch to the index only (`git apply
// --cached`), inside the shared cmd lock. RevertHunk applies it in
// reverse to the worktree. Both hand the patch to git through a temp
// file (Transport has no stdin for Run), removed after. Local
// transports write the temp file via os.CreateTemp outside the repo
// entirely, so a project inside a parent repo never pollutes the
// worktree; remote transports keep the in-repo .git location (or a
// project-root temp when .git lives outside the project).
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
	if err := s.t.Write(relPath, []byte(h.Patch)); err != nil {
		return err
	}
	defer func() { _ = s.t.Remove(relPath) }()
	_, err := s.t.Run(ctx, ".", "git", safeGitArgs("apply", mode, relPath)...)
	return err
}

// hunkPatchRel picks the temp patch path visible from the project
// root: .git/... when the git dir lives under the project (the
// normal case, and where the task pins it), else a project-root
// temp file (project = repo subdir, .git outside the project).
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
	// Relative git-dir (".git" at repo root, "../.git" in a subdir):
	// only the in-project form can be written via Transport.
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
