package transport

import (
	"slices"
	"testing"
)

func TestWSLUNCPathMapping(t *testing.T) {
	w := &WSL{unc: `\\wsl.localhost\Fedora-44`}
	cases := map[string]string{
		"/":             `\\wsl.localhost\Fedora-44`,
		"/home/u":       `\\wsl.localhost\Fedora-44\home\u`,
		"/home/u/proj/": `\\wsl.localhost\Fedora-44\home\u\proj`,
	}
	for abs, want := range cases {
		if got := w.uncPath(abs); got != want {
			t.Errorf("uncPath(%q) = %q, want %q", abs, got, want)
		}
	}
}

func TestWSLURIRoundTrip(t *testing.T) {
	w := &WSL{root: "/home/u/proj", unc: `\\wsl.localhost\Fedora-44`}
	uri := w.RelURI("src/a b.go")
	if uri != "file:///home/u/proj/src/a%20b.go" {
		t.Fatalf("RelURI = %q", uri)
	}
	if rel, ok := w.URIToRel(uri); !ok || rel != "src/a b.go" {
		t.Fatalf("URIToRel = %q, %v", rel, ok)
	}
	if _, ok := w.URIToRel("file:///etc/passwd"); ok {
		t.Fatal("URIToRel accepted a path outside the root")
	}
	if abs, ok := w.AbsFromURI(uri); !ok || abs != "/home/u/proj/src/a b.go" {
		t.Fatalf("AbsFromURI = %q, %v", abs, ok)
	}
	if _, ok := w.AbsFromURI("file://otherhost/home/u/x"); ok {
		t.Fatal("AbsFromURI accepted a foreign host")
	}
	if _, ok := w.AbsFromURI("untitled:1"); ok {
		t.Fatal("AbsFromURI accepted a non-file scheme")
	}
}

func TestWSLRelToAbsRejectsEscapes(t *testing.T) {
	w := &WSL{root: "/home/u/proj"}
	if got := w.RelToAbs("a/b.go"); got != "/home/u/proj/a/b.go" {
		t.Fatalf("RelToAbs = %q", got)
	}
	if got := w.RelToAbs("../etc"); got != "/home/u/proj" {
		t.Fatalf("RelToAbs escape = %q, want root", got)
	}
	if _, _, err := w.relToAbsStrict("/abs"); err == nil {
		t.Fatal("relToAbsStrict accepted an absolute rel")
	}
}

func TestWSLRootScript(t *testing.T) {
	cases := []struct{ spec, want string }{
		{"", `printf %s "$HOME"`},
		{"~", `printf %s "$HOME"`},
		{"/home/u/proj", `cd -- /home/u/proj && pwd -P`},
		{"~/my proj", `cd -- "$HOME"/'my proj' && pwd -P`},
		{"/tmp/a'b", `cd -- '/tmp/a'\''b' && pwd -P`},
	}
	for _, c := range cases {
		if got := wslRootScript(c.spec); got != c.want {
			t.Errorf("wslRootScript(%q) = %q, want %q", c.spec, got, c.want)
		}
	}
}

func TestWSLArgvPutsExecBeforeCommand(t *testing.T) {
	got := wslArgv(WSLConfig{Distro: "Fedora-44", User: "wuren"}, "/home/u/proj", "git", "status", "--short")
	want := []string{"--user", "wuren", "--distribution", "Fedora-44", "--cd", "/home/u/proj", "--exec", "git", "status", "--short"}
	if !slices.Equal(got, want) {
		t.Fatalf("wslArgv = %v, want %v", got, want)
	}
	plain := wslArgv(WSLConfig{Distro: "Ubuntu"}, "/", "sh", "-c", "pwd")
	if slices.Contains(plain, "--user") {
		t.Fatalf("wslArgv added --user without a user: %v", plain)
	}
}

func TestDecodeWSLTextReadsUTF16AndUTF8(t *testing.T) {
	utf16le := []byte{'F', 0, 'e', 0, 'd', 0, 'o', 0, 'r', 0, 'a', 0, '\r', 0, '\n', 0}
	if got := decodeWSLText(utf16le); got != "Fedora\r\n" {
		t.Fatalf("decodeWSLText(utf16le) = %q", got)
	}
	if got := decodeWSLText([]byte("main.go\n")); got != "main.go\n" {
		t.Fatalf("decodeWSLText(utf8) = %q", got)
	}
}

func TestParseWSLDistroList(t *testing.T) {
	var out []byte
	for _, name := range []string{"Fedora-44", "docker-desktop", "docker-desktop-data", "Ubuntu", ""} {
		for _, r := range name + "\r\n" {
			out = append(out, byte(r), 0)
		}
	}
	got := parseWSLDistroList(out)
	if !slices.Equal(got, []string{"Fedora-44", "Ubuntu"}) {
		t.Fatalf("parseWSLDistroList = %v", got)
	}
}

func TestCaseInsensitiveTransportForWSL(t *testing.T) {
	if CaseInsensitiveTransport(&WSL{}) {
		t.Fatal("WSL paths must stay case-sensitive")
	}
}
