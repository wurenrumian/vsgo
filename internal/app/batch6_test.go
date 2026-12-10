package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vsgo/internal/gitsvc"
)

// T-0033 follow-up / SCM: parseCommitStat lifts the header and the
// totals line out of the raw `git show --stat` text; per-file stat
// lines are dropped (the card lists those paths itself).
func TestParseCommitStat(t *testing.T) {
	text := "860d7a1 fix: picker card moved below the breadcrumb\n" +
		"Author: wurenrumian\n" +
		"Date:   2026-12-10\n" +
		"\n" +
		" internal/app/picker.go | 6 ++++--\n" +
		" 1 file changed, 4 insertions(+), 2 deletions(-)\n"
	info := parseCommitStat(text)
	if info.Short != "860d7a1" || info.Subject != "fix: picker card moved below the breadcrumb" {
		t.Errorf("head = %q %q", info.Short, info.Subject)
	}
	if info.Author != "wurenrumian" || info.Date != "2026-12-10" {
		t.Errorf("meta = %q %q", info.Author, info.Date)
	}
	if info.Summary != "1 file changed, 4 insertions(+), 2 deletions(-)" {
		t.Errorf("summary = %q", info.Summary)
	}
	if empty := parseCommitStat(""); empty.Subject != "" || empty.Summary != "" {
		t.Errorf("empty parse = %+v", empty)
	}
	// A stat block without a totals line (possible for empty
	// commits) leaves Summary empty, not garbage.
	noTotals := parseCommitStat("abc1234 empty commit\nAuthor: A\nDate:   2026-01-01\n")
	if noTotals.Summary != "" {
		t.Errorf("noTotals summary = %q, want empty", noTotals.Summary)
	}
	chip := func(b byte) string {
		s, _ := commitFileChip(gitsvc.CommitFile{Status: b})
		return s
	}
	if chip('A') != "A" || chip('M') != "M" || chip('D') != "D" || chip('R') != "R" || chip('C') != "R" {
		t.Errorf("chips wrong: A=%q M=%q D=%q R=%q C=%q", chip('A'), chip('M'), chip('D'), chip('R'), chip('C'))
	}
}

// Mermaid: splitMermaidChunks cuts the document at mermaid fences
// only; other fences (and mermaid-looking lines inside them) stay
// ordinary Markdown.
func TestSplitMermaidChunks(t *testing.T) {
	src := "# Title\n\n```go\nx := \"```mermaid\"\n```\n\n```mermaid\nflowchart LR\n  A --> B\n```\n\nmiddle\n\n~~~mermaid extra\nsequenceDiagram\n  A->>B: hi\n~~~\n\ntail\n"
	chunks := splitMermaidChunks(src)
	var diagrams []string
	for _, c := range chunks {
		if c.diagram {
			diagrams = append(diagrams, c.text)
		}
	}
	if len(diagrams) != 2 {
		t.Fatalf("diagrams = %d, want 2: %+v", len(diagrams), chunks)
	}
	if !strings.Contains(diagrams[0], "A --> B") || !strings.Contains(diagrams[1], "A->>B") {
		t.Errorf("diagram bodies = %q / %q", diagrams[0], diagrams[1])
	}
	joined := ""
	for _, c := range chunks {
		if !c.diagram {
			joined += c.text
		}
	}
	if !strings.Contains(joined, "# Title") || !strings.Contains(joined, "middle") || !strings.Contains(joined, "tail") || !strings.Contains(joined, "```go") {
		t.Errorf("text chunks lost content: %q", joined)
	}
	// Unterminated mermaid fence runs to EOF as one diagram.
	open := splitMermaidChunks("before\n\n```mermaid\nflowchart TD\n  A --> B\n")
	if len(open) != 2 || !open[1].diagram || !strings.Contains(open[1].text, "A --> B") {
		t.Errorf("unterminated = %+v", open)
	}
}

