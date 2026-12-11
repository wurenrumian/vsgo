package gitsvc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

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
