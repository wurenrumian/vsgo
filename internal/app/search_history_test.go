package app

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func TestSearchHistoryCyclePure(t *testing.T) {
	hist := []string{"newest", "older", "oldest"}
	idx := -1
	draft := "draft"
	step := func(older bool, want string, wantIdx int) {
		t.Helper()
		got, ni, ok := cycleSearchHistory(hist, idx, draft, older)
		if !ok || got != want || ni != wantIdx {
			t.Fatalf("cycle(older=%v idx=%d) = %q,%d,%v want %q,%d", older, idx, got, ni, ok, want, wantIdx)
		}
		idx = ni
	}
	step(true, "newest", 0)
	step(true, "older", 1)
	step(true, "oldest", 2)
	step(true, "oldest", 2) // clamps at oldest
	step(false, "older", 1)
	step(false, "newest", 0)
	step(false, "draft", -1)
	if _, _, ok := cycleSearchHistory(hist, -1, draft, false); ok {
		t.Fatal("Down while not cycling must not cycle")
	}
	if _, _, ok := cycleSearchHistory(nil, -1, draft, true); ok {
		t.Fatal("empty history must not cycle")
	}
}

func TestSearchHistoryPushDedupeCap(t *testing.T) {
	a, _ := openTreeApp(t)
	for i := range 25 {
		a.recordSearchHistory(fmt.Sprintf("q%d", i))
	}
	if len(a.settings.SearchHistory) != 20 {
		t.Fatalf("history len = %d, want 20: %v", len(a.settings.SearchHistory), a.settings.SearchHistory)
	}
	if a.settings.SearchHistory[0] != "q24" {
		t.Fatalf("newest = %q, want q24", a.settings.SearchHistory[0])
	}
	a.recordSearchHistory(" q10 ")
	a.recordSearchHistory("Q10") // case-sensitive: distinct entry
	if a.settings.SearchHistory[0] != "Q10" || a.settings.SearchHistory[1] != "q10" {
		t.Fatalf("dedupe/trim order = %v, want [Q10 q10 ...]", a.settings.SearchHistory[:2])
	}
	if len(a.settings.SearchHistory) != 20 {
		t.Fatalf("history len after dedupe = %d, want 20", len(a.settings.SearchHistory))
	}
	a.clearSearchHistory()
	if len(a.settings.SearchHistory) != 0 {
		t.Fatalf("after clear = %v", a.settings.SearchHistory)
	}
}

func TestSearchRegexValidationRE2(t *testing.T) {
	valid := []searchOptions{
		{Query: `(?i)deep`, Regex: true},
		{Query: `\d+`, Regex: true},
		{Query: `([a-z]+)([0-9]+)`, Regex: true},
		{Query: `deep`, Regex: true, Word: true},
		{Query: `deep`, Regex: true, Word: true, MatchCase: false},
		{Query: `[`, Regex: false},
	}
	for _, o := range valid {
		if err := validateSearchRegex(o); err != nil {
			t.Errorf("validate %+v: unexpected error %v", o, err)
		}
	}
	invalid := []searchOptions{
		{Query: `foo(?=bar)`, Regex: true},
		{Query: `(a)\1`, Regex: true},
		{Query: `(`, Regex: true},
		{Query: `foo(?=bar)`, Regex: true, Word: true},
		{Query: `foo(?=bar)`, Regex: true, MatchCase: false},
	}
	for _, o := range invalid {
		err := validateSearchRegex(o)
		if err == nil {
			t.Errorf("validate %+v: want error, got nil", o)
		} else if strings.TrimSpace(err.Error()) == "" {
			t.Errorf("validate %+v: empty error text", o)
		}
	}
	// Search and replace agree on samples a valid pattern finds.
	for _, tc := range []struct {
		opts searchOptions
		line string
	}{
		{searchOptions{Query: `\d+`, Regex: true}, "abc123 def45"},
		{searchOptions{Query: `(?i)deep`, Regex: true, MatchCase: true}, "x Deep y"},
	} {
		if err := validateSearchRegex(tc.opts); err != nil {
			t.Fatalf("validate %+v: %v", tc.opts, err)
		}
		m, err := newSearchMatcher(tc.opts)
		if err != nil {
			t.Fatalf("matcher %+v: %v", tc.opts, err)
		}
		if _, _, ok := m.find(tc.line); !ok {
			t.Fatalf("matcher missed %q for %+v", tc.line, tc.opts)
		}
		if _, ok := replacementPreviewAllLine(tc.line, "X", tc.opts); !ok {
			t.Fatalf("preview missed %q for %+v", tc.line, tc.opts)
		}
	}
}

