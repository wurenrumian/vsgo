package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReplaceSearchHitOpenDocFirstMatchOnly(t *testing.T) {
	a, tt, dir := openBatch20App(t, map[string]string{
		"a.txt": "foo foo\nfoo foo\n",
		"b.txt": "foo\n",
	})
	d := a.openRel("a.txt", nil, false)
	if d == nil {
		t.Fatal("openRel returned nil")
	}
	tt.Advance(100 * time.Millisecond)
	a.search.query.Set("foo")
	a.search.replace.Set("bar")
	a.search.results.Set([]searchHit{
		{ID: "h1", Rel: "a.txt", Line: 1, Text: "foo foo"},
		{ID: "h2", Rel: "a.txt", Line: 2, Text: "foo foo"},
		{ID: "h3", Rel: "b.txt", Line: 1, Text: "foo"},
	})
	a.ReplaceSearchHit("h2")
	if got, want := d.Buffer.String(), "foo foo\nbar foo\n"; got != want {
		t.Fatalf("buffer = %q, want %q", got, want)
	}
	if !d.Buffer.Modified() {
		t.Fatal("buffer should stay dirty after per-hit replace")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "b.txt")); string(b) != "foo\n" {
		t.Fatalf("b.txt touched: %q", b)
	}
	if !d.Buffer.Undo() {
		t.Fatal("nothing to undo")
	}
	if got, want := d.Buffer.String(), "foo foo\nfoo foo\n"; got != want {
		t.Fatalf("after one undo buffer = %q, want %q", got, want)
	}
}

func TestReplaceSearchHitClosedFileCRLF(t *testing.T) {
	a, tt, dir := openBatch20App(t, map[string]string{
		"c.txt": "foo foo\r\nfoo\r\n",
	})
	tt.Advance(100 * time.Millisecond)
	a.search.query.Set("foo")
	a.search.replace.Set("bar")
	a.search.results.Set([]searchHit{
		{ID: "h1", Rel: "c.txt", Line: 1, Text: "foo foo"},
		{ID: "h2", Rel: "c.txt", Line: 2, Text: "foo"},
	})
	a.ReplaceSearchHit("h1")
	if !pollUntil(tt, func() bool {
		b, err := os.ReadFile(filepath.Join(dir, "c.txt"))
		return err == nil && string(b) == "bar foo\r\nfoo\r\n"
	}) {
		b, _ := os.ReadFile(filepath.Join(dir, "c.txt"))
		t.Fatalf("closed c.txt = %q, want bar foo\\r\\nfoo\\r\\n", b)
	}
	if _, ok := a.bufs.Get("c.txt"); ok {
		t.Fatal("closed file should not be opened by per-hit replace")
	}
}

func TestReplaceSearchHitStaleNoWrite(t *testing.T) {
	a, tt, dir := openBatch20App(t, map[string]string{
		"a.txt": "foo\nbar\n",
		"b.txt": "foo\n",
	})
	d := a.openRel("a.txt", nil, false)
	if d == nil {
		t.Fatal("openRel returned nil")
	}
	tt.Advance(100 * time.Millisecond)
	a.search.query.Set("foo")
	a.search.replace.Set("baz")
	a.search.results.Set([]searchHit{
		{ID: "h1", Rel: "a.txt", Line: 2, Text: "bar"},
		{ID: "h2", Rel: "a.txt", Line: 99, Text: "foo"},
		{ID: "h3", Rel: "b.txt", Line: 99, Text: "foo"},
	})
	for _, id := range []string{"gone", "h1", "h2", "h3", ""} {
		a.ReplaceSearchHit(id) // must not panic or write
	}
	if got := d.Buffer.String(); got != "foo\nbar\n" {
		t.Fatalf("buffer changed on stale hits: %q", got)
	}
	if d.Buffer.Modified() {
		t.Fatal("buffer should stay clean on stale hits")
	}
	tt.Advance(300 * time.Millisecond)
	if b, _ := os.ReadFile(filepath.Join(dir, "b.txt")); string(b) != "foo\n" {
		t.Fatalf("b.txt touched by stale hit: %q", b)
	}
}

func TestReplacementPreviewLine(t *testing.T) {
	cases := []struct {
		name string
		line string
		with string
		opts searchOptions
		want string
		ok   bool
	}{
		{"literal first only", "foo foo", "bar", searchOptions{Query: "foo"}, "bar foo", true},
		{"regex groups", "abc123 xyz", "$2-$1", searchOptions{Query: `([a-z]+)([0-9]+)`, Regex: true, MatchCase: true}, "123-abc xyz", true},
		{"case insensitive", "Deep deep", "X", searchOptions{Query: "deep"}, "X deep", true},
		{"named groups", "abc123", "${num}-${word}", searchOptions{Query: `(?P<word>[a-z]+)(?P<num>[0-9]+)`, Regex: true, MatchCase: true}, "123-abc", true},
		{"no match", "abc", "X", searchOptions{Query: "zzz"}, "", false},
		{"invalid regex", "abc", "X", searchOptions{Query: "([", Regex: true}, "", false},
	}
	for _, tc := range cases {
		got, ok := replacementPreviewLine(tc.line, tc.with, tc.opts)
		if ok != tc.ok || (ok && got != tc.want) {
			t.Errorf("%s: got %q,%v want %q,%v", tc.name, got, ok, tc.want, tc.ok)
		}
	}
}

func TestSearchReplacementPreviewShownInView(t *testing.T) {
	a, tt, _ := openBatch20App(t, map[string]string{
		"a.txt": "foo foo\nfoo foo\n",
	})
	tt.Advance(100 * time.Millisecond)
	a.search.query.Set("foo")
	a.search.replace.Set("bar")
	a.search.results.Set([]searchHit{
		{ID: "h1", Rel: "a.txt", Line: 1, Text: "foo one"},
		{ID: "h2", Rel: "a.txt", Line: 2, Text: "foo two"},
	})
	a.search.sel.Set("h2")
	a.setActivity("search")
	tt.Advance(200 * time.Millisecond)
	if !pollUntil(tt, func() bool { return tt.HasText("+ bar two") && tt.HasText("− foo two") }) {
		t.Fatalf("replacement preview missing; texts=%q", strings.Join(tt.Texts(), "|"))
	}
}
