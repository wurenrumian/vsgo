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
