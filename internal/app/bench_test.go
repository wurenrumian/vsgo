package app

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// Benchmark scales (T-0023). Kept in one place so a number in a
// report can be traced to its input size.
const (
	benchPickerItems    = 1000 // synthetic quick-pick candidates
	benchSearchLines    = 2000 // lines in the "dirty buffer" text
	benchProblemFiles   = 50   // files in the problems-panel input
	benchProblemPerFile = 20   // diagnostics per file (1000 total)
	benchRecentProjects = 8    // recents in the round-trip settings
)

// BenchmarkPickerFilter1000 measures the quick-pick fuzzy filter.
// Input: 1000 synthetic paths internal/pkgNN/featureMM/fileKK.go
// (i mod 100 / mod 20 / raw i). Query "pkg99file" is a subsequence
// hit only for the ~10 pkg99 paths; the other ~990 are misses that
// still pay the full fuzzyScore scan — the realistic typing case.
func BenchmarkPickerFilter1000(b *testing.B) {
	items := make([]pickItem, benchPickerItems)
	for i := range items {
		rel := fmt.Sprintf("internal/pkg%02d/feature%02d/file%04d.go", i%100, i%20, i)
		items[i] = pickItem{ID: rel, Title: rel, Rel: rel, File: true}
	}
	var sink []pickItem
	b.ReportAllocs()
	for b.Loop() {
		sink = filterPickItems(items, "pkg99file")
	}
	_ = sink
}

// BenchmarkSearchMatcherDirtyBuffer measures the in-memory matcher
// behind dirty-buffer search (matchBufferContent + searchMatcher.find,
// the same surface dirtySearchData uses; rg covers closed files).
// Input: a 2000-line document, ~60 chars/line, "NeedleToken" on
// every 10th line (~10% hit lines). Sub-benches split the literal
// paths production actually takes: case-insensitive (default) pays
// the rune-folding scan, case-sensitive takes strings.Index.
func BenchmarkSearchMatcherDirtyBuffer(b *testing.B) {
	filler := "func handleRequest(ctx context.Context, req *Request) error { return nil }"
	var sb strings.Builder
	for i := range benchSearchLines {
		if i%10 == 0 {
			fmt.Fprintf(&sb, "value := computeNeedleToken(%d) // token\n", i)
		} else {
			sb.WriteString(filler)
			sb.WriteByte('\n')
		}
	}
	text := sb.String()

	for _, tc := range []struct {
		name string
		opts searchOptions
	}{
		{"LiteralCaseInsensitive", searchOptions{Query: "NeedleToken"}},
		{"LiteralCaseSensitive", searchOptions{Query: "NeedleToken", MatchCase: true}},
		{"Regex", searchOptions{Query: `NeedleT\w+`, Regex: true}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			m, err := newSearchMatcher(tc.opts)
			if err != nil {
				b.Fatal(err)
			}
			var sink []searchHit
			b.ReportAllocs()
			for b.Loop() {
				sink = matchBufferContent("dirty.go", text, m, searchMaxHits)
			}
			_ = sink
		})
	}
}

// BenchmarkSettingsRoundTrip measures load+save of a representative
// Settings (8 recents — the recordRecent cap — plus a few sessions)
// through the real atomic file path: temp file + rename in the same
// directory, so this includes the write syscall cost. The file
// lives in a throwaway temp dir created once outside the loop.
func BenchmarkSettingsRoundTrip(b *testing.B) {
	path := filepath.Join(b.TempDir(), "settings.json")
	s := defaultSettings()
	s.ThemeMode = "dark"
	for i := range benchRecentProjects {
		s.Recent = append(s.Recent, RecentProject{
			Kind: "local", Path: fmt.Sprintf("/work/proj%02d", i), LastOpened: int64(i),
		})
	}
	s.Sessions = map[string]Session{
		"local|/work/proj00": {OpenFiles: []string{"a.go", "b.go"}, Active: "a.go"},
	}
	if err := saveSettingsFile(path, s); err != nil {
		b.Fatal(err)
	}
	var sink Settings
	b.ReportAllocs()
	for b.Loop() {
		if err := saveSettingsFile(path, s); err != nil {
			b.Fatal(err)
		}
		sink = loadSettings(path)
	}
	_ = sink
}

