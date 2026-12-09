package gitsvc

import (
	"strings"
	"testing"
)

func rec(parts ...string) string { return strings.Join(parts, "\x00") + "\x00" }

func TestParseStatus(t *testing.T) {
	out := "# branch.head main\x00" +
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
	out := "abc123\x1fabc123\x1fTest\x1f2026-12-09\x1ffix: one\x1ftwo\x00"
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
}

func TestRelSlash(t *testing.T) {
	cases := []struct{ from, to, want string }{
		{"/home/u/repo", "/home/u/repo", "."},
		{"/home/u/repo", "/home/u/repo/sub/dir", "sub/dir"},
		{"D:/work/app", "D:/work/app/src", "src"},
		{"D:/work/app", "d:/work/app/src", "src"}, // EqualFold segments
		{"/a/b", "/a", ".."},
	}
	for _, c := range cases {
		if got := relSlash(c.from, c.to); got != c.want {
			t.Errorf("relSlash(%q,%q) = %q want %q", c.from, c.to, got, c.want)
		}
	}
}
