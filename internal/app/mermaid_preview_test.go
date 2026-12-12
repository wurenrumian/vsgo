package app

import (
	"strings"
	"testing"
)

// previewMermaid gate: the same sample splits into a diagram chunk
// when rendering is on and into verbatim text (fences included, so
// the stock Markdown view shows a code block) when it is off.
func TestMermaidPreviewGateChunks(t *testing.T) {
	src := "# T\n\n```mermaid\nflowchart LR\n  A --> B\n```\n\nafter\n"
	on := splitMermaidChunksFor(src, true)
	var sawDiagram bool
	for _, c := range on {
		sawDiagram = sawDiagram || c.diagram
	}
	if !sawDiagram {
		t.Fatalf("render=true chunks have no diagram chunk: %+v", on)
	}
	off := splitMermaidChunksFor(src, false)
	var text strings.Builder
	for _, c := range off {
		if c.diagram {
			t.Fatalf("render=false chunks contain a diagram chunk: %+v", off)
		}
		text.WriteString(c.text)
	}
	for _, want := range []string{"```mermaid", "flowchart LR", "A --> B", "```", "after"} {
		if !strings.Contains(text.String(), want) {
			t.Errorf("render=false text missing %q in %q", want, text.String())
		}
	}
	// The legacy entry point keeps rendering on.
	if got := splitMermaidChunks(src); !got[1].diagram {
		t.Fatalf("splitMermaidChunks = %+v, want diagram chunk second", got)
	}
}

// The render cache key carries the switch state, so toggling the
// setting off and back on cannot serve a stale entry under the
// other state's key.
func TestMermaidCacheKeyIncludesPreviewSwitch(t *testing.T) {
	src := "flowchart LR\n  A --> B\n"
	on := mermaidCacheKey(false, true, src)
	off := mermaidCacheKey(false, false, src)
	if on == off {
		t.Fatalf("cache key ignores the preview switch: %q", on)
	}
	if mermaidCacheKey(false, true, src) != on {
		t.Fatal("cache key not stable for same inputs")
	}
	if mermaidCacheKey(true, true, src) == on {
		t.Fatal("cache key ignores theme")
	}
	if mermaidCacheKey(false, true, src+"x") == on {
		t.Fatal("cache key ignores source")
	}
}
