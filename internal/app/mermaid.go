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

	"vsgo/internal/bg"
	"vsgo/internal/locales"
)

// mdChunk is one slice of a Markdown document: either Markdown
type mdChunk struct {
	text    string
	diagram bool
}

// splitMermaidChunksFor is splitMermaidChunks with the preview
func splitMermaidChunksFor(src string, render bool) []mdChunk {
	if render {
		return splitMermaidChunks(src)
	}
	return splitMermaidChunksGated(src, false)
}

// splitMermaidChunks splits src at mermaid fences. A fence is a
// line whose first non-space run (<= 3 leading spaces) is at least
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
func mermaidCacheKey(dark, preview bool, srcText string) string {
	return fmt.Sprintf("%t/%t/%x", dark, preview, sha256.Sum256([]byte(srcText)))
}

var errMermaidPending = errors.New("mermaid render pending")

// mermaidRender builds one cache entry off the UI thread; a test seam.
var mermaidRender = func(ctx context.Context, srcText string, dark bool) mermaidCacheEntry {
	res, err := pele.Render(ctx, srcText, pele.Options{})
	if err != nil {
		return mermaidCacheEntry{err: err}
	}
	decoded, derr := ui.DecodeImage([]byte(substitutePeleVars(res.SVG, dark)))
	switch {
	case derr != nil:
		return mermaidCacheEntry{err: fmt.Errorf("decode diagram: %w", derr)}
	case decoded == nil:
		return mermaidCacheEntry{err: errors.New("decode diagram: unsupported SVG")}
	default:
		return mermaidCacheEntry{src: decoded, width: res.Width, height: res.Height}
	}
}

func (a *App) previewVersion() *ui.Signal[int] {
	if a.previewVer == nil {
		a.previewVer = ui.NewSignal(0)
	}
	return a.previewVer
}

// mermaidImageSource returns the cached diagram, or errMermaidPending
// while a background render runs (cache clears wholesale past 64).
func (a *App) mermaidImageSource(srcText string) (ui.ImageSource, float64, float64, error) {
	dark := a.effectiveDark()
	const widthBucket = 640
	key := mermaidCacheKey(dark, a.effectivePreviewMermaid(), srcText) + fmt.Sprintf("/w%d", widthBucket)
	if a.mermaidCache == nil {
		a.mermaidCache = map[string]mermaidCacheEntry{}
	}
	if e, ok := a.mermaidCache[key]; ok {
		return e.src, e.width, e.height, e.err
	}
	if a.mermaidPending == nil {
		a.mermaidPending = map[string]bool{}
	}
	if a.mermaidPending[key] {
		return nil, 0, 0, errMermaidPending
	}
	a.mermaidPending[key] = true
	bundle := a.activeBundle
	ctx := a.gitCtx()
	bg.Go(func() {
		entry := mermaidRender(ctx, srcText, dark)
		a.postRun(func() {
			delete(a.mermaidPending, key)
			if !a.bundleIsActive(bundle) {
				return
			}
			if len(a.mermaidCache) >= 64 {
				a.mermaidCache = map[string]mermaidCacheEntry{}
			}
			a.mermaidCache[key] = entry
			a.previewVersion().Update(func(v int) int { return v + 1 })
		})
	})
	return nil, 0, 0, errMermaidPending
}

// mermaidDiagramView renders one Mermaid diagram in the Markdown preview,
// scoping previewVersion() reactivity to this diagram slot alone.
func (a *App) mermaidDiagramView(srcText string) {
	ui.Dynamic(func() {
		_ = a.previewVersion().Get()
		imgSrc, w, h, err := a.mermaidImageSource(srcText)
		if errors.Is(err, errMermaidPending) {
			ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(6),
				s.Background(colInputBG), s.Radius(radiusControl), ui.Animate(motionTheme)).Children(func() {
				ui.Text(strings.TrimSpace(srcText)).Style(s.FontSize(12), s.TextColor(colChromeText))
				ui.Text(locales.MarkdownRenderingDiagram()).Style(s.FontSize(11), s.TextColor(colChromeText))
			})
			return
		}
		if err != nil || imgSrc == nil {
			msg := locales.MermaidRenderFailed()
			if err != nil {
				msg = locales.MermaidError(err.Error())
			}
			ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(6),
				s.Background(colInputBG), s.Radius(radiusControl), ui.Animate(motionTheme)).Children(func() {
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
			s.Background(colInputBG), s.Radius(radiusControl), ui.Animate(motionTheme)).Children(func() {
			img := ui.Image(func() ui.ImageSource { return imgSrc }).Fit(ui.Contain)
			img.Label("Mermaid diagram").Style(s.Width(s.Fill), s.Height(float32(boxH)))
		})
	})
}
