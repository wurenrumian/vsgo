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
	At      time.Time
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
	t          transport.Transport
	prefix     string // project root inside the repo, "" at repo root
	prefixOnce sync.Once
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
	s.cmd.Lock()
	defer s.cmd.Unlock()
	out, err := s.t.Run(ctx, ".", "git", "status", "--porcelain=v2", "-z", "--branch",
		"--untracked-files=all", "--ignored=matching")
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
			p := strings.TrimSpace(rec[1:])
			st.Files[p] = FileStatus{Staged: '?', Worktree: '?', Untracked: true}
		case '!':
			// Ignored (--ignored=matching). A directory comes with a
			// trailing slash; store it without so callers can use the
			// key as an exact path or a directory prefix. Bounded so a
			// huge ignored tree cannot bloat every refresh.
			if len(st.Ignored) < maxIgnored {
				p := strings.TrimSuffix(strings.TrimSpace(rec[1:]), "/")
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
	out, err := s.t.Run(ctx, ".", "git", "show", "HEAD:"+s.toRepo(rel))
	if err != nil {
		return "", false
	}
	return string(out), true
}

// Stage puts the worktree state of a project-relative path into the
// index (`git add -A`, so deletions and untracked files stage too).
func (s *Service) Stage(ctx context.Context, rel string) error {
	s.cmd.Lock()
	defer s.cmd.Unlock()
	_, err := s.t.Run(ctx, ".", "git", "add", "-A", "--", rel)
	return err
}

// Unstage takes a path's changes out of the index. Before the first
// commit there is no HEAD to restore from, so the path leaves the
// index entirely (the Mayoi approach to the same edge).
func (s *Service) Unstage(ctx context.Context, rel string) error {
	s.cmd.Lock()
	defer s.cmd.Unlock()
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
	s.cmd.Lock()
	defer s.cmd.Unlock()
	_, err := s.t.Run(ctx, ".", "git", "restore", "--worktree", "--", rel)
	return err
}

// Commit commits the index with message. Errors (nothing staged, no
// author identity…) carry git's stderr via the transport's wrapping.
func (s *Service) Commit(ctx context.Context, message string) error {
	s.cmd.Lock()
	defer s.cmd.Unlock()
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
	out, err := s.t.Run(ctx, ".", "git", "branch", "-a", "--no-color", "--format="+branchFormat)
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
	_, err := s.t.Run(ctx, ".", "git", "checkout", branch)
	return err
}

// remotes returns the configured remote names (`git remote`).
func (s *Service) remotes(ctx context.Context) ([]string, error) {
	out, err := s.t.Run(ctx, ".", "git", "remote")
	if err != nil {
		return nil, err
	}
	return strings.Fields(string(out)), nil
}

// hasUpstream reports whether the current branch has an upstream.
func (s *Service) hasUpstream(ctx context.Context) bool {
	_, err := s.t.Run(ctx, ".", "git", "rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{u}")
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
	_, err = s.t.Run(ctx, ".", "git", "fetch", "--all", "--prune", "-q")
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
	_, err = s.t.Run(ctx, ".", "git", "pull", "--ff-only", "-q")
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
	_, err = s.t.Run(ctx, ".", "git", "push", "-q")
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

// Log returns the newest n commits of HEAD, or an empty list before the
// first commit (an unborn HEAD is not an error).
func (s *Service) Log(ctx context.Context, n int) ([]LogCommit, error) {
	if n <= 0 {
		n = 20
	}
	out, err := s.t.Run(ctx, ".", "git", "log", "-z", "-n", strconv.Itoa(n),
		"--no-color", "--date=short", "--format="+logFormat)
	if err != nil {
		if _, headErr := s.t.Run(ctx, ".", "git", "rev-parse", "--verify", "-q", "HEAD"); headErr != nil {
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
	out, err := s.t.Run(ctx, ".", "git", "show", "--stat", "--no-color", "--date=short",
		"--format=%h %s%nAuthor: %an%nDate:   %ad%n", rev)
	if err != nil {
		return "", err
	}
	return string(out), nil
}
