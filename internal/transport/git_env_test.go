package transport

import (
	"strings"
	"testing"
)

func TestGitCommandDetection(t *testing.T) {
	for _, name := range []string{"git", "GIT.EXE", "/usr/bin/git", `C:\Program Files\Git\cmd\git.exe`, "git.exe"} {
		if !isGitCommand(name) {
			t.Errorf("isGitCommand(%q) = false, want true", name)
		}
	}
	for _, name := range []string{"git-lfs", "gopls", "ssh", "/usr/bin/git-lfs", ""} {
		if isGitCommand(name) {
			t.Errorf("isGitCommand(%q) = true, want false", name)
		}
	}
}

func TestGitEnv(t *testing.T) {
	byKey := func(env []string) map[string]string {
		m := map[string]string{}
		for _, e := range env {
			k, v, _ := strings.Cut(e, "=")
			if _, dup := m[k]; dup {
				t.Errorf("duplicate key %q in %v", k, env)
			}
			m[k] = v
		}
		return m
	}
	got := byKey(gitEnv([]string{
		"PATH=/bin",
		"GIT_TERMINAL_PROMPT=1",
		"GIT_EDITOR=vim",
		"GIT_SSH_COMMAND=plink -batch",
		"LC_ALL=fr_FR.UTF-8",
		"GIT_TERMINAL_PROMPT=again",
	}))
	want := map[string]string{
		"PATH":                "/bin",
		"GIT_TERMINAL_PROMPT": "0",
		"GIT_EDITOR":          "true",
		"GIT_SSH_COMMAND":     "plink -batch",
		"LC_ALL":              "fr_FR.UTF-8",
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q (all: %v)", k, got[k], v, got)
		}
	}
	if len(got) != len(want) {
		t.Errorf("len = %d, want %d (%v)", len(got), len(want), got)
	}

	got = byKey(gitEnv([]string{"PATH=/bin"}))
	if got["GIT_SSH_COMMAND"] != "ssh -oBatchMode=yes" {
		t.Errorf("default GIT_SSH_COMMAND = %q", got["GIT_SSH_COMMAND"])
	}
	if got["LC_ALL"] != "C" {
		t.Errorf("default LC_ALL = %q", got["LC_ALL"])
	}
	if got["GIT_TERMINAL_PROMPT"] != "0" || got["GIT_EDITOR"] != "true" {
		t.Errorf("forced vars missing: %v", got)
	}
}

func TestSSHExecCommandGitEnv(t *testing.T) {
	s := &SSH{root: "/remote/proj"}
	got := s.execCommand(".", "git", []string{"status", "--porcelain"})
	if !strings.HasPrefix(got, "cd -- /remote/proj && exec env ") {
		t.Errorf("execCommand git = %q, want cd/exec/env prefix", got)
	}
	for _, want := range []string{
		"'GIT_TERMINAL_PROMPT=0'",
		"'GIT_EDITOR=true'",
		"'GIT_SSH_COMMAND=ssh -oBatchMode=yes'",
		"'LC_ALL=C'",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("execCommand git = %q, missing %s", got, want)
		}
	}
	envIdx := strings.Index(got, "env ")
	gitIdx := strings.Index(got, " git ")
	if gitIdx < 0 || envIdx > gitIdx {
		t.Errorf("env not before git: %q", got)
	}
	if !strings.HasSuffix(got, "git status --porcelain") {
		t.Errorf("execCommand git = %q, want quoted command suffix", got)
	}

	gotPath := s.execCommand("sub dir", "/usr/bin/git.exe", []string{"log", "-1"})
	for _, want := range []string{"cd -- '/remote/proj/sub dir' && exec env ", "'LC_ALL=C' /usr/bin/git.exe log -1"} {
		if !strings.Contains(gotPath, want) {
			t.Errorf("execCommand git.exe = %q, missing %q", gotPath, want)
		}
	}

	gotGopls := s.execCommand(".", "gopls", []string{"serve"})
	if strings.Contains(gotGopls, "env ") || strings.Contains(gotGopls, "GIT_TERMINAL_PROMPT") {
		t.Errorf("execCommand gopls = %q, want no env prefix", gotGopls)
	}
	if want := "cd -- /remote/proj && exec gopls serve"; gotGopls != want {
		t.Errorf("execCommand gopls = %q, want %q", gotGopls, want)
	}
}
