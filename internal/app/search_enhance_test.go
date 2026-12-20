package app

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/lsp"
)

// The line matcher reproduces rg's four option semantics for the
// in-memory (unsaved buffer) path.
func TestSearchMatcherLiteralCaseWordRegex(t *testing.T) {
	m, err := newSearchMatcher(searchOptions{Query: "Deep", MatchCase: true, Word: true})
	if err != nil {
		t.Fatal(err)
	}
	s, e, ok := m.find("func Deep() {}")
	if !ok || s != 5 || e != 9 {
		t.Fatalf("match = %d..%d %v, want 5..9", s, e, ok)
	}
	if _, _, ok := m.find("func Deeply() {}"); ok {
		t.Fatal("whole-word match must not hit Deeply")
	}
	if _, _, ok := m.find("func deep() {}"); ok {
		t.Fatal("case-sensitive match must not hit lowercase deep")
	}

	ci, _ := newSearchMatcher(searchOptions{Query: "deep", Word: true})
	if s, e, ok := ci.find("func Deep() {}"); !ok || s != 5 || e != 9 {
		t.Fatalf("case-insensitive match = %d..%d %v, want 5..9", s, e, ok)
	}

	re, err := newSearchMatcher(searchOptions{Query: `D\w+p`, Regex: true})
	if err != nil {
		t.Fatal(err)
	}
	if s, e, ok := re.find("func Deep() {}"); !ok || s != 5 || e != 9 {
		t.Fatalf("regex match = %d..%d %v, want 5..9", s, e, ok)
	}
	reWord, _ := newSearchMatcher(searchOptions{Query: `Deep`, Regex: true, Word: true})
	if _, _, ok := reWord.find("Deeply"); ok {
		t.Fatal("regex whole-word match must not hit Deeply")
	}
}

// findLiteralReference is the pre-fast-path matcher used to lock the
// folded literal semantics (byte offsets, word bounds, Unicode lower).
func findLiteralReference(query, line string, ci, word bool) (int, int, bool) {
	if !ci {
		for at := 0; at <= len(line); {
			i := strings.Index(line[at:], query)
			if i < 0 {
				return 0, 0, false
			}
			s, e := at+i, at+i+len(query)
			if !word || byteWordBounds(line, s, e) {
				return s, e, true
			}
			at = s + 1
		}
		return 0, 0, false
	}
	lr, qr := []rune(line), []rune(query)
	offsets := make([]int, len(lr)+1)
	at := 0
	for i, r := range lr {
		offsets[i] = at
		at += len(string(r))
	}
	offsets[len(lr)] = at
	for i := 0; i+len(qr) <= len(lr); i++ {
		match := true
		for k := range qr {
			if unicode.ToLower(lr[i+k]) != unicode.ToLower(qr[k]) {
				match = false
				break
			}
		}
		if !match {
			continue
		}
		if word && !runeWordBoundsRef(lr, i, i+len(qr)) {
			continue
		}
		return offsets[i], offsets[i+len(qr)], true
	}
	return 0, 0, false
}

func runeWordBoundsRef(rs []rune, start, end int) bool {
	if start > 0 && isSearchWordRune(rs[start-1]) {
		return false
	}
	if end < len(rs) && isSearchWordRune(rs[end]) {
		return false
	}
	return true
}

func TestSearchMatcherLiteralFoldedMatchesReference(t *testing.T) {
	cases := []struct {
		query, line string
		ci, word    bool
	}{
		{"deep", "func Deep() {}", true, false},
		{"deep", "func Deep() {}", true, true},
		{"deep", "Deeply deep deep", true, true},
		{"aa", "aaaa", true, false},
		{"café", "xx CAFÉ yy", true, false},
		{"café", "xx CAFÉ yy", true, true},
		{"αβ", "x ΑΒγ y", true, false},
		{"ΑΒ", "x αβγ y", true, true},
		{"你好", "前 你好 后", true, false},
		{"Deep", "deep DEEP", false, false},
		{"x", "xx", true, true},
	}
	for _, tc := range cases {
		m, err := newSearchMatcher(searchOptions{Query: tc.query, MatchCase: !tc.ci, Word: tc.word})
		if err != nil {
			t.Fatal(err)
		}
		ws, we, wok := m.find(tc.line)
		rs, re, rok := findLiteralReference(tc.query, tc.line, tc.ci, tc.word)
		if ws != rs || we != re || wok != rok {
			t.Errorf("find(%q, %q, ci=%v word=%v) = %d..%d/%v, want %d..%d/%v",
				tc.query, tc.line, tc.ci, tc.word, ws, we, wok, rs, re, rok)
		}
	}
}

