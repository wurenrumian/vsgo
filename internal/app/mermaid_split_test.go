package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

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
	countCache := func() {
		rendered, failed = 0, 0
		for _, e := range a.mermaidCache {
			if e.err != nil {
				failed++
			} else if e.src != nil && e.width > 0 && e.height > 0 {
				rendered++
			}
		}
	}
	if !pollWall(tt, 15*time.Second, func() bool {
		countCache()
		return rendered == 1 && failed == 1
	}) {
		countCache()
		t.Fatalf("mermaid cache rendered=%d failed=%d, want 1/1 (cache=%+v)", rendered, failed, a.mermaidCache)
	}
	if !tt.HasText("Mermaid:") {
		t.Fatalf("parse-error fallback not shown; texts=%q", tt.Texts())
	}
}
