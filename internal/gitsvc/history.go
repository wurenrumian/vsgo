package gitsvc

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// GitRefKind classifies a commit decoration from `git log --decorate=full`.
type GitRefKind int

const (
	RefBranch GitRefKind = iota
	RefHead
	RefRemote
	RefTag
	RefDetached
)

// GitRef is one branch, remote, tag, or HEAD pointer attached to a commit.
type GitRef struct {
	Kind GitRefKind
	Name string
}

type LogCommit struct {
	Hash    string // full hash
	Short   string // git's abbreviated hash
	Author  string
	Date    string   // %ad with --date=short: YYYY-MM-DD
	Parents []string // full parent hashes, newest first
	Refs    []GitRef // decorations attached to this commit (HEAD, branches, remotes, tags)
	Subject string
}

// logFormat: NUL record end, %1f field separator (absent from messages/refs).
// Parents and decorations share field 5 via %1e so subject stays last and a
// %1f inside a commit message cannot shift fields.
const logFormat = "%H%x1f%h%x1f%an%x1f%ad%x1f%P%x1e%D%x1f%s"

// Log returns newest n commits (all refs if allBranches); unborn HEAD = empty.
func (s *Service) Log(ctx context.Context, n int, allBranches bool) ([]LogCommit, error) {
	if n <= 0 {
		n = 20
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	args := []string{"log", "-z", "-n", strconv.Itoa(n),
		"--no-color", "--date=short", "--date-order", "--decorate=full", "--format=" + logFormat}
	if allBranches {
		args = append(args, "--all")
	}
	out, err := s.t.Run(ctx, ".", "git", safeReadArgs(args...)...)
	if err != nil {
		// Only git's own "unborn HEAD" refusal means an empty repo;
		// transport and cancellation errors must surface to the caller.
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if emptyLogError(err) {
			return nil, nil // no commits yet / not a git repo
		}
		return nil, err
	}
	return parseLog(out), nil
}

// emptyLogError reports whether err is git saying there is nothing to
// log: an unborn HEAD or a directory outside any repository. Transports
// flatten exit codes into the error text, so the stderr marker is the
// signal available here.
func emptyLogError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "does not have any commits yet") ||
		strings.Contains(msg, "bad default revision 'head'") ||
		strings.Contains(msg, "not a git repository") ||
		(strings.Contains(msg, "unknown revision or path not in the working tree") && strings.Contains(msg, "head"))
}

// missingObjectError reports whether err is git saying the requested
// path/object is absent from the revision (not a transport failure).
func missingObjectError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, marker := range []string{
		"does not exist in '",
		"exists on disk, but not in '",
		"but not at stage ",
		"does not exist (neither on disk nor in the index)",
		"invalid object name",
		"not a valid object name",
		"bad revision",
		"unknown revision",
		"bad object",
	} {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return false
}

func parseLog(out []byte) []LogCommit {
	var commits []LogCommit
	for rec := range strings.SplitSeq(string(out), "\x00") {
		if rec == "" {
			continue
		}
		f := strings.SplitN(rec, "\x1f", 6)
		if len(f) < 6 || f[0] == "" {
			continue
		}
		parentsRaw, refsRaw, _ := strings.Cut(f[4], "\x1e")
		commits = append(commits, LogCommit{
			Hash: f[0], Short: f[1], Author: f[2], Date: f[3],
			Parents: strings.Fields(parentsRaw),
			Refs:    parseLogRefs(refsRaw),
			Subject: f[5],
		})
	}
	return commits
}

// parseLogRefs decodes git's `--decorate=full` `%D` decoration list into
// structured refs without relying on slash heuristics for branch names.
func parseLogRefs(raw string) []GitRef {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var refs []GitRef
	for part := range strings.SplitSeq(raw, ",") {
		p := strings.TrimSpace(part)
		if p == "" {
			continue
		}
		switch {
		case strings.HasPrefix(p, "HEAD -> "):
			target := strings.TrimSpace(strings.TrimPrefix(p, "HEAD -> "))
			target = strings.TrimPrefix(target, "refs/heads/")
			refs = append(refs, GitRef{Kind: RefHead, Name: target})
		case p == "HEAD":
			refs = append(refs, GitRef{Kind: RefDetached, Name: "HEAD"})
		case strings.HasPrefix(p, "tag: "):
			name := strings.TrimSpace(strings.TrimPrefix(p, "tag: "))
			name = strings.TrimPrefix(name, "refs/tags/")
			if name != "" {
				refs = append(refs, GitRef{Kind: RefTag, Name: name})
			}
		case strings.HasPrefix(p, "refs/heads/"):
			name := strings.TrimPrefix(p, "refs/heads/")
			if name != "" {
				refs = append(refs, GitRef{Kind: RefBranch, Name: name})
			}
		case strings.HasPrefix(p, "refs/remotes/"):
			name := strings.TrimPrefix(p, "refs/remotes/")
			if name == "" || strings.HasSuffix(name, "/HEAD") {
				continue
			}
			refs = append(refs, GitRef{Kind: RefRemote, Name: name})
		case strings.HasPrefix(p, "refs/tags/"):
			name := strings.TrimPrefix(p, "refs/tags/")
			if name != "" {
				refs = append(refs, GitRef{Kind: RefTag, Name: name})
			}
		case strings.HasPrefix(p, "refs/stash"):
			continue
		default:
			if strings.HasSuffix(p, "/HEAD") {
				continue
			}
			refs = append(refs, GitRef{Kind: RefBranch, Name: p})
		}
	}
	return refs
}

