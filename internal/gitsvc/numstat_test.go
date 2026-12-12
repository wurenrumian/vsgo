package gitsvc

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestParseNumstat(t *testing.T) {
	got := ParseNumstat([]byte("3\t1\tmain.go\x005\t0\textra.go\x00"))
	if len(got) != 2 {
		t.Fatalf("want 2 entries, got %+v", got)
	}
	if got["main.go"] != (DiffStat{Additions: 3, Deletions: 1}) {
		t.Errorf("main.go = %+v", got["main.go"])
	}
	if got["extra.go"] != (DiffStat{Additions: 5}) {
		t.Errorf("extra.go = %+v", got["extra.go"])
	}
}

func TestParseNumstatBinary(t *testing.T) {
	got := ParseNumstat([]byte("-\t-\tblob.bin\x001\t0\ta.go\x00"))
	st, ok := got["blob.bin"]
	if !ok || st != (DiffStat{}) {
		t.Fatalf("binary entry = %+v, %v; want recorded 0/0", st, ok)
	}
	if got["a.go"] != (DiffStat{Additions: 1}) {
		t.Errorf("a.go = %+v", got["a.go"])
	}
}

func TestParseNumstatEmpty(t *testing.T) {
	if got := ParseNumstat(nil); got == nil || len(got) != 0 {
		t.Fatalf("nil input = %v, want empty non-nil map", got)
	}
	if got := ParseNumstat([]byte{}); len(got) != 0 {
		t.Fatalf("empty input = %v", got)
	}
}

func TestParseNumstatCRLF(t *testing.T) {
	got := ParseNumstat([]byte("2\t1\tmain.go\r\n\x001\t0\textra.go\r\x00"))
	if got["main.go"] != (DiffStat{Additions: 2, Deletions: 1}) {
		t.Errorf("main.go = %+v (map %+v)", got["main.go"], got)
	}
	if got["extra.go"] != (DiffStat{Additions: 1}) {
		t.Errorf("extra.go = %+v (map %+v)", got["extra.go"], got)
	}
	if _, bad := got["main.go\r\n"]; bad {
		t.Errorf("CRLF not trimmed: %+v", got)
	}
}

func TestParseNumstatSkipsMalformed(t *testing.T) {
	// Rename shape under -z ("add\tdel\t<NUL>src<NUL>dst") and entries
	// with extra fields / bad counts yield no entry and no error.
	got := ParseNumstat([]byte("1\t0\t\x00old.go\x00new.go\x002\t1\tpath.go\textra\x00x\ty\tz.go\x00"))
	if len(got) != 0 {
		t.Fatalf("malformed entries parsed: %+v", got)
	}
}

func TestCommitNumstat(t *testing.T) {
	svc, dir := newOpsRepo(t)
	ctx := context.Background()

	// Root commit (template "init"): main.go = "package main\n".
	root, err := svc.CommitNumstat(ctx, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if root["main.go"] != (DiffStat{Additions: 1}) {
		t.Fatalf("root main.go = %+v (map %+v)", root["main.go"], root)
	}

	// Second commit: main.go gains a line, extra.go is new.
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("main.go", "package main\n\nfunc main() {}\n")
	write("extra.go", "package main\n")
	gitRun(t, dir, "add", ".")
	gitRun(t, dir, "commit", "-qm", "second")

	got, err := svc.CommitNumstat(ctx, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if got["main.go"] != (DiffStat{Additions: 2}) {
		t.Errorf("second main.go = %+v (map %+v)", got["main.go"], got)
	}
	if got["extra.go"] != (DiffStat{Additions: 1}) {
		t.Errorf("second extra.go = %+v (map %+v)", got["extra.go"], got)
	}
}

func TestCommitNumstatRejectsBadRev(t *testing.T) {
	svc, _ := newOpsRepo(t)
	ctx := context.Background()
	for _, rev := range []string{"", "-x", "--numstat"} {
		if _, err := svc.CommitNumstat(ctx, rev); err == nil {
			t.Errorf("CommitNumstat(%q) succeeded, want error", rev)
		}
	}
}
