package gitsvc

import (
	"strings"
	"testing"
)

func rec(parts ...string) string { return strings.Join(parts, "\x00") + "\x00" }

func TestParseStatus(t *testing.T) {
	out := "# branch.oid 0123456789abcdef\x00" +
		"# branch.head main\x00" +
		"# branch.ab +2 -1\x00" +
		rec("1 .M S... 100644 100644 100644 abc def src/main.go") +
		rec("1 A. S... 000000 100644 100644 00000 abc src/new file.go") +
		rec("? notes.txt") +
		rec("u UU S... 100644 100644 100644 100644 a b c conflicted.go") +
		rec("! build/") +
		rec("! .cache/tmp.bin") +
		// rename: record then origPath record
		rec("2 R. S... 100644 100644 100644 abc def R100 src/renamed.go", "src/old.go")
	st := ParseStatus([]byte(out))
	if st.Branch != "main" || st.Ahead != 2 || st.Behind != 1 {
		t.Errorf("branch = %q +%d -%d", st.Branch, st.Ahead, st.Behind)
	}
	if st.Head != "0123456789abcdef" {
		t.Errorf("Head = %q, want the branch.oid value", st.Head)
	}
	if got := st.Files["src/main.go"]; got.Worktree != 'M' || got.Staged != '.' {
		t.Errorf("main.go = %+v", got)
	}
	if got := st.Files["src/new file.go"]; got.Staged != 'A' {
		t.Errorf("new file.go = %+v (path with space)", got)
	}
	if got, ok := st.Files["notes.txt"]; !ok || !got.Untracked {
		t.Errorf("notes.txt = %+v ok=%v", got, ok)
	}
	if got := st.Files["conflicted.go"]; !got.Conflict {
		t.Errorf("conflicted.go = %+v", got)
	}
	if got, ok := st.Files["src/renamed.go"]; !ok || got.Staged != 'R' {
		t.Errorf("renamed.go = %+v ok=%v", got, ok)
	}
	if _, ok := st.Files["src/old.go"]; ok {
		t.Error("origPath record leaked into Files")
	}
	// Ignored entries live in their own set, never in Files; a
	// directory record's trailing slash is stripped.
	if !st.Ignored["build"] || !st.Ignored[".cache/tmp.bin"] {
		t.Errorf("Ignored = %v, want build and .cache/tmp.bin", st.Ignored)
	}
	if _, ok := st.Files["build"]; ok {
		t.Error("ignored path leaked into Files")
	}
}

// An unborn branch reports "(initial)": Head stays empty so base
// caching treats the rev as unknown instead of keying on a sentinel.
func TestParseStatusUnbornHead(t *testing.T) {
	st := ParseStatus([]byte("# branch.oid (initial)\x00# branch.head main\x00"))
	if st.Head != "" {
		t.Errorf("Head = %q, want empty for an unborn branch", st.Head)
	}
}

func TestParseBranches(t *testing.T) {
	out := "refs/heads/main\x1fmain\x1f*\x1forigin/main\n" +
		"refs/heads/feature\x1ffeature\x1f\x1f\n" +
		"refs/remotes/origin/main\x1forigin/main\x1f\x1f\n" +
		"refs/remotes/origin/HEAD\x1forigin/HEAD\x1f\x1f\n"
	bs := parseBranches([]byte(out))
	if len(bs) != 3 {
		t.Fatalf("branches = %+v, want 3 (remote HEAD skipped)", bs)
	}
	if b := bs[0]; b.Name != "main" || !b.Current || b.Remote || b.Upstream != "origin/main" {
		t.Errorf("main = %+v", b)
	}
	if b := bs[1]; b.Name != "feature" || b.Current || b.Remote {
		t.Errorf("feature = %+v", b)
	}
	if b := bs[2]; b.Name != "origin/main" || !b.Remote || b.Current {
		t.Errorf("origin/main = %+v", b)
	}
}

// A subject containing the field separator must not drop the commit
// (SUBJECT is the last field, so SplitN keeps the separator in it).
func TestParseLogKeepsSeparatorInSubject(t *testing.T) {
	out := "abc123\x1fabc123\x1fTest\x1f2026-12-09\x1fdef456 ghi789\x1ffix: one\x1ftwo\x00"
	cs := parseLog([]byte(out))
	if len(cs) != 1 {
		t.Fatalf("commits = %+v", cs)
	}
	if cs[0].Subject != "fix: one\x1ftwo" {
		t.Errorf("subject = %q", cs[0].Subject)
	}
	if cs[0].Hash != "abc123" || cs[0].Date != "2026-12-09" || cs[0].Author != "Test" {
		t.Errorf("commit = %+v", cs[0])
	}
	if len(cs[0].Parents) != 2 || cs[0].Parents[0] != "def456" || cs[0].Parents[1] != "ghi789" {
		t.Errorf("parents = %v", cs[0].Parents)
	}
}

