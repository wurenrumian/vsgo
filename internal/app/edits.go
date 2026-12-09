package app

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
	"vsgo/internal/lsp"
)

// applyEdits applies WorkspaceEdit-style edits (format, rename) to the
// open buffers, one undo step per file. Must run on the UI thread.
func (a *App) applyEdits(edits []lsp.Edit) {
	byURI := map[string][]lsp.Edit{}
	var order []string
	for _, e := range edits {
		if _, seen := byURI[e.URI]; !seen {
			order = append(order, e.URI)
		}
		byURI[e.URI] = append(byURI[e.URI], e)
	}
	for _, uri := range order {
		rel, ok := a.proj.T.URIToRel(uri)
		if !ok {
			continue
		}
		d := a.openRel(rel, nil, false)
		if d == nil {
			continue
		}
		snap := d.Snapshot()
		type ranged struct {
			start, end int
			text       string
		}
		var rs []ranged
		for _, e := range byURI[uri] {
			rs = append(rs, ranged{
				start: lsp.OffsetForPosition(snap, e.StartLine, e.StartChar, e.Encoding),
				end:   lsp.OffsetForPosition(snap, e.EndLine, e.EndChar, e.Encoding),
				text:  e.NewText,
			})
		}
		// Descending order keeps earlier offsets valid while editing.
		sort.Slice(rs, func(i, j int) bool { return rs[i].start > rs[j].start })
		d.Buffer.Transact(func() {
			for _, r := range rs {
				d.Buffer.Edit(editor.Edit{Start: r.start, End: r.end, Text: r.text})
			}
		})
	}
}

// FormatActive formats the active document (Shift+Alt+F in VS Code).
func (a *App) FormatActive() {
	d := a.activeDoc()
	if d == nil {
		return
	}
	uri := d.URI()
	ctx := a.lspCtx
	tabSize := 4
	if d.State.TabSize > 0 {
		tabSize = d.State.TabSize
	}
	go func() {
		edits, err := a.lspm.Format(ctx, uri, tabSize, true)
		a.postRun(func() {
			if err != nil {
				a.toastMsg("format: " + err.Error())
				return
			}
			if len(edits) == 0 {
				a.toastMsg("no formatting changes")
				return
			}
			a.applyEdits(edits)
		})
	}()
}

// wordAtCursor returns the identifier-ish word at the active caret.
func wordAtCursor(d *buffers.Doc) string {
	snap := d.Snapshot()
	text := snap.String()
	off := d.State.Cursor()
	if off > len(text) {
		off = len(text)
	}
	isWord := func(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }
	start := off
	for start > 0 {
		r, size := lastRuneOf(text[:start])
		if !isWord(r) {
			break
		}
		start -= size
	}
	end := off
	for end < len(text) {
		r, size := firstRuneOf(text[end:])
		if !isWord(r) {
			break
		}
		end += size
	}
	return text[start:end]
}

func firstRuneOf(s string) (rune, int) {
	for _, r := range s {
		return r, len(string(r))
	}
	return 0, 0
}

func lastRuneOf(s string) (rune, int) {
	if s == "" {
		return 0, 0
	}
	start := len(s) - 4
	if start < 0 {
		start = 0
	}
	last := start
	for i := range s[start:] {
		last = start + i
	}
	r := []rune(s[last:])[0]
	return r, len(s) - last
}

// BeginRename opens the F2 rename panel for the word at the caret.
func (a *App) BeginRename() {
	d := a.activeDoc()
	if d == nil {
		return
	}
	a.renameDoc = d
	a.renameOff = d.State.Cursor()
	a.renameInput.Set(wordAtCursor(d))
	a.renameOpen.Set(true)
}

// ApplyRenamePanel runs the rename with the panel's input.
func (a *App) ApplyRenamePanel() {
	name := strings.TrimSpace(a.renameInput.Peek())
	doc := a.renameDoc
	a.renameOpen.Set(false)
	if name == "" || doc == nil {
		return
	}
	ctx := a.lspCtx
	uri, off := doc.URI(), a.renameOff
	go func() {
		edits, err := a.lspm.Rename(ctx, uri, off, name)
		a.postRun(func() {
			if err != nil {
				a.toastMsg("rename: " + err.Error())
				return
			}
			a.applyEdits(edits)
		})
	}()
}

