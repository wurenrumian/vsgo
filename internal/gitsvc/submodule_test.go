package gitsvc

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

const subHash = "0123456789abcdef0123456789abcdef01234567"

func TestParseSubmoduleStatus(t *testing.T) {
	out := []byte(" " + subHash + " vendor/lib (v1.2.3)\n" +
		"-" + subHash + " vendor/uninit\n" +
		"+" + subHash + " vendor/my lib (v1.0-2-gabc123)\r\n" +
		"U" + subHash + " vendor/conflicted\n" +
		"\n")
	got := ParseSubmoduleStatus(out)
	want := []Submodule{
		{Path: "vendor/lib", Hash: subHash, Describe: "v1.2.3", State: ' '},
		{Path: "vendor/uninit", Hash: subHash, State: '-'},
		{Path: "vendor/my lib", Hash: subHash, Describe: "v1.0-2-gabc123", State: '+'},
		{Path: "vendor/conflicted", Hash: subHash, State: 'U'},
	}
	if len(got) != len(want) {
		t.Fatalf("ParseSubmoduleStatus = %+v, want %d rows", got, len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("row %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if got := ParseSubmoduleStatus(nil); got != nil {
		t.Errorf("ParseSubmoduleStatus(nil) = %v, want nil", got)
	}
	if got := ParseSubmoduleStatus([]byte("\n")); got != nil {
		t.Errorf("ParseSubmoduleStatus(blank) = %v, want nil", got)
	}
}

func TestSubmodulesRealRepoUpdate(t *testing.T) {
	src := filepath.Join(t.TempDir(), "src")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	gitRun(t, src, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(src, "lib.txt"), []byte("lib\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(t, src, "add", ".")
	gitRun(t, src, "commit", "-qm", "lib init")

	svc, dir := newOpsRepo(t)
	gitRun(t, dir, "-c", "protocol.file.allow=always", "submodule", "add", "-q", filepath.ToSlash(src), "vendor/lib")
	gitRun(t, dir, "commit", "-qm", "add submodule")
	gitRun(t, dir, "submodule", "deinit", "-q", "-f", "vendor/lib")

	ctx := context.Background()
	subs, err := svc.Submodules(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(subs) != 1 || subs[0].Path != "vendor/lib" || subs[0].State != '-' {
		t.Fatalf("Submodules after deinit = %+v, want one '-' vendor/lib", subs)
	}
	if err := svc.UpdateSubmodule(ctx, "vendor/lib"); err != nil {
		t.Fatalf("UpdateSubmodule: %v", err)
	}
	subs, err = svc.Submodules(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(subs) != 1 || subs[0].State != ' ' {
		t.Fatalf("Submodules after update = %+v, want one clean vendor/lib", subs)
	}
	if err := svc.UpdateSubmodule(ctx, ""); err != nil {
		t.Fatalf("UpdateSubmodule(all): %v", err)
	}
}
