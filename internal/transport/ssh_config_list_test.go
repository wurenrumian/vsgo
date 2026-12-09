package transport_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"vsgo/internal/transport"
)

func writeConfigFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func listAliases(t *testing.T, path string) []transport.SSHConfigHostEntry {
	t.Helper()
	entries, err := transport.ListSSHConfigHosts(path)
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

func aliasesOf(entries []transport.SSHConfigHostEntry) []string {
	var out []string
	for _, e := range entries {
		out = append(out, e.Alias)
	}
	return out
}

func TestListSSHConfigHostsOrderAndDefaults(t *testing.T) {
	path := writeSSHConfig(t,
		"User globaluser\n"+
			"Port 2200\n"+
			"\n"+
			"Host beta\n"+
			"    HostName beta.example.com\n"+
			"\n"+
			"Host *\n"+
			"    User staruser\n"+
			"    IdentityFile ~/.ssh/star-key\n"+
			"\n"+
			"Host alpha\n"+
			"    HostName alpha.example.com\n"+
			"    User alice\n")
	entries := listAliases(t, path)
	if got := aliasesOf(entries); len(got) != 2 || got[0] != "beta" || got[1] != "alpha" {
		t.Fatalf("aliases = %v, want [beta alpha] (pure-wildcard block not listed)", got)
	}
	// Global section is first: its User/Port win over Host * and the
	// specific block. Host * still supplies IdentityFile.
	if want := (transport.SSHConfigHost{HostName: "beta.example.com", User: "globaluser", Port: 2200, IdentityFile: "~/.ssh/star-key"}); entries[0].Host != want {
		t.Errorf("beta = %+v, want %+v", entries[0].Host, want)
	}
	// IdentityFile keeps the raw ~/ form: expandHome in the auth
	// layer expands it when the key is read.
	if want := (transport.SSHConfigHost{HostName: "alpha.example.com", User: "globaluser", Port: 2200, IdentityFile: "~/.ssh/star-key"}); entries[1].Host != want {
		t.Errorf("alpha = %+v, want %+v", entries[1].Host, want)
	}
}

func TestListSSHConfigHostsMixedAndNegatedPatterns(t *testing.T) {
	path := writeSSHConfig(t,
		"Host web *.corp\n"+
			"    HostName web.example.com\n"+
			"\n"+
			"Host * !secret bastion\n"+
			"    User ops\n"+
			"\n"+
			"Host !hidden db?\n"+
			"    HostName db.example.com\n")
	entries := listAliases(t, path)
	// Only concrete positive patterns list: web and bastion.
	// *.corp, *, !secret, !hidden and db? list nothing.
	if got := aliasesOf(entries); len(got) != 2 || got[0] != "web" || got[1] != "bastion" {
		t.Fatalf("aliases = %v, want [web bastion]", got)
	}
}

func TestListSSHConfigHostsDuplicateAliasFirstWins(t *testing.T) {
	path := writeSSHConfig(t,
		"Host api\n"+
			"    HostName first.example.com\n"+
			"    User firstuser\n"+
			"\n"+
			"Host API\n"+
			"    HostName second.example.com\n"+
			"    Port 2222\n")
	entries := listAliases(t, path)
	if got := aliasesOf(entries); len(got) != 1 || got[0] != "api" {
		t.Fatalf("aliases = %v, want [api] once", got)
	}
	// Later block contributes only the still-unset Port.
	want := transport.SSHConfigHost{HostName: "first.example.com", User: "firstuser", Port: 2222}
	if entries[0].Host != want {
		t.Errorf("api = %+v, want %+v", entries[0].Host, want)
	}
}

func TestListSSHConfigHostsMissingFile(t *testing.T) {
	entries, err := transport.ListSSHConfigHosts(filepath.Join(t.TempDir(), "nope", "config"))
	if err != nil || len(entries) != 0 {
		t.Fatalf("missing file: entries=%v err=%v, want empty/nil", entries, err)
	}
}

func TestListSSHConfigHostsCap(t *testing.T) {
	var b strings.Builder
	for i := range 105 {
		fmt.Fprintf(&b, "Host h%03d\n    HostName h%03d.example.com\n", i, i)
	}
	entries := listAliases(t, writeSSHConfig(t, b.String()))
	if len(entries) != 100 {
		t.Fatalf("len = %d, want cap 100", len(entries))
	}
	if entries[99].Alias != "h099" {
		t.Errorf("last alias = %q, want h099", entries[99].Alias)
	}
}

func TestSSHConfigIncludeRelativeGlobOrder(t *testing.T) {
	dir := t.TempDir()
	// Created in reverse order; glob splices lexicographically.
	writeConfigFile(t, filepath.Join(dir, "conf.d", "b.conf"),
		"Host second\n    HostName second.example.com\n")
	writeConfigFile(t, filepath.Join(dir, "conf.d", "a.conf"),
		"Host first\n    HostName first.example.com\n    User alice\n")
	top := filepath.Join(dir, "config")
	writeConfigFile(t, top,
		"Include conf.d/*.conf\n"+
			"\n"+
			"Host main\n"+
			"    HostName main.example.com\n")
	entries := listAliases(t, top)
	if got := aliasesOf(entries); len(got) != 3 || got[0] != "first" || got[1] != "second" || got[2] != "main" {
		t.Fatalf("aliases = %v, want [first second main]", got)
	}
	if entries[0].Host.User != "alice" {
		t.Errorf("first user = %q, want alice (from included file)", entries[0].Host.User)
	}
	// Resolve follows the same loader.
	got, found, err := transport.ResolveSSHConfig(top, "second")
	if err != nil || !found || got.HostName != "second.example.com" {
		t.Errorf("Resolve(second) = %+v found=%v err=%v, want HostName from include", got, found, err)
	}
}

func TestSSHConfigIncludeAbsoluteAndMissing(t *testing.T) {
	dir := t.TempDir()
	inc := filepath.Join(dir, "inc.conf")
	writeConfigFile(t, inc, "Host absinc\n    HostName abs.example.com\n")
	top := filepath.Join(dir, "config")
	writeConfigFile(t, top,
		"Include absent.conf\n"+
			"Include "+inc+"\n"+
			"Include missing.d/*.conf\n"+
			"\n"+
			"Host main\n"+
			"    HostName main.example.com\n")
	entries := listAliases(t, top)
	if got := aliasesOf(entries); len(got) != 2 || got[0] != "absinc" || got[1] != "main" {
		t.Fatalf("aliases = %v, want [absinc main] (missing includes silent)", got)
	}
}

func TestSSHConfigIncludeTilde(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // Windows os.UserHomeDir reads this
	writeConfigFile(t, filepath.Join(home, ".ssh", "inc.conf"),
		"Host tildehost\n    HostName tilde.example.com\n")
	top := filepath.Join(t.TempDir(), "config")
	writeConfigFile(t, top, "Include ~/.ssh/inc.conf\n")
	entries := listAliases(t, top)
	if got := aliasesOf(entries); len(got) != 1 || got[0] != "tildehost" {
		t.Fatalf("aliases = %v, want [tildehost] via ~ expansion", got)
	}
}

func TestSSHConfigIncludeCycleDoesNotHang(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.conf")
	b := filepath.Join(dir, "b.conf")
	writeConfigFile(t, a,
		"Include b.conf\n"+
			"Host ah\n    HostName a.example.com\n")
	writeConfigFile(t, b,
		"Include a.conf\n"+ // back-edge to the top file
			"Include b.conf\n"+ // self-include
			"Host bh\n    HostName b.example.com\n")
	entries := listAliases(t, a)
	if got := aliasesOf(entries); len(got) != 2 || got[0] != "bh" || got[1] != "ah" {
		t.Fatalf("aliases = %v, want [bh ah] (cycle cut, no hang, no dup)", got)
	}
}

func TestSSHConfigIncludeDepthCap(t *testing.T) {
	dir := t.TempDir()
	// Chain f0(top) -> f1 -> ... -> f6; depth cap 5 means f6's Host
	// never loads, f5's does.
	for i := 6; i >= 1; i-- {
		writeConfigFile(t, filepath.Join(dir, fmt.Sprintf("f%d.conf", i)),
			fmt.Sprintf("Include f%d.conf\nHost deep%d\n    HostName deep%d.example.com\n", i+1, i, i))
	}
	writeConfigFile(t, filepath.Join(dir, "f7.conf"), "Host deep7\n    HostName deep7.example.com\n")
	top := filepath.Join(dir, "f0.conf")
	writeConfigFile(t, top, "Include f1.conf\nHost top\n    HostName top.example.com\n")
	entries := listAliases(t, top)
	got := aliasesOf(entries)
	for _, want := range []string{"deep5", "top"} {
		found := false
		for _, a := range got {
			if a == want {
				found = true
			}
		}
		if !found {
			t.Errorf("aliases %v missing %q (within depth cap)", got, want)
		}
	}
	for _, alias := range got {
		if alias == "deep6" || alias == "deep7" {
			t.Errorf("aliases %v contains %q beyond the include depth cap", got, alias)
		}
	}
}