// OpenOutline shows document symbols in the locations picker (Ctrl+Shift+O).
func (a *App) OpenOutline() {
	d := a.activeDoc()
	if d == nil {
		return
	}
	ctx := a.lspCtx
	uri := d.URI()
	go func() {
		syms, err := a.lspm.DocumentSymbols(ctx, uri)
		a.postRun(func() {
			if err != nil {
				a.toastMsg("outline: " + err.Error())
				return
			}
			if len(syms) == 0 {
				a.toastMsg("no symbols in this file")
				return
			}
			items := make([]pickItem, 0, len(syms))
			for _, sy := range syms {
				loc := lsp.Location{URI: uri, Line: sy.Line, Character: sy.Character, Encoding: sy.Encoding}
				indent := strings.Repeat("  ", sy.Depth)
				items = append(items, pickItem{
					ID:    fmt.Sprintf("sym-%s-%d-%d", sy.Name, sy.Line, sy.Character),
					Title: indent + sy.Name,
					Sub:   fmt.Sprintf("Ln %d", sy.Line+1),
					Rel:   d.Rel,
					Loc:   &loc,
				})
			}
			a.locItems = items
			a.pickerMode.Set("locations")
			a.pickerQuery.Set("")
			a.pickerOpen.Set(true)
			a.focusPickerInput()
		})
	}()
}

// searchHit is one rg result row.
type searchHit struct {
	ID   string
	Rel  string
	Line int // 1-based
	Text string
}

// searchRow is one row of the grouped results: a file header
// (Header, Count matches) or one match line.
type searchRow struct {
	ID     string
	Rel    string
	Line   int // 1-based, matches only
	Text   string
	Header bool
	Count  int
}

// buildSearchRows groups hits by file, in result order, with a
// collapsible header row per file.
func buildSearchRows(hits []searchHit, collapsed map[string]bool) []searchRow {
	var rows []searchRow
	for i := 0; i < len(hits); {
		j := i + 1
		for j < len(hits) && hits[j].Rel == hits[i].Rel {
			j++
		}
		rel := hits[i].Rel
		rows = append(rows, searchRow{ID: "h:" + rel, Rel: rel, Header: true, Count: j - i})
		if !collapsed[rel] {
			for _, h := range hits[i:j] {
				rows = append(rows, searchRow{ID: h.ID, Rel: h.Rel, Line: h.Line, Text: h.Text})
			}
		}
		i = j
	}
	return rows
}

// showSearch pops the search view up with the keyboard in its query,
// seeded from the editor selection when it is one line (Mayoi/VS Code
// behavior: Ctrl+Shift+F searches what you selected).
func (a *App) showSearch() {
	if d := a.activeDoc(); d != nil {
		if txt := d.State.SelectedText(); txt != "" && !strings.Contains(txt, "\n") && len(txt) < 200 {
			a.searchQuery.Set(txt)
		}
	}
	a.searchFocus = true
}

// scheduleSearch (re)arms the debounced auto-search: it runs a pause
// after the last query change, like VS Code's live search.
func (a *App) scheduleSearch() {
	if a.searchTimer != nil {
		a.searchTimer.Stop()
	}
	if strings.TrimSpace(a.searchQuery.Peek()) == "" {
		a.searchResults.Set(nil)
		a.searchRan.Set(false)
		a.searchRunning.Set(false)
		return
	}
	a.searchTimer = time.AfterFunc(250*time.Millisecond, func() { a.RunSearch() })
}

// RunSearch runs rg on the hosting machine (with the case/word/regex
// options) and publishes results.
func (a *App) RunSearch() {
	q := strings.TrimSpace(a.searchQuery.Peek())
	if q == "" || a.proj == nil {
		return
	}
	args := []string{"-n", "--no-heading", "--max-count", "50"}
	if !a.searchRegex.Peek() {
		args = append(args, "-F")
	}
	if !a.searchMatchCase.Peek() {
		args = append(args, "-i")
	}
	if a.searchWord.Peek() {
		args = append(args, "-w")
	}
	args = append(args, "-e", q, ".")
	a.searchRunning.Set(true)
	t := a.proj.T
	go func() {
		out, err := t.Run(context.Background(), ".", "rg", args...)
		a.postRun(func() {
			a.searchRunning.Set(false)
			a.searchRan.Set(true)
			if err != nil && len(out) == 0 {
				a.toastRateLimited("search: " + err.Error())
				a.searchResults.Set(nil)
				return
			}
			hits := parseRgOutput(string(out))
			sort.SliceStable(hits, func(i, j int) bool {
				if hits[i].Rel != hits[j].Rel {
					return hits[i].Rel < hits[j].Rel
				}
				return hits[i].Line < hits[j].Line
			})
			a.searchResults.Set(hits)
		})
	}()
}

