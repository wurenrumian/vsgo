package main

import (
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
)

// deepLinkStat builds a statFn from cleaned absolute path -> isDir;
// paths missing from the map do not exist.
func deepLinkStat(entries map[string]bool) func(string) (bool, bool) {
	return func(p string) (bool, bool) {
		isDir, ok := entries[p]
		return isDir, ok
	}
}

// deepLinkURL builds an encoded vsgo:// URL from query values.
func deepLinkURL(q url.Values) string {
	return "vsgo://open?" + q.Encode()
}

func TestDeepLinkParseFileWithLineCol(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(cwd, "tmp", "a.go")
	statFn := deepLinkStat(map[string]bool{file: false})
	raw := deepLinkURL(url.Values{"path": {file}, "line": {"12"}, "col": {"3"}})
	got, ok := parseDeepLink(raw, statFn)
	if !ok {
		t.Fatalf("parseDeepLink(%q) rejected, want accepted", raw)
	}
	want := deepLink{Kind: "path", Path: filepath.Clean(file), Line: 12, Col: 3}
	if got != want {
		t.Errorf("parseDeepLink(%q) = %+v, want %+v", raw, got, want)
	}
}

func TestDeepLinkParseWindowsLiteral(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("literal Windows drive path only parses as absolute on Windows")
	}
	statFn := deepLinkStat(map[string]bool{`C:\tmp\a.go`: false})
	got, ok := parseDeepLink(`vsgo://open?path=C%3A%5Ctmp%5Ca.go&line=12&col=3`, statFn)
	if !ok {
		t.Fatal("literal spec URL rejected, want accepted")
	}
	want := deepLink{Kind: "path", Path: `C:\tmp\a.go`, Line: 12, Col: 3}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestDeepLinkParseDirPathAndCaseInsensitive(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(cwd, "tmp", "proj")
	statFn := deepLinkStat(map[string]bool{dir: true})
	raw := "VSGO://OPEN?" + url.Values{"path": {dir}}.Encode()
	got, ok := parseDeepLink(raw, statFn)
	if !ok {
		t.Fatalf("parseDeepLink(%q) rejected, want accepted", raw)
	}
	if got.Kind != "path" || got.Path != filepath.Clean(dir) {
		t.Errorf("got %+v, want path=%q", got, filepath.Clean(dir))
	}
	if isDir, _ := statFn(got.Path); !isDir {
		t.Error("dir path target must stat as directory (handler opens it as project)")
	}
}

func TestDeepLinkParseProject(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(cwd, "tmp", "proj")
	file := filepath.Join(dir, "a.go")
	statFn := deepLinkStat(map[string]bool{dir: true, file: false})
	got, ok := parseDeepLink(deepLinkURL(url.Values{"project": {dir}}), statFn)
	if !ok || got.Kind != "project" || got.Path != filepath.Clean(dir) {
		t.Errorf("project dir: got %+v, ok=%v", got, ok)
	}
	if _, ok := parseDeepLink(deepLinkURL(url.Values{"project": {file}}), statFn); ok {
		t.Error("project=<file> accepted, want rejected")
	}
}

func TestDeepLinkParseRejects(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(cwd, "tmp", "a.go")
	dir := filepath.Join(cwd, "tmp")
	statFn := deepLinkStat(map[string]bool{file: false, dir: true})
	enc := func(k, v string) string { return deepLinkURL(url.Values{k: {v}}) }
	tests := []struct{ name, raw string }{
		{"no query", "vsgo://open"},
		{"empty path", enc("path", "")},
		{"empty project", enc("project", "")},
		{"both path and project", deepLinkURL(url.Values{"path": {file}, "project": {dir}})},
		{"relative path", enc("path", "a.go")},
		{"relative project", enc("project", "proj")},
		{"nonexistent path", enc("path", filepath.Join(cwd, "nope.go"))},
		{"wrong scheme", "http://open?" + url.Values{"path": {file}}.Encode()},
		{"unknown host", "vsgo://foo?" + url.Values{"path": {file}}.Encode()},
		{"extra path segment", "vsgo://open/extra?" + url.Values{"path": {file}}.Encode()},
		{"unknown param", deepLinkURL(url.Values{"path": {file}, "foo": {"1"}})},
		{"duplicate path", "vsgo://open?" + url.Values{"path": {file}}.Encode() + "&" + url.Values{"path": {file}}.Encode()},
		{"blank", "  "},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got, ok := parseDeepLink(tc.raw, statFn); ok {
				t.Errorf("parseDeepLink(%q) = %+v, ok=true; want rejected", tc.raw, got)
			}
		})
	}
}

