package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"regexp"
	"strings"

	pele "github.com/Broderick-Westrope/pele-go"
	_ "github.com/Broderick-Westrope/pele-go/all" // register every diagram type
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Mermaid diagrams in Markdown previews render through pele-go, a
// pure-Go port of Obsidian's Pele (github.com/obsidianmd/pele):
// Mermaid source in, themed SVG out, no cgo and no JS runtime.
// The framework's Markdown view has no code-block hook, so the
// preview splits the document at ```mermaid fences (see
// splitMermaidChunks): text segments keep the stock renderer and
// diagram segments render here in place.

// mdChunk is one slice of a Markdown document: either Markdown
// source (diagram=false) or one mermaid fence's body.
type mdChunk struct {
	text    string
	diagram bool
}

// splitMermaidChunksFor is splitMermaidChunks with the preview
// switch applied: when render is false a mermaid fence is copied
// verbatim like any ordinary code fence (fence lines included), so
// the stock Markdown renderer shows it as a code block.
func splitMermaidChunksFor(src string, render bool) []mdChunk {
	if render {
		return splitMermaidChunks(src)
	}
	return splitMermaidChunksGated(src, false)
}

// splitMermaidChunks splits src at mermaid fences. A fence is a
// line whose first non-space run (<= 3 leading spaces) is at least
// three backticks or tildes; the info string's first word decides
// (case-insensitive "mermaid"). Fences of other languages are
// copied verbatim, including any mermaid-looking lines inside
// them, so code samples are never mistaken for diagrams. An
// unterminated mermaid fence runs to EOF (the renderer then shows
// its parse error, which is the honest preview).
func splitMermaidChunks(src string) []mdChunk { return splitMermaidChunksGated(src, true) }

func splitMermaidChunksGated(src string, renderMermaid bool) []mdChunk {
	fence := func(ln string) (marker byte, n int, info string, ok bool) {
		t := strings.TrimLeft(ln, " ")
		if len(ln)-len(t) > 3 || len(t) < 3 {
			return 0, 0, "", false
		}
		if t[0] != '`' && t[0] != '~' {
			return 0, 0, "", false
		}
		for n < len(t) && t[n] == t[0] {
			n++
		}
		if n < 3 {
			return 0, 0, "", false
		}
		return t[0], n, strings.TrimSpace(t[n:]), true
	}
	isClose := func(ln string, marker byte, n int) bool {
		m2, n2, rest, ok2 := fence(ln)
		return ok2 && m2 == marker && n2 >= n && strings.TrimSpace(rest) == ""
	}

	var chunks []mdChunk
	var text strings.Builder
	flush := func() {
		if text.Len() > 0 {
			chunks = append(chunks, mdChunk{text: text.String()})
			text.Reset()
		}
	}
	lines := strings.Split(src, "\n")
	for i := 0; i < len(lines); {
		marker, n, info, isFence := fence(lines[i])
		if !isFence {
			text.WriteString(lines[i] + "\n")
			i++
			continue
		}
		word := info
		if sp := strings.IndexAny(word, " \t"); sp >= 0 {
			word = word[:sp]
		}
		if !strings.EqualFold(word, "mermaid") || !renderMermaid {
			// Ordinary code fence: copy the opening line, then
			// lines through its close.
			text.WriteString(lines[i] + "\n")
			i++
			for i < len(lines) {
				text.WriteString(lines[i] + "\n")
				closed := isClose(lines[i], marker, n)
				i++
				if closed {
					break
				}
			}
			continue
		}
		flush()
		i++
		var body []string
		for i < len(lines) && !isClose(lines[i], marker, n) {
			body = append(body, lines[i])
			i++
		}
		if i < len(lines) {
			i++ // consume the closing fence
		}
		chunks = append(chunks, mdChunk{text: strings.Join(body, "\n"), diagram: true})
	}
	flush()
	return chunks
}

type mermaidCacheEntry struct {
	src    ui.ImageSource
	width  float64
	height float64
	err    error
}

// peleThemeVars maps Pele CSS variables onto the VSGO palettes
// (theme.go's LightDark pairs, as hex).
func peleThemeVars(dark bool) map[string]string {
	if dark {
		return map[string]string{
			"bg": "#1e1e1e", "fg": "#cccccc", "muted": "#8b8b8b",
			"line": "#cccccc", "surface": "#252526", "surface-alt": "#3c3c3c",
			"border": "#454545", "accent": "#4c7da8",
		}
	}
	return map[string]string{
		"bg": "#ffffff", "fg": "#333333", "muted": "#767676",
		"line": "#333333", "surface": "#f3f3f3", "surface-alt": "#e5e5e5",
		"border": "#d4d4d4", "accent": "#3d6fa8",
	}
}

var (
	peleVarRe   = regexp.MustCompile(`var\(--pele-([a-z0-9-]+)(?:,\s*([^)]*))?\)`)
	peleAliasRe = regexp.MustCompile(`var\(--_([a-z]+)\)`)
)