func TestMatchBufferContentCRLFAndAnnotate(t *testing.T) {
	m, _ := newSearchMatcher(searchOptions{Query: "deep"})
	hits := matchBufferContent("f.go", "x\r\n  Deep\r\ntail", m, 10)
	if len(hits) != 1 || hits[0].Line != 2 || hits[0].Text != "Deep" || hits[0].Col != 0 || hits[0].Len != 4 {
		t.Fatalf("hits = %+v, want one CRLF hit at col 0 len 4", hits)
	}
}

// Unsaved-buffer hits carry the buffer's line numbers and the match's
// column in the trimmed row text.
func TestMatchBufferContentLinesAndColumns(t *testing.T) {
	m, _ := newSearchMatcher(searchOptions{Query: "deep", Word: true})
	text := "package top\n\n    func Deep() {}\nvar deep = Deep\n"
	hits := matchBufferContent("src/top.go", text, m, 10)
	if len(hits) != 2 {
		t.Fatalf("hits = %+v, want 2 (lines 3 and 4)", hits)
	}
	if hits[0].Line != 3 || hits[0].Text != "func Deep() {}" || hits[0].Col != 5 || hits[0].Len != 4 {
		t.Errorf("line 3 hit = %+v, want col 5 len 4 of trimmed text", hits[0])
	}
	if !hits[0].Dirty {
		t.Error("buffer hit must be marked Dirty")
	}
	if hits[1].Line != 4 || hits[1].Col != 4 {
		t.Errorf("line 4 hit = %+v, want col 4", hits[1])
	}
	if got := matchBufferContent("x", "Deeply\n", m, 10); len(got) != 0 {
		t.Errorf("whole-word match hit Deeply: %+v", got)
	}
}

// Highlight splitting keeps a cropped, ellipsized context before the
// match so the hit is not pushed past the row's right edge, and
// degrades to plain text for an invalid range.
func TestSplitHighlightContext(t *testing.T) {
	text := strings.Repeat("x", 40) + "NEEDLE" + "tail"
	pre, hit, post := splitHighlight(text, 40, 6)
	if hit != "NEEDLE" || post != "tail" {
		t.Fatalf("hit=%q post=%q", hit, post)
	}
	if !strings.HasPrefix(pre, "…") || len([]rune(pre)) != searchContextRunes+1 {
		t.Fatalf("pre = %q, want … + %d context runes", pre, searchContextRunes)
	}
	pre, hit, post = splitHighlight("plain text", -1, 0)
	if pre != "plain text" || hit != "" || post != "" {
		t.Fatalf("invalid range = %q %q %q", pre, hit, post)
	}
}

// Include/exclude and dirty-buffer exclusions become rg -g globs,
// while the per-file --max-count stays as before.
func TestBuildSearchArgsGlobs(t *testing.T) {
	o := searchOptions{
		Query:     "needle",
		MatchCase: true,
		Word:      true,
		Includes:  splitSearchPatterns(" *.go , ,src/** "),
		Excludes:  splitSearchPatterns("vendor/**, !keep/**"),
	}
	args := buildSearchArgs(o, []string{"src/dirty [1].go"})
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"-n --no-heading --max-count 50",
		"-F", "-w",
		"-g *.go", "-g src/**",
		"-g !vendor/**", "-g !keep/**",
		`-g !src/dirty \[1\].go`,
		"-e needle .",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("args %q missing %q", joined, want)
		}
	}
	if strings.Contains(joined, " -i ") {
		t.Errorf("match-case arguments contain -i: %q", joined)
	}
	if got := len(splitSearchPatterns(" *.go , ,src/** ")); got != 2 {
		t.Errorf("splitSearchPatterns = %d patterns, want 2", got)
	}

	// Regex mode drops -F; case-insensitive adds -i.
	re := buildSearchArgs(searchOptions{Query: `a+`, Regex: true}, nil)
	if rj := strings.Join(re, " "); strings.Contains(rj, "-F") || !strings.Contains(rj, "-i") {
		t.Errorf("regex args = %q, want -i but no -F", rj)
	}
}