func TestDeepLinkParseInvalidLineColIgnored(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(cwd, "tmp", "a.go")
	statFn := deepLinkStat(map[string]bool{file: false})
	tests := []struct {
		name      string
		line, col string
		wantLine  int
		wantCol   int
	}{
		{"zero line, negative col", "0", "-2", 0, 1},
		{"non-numeric line, zero col", "abc", "0", 0, 1},
		{"valid line, invalid col", "7", "x", 7, 1},
		{"valid line, absent col", "7", "", 7, 1},
		{"absent line, valid col", "", "4", 0, 4},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			q := url.Values{"path": {file}}
			if tc.line != "" {
				q.Set("line", tc.line)
			}
			if tc.col != "" {
				q.Set("col", tc.col)
			}
			got, ok := parseDeepLink(deepLinkURL(q), statFn)
			if !ok {
				t.Fatalf("parseDeepLink(%q) rejected, want accepted with ignored param", deepLinkURL(q))
			}
			if got.Line != tc.wantLine || got.Col != tc.wantCol {
				t.Errorf("got Line=%d Col=%d, want %d/%d", got.Line, got.Col, tc.wantLine, tc.wantCol)
			}
		})
	}
}

func TestDeepLinkParseEncodedSpaceAndChinese(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(cwd, "my dir", "中文 文件.go")
	statFn := deepLinkStat(map[string]bool{file: false})
	raw := deepLinkURL(url.Values{"path": {file}})
	got, ok := parseDeepLink(raw, statFn)
	if !ok {
		t.Fatalf("parseDeepLink(%q) rejected, want accepted", raw)
	}
	if got.Path != filepath.Clean(file) {
		t.Errorf("got Path %q, want %q", got.Path, filepath.Clean(file))
	}
}

func TestDeepLinkClaimDedup(t *testing.T) {
	c := newDeepLinkClaimSet()
	raw := "vsgo://open?path=C%3A%5Ctmp%5Ca.go"
	if !c.claim(raw) {
		t.Fatal("first claim = false, want true")
	}
	if c.claim(raw) {
		t.Error("second claim of same raw = true, want false")
	}
	if !c.claim(raw + "&line=1") {
		t.Error("different raw claim = false, want true")
	}
	if c.claim("") || c.claim("  ") {
		t.Error("empty raw claimed, want false")
	}
}

func TestDeepLinkPartitionLaunchPaths(t *testing.T) {
	url1 := "vsgo://open?path=C%3A%5Ctmp%5Ca.go&line=2"
	lf, err := parseLaunchFlags([]string{"-n", url1, "file.go", "VSGO://OPEN?project=C%3A%5Cwork"}, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	urls, plain := partitionDeepLinkPaths(lf.Paths)
	wantURLs := []string{url1, "VSGO://OPEN?project=C%3A%5Cwork"}
	wantPlain := []string{"file.go"}
	if !reflect.DeepEqual(urls, wantURLs) {
		t.Errorf("urls = %q, want %q", urls, wantURLs)
	}
	if !reflect.DeepEqual(plain, wantPlain) {
		t.Errorf("plain = %q, want %q (URLs must not reach classifyLaunchPaths)", plain, wantPlain)
	}
	lf.Paths = plain
	tgt := classifyLaunchPaths(lf, ".", deepLinkStat(map[string]bool{}))
	if tgt.ProjectDir != "" || len(tgt.Files) != 0 {
		t.Errorf("classified plain remainder = %+v, want no project/files from URLs", tgt)
	}
}