func TestRelSlash(t *testing.T) {
	cases := []struct {
		from, to string
		fold     bool
		want     string
	}{
		{"/home/u/repo", "/home/u/repo", false, "."},
		{"/home/u/repo", "/home/u/repo/sub/dir", false, "sub/dir"},
		{"D:/work/app", "D:/work/app/src", true, "src"},
		{"D:/work/app", "d:/work/app/src", true, "src"}, // EqualFold segments
		// Exact mode (Linux/SSH): a case-differing segment is a
		// different directory, so the path goes up and back down.
		{"D:/work/app", "d:/work/app/src", false, "../../../d:/work/app/src"},
		{"/a/b", "/a", false, ".."},
	}
	for _, c := range cases {
		if got := relSlash(c.from, c.to, c.fold); got != c.want {
			t.Errorf("relSlash(%q,%q,%v) = %q want %q", c.from, c.to, c.fold, got, c.want)
		}
	}
}

// Dirty must treat porcelain v2 '.' (and the zero value) as clean;
// only real XY codes, untracked and conflicted entries are dirty.
func TestFileStatusDirty(t *testing.T) {
	clean := []FileStatus{
		{},
		{Staged: '.', Worktree: '.'},
		{Staged: ' ', Worktree: ' '},
		{Staged: '.', Worktree: ' '},
	}
	for _, f := range clean {
		if f.Dirty() {
			t.Errorf("%+v Dirty() = true, want false", f)
		}
	}
	dirty := []FileStatus{
		{Staged: 'M'},
		{Worktree: 'M'},
		{Staged: 'A', Worktree: '.'},
		{Untracked: true},
		{Conflict: true},
	}
	for _, f := range dirty {
		if !f.Dirty() {
			t.Errorf("%+v Dirty() = false, want true", f)
		}
	}
}

// Leading/trailing spaces in filenames survive ParseStatus: the
// "? "/"! " records are "? <path>" with exactly one separator space.
func TestParseStatusSpaceFilenames(t *testing.T) {
	out := rec("?  lead.txt") + rec("? trail.txt ") + rec("!  ign dir/")
	st := ParseStatus([]byte(out))
	if _, ok := st.Files[" lead.txt"]; !ok {
		t.Errorf("Files = %v, want key %q (leading space kept)", st.Files, " lead.txt")
	}
	if _, ok := st.Files["trail.txt "]; !ok {
		t.Errorf("Files = %v, want key %q (trailing space kept)", st.Files, "trail.txt ")
	}
	if !st.Ignored[" ign dir"] {
		t.Errorf("Ignored = %v, want key %q (leading space kept, slash stripped)", st.Ignored, " ign dir")
	}
}

// Read args must disarm .git/config hooks (including hooksPath,
// since reads can run on untrusted repos). Write/network args must
// NOT: write commands are Trust-Mode gated, so legitimate hooks and
// the user's credential helpers (GCM/osxkeychain/libsecret) keep
// working.
func TestSafeGitArgsNeutraliseConfigHooks(t *testing.T) {
	joined := strings.Join(safeReadArgs("status"), " ")
	for _, want := range []string{"core.fsmonitor=false", "diff.external=", "core.hooksPath=/dev/null", "core.pager=cat"} {
		if !strings.Contains(joined, want) {
			t.Errorf("safeReadArgs missing %q in %q", want, joined)
		}
	}
	if args := safeReadArgs("status"); len(args) < 2 || args[0] != "--no-optional-locks" || args[1] != "-c" {
		t.Errorf("safeReadArgs must start with --no-optional-locks then -c overrides: %v", args)
	}
	write := strings.Join(safeGitArgs("commit", "-q"), " ")
	for _, banned := range []string{"core.hooksPath", "credential.helper", "core.askPass"} {
		if strings.Contains(write, banned) {
			t.Errorf("safeGitArgs must not touch %q (trusted write hooks must work): %q", banned, write)
		}
	}
	net := strings.Join(safeNetworkArgs("fetch"), " ")
	for _, want := range []string{"core.fsmonitor=false", "diff.external=", "core.pager=cat"} {
		if !strings.Contains(net, want) {
			t.Errorf("safeNetworkArgs missing %q in %q", want, net)
		}
	}
	for _, banned := range []string{"core.askPass=", "credential.helper=", "core.hooksPath"} {
		if strings.Contains(net, banned) {
			t.Errorf("safeNetworkArgs must not clear %q (user credential helpers/hooks must work): %q", banned, net)
		}
	}
	// Subcommand stays last-ish: args follow the overrides verbatim.
	if got := safeGitArgs("commit", "-q"); got[len(got)-2] != "commit" || got[len(got)-1] != "-q" {
		t.Errorf("safeGitArgs(commit,-q) tail = %v", got)
	}
}