func TestSubstitutePeleVarsAndRender(t *testing.T) {
	svg := `<svg style="--_bg:var(--pele-bg,#fff);--_fg:var(--pele-fg,#1f1f1f)" fill="var(--_fg)"><rect fill="var(--pele-surface,#f3f3f3)"/><rect fill="var(--pele-series-3,#aa0000)"/></svg>`
	out := substitutePeleVars(svg, false)
	if strings.Contains(out, "var(--pele-") || strings.Contains(out, "var(--_") {
		t.Errorf("vars left after substitution: %s", out)
	}
	if !strings.Contains(out, "#ffffff") || !strings.Contains(out, "#333333") {
		t.Errorf("light palette missing: %s", out)
	}
	if !strings.Contains(out, "#aa0000") {
		t.Errorf("unknown series var should keep its fallback: %s", out)
	}
	dark := substitutePeleVars(svg, true)
	if !strings.Contains(dark, "#1e1e1e") || !strings.Contains(dark, "#cccccc") {
		t.Errorf("dark palette missing: %s", dark)
	}

	// Rendering goes through the Markdown preview (the production
	// path): one good diagram renders to a decoded image, the bad
	// one lands in the cache as an error and shows the source
	// fallback with Pele's message.
	a, tt := openTreeApp(t)
	dir := a.proj.T.RootAbs()
	md := "# Diagram\n\n```mermaid\nflowchart LR\n  A[Mermaid text] --> B[SVG]\n```\n\n```mermaid\nflowchart LR\n A -->\n```\n"
	if err := os.WriteFile(filepath.Join(dir, "diagrams.md"), []byte(md), 0o644); err != nil {
		t.Fatal(err)
	}
	a.openRel("diagrams.md", nil, false)
	a.mdPreview.Set(true)
	tt.Advance(300 * time.Millisecond)
	var rendered, failed int
	for _, e := range a.mermaidCache {
		if e.err != nil {
			failed++
		} else if e.src != nil && e.width > 0 && e.height > 0 {
			rendered++
		}
	}
	if rendered != 1 || failed != 1 {
		t.Fatalf("mermaid cache rendered=%d failed=%d, want 1/1 (cache=%+v)", rendered, failed, a.mermaidCache)
	}
	if !tt.HasText("Mermaid:") {
		t.Fatalf("parse-error fallback not shown; texts=%q", tt.Texts())
	}
}

// Project row: the toggle button carries the name (and the app
// icon), so activating it by its label — the whole row's hit area
// — folds/unfolds the subtree.
func TestProjectRowToggle(t *testing.T) {
	a, tt := openTreeApp(t)
	base := filepath.Base(a.proj.T.RootAbs())
	if !tt.HasText(base) {
		t.Fatalf("project name %q not rendered; texts=%q", base, tt.Texts())
	}
	was := a.treeRootOpen.Peek()
	if err := tt.Click("Toggle Project Folders"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(50 * time.Millisecond)
	if a.treeRootOpen.Peek() == was {
		t.Fatal("toggle button did not flip treeRootOpen")
	}
	if err := tt.Click("Toggle Project Folders"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(50 * time.Millisecond)
	if a.treeRootOpen.Peek() != was {
		t.Fatal("second toggle did not restore treeRootOpen")
	}
}

// SCM row actions: the + button on a Changes row stages exactly
// that file (and does not open its diff).
func TestSCMRowStageAction(t *testing.T) {
	skipIfShort(t)
	a, tt := openGitFixture(t)
	dir := a.proj.T.RootAbs()
	if err := writeFile(filepath.Join(dir, "main.go"), "package main\n\n// row action\n"); err != nil {
		t.Fatal(err)
	}
	a.refreshGit()
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		f, ok := st.Files["main.go"]
		return ok && f.Worktree == 'M'
	}) {
		t.Fatalf("main.go never became worktree-modified: %+v", a.gitState.status.Peek().Files)
	}
	if err := tt.Click("Source Control"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(150 * time.Millisecond)
	if err := tt.Click("Stage main.go"); err != nil {
		t.Fatalf("row stage button: %v (texts=%q)", err, tt.Texts())
	}
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		f, ok := st.Files["main.go"]
		return ok && f.Staged == 'M'
	}) {
		t.Fatalf("row Stage did not stage main.go: %+v", a.gitState.status.Peek().Files)
	}
	tt.Advance(100 * time.Millisecond)
	if got := a.gitState.diffRel.Peek(); got != "" {
		t.Fatalf("row button also opened the diff (%q), want no activation", got)
	}
}

// Binary preview: a known binary opens as a read-only placeholder
// doc and pane instead of an error or editable garbage.
func TestBinaryPreviewPane(t *testing.T) {
	a, tt := openTreeApp(t)
	dir := a.proj.T.RootAbs()
	if err := os.WriteFile(filepath.Join(dir, "bundle.zip"), []byte("PK\x03\x04\x00\x00\x01\x02\x03"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.openRel("bundle.zip", nil, false)
	tt.Advance(200 * time.Millisecond)
	d, ok := a.bufs.Get("bundle.zip")
	if !ok {
		t.Fatal("bundle.zip doc not open")
	}
	if !d.IsBinary || d.IsImage {
		t.Fatalf("IsBinary=%v IsImage=%v, want binary only", d.IsBinary, d.IsImage)
	}
	if !tt.HasText("Binary file") {
		t.Fatalf("binary pane not rendered; texts=%q", tt.Texts())
	}
}