func TestSearchReplacePreviewMatchesActualReplace(t *testing.T) {
	cases := []struct {
		name string
		opts searchOptions
		line string
		with string
	}{
		{"plain", searchOptions{Query: "deep", MatchCase: true}, "a deep b deep", "X"},
		{"group", searchOptions{Query: `([a-z]+)([0-9]+)`, Regex: true, MatchCase: true}, "abc123 xyz9", "$2-$1"},
		{"named", searchOptions{Query: `(?P<word>[a-z]+)(?P<num>[0-9]+)`, Regex: true, MatchCase: true}, "abc123", "${num}-${word}"},
		{"ci_word", searchOptions{Query: "deep", Word: true}, "Deep Deeply deep", "X"},
		{"ci_regex_i", searchOptions{Query: `(?i)d\w+p`, Regex: true, MatchCase: true}, "a Deep b", "X"},
	}
	a, _ := openTreeApp(t)
	d := a.openRel("src/top.go", nil, false)
	if d == nil {
		t.Fatal("openRel returned nil")
	}
	for _, tc := range cases {
		preview, ok := replacementPreviewAllLine(tc.line, tc.with, tc.opts)
		if !ok {
			t.Fatalf("%s: preview no match on %q", tc.name, tc.line)
		}
		re, expand, err := compileReplaceForOptions(tc.opts)
		if err != nil {
			t.Fatalf("%s: compile %v", tc.name, err)
		}
		closed, _ := replaceClosedTextMode(tc.line+"\n", tc.opts.Query, tc.with, re, expand)
		if got := strings.TrimSuffix(closed, "\n"); got != preview {
			t.Fatalf("%s: preview %q != replaceClosedText %q", tc.name, preview, got)
		}
		orig := d.Buffer.String()
		d.Buffer.Edit(editor.Edit{Start: 0, End: len(orig), Text: tc.line + "\n"})
		replaceMatchesInBuffer(d, re, tc.with, expand)
		if got := strings.TrimSuffix(d.Buffer.String(), "\n"); got != preview {
			t.Fatalf("%s: preview %q != replaceMatchesInBuffer %q", tc.name, preview, got)
		}
		d.Buffer.Edit(editor.Edit{Start: 0, End: d.Buffer.Len(), Text: orig})
	}
}

func TestSearchPreviewCollapsedGroupHidesRows(t *testing.T) {
	hits := []searchHit{
		{ID: "1", Rel: "a.go", Line: 1, Text: "deep a"},
		{ID: "2", Rel: "b.go", Line: 1, Text: "deep b"},
	}
	rows := buildSearchRows(hits, map[string]bool{"a.go": true})
	for _, r := range rows {
		if !r.Header && r.Rel == "a.go" {
			t.Fatalf("collapsed file produced a preview row: %+v", r)
		}
	}
	plan := replacePreviewPlan{with: "X", re: regexp.MustCompile(`deep`), expand: false}
	if _, ok := plan.line("deep b"); !ok {
		t.Fatal("expanded group should preview")
	}
}

func TestSearchHistoryUpDownAndPreviewUI(t *testing.T) {
	skipIfNoRg(t)
	a, tt := openTreeApp(t)
	tt.Key(ui.Cmd|ui.Shift, ui.KeyF)
	tt.Advance(100 * time.Millisecond)
	a.recordSearchHistory("package")
	a.recordSearchHistory("deep")
	a.search.query.Set("draftx")
	if !pollUntilFor(tt, 10*time.Second, func() bool {
		return strings.Contains(a.search.query.Peek(), "draftx")
	}) {
		t.Fatal("draft not set")
	}
	// Focus rests in the search box after Cmd+Shift+F; ensure by re-focusing.
	tt.Key(ui.Cmd|ui.Shift, ui.KeyF)
	tt.Advance(50 * time.Millisecond)
	a.search.query.Set("draftx")
	tt.Advance(50 * time.Millisecond)
	tt.Key(0, ui.KeyUp)
	tt.Advance(50 * time.Millisecond)
	if got := a.search.query.Peek(); got != "deep" {
		t.Fatalf("Up once = %q, want deep (newest history)", got)
	}
	tt.Key(0, ui.KeyUp)
	tt.Advance(50 * time.Millisecond)
	if got := a.search.query.Peek(); got != "package" {
		t.Fatalf("Up twice = %q, want package", got)
	}
	tt.Key(0, ui.KeyDown)
	tt.Advance(50 * time.Millisecond)
	if got := a.search.query.Peek(); got != "deep" {
		t.Fatalf("Down once = %q, want deep", got)
	}
	tt.Key(0, ui.KeyDown)
	tt.Advance(50 * time.Millisecond)
	if got := a.search.query.Peek(); got != "draftx" {
		t.Fatalf("Down to draft = %q, want draftx", got)
	}
	// Run the deep search, then Alt+Down reaches results and previews show.
	if !pollUntilFor(tt, 10*time.Second, func() bool { return len(a.search.results.Peek()) > 0 }) {
		// draftx likely has no hits; fall back to explicit deep run.
		a.search.query.Set("deep")
		if !pollUntilFor(tt, 10*time.Second, func() bool { return len(a.search.results.Peek()) > 0 }) {
			t.Fatalf("no results for deep; texts=%q", tt.Texts())
		}
	}
	a.search.replace.Set("X")
	if !pollUntilFor(tt, 5*time.Second, func() bool {
		_, ok := tt.Find("+ func X() {}")
		return ok
	}) {
		t.Fatalf("replace preview line missing; texts=%q", tt.Texts())
	}
	foundMinus := false
	for _, s := range tt.Texts() {
		if strings.HasPrefix(s, "− ") {
			foundMinus = true
		}
	}
	if !foundMinus {
		t.Fatalf("minus preview line missing; texts=%q", tt.Texts())
	}
	tt.Key(ui.Alt, ui.KeyDown)
	tt.Advance(100 * time.Millisecond)
	if a.search.sel.Peek() == "" {
		t.Fatal("Alt+Down did not move into the results")
	}
}