// substitutePeleVars resolves Pele's CSS variables to literal hex
// for the framework's SVG decoder, which does not evaluate var():
// known --pele-* names take the palette above, anything else
// (series palettes, fonts, radius) keeps its own fallback, and
// Pele's internal --_bg/--_fg/... aliases resolve to the same
// values. Under a browser this would be exactly what the CSS
// variables would compute.
func substitutePeleVars(svg string, dark bool) string {
	vars := peleThemeVars(dark)
	aliases := map[string]string{
		"bg": vars["bg"], "fg": vars["fg"], "m": vars["muted"],
		"l": vars["line"], "s": vars["surface"], "a": vars["surface-alt"],
		"b": vars["border"], "c": vars["accent"],
		"r": "4px", "fm": "monospace",
	}
	svg = peleVarRe.ReplaceAllStringFunc(svg, func(m string) string {
		parts := peleVarRe.FindStringSubmatch(m)
		if hex, ok := vars[parts[1]]; ok {
			return hex
		}
		if len(parts) > 2 && strings.TrimSpace(parts[2]) != "" {
			return strings.TrimSpace(parts[2])
		}
		return m
	})
	return peleAliasRe.ReplaceAllStringFunc(svg, func(m string) string {
		parts := peleAliasRe.FindStringSubmatch(m)
		if v, ok := aliases[parts[1]]; ok {
			return v
		}
		return m
	})
}

// mermaidCacheKey keys the render cache by theme and preview switch
// state (plus source hash), so toggling previewMermaid cannot serve
// an entry rendered under the other state.
func mermaidCacheKey(dark, preview bool, srcText string) string {
	return fmt.Sprintf("%t/%t/%x", dark, preview, sha256.Sum256([]byte(srcText)))
}

// mermaidImageSource renders one diagram (cached by source+theme+switch;
// the cache clears wholesale past 64 diagrams rather than growing
// without bound across a long session). The returned error is
// Pele's parse error or a decode failure; the view falls back to
// showing the source in that case.
func (a *App) mermaidImageSource(srcText string) (ui.ImageSource, float64, float64, error) {
	dark := a.effectiveDark()
	// Width bucket: the preview column is fixed (~640px), so one
	// bucket suffices today; keying it keeps a future resizable
	// preview from serving a render sized for another width.
	const widthBucket = 640
	key := mermaidCacheKey(dark, a.effectivePreviewMermaid(), srcText) + fmt.Sprintf("/w%d", widthBucket)
	if a.mermaidCache == nil {
		a.mermaidCache = map[string]mermaidCacheEntry{}
	}
	if e, ok := a.mermaidCache[key]; ok {
		return e.src, e.width, e.height, e.err
	}
	var entry mermaidCacheEntry
	res, err := pele.Render(context.Background(), srcText, pele.Options{})
	switch {
	case err != nil:
		entry.err = err
	default:
		decoded, derr := ui.DecodeImage([]byte(substitutePeleVars(res.SVG, dark)))
		switch {
		case derr != nil:
			entry.err = fmt.Errorf("decode diagram: %w", derr)
		case decoded == nil:
			entry.err = errors.New("decode diagram: unsupported SVG")
		default:
			entry.src, entry.width, entry.height = decoded, res.Width, res.Height
		}
	}
	// Bounded: never exceed 64 entries — clear wholesale before
	// inserting a 65th distinct diagram rather than drifting past.
	if len(a.mermaidCache) >= 64 {
		a.mermaidCache = map[string]mermaidCacheEntry{}
	}
	a.mermaidCache[key] = entry
	return entry.src, entry.width, entry.height, entry.err
}

// mermaidDiagramView is one rendered diagram in the Markdown
// preview: the SVG image at its aspect (height estimated for a
// ~640px column, clamped), or the diagram source plus Pele's
// error when it does not parse.
func (a *App) mermaidDiagramView(srcText string) {
	imgSrc, w, h, err := a.mermaidImageSource(srcText)
	if err != nil || imgSrc == nil {
		msg := "Mermaid diagram failed to render."
		if err != nil {
			msg = "Mermaid: " + err.Error()
		}
		ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(6),
			s.Background(colInputBG), s.Radius(radiusControl)).Children(func() {
			ui.Text(strings.TrimSpace(srcText)).Style(s.FontSize(12), s.TextColor(colChromeText))
			ui.Text(msg).Style(s.FontSize(11), s.TextColor(colError))
		})
		return
	}
	boxH := 160.0
	if w > 0 {
		boxH = 640 * h / w
		if boxH < 90 {
			boxH = 90
		}
		if boxH > 560 {
			boxH = 560
		}
	}
	ui.Column().Style(s.Width(s.Fill), s.Padding(12),
		s.Background(colInputBG), s.Radius(radiusControl)).Children(func() {
		img := ui.Image(func() ui.ImageSource { return imgSrc }).Fit(ui.Contain)
		img.Label("Mermaid diagram").Style(s.Width(s.Fill), s.Height(float32(boxH)))
	})
}