// Include/exclude globs filter the in-memory (dirty) files the same
// way rg would filter on-disk ones.
func TestMatchFileFilters(t *testing.T) {
	rel := "src/sub/deep.go"
	if !matchFileFilters(rel, []string{"*.go"}, nil) {
		t.Error("*.go should include a .go file")
	}
	if matchFileFilters(rel, []string{"*.md"}, nil) {
		t.Error("*.md should exclude a .go file")
	}
	if !matchFileFilters(rel, []string{"src/**"}, nil) {
		t.Error("src/** should include src/sub/deep.go")
	}
	if !matchFileFilters(rel, nil, []string{"vendor/**"}) {
		t.Error("vendor/** should not exclude src/sub/deep.go")
	}
	if matchFileFilters(rel, nil, []string{"src/**"}) {
		t.Error("src/** should exclude src/sub/deep.go")
	}
}

// Late results from an older request generation are dropped; only the
// newest generation may publish.
func TestSearchResultsDiscardStaleGeneration(t *testing.T) {
	a := New()
	a.search.query.Set("old")
	oldGen := a.beginSearch()
	a.search.query.Set("new")
	newGen := a.beginSearch()

	if !a.deliverSearch(newGen, []byte("new.go:1:new result\n"), nil, nil, nil, nil) {
		t.Fatal("new generation result was dropped")
	}
	if got := a.search.results.Peek(); len(got) != 1 || got[0].Rel != "new.go" {
		t.Fatalf("results = %+v, want new.go", got)
	}
	// The slow, older request returns last and must not overwrite.
	if a.deliverSearch(oldGen, []byte("old.go:1:old result\n"), nil, nil, nil, nil) {
		t.Fatal("stale generation result was published")
	}
	if got := a.search.results.Peek(); len(got) != 1 || got[0].Rel != "new.go" {
		t.Fatalf("stale result overwrote newer: %+v", got)
	}
}

// The collection layer caps the total and reports it.
func TestSearchResultCap(t *testing.T) {
	a := New()
	var b strings.Builder
	for i := 0; i < searchMaxHits+5; i++ {
		fmt.Fprintf(&b, "f%04d.go:1:line %d\n", i, i)
	}
	gen := a.beginSearch()
	if !a.deliverSearch(gen, []byte(b.String()), nil, nil, nil, nil) {
		t.Fatal("result dropped")
	}
	hits := a.search.results.Peek()
	if len(hits) != searchMaxHits {
		t.Fatalf("hits = %d, want cap %d", len(hits), searchMaxHits)
	}
	if !a.search.capped.Peek() {
		t.Fatal("capped flag not set")
	}
}

// MRU files lead the files picker, without duplicates.
func TestPickerMRUOrder(t *testing.T) {
	items := pickItemsFromFiles([]string{"b.go", "a.go", "c.go"}, []string{"c.go", "a.go"})
	var got []string
	for _, it := range items {
		got = append(got, it.Rel)
	}
	want := []string{"c.go", "a.go", "b.go"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("order = %v, want %v", got, want)
	}
	for _, it := range items {
		if !it.File {
			t.Errorf("file row %+v not marked File", it)
		}
	}
}