// BenchmarkProblemRows measures problems-panel row building:
// buildProblemRows over 50 files × 20 diagnostics = 1000 items,
// then problemRowLabel per row (the text the panel actually shows).
// Diagnostics arrive pre-sorted as problemGroups would deliver
// them, so this isolates the flatten+label cost, not LSP plumbing.
func BenchmarkProblemRows(b *testing.B) {
	groups := make([]problemGroup, benchProblemFiles)
	for f := range groups {
		rel := fmt.Sprintf("src/pkg%02d/file%02d.go", f%10, f)
		g := problemGroup{Rel: rel}
		for d := range benchProblemPerFile {
			sev := editor.SeverityWarning
			if d%5 == 0 {
				sev = editor.SeverityError
			}
			g.Items = append(g.Items, problemItem{
				Rel:  rel,
				Pos:  editor.Pos{Line: d, Col: 2 * d},
				Diag: editor.Diagnostic{Start: 100*d + f, End: 100*d + f + 3, Message: "undefined: Name", Source: "gopls", Severity: sev},
			})
		}
		groups[f] = g
	}
	var sink []problemRow
	n := 0
	b.ReportAllocs()
	for b.Loop() {
		rows := buildProblemRows(groups)
		n = 0
		for _, r := range rows {
			n += len(problemRowLabel(r))
		}
		sink = rows
	}
	_ = sink
	_ = n
}

// BenchmarkAppStartupFirstFrame measures empty-App startup to the
// first painted frame: New() + tester window creation (which lays
// out and paints frame one, like existing tests' NewTester+Advance)
// + one Advance. No project is opened, so this is the floor cost
// of showing the shell. Settings are disabled by the test harness
// (runningUnderTest), matching other app tests.
func BenchmarkAppStartupFirstFrame(b *testing.B) {
	n := 0
	b.ReportAllocs()
	for b.Loop() {
		tt := ui.NewTester(New().View, 1280, 800)
		tt.Advance(16 * time.Millisecond)
		n = len(tt.Texts())
	}
	_ = n
}

// TestStartupBudget is a deliberately loose order-of-magnitude
// guard (<2s vs a locally observed first frame in the tens of ms),
// NOT a performance gate: CI machines jitter far more than that on
// a loaded runner, so a tighter bound would flake without meaning.
// If this ever trips, read the number first (BenchmarkAppStartup-
// FirstFrame) and only then discuss tightening — do not just raise
// it blindly. One warm-up frame runs first so one-time framework
// init (text system etc.) does not dominate the timed frame.
func TestStartupBudget(t *testing.T) {
	tt0 := ui.NewTester(New().View, 1280, 800)
	tt0.Advance(16 * time.Millisecond)

	start := time.Now()
	tt := ui.NewTester(New().View, 1280, 800)
	tt.Advance(16 * time.Millisecond)
	elapsed := time.Since(start)
	if !tt.HasText("Open Folder…") {
		t.Fatalf("first frame missing toolbar; texts %q", tt.Texts())
	}
	const startupBudget = 2 * time.Second
	if elapsed > startupBudget {
		t.Fatalf("startup to first frame took %v, budget %v (loose CI guard — investigate the number before raising)", elapsed, startupBudget)
	}
	t.Logf("startup to first frame: %v (budget %v)", elapsed, startupBudget)
}

// TestSetThemeModeStartupOverride covers main's -theme flag path:
// valid values set the signal, invalid ones leave New's resolution
// (env/settings) untouched.
func TestSetThemeModeStartupOverride(t *testing.T) {
	a := New()
	a.SetThemeMode("Dark")
	if got := a.themeMode.Peek(); got != "dark" {
		t.Fatalf("themeMode = %q, want dark", got)
	}
	for _, bad := range []string{"bogus", ""} {
		a.SetThemeMode(bad)
		if got := a.themeMode.Peek(); got != "dark" {
			t.Fatalf("override %q changed themeMode to %q, want dark kept", bad, got)
		}
	}
}
