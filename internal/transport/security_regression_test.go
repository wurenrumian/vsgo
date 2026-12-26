package transport

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestKnownHostCandidatesNon22PortExcludesBareHost(t *testing.T) {
	cands := knownHostCandidates("example.com:2222")
	if slices.Contains(cands, "example.com") {
		t.Fatalf("non-22 port candidates included bare host: %v", cands)
	}
	if !slices.Contains(cands, "[example.com]:2222") {
		t.Fatalf("missing [host]:port candidate: %v", cands)
	}
	cands22 := knownHostCandidates("example.com:22")
	if !slices.Contains(cands22, "example.com") {
		t.Fatalf("port 22 candidates missing bare host: %v", cands22)
	}
}

func TestProbeCommandScriptQuotesNvmGlobName(t *testing.T) {
	s := &SSH{home: "/home/dev"}
	script := s.probeCommandScript("gopls|id&echo")
	if !strings.Contains(script, "/.nvm/versions/node/*/bin/'gopls|id&echo'") {
		t.Fatalf("nvm glob did not quote command name: %s", script)
	}
}

func TestLocalWriteRejectsEscapeAndRoot(t *testing.T) {
	dir := t.TempDir()
	lt, err := NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"../escape.txt", ".", "", "/abs.txt"} {
		if err := lt.Write(context.Background(), bad, []byte("x")); err == nil {
			t.Errorf("Write(%q) = nil, want error", bad)
		}
	}
}

func TestExpandHomeBackslash(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		t.Skip("no user home dir")
	}
	got := expandHome(`~\.ssh\id_ed25519`)
	want := filepath.Join(home, `.ssh\id_ed25519`)
	if got != want {
		t.Fatalf("expandHome = %q, want %q", got, want)
	}
}