// Search results highlight the hit (the row's match text is its own
// node, in the accent, and differs in case from the typed query), and
// Alt+Down moves into the results, Enter opens the chosen match.
func TestSearchHighlightAndKeyboardOpen(t *testing.T) {
	skipIfNoRg(t)
	a, tt := openTreeApp(t)
	tt.Key(ui.Cmd|ui.Shift, ui.KeyF)
	tt.Advance(100 * time.Millisecond) // 100ms
	a.search.query.Set("DEEP")         // case-insensitive: file says "Deep"
	if !pollUntilFor(tt, 10*time.Second, func() bool { return len(a.search.results.Peek()) > 0 }) {
		t.Fatalf("no results for DEEP; texts=%q", tt.Texts())
	}
	tt.Advance(100 * time.Millisecond)
	if _, ok := tt.Find("Deep"); !ok {
		t.Fatalf("highlighted hit node %q missing; texts=%q", "Deep", tt.Texts())
	}

	tt.Key(ui.Alt, ui.KeyDown)
	tt.Advance(100 * time.Millisecond)
	if a.search.sel.Peek() == "" {
		t.Fatal("Down did not select a result row")
	}
	if !tt.Focused("Deep") {
		t.Fatal("Down did not move the keyboard focus into the results")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Advance(200 * time.Millisecond)
	if got := a.activeRel.Peek(); got != "src/sub/deep.go" {
		t.Fatalf("Enter opened %q, want src/sub/deep.go", got)
	}
	if d, ok := a.bufs.Get("src/sub/deep.go"); ok {
		if line := d.State.CursorPos().Line; line != 2 {
			t.Errorf("cursor line = %d, want 2 (the Deep() line)", line)
		}
	}

	// Esc in the list returns the keyboard to the query.
	tt.Key(ui.Cmd|ui.Shift, ui.KeyF)
	tt.Advance(100 * time.Millisecond)
	tt.Key(ui.Alt, ui.KeyDown)
	tt.Advance(50 * time.Millisecond)
	tt.Key(0, ui.KeyEscape)
	tt.Advance(50 * time.Millisecond)
	tt.Type("z")
	tt.Advance(50 * time.Millisecond)
	if got := a.search.query.Peek(); got == "DEEP" || !strings.Contains(got, "z") {
		t.Fatalf("query after Esc+typing = %q, want a typed character (focus did not return)", got)
	}
}

// Include/exclude inputs re-run the search live and filter the
// results (rg -g globs).
func TestSearchIncludeExcludeUI(t *testing.T) {
	skipIfNoRg(t)
	skipIfShort(t)
	a, tt := openTreeApp(t)
	tt.Key(ui.Cmd|ui.Shift, ui.KeyF)
	tt.Advance(100 * time.Millisecond)
	a.search.query.Set("package")
	if !pollUntil(tt, func() bool { return len(a.search.results.Peek()) > 0 }) {
		t.Fatalf("no results for package; texts=%q", tt.Texts())
	}

	a.search.include.Set("src/top.go")
	if !pollUntil(tt, func() bool {
		hits := a.search.results.Peek()
		return len(hits) == 1 && hits[0].Rel == "src/top.go"
	}) {
		t.Fatalf("include filter not applied: %+v", a.search.results.Peek())
	}

	a.search.include.Set("")
	a.search.exclude.Set("src/**")
	if !pollUntil(tt, func() bool { return len(a.search.results.Peek()) == 0 }) {
		t.Fatalf("exclude filter not applied: %+v", a.search.results.Peek())
	}
}

// A dirty (unsaved) buffer is excluded from rg and searched from
// memory: the group is marked, and typing a token that exists only in
// the buffer still finds it.
func TestSearchUnsavedBuffer(t *testing.T) {
	skipIfNoRg(t)
	skipIfShort(t)
	a, tt := openTreeApp(t)
	d := a.openRel("src/top.go", nil, false)
	if d == nil {
		t.Fatal("openRel failed")
	}
	diskLen := len(d.Buffer.String())
	d.Buffer.Edit(editor.Edit{Start: 0, End: diskLen, Text: "ZZUNIQUE\n"})
	if !d.Buffer.Modified() {
		t.Fatal("buffer not dirty after edit")
	}
	tt.Advance(100 * time.Millisecond)
	tt.Key(ui.Cmd|ui.Shift, ui.KeyF)
	tt.Advance(100 * time.Millisecond)
	a.search.query.Set("ZZUNIQUE")
	if !pollUntil(tt, func() bool { return len(a.search.results.Peek()) > 0 }) {
		t.Fatalf("dirty buffer content not searched; texts=%q", tt.Texts())
	}
	hits := a.search.results.Peek()
	if len(hits) != 1 || !hits[0].Dirty || hits[0].Line != 1 {
		t.Fatalf("hits = %+v, want one dirty hit at line 1", hits)
	}
	tt.Advance(100 * time.Millisecond)
	if !tt.HasText("•") {
		t.Fatalf("unsaved-buffer marker missing; texts=%q", tt.Texts())
	}

	// The disk text of the dirty file (which still says "package") must
	// not come back from rg: only deep.go's package remains.
	a.search.query.Set("package")
	if !pollUntil(tt, func() bool {
		hits := a.search.results.Peek()
		if len(hits) == 0 {
			return false
		}
		for _, h := range hits {
			if h.Rel == "src/top.go" {
				return false
			}
		}
		return true
	}) {
		t.Fatalf("dirty file leaked on-disk hits: %+v", a.search.results.Peek())
	}
}

// "@" lists the active document's symbols and Enter jumps to one.
func TestPickerSymbolsModeJumps(t *testing.T) {
	a, tt := openTreeApp(t)
	a.openRel("src/sub/deep.go", nil, false)
	a.symbolSource = func(ctx context.Context, uri string) ([]lsp.Symbol, error) {
		return []lsp.Symbol{{Name: "Deep", Line: 2, Character: 5}}, nil
	}
	tt.Advance(100 * time.Millisecond)

	tt.Key(ui.Cmd, ui.KeyP)
	tt.Advance(100 * time.Millisecond)
	tt.Type("@")
	if !pollUntil(tt, func() bool {
		return a.pickerMode.Peek() == "symbols" && len(a.pickerItems.Peek()) > 0
	}) {
		t.Fatalf("symbols never loaded; mode=%q items=%+v", a.pickerMode.Peek(), a.pickerItems.Peek())
	}
	if got := a.pickerItems.Peek()[0].Title; !strings.Contains(got, "Deep") {
		t.Fatalf("symbol row = %q, want Deep", got)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Advance(200 * time.Millisecond)
	if a.pickerOpen.Peek() {
		t.Fatal("picker still open after jumping to a symbol")
	}
	if d, ok := a.bufs.Get("src/sub/deep.go"); ok {
		if line := d.State.CursorPos().Line; line != 2 {
			t.Errorf("cursor line = %d, want 2", line)
		}
	}
}

// ":" accepts a line number, clamps it to the file, and Enter jumps.
func TestPickerLineModeClamps(t *testing.T) {
	a, tt := openTreeApp(t)
	a.openRel("src/sub/deep.go", nil, false) // 3 lines
	tt.Advance(100 * time.Millisecond)

	tt.Key(ui.Cmd, ui.KeyP)
	tt.Advance(100 * time.Millisecond)
	doc, _ := a.bufs.Get("src/sub/deep.go")
	total := doc.Snapshot().LineCount()
	tt.Type(":999")
	if !pollUntil(tt, func() bool {
		return a.pickerMode.Peek() == "line" && len(a.pickerItems.Peek()) == 1
	}) {
		t.Fatalf("line mode did not produce a row; mode=%q items=%+v", a.pickerMode.Peek(), a.pickerItems.Peek())
	}
	if got := a.pickerItems.Peek()[0].Line; got != total {
		t.Fatalf("clamped line = %d, want %d (file line count)", got, total)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Advance(200 * time.Millisecond)
	if d, ok := a.bufs.Get("src/sub/deep.go"); ok {
		if line := d.State.CursorPos().Line; line != total-1 {
			t.Errorf("cursor line = %d, want %d (last line)", line, total-1)
		}
	}
}
