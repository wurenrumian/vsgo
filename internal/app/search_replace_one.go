package app

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/bg"
	"vsgo/internal/buffers"
	"vsgo/internal/locales"
)

// searchHitReplaceButton is the per-match Replace affordance.
func (a *App) searchHitReplaceButton(id string) {
	ui.Show(func() bool { return a.search.replace.Get() != "" }, func() {
		ui.Button(locales.DialogReplace()).Style(s.Height(18), s.Padding(0, 6), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
			s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
			s.FontSize(11), s.TextColor(colChromeMuted)).
			Tooltip(locales.SearchReplaceOneTooltip()).
			OnClick(func() { a.ReplaceSearchHit(id) })
	})
}

func compileReplaceForOptions(o searchOptions) (*regexp.Regexp, bool, error) {
	if o.Regex {
		re, err := compileReplaceRegex(o)
		return re, true, err
	}
	re, err := compileLiteralReplaceRegex(o)
	return re, false, err
}

// replaceFirstMatchInLine replaces only the first match in line.
func replaceFirstMatchInLine(line, with string, re *regexp.Regexp, expand bool) (string, bool) {
	if re == nil {
		return line, false
	}
	loc := re.FindStringSubmatchIndex(line)
	if loc == nil {
		return line, false
	}
	repl := with
	if expand {
		repl = string(re.ExpandString(nil, with, line, loc))
	}
	return line[:loc[0]] + repl + line[loc[1]:], true
}

// replacementPreviewLine returns line after replacing its first match.
func replacementPreviewLine(line, with string, opts searchOptions) (string, bool) {
	re, expand, err := compileReplaceForOptions(opts)
	if err != nil {
		return "", false
	}
	return replaceFirstMatchInLine(line, with, re, expand)
}

// replaceFirstMatchInClosedText replaces the first match on 1-based line only.
func replaceFirstMatchInClosedText(text string, line int, with string, re *regexp.Regexp, expand bool) (string, bool) {
	if line < 1 {
		return text, false
	}
	parts := strings.SplitAfter(text, "\n")
	if line > len(parts) {
		return text, false
	}
	chunk := parts[line-1]
	ending := ""
	core := chunk
	switch {
	case strings.HasSuffix(core, "\r\n"):
		ending, core = "\r\n", core[:len(core)-2]
	case strings.HasSuffix(core, "\n"):
		ending, core = "\n", core[:len(core)-1]
	case strings.HasSuffix(core, "\r"):
		ending, core = "\r", core[:len(core)-1]
	}
	newCore, ok := replaceFirstMatchInLine(core, with, re, expand)
	if !ok {
		return text, false
	}
	parts[line-1] = newCore + ending
	return strings.Join(parts, ""), true
}

func replaceOneMatchInClosedFile(ctx context.Context, t interface {
	Read(context.Context, string) ([]byte, error)
	Write(context.Context, string, []byte) error
}, rel string, line int, with string, re *regexp.Regexp, expand bool) (int, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	data, err := t.Read(ctx, rel)
	if err != nil {
		return 0, fmt.Errorf("replace: %s: %w", rel, err)
	}
	if int64(len(data)) > buffers.MaxOpenSize {
		return 0, fmt.Errorf("replace: %s: file too large", rel)
	}
	text, meta, okDec := buffers.DecodeText(data)
	if !okDec {
		return 0, fmt.Errorf("replace: %s: cannot decode file encoding", rel)
	}
	newText, ok := replaceFirstMatchInClosedText(text, line, with, re, expand)
	if !ok {
		return 0, nil
	}
	if err := t.Write(ctx, rel, buffers.EncodeText(newText, meta)); err != nil {
		return 0, fmt.Errorf("replace: %s: %w", rel, err)
	}
	return 1, nil
}

// ReplaceSearchHit replaces exactly the first match on hit id's line.
func (a *App) ReplaceSearchHit(id string) {
	if a == nil || a.search == nil || id == "" {
		if a != nil {
			a.toldReplaced(0, 0)
		}
		return
	}
	q := strings.TrimSpace(a.search.query.Peek())
	with := a.search.replace.Peek()
	var hit *searchHit
	for _, h := range a.search.results.Peek() {
		if h.ID == id {
			hit = &h
			break
		}
	}
	if hit == nil || q == "" || a.proj == nil {
		a.toldReplaced(0, 0)
		return
	}
	opts := a.searchOptions()
	opts.Query = q
	re, expand, err := compileReplaceForOptions(opts)
	if err != nil {
		a.toastError(locales.ToastReplaceInvalidRegex(err.Error()))
		return
	}
	if d, ok := a.bufs.Get(hit.Rel); ok {
		if d.Truncated || d.IsImage || d.IsBinary || d.External() || (d.State != nil && d.State.ReadOnly) {
			a.toldReplaced(0, 0)
			return
		}
		idx := hit.Line - 1
		if idx < 0 || d.Buffer == nil || idx >= d.Buffer.LineCount() {
			a.toldReplaced(0, 1)
			return
		}
		core := strings.TrimSuffix(d.Buffer.Line(idx), "\r")
		newCore, replaced := replaceFirstMatchInLine(core, with, re, expand)
		if !replaced {
			a.toldReplaced(0, 1)
			return
		}
		start := d.Buffer.Offset(editor.Pos{Line: idx, Col: 0})
		d.Buffer.Edit(editor.Edit{Start: start, End: start + len(core), Text: newCore})
		a.pinEditedPreview(d)
		a.toldReplaced(1, 1)
		a.refreshGitSoon()
		a.scheduleSearch()
		return
	}
	t, bundle := a.proj.T, a.activeBundle
	ctx := a.gitCtx()
	rel, line := hit.Rel, hit.Line
	bg.Go(func() {
		n, rerr := replaceOneMatchInClosedFile(ctx, t, rel, line, with, re, expand)
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			if rerr != nil {
				a.toastError(rerr.Error())
				return
			}
			a.toldReplaced(n, 1)
			a.refreshGitSoon()
			a.scheduleSearch()
		})
	})
}