// ShowStat returns `git show --stat` for rev.
func (s *Service) ShowStat(ctx context.Context, rev string) (string, error) {
	if rev == "" || strings.HasPrefix(rev, "-") {
		return "", errors.New("invalid revision")
	}
	out, err := s.t.Run(ctx, ".", "git", safeReadArgs("show", "--no-ext-diff", "--no-textconv", "--stat", "--no-color", "--date=short",
		"--format=%h %s%nAuthor: %an%nDate:   %ad%n%x1e%b%x1e%n", rev)...)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// BlameLine is one blamed line of the committed version.
type BlameLine struct {
	Line    int       // final-file line number, 1-based
	Author  string    // author name (author-time's author, not committer)
	Time    time.Time // author-time, seconds since the epoch (UTC)
	Summary string    // commit subject
	Commit  string    // abbreviated commit hash
}

// Blame blames the committed version only (no worktree edits) and
// takes no cmd lock (read-only class like Log/Branches/ShowStat).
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

// parseBlame: headers print once per sha; later lines carry per-sha
// author/time/summary forward (group lines increment the final line).
func parseBlame(out []byte) []BlameLine {
	bySHA := map[string]*BlameLine{}
	var lines []BlameLine
	var cur *BlameLine // entry being described (points into bySHA)
	curFinal := 0
	haveHeader := false // entry header seen since the last content line
	for raw := range strings.SplitSeq(string(out), "\n") {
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
		}
	}
	return lines
}

// isBlameEntryHeader: hex sha plus three decimal line numbers.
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

type CommitFile struct {
	Path    string // project-relative
	OldPath string // project-relative source path for R/C entries
	Status  byte   // A/M/D/R/C/T from --name-status
}

// CommitFiles lists files changed by rev including root and merge commits.
func (s *Service) CommitFiles(ctx context.Context, rev string) ([]CommitFile, error) {
	if rev == "" || strings.HasPrefix(rev, "-") {
		return nil, errors.New("invalid revision")
	}
	out, err := s.t.Run(ctx, ".", "git", safeReadArgs("diff-tree", "--no-commit-id", "--name-status", "-r", "-z", "-m", "--first-parent", "--root", rev)...)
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
		var p, oldP string
		if code == 'R' || code == 'C' {
			if i+2 >= len(fields) {
				break
			}
			oldP = fields[i+1]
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
			cf := CommitFile{Path: proj, Status: code}
			if oldP != "" {
				if projOld, okOld := toProject(oldP); okOld {
					cf.OldPath = projOld
				}
			}
			files = append(files, cf)
		}
	}
	return files
}

// DiffStat is the added/deleted line count for one file.
type DiffStat struct {
	Additions int
	Deletions int
}

// ParseNumstat parses `git show --numstat -z` output: "add<tab>del<tab>path<NUL>"
// and rename entries "add<tab>del<tab><NUL>old<NUL>new<NUL>". Binary files
// ("-<tab>-<tab>path") are recorded as 0/0. Malformed entries are skipped.
func ParseNumstat(out []byte) map[string]DiffStat {
	stats := make(map[string]DiffStat)
	parts := strings.Split(string(out), "\x00")
	for i := 0; i < len(parts); i++ {
		entry := parts[i]
		if entry == "" {
			continue
		}
		fields := strings.Split(entry, "\t")
		if len(fields) != 3 {
			continue
		}
		st, ok := parseNumstatCounts(fields[0], fields[1])
		if !ok {
			continue
		}
		path := strings.TrimRight(fields[2], "\r\n")
		if path == "" {
			// Rename/copy entry in -z format: empty path followed by NUL-separated old and new paths.
			if i+2 < len(parts) && parts[i+1] != "" && parts[i+2] != "" &&
				!strings.Contains(parts[i+1], "\t") && !strings.Contains(parts[i+2], "\t") {
				path = strings.TrimRight(parts[i+2], "\r\n")
				i += 2
			} else {
				continue
			}
		}
		stats[path] = st
	}
	return stats
}

