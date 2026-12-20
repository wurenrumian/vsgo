package app

import (
	"testing"
	"time"
	"unicode"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/transport"
)

func fuzzyScoreReference(text, query string) (int, bool) {
	tr := []rune(text)
	qr := []rune(query)
	if len(qr) == 0 {
		return 0, true
	}
	score := 0
	ti := 0
	prev := -2
	for _, q := range qr {
		ql := unicode.ToLower(q)
		found := false
		for ti < len(tr) {
			c := tr[ti]
			if unicode.ToLower(c) == ql {
				pts := 1
				switch {
				case ti == 0:
					pts += 8
				case ti == prev+1:
					pts += 5
				case isBoundary(tr[ti-1], c):
					pts += 4
				}
				if c == q {
					pts++
				}
				score += pts*16 - ti
				prev = ti
				ti++
				found = true
				break
			}
			ti++
		}
		if !found {
			return 0, false
		}
	}
	score -= len(tr) - len(qr)
	return score, true
}

func TestFuzzyScoreMatchesReference(t *testing.T) {
	cases := [][2]string{
		{"src/components/Button.tsx", "btn"},
		{"src/components/Button.tsx", "BTN"},
		{"internal/AppState.go", "as"},
		{"日本語のファイル.go", "ファ"},
		{"αβγδ", "ΒΔ"},
		{"mixed café path", "CAF"},
		{"abc", "abcd"},
		{"", ""},
		{"x", ""},
	}
	for _, tc := range cases {
		gs, gok := fuzzyScore(tc[0], tc[1])
		rs, rok := fuzzyScoreReference(tc[0], tc[1])
		if gs != rs || gok != rok {
			t.Errorf("fuzzyScore(%q, %q) = %d/%v, want %d/%v", tc[0], tc[1], gs, gok, rs, rok)
		}
	}
}

func TestFuzzyScore(t *testing.T) {
	if _, ok := fuzzyScore("src/components/Button.tsx", "btn"); !ok {
		t.Error("btn should match Button.tsx path")
	}
	if _, ok := fuzzyScore("src/main.go", "xyz"); ok {
		t.Error("xyz should not match")
	}
	better, _ := fuzzyScore("main.go", "mg")
	worse, _ := fuzzyScore("very/long/path/to/main.go", "mg")
	if better <= worse {
		t.Errorf("short path should score higher: %d vs %d", better, worse)
	}
	items := filterPickItems([]pickItem{
		{ID: "a", Title: "src/alpha.go", Rel: "src/alpha.go"},
		{ID: "b", Title: "beta.go", Rel: "beta.go"},
	}, "alp")
	if len(items) != 1 || items[0].Rel != "src/alpha.go" {
		t.Errorf("filter = %+v", items)
	}
}

func TestPickerOpensAndFiltersFiles(t *testing.T) {
	dir := writeFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1100, 750)
	tt.Advance(100 * time.Millisecond)

	a.openFilesPicker()
	// The candidate goroutine (bg-counted) runs in real time while the
	// tester clock is virtual; poll until its Post lands.
	if !pollUntil(tt, func() bool { return a.fileCandsVer.Peek() > 0 }) {
		t.Fatalf("candidates never arrived; fileCands=%v", a.fileCands)
	}
	tt.Advance(100 * time.Millisecond)
	tt.Type("mai")
	tt.Advance(100 * time.Millisecond)

	items := a.pickerItems.Peek()
	if len(items) == 0 {
		t.Fatalf("picker items empty; query=%q texts=%q", a.pickerQuery.Peek(), tt.Texts())
	}
	if items[0].Rel != "main.go" {
		t.Errorf("first item = %+v, want main.go (query typed: %q)", items[0], a.pickerQuery.Peek())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("signals read once, outside any binding, at %v", u)
	}
}

// The quick-pick is an overlay (VS Code floats it over the editor):
// opening it must not move or shrink the editor underneath.
func TestPickerOverlayDoesNotMoveEditor(t *testing.T) {
	a, tt := openTreeApp(t)
	a.openRel("src/sub/deep.go", nil, false)
	tt.Advance(200 * time.Millisecond)
	before := a.editorEl.Bounds()
	if before.H == 0 {
		t.Fatalf("editor bounds empty before picker: %+v", before)
	}

	a.openFilesPicker()
	tt.Advance(200 * time.Millisecond)
	if !a.pickerOpen.Peek() {
		t.Fatal("picker did not open")
	}
	after := a.editorEl.Bounds()
	if after.Y != before.Y || after.H != before.H || after.X != before.X || after.W != before.W {
		t.Fatalf("editor moved when picker opened: before %+v after %+v", before, after)
	}
}

// Picker loading state: while candidates are in flight the empty
// area reads Loading…; once loaded-empty it reads No matching….
func TestPickerLoadingState(t *testing.T) {
	a, tt := openTreeApp(t)
	a.pickerMode.Set("files")
	a.pickerQuery.Set("")
	a.fileCands = nil
	a.pickerOpen.Set(true)
	gen := a.beginPickerLoad()
	tt.Advance(150 * time.Millisecond)
	if !a.pickerShowLoading() {
		t.Fatal("pickerShowLoading = false while load in flight")
	}
	if !tt.HasText("Loading…") {
		t.Fatalf("Loading… missing; texts=%q", tt.Texts())
	}
	if tt.HasText("No matching files") {
		t.Fatalf("empty text shown while loading; texts=%q", tt.Texts())
	}

	a.endPickerLoad(gen)
	tt.Advance(150 * time.Millisecond)
	if a.pickerShowLoading() {
		t.Fatal("still loading after endPickerLoad")
	}
	if !tt.HasText("No matching files") {
		t.Fatalf("loaded-empty text missing; texts=%q", tt.Texts())
	}
}