// ReplaceAllInSearch replaces every match of the current results:
// open documents change as one undo step (and stay dirty to save),
// closed files are written directly. Asks first, like VS Code.
func (a *App) ReplaceAllInSearch() {
	q := strings.TrimSpace(a.searchQuery.Peek())
	with := a.replaceQuery.Peek()
	hits := a.searchResults.Peek()
	if q == "" || a.proj == nil || len(hits) == 0 {
		return
	}
	if a.searchRegex.Peek() {
		a.toastMsg("replace-all is not available for regex search yet")
		return
	}
	rels, seen := []string{}, map[string]bool{}
	for _, h := range hits {
		if !seen[h.Rel] {
			seen[h.Rel] = true
			rels = append(rels, h.Rel)
		}
	}
	msg := fmt.Sprintf("Replace %d matches in %d files with %q?", len(hits), len(rels), with)
	if closed := countClosed(a, rels); closed > 0 {
		if closed == 1 {
			msg += "\n1 closed file will be written to disk directly."
		} else {
			msg += fmt.Sprintf("\n%d closed files will be written to disk directly.", closed)
		}
	}
	if !confirmAction(a, msg, "Replace All") {
		return
	}
	total, files := 0, 0
	var closed []string
	for _, rel := range rels {
		if d, ok := a.bufs.Get(rel); ok {
			if n := replaceInBuffer(d, q, with); n > 0 {
				total += n
				files++
			}
			continue
		}
		closed = append(closed, rel)
	}
	if len(closed) == 0 {
		a.toldReplaced(total, files)
		a.refreshGitSoon()
		a.scheduleSearch()
		return
	}
	t := a.proj.T
	go func() {
		for _, rel := range closed {
			data, err := t.Read(rel)
			if err != nil {
				continue
			}
			text := string(data)
			crlf := strings.Contains(text, "\r\n")
			if crlf {
				text = strings.ReplaceAll(text, "\r\n", "\n")
			}
			n := strings.Count(text, q)
			if n == 0 {
				continue
			}
			text = strings.ReplaceAll(text, q, with)
			if crlf {
				text = strings.ReplaceAll(text, "\n", "\r\n")
			}
			if err := t.Write(rel, []byte(text)); err == nil {
				total += n
				files++
			}
		}
		a.postRun(func() {
			a.toldReplaced(total, files)
			a.refreshGitSoon()
			a.scheduleSearch()
		})
	}()
}

func countClosed(a *App, rels []string) int {
	n := 0
	for _, rel := range rels {
		if _, ok := a.bufs.Get(rel); !ok {
			n++
		}
	}
	return n
}

func (a *App) toldReplaced(n, files int) {
	if n == 0 {
		a.toastMsg("nothing to replace (matches changed?)")
		return
	}
	if files == 1 {
		a.toastMsg(fmt.Sprintf("Replaced %d match in 1 file", n))
	} else {
		a.toastMsg(fmt.Sprintf("Replaced %d matches in %d files", n, files))
	}
}

// replaceInBuffer replaces all literal occurrences of q in d as one
// undo step. Must run on the UI thread.
func replaceInBuffer(d *buffers.Doc, q, with string) int {
	text := d.Buffer.String()
	var starts []int
	for at := 0; ; {
		i := strings.Index(text[at:], q)
		if i < 0 {
			break
		}
		starts = append(starts, at+i)
		at += i + len(q)
	}
	if len(starts) == 0 {
		return 0
	}
	d.Buffer.Transact(func() {
		for i := len(starts) - 1; i >= 0; i-- {
			s := starts[i]
			d.Buffer.Edit(editor.Edit{Start: s, End: s + len(q), Text: with})
		}
	})
	return len(starts)
}

func parseRgOutput(out string) []searchHit {
	var hits []searchHit
	for _, line := range strings.Split(out, "\n") {
		// path:line:text — path may itself contain ':' on Windows when
		// rg is run with absolute paths; we pass "." so paths are
		// relative and the first ':' separates reliably. Drive-letter
		// paths (C:...) are handled by finding ":<digits>:".
		idx := findLineSep(line)
		if idx < 0 {
			continue
		}
		parts := strings.SplitN(line, ":", 3)
		_ = parts
		rest := line[idx+1:]
		colon := strings.Index(rest, ":")
		if colon < 0 {
			continue
		}
		n, err := strconv.Atoi(rest[:colon])
		if err != nil {
			continue
		}
		rel := strings.TrimPrefix(line[:idx], "./")
		rel = strings.ReplaceAll(rel, "\\", "/")
		text := rest[colon+1:]
		hits = append(hits, searchHit{
			ID:   fmt.Sprintf("%s:%d:%s", rel, n, text),
			Rel:  rel,
			Line: n,
			Text: strings.TrimSpace(text),
		})
		if len(hits) >= 500 {
			break
		}
	}
	return hits
}

// findLineSep returns the index of the ':' before the line number.
func findLineSep(line string) int {
	// Scan for ":<digits>:" — the separator before the line number.
	for i := 0; i < len(line); i++ {
		if line[i] != ':' {
			continue
		}
		j := i + 1
		for j < len(line) && line[j] >= '0' && line[j] <= '9' {
			j++
		}
		if j > i+1 && j < len(line) && line[j] == ':' {
			return i
		}
	}
	return -1
}