func parseNumstatCounts(add, del string) (DiffStat, bool) {
	if add == "-" && del == "-" {
		return DiffStat{}, true
	}
	a, errA := strconv.Atoi(add)
	d, errD := strconv.Atoi(del)
	if errA != nil || errD != nil {
		return DiffStat{}, false
	}
	return DiffStat{Additions: a, Deletions: d}, true
}

// toProjectNumstat remaps repo-relative numstat keys to project-relative
// paths, dropping outside-project files. Callers settle the prefix first
// via projectPrefix.
func (s *Service) toProjectNumstat(raw map[string]DiffStat) map[string]DiffStat {
	stats := make(map[string]DiffStat, len(raw))
	for repoRel, st := range raw {
		if proj, ok := s.toProject(repoRel); ok {
			stats[proj] = st
		}
	}
	return stats
}

// WorktreeNumstat returns per-file added/deleted counts for the index
// (staged: cached diff vs HEAD) and the worktree (unstaged: diff vs
// index), keyed by project-relative path. Binary files parse as 0/0
// via ParseNumstat, indistinguishable from a content-free (mode-only)
// change — callers render a side only when its count is positive.
// Renamed paths are dropped by ParseNumstat's -z format handling.
func (s *Service) WorktreeNumstat(ctx context.Context) (staged, unstaged map[string]DiffStat, err error) {
	_ = s.projectPrefix(ctx)
	stagedOut, err := s.t.Run(ctx, ".", "git", safeReadArgs("diff", "--no-ext-diff", "--no-textconv", "--cached", "--numstat", "-z")...)
	if err != nil {
		return nil, nil, err
	}
	unstagedOut, err := s.t.Run(ctx, ".", "git", safeReadArgs("diff", "--no-ext-diff", "--no-textconv", "--numstat", "-z")...)
	if err != nil {
		return nil, nil, err
	}
	return s.toProjectNumstat(ParseNumstat(stagedOut)), s.toProjectNumstat(ParseNumstat(unstagedOut)), nil
}

// CommitNumstat returns per-file added/deleted counts for rev, keyed by
// project-relative path; outside-project files are dropped.
func (s *Service) CommitNumstat(ctx context.Context, rev string) (map[string]DiffStat, error) {
	if rev == "" || strings.HasPrefix(rev, "-") {
		return nil, errors.New("invalid revision")
	}
	out, err := s.t.Run(ctx, ".", "git", safeReadArgs("show", "--format=", "--numstat", "-m", "--first-parent", "-z", rev)...)
	if err != nil {
		return nil, err
	}
	_ = s.projectPrefix(ctx)
	return s.toProjectNumstat(ParseNumstat(out)), nil
}

// CommitTextPair: (parent, commit) text; "" for added/deleted side; binary = ErrBinaryFile.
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
		return "", "", perr
	}
	if !parOK && curOK {
		if oldRepoRel := s.renamedParentPath(ctx, rev, repoRel); oldRepoRel != "" {
			if p, ok, err := s.blobText(ctx, parentRev, oldRepoRel); err != nil {
				return "", "", err
			} else if ok {
				par, parOK = p, true
			}
		}
	}
	if !parOK {
		par = ""
	}
	if !curOK && !parOK {
		return "", "", fmt.Errorf("path %s not in commit %s", rel, rev)
	}
	if (curOK && strings.IndexByte(cur, 0) >= 0) || (parOK && strings.IndexByte(par, 0) >= 0) {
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
	if err := ctx.Err(); err != nil {
		return "", false, err
	}
	out, err := s.t.Run(ctx, ".", "git", safeReadArgs("show", "--no-ext-diff", "--no-textconv", rev+":"+repoRel)...)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", false, ctxErr
		}
		if missingObjectError(err) {
			return "", false, nil
		}
		return "", false, err
	}
	return string(out), true, nil
}

// renamedParentPath returns the pre-rename repo-relative path when repoRel was
// renamed or copied in rev, or "" otherwise.
func (s *Service) renamedParentPath(ctx context.Context, rev, repoRel string) string {
	out, err := s.t.Run(ctx, ".", "git", safeReadArgs("diff-tree", "--no-commit-id", "--name-status", "-r", "-z", "-m", "--first-parent", "-M", "-C", rev)...)
	if err != nil {
		return ""
	}
	fields := strings.Split(string(out), "\x00")
	for i := 0; i < len(fields); i++ {
		st := fields[i]
		if st == "" {
			continue
		}
		code := st[0]
		if code == 'R' || code == 'C' {
			if i+2 >= len(fields) {
				break
			}
			if fields[i+2] == repoRel {
				return fields[i+1]
			}
			i += 2
		} else {
			i++
		}
	}
	return ""
}
