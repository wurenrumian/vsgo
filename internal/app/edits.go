package app

import (
	"fmt"
	"path"
	"regexp"
	"strings"
	"unicode"
	"vsgo/internal/buffers"

	"github.com/egoist/mygo/ui/editor"
)

// searchMatcher applies one search's literal/case/word/regex semantics
// to a line, returning the first match's byte range.
type searchMatcher struct {
	query   string
	ci      bool
	word    bool
	literal bool
	re      *regexp.Regexp
}

// newSearchMatcher compiles the line matcher. A bad regex returns the
// error; callers let rg report it.
func newSearchMatcher(o searchOptions) (*searchMatcher, error) {
	m := &searchMatcher{query: o.Query, ci: !o.MatchCase, word: o.Word, literal: !o.Regex}
	if o.Regex {
		pat := o.Query
		if m.ci {
			pat = "(?i)" + pat
		}
		re, err := regexp.Compile(pat)
		if err != nil {
			return nil, err
		}
		m.re = re
	}
	return m, nil
}

// find returns the first match in line as [start, end) bytes.
func (m *searchMatcher) find(line string) (int, int, bool) {
	if m.query == "" {
		return 0, 0, false
	}
	if m.literal {
		return m.findLiteral(line)
	}
	if m.re == nil {
		return 0, 0, false
	}
	for at := 0; at <= len(line); {
		loc := m.re.FindStringIndex(line[at:])
		if loc == nil {
			return 0, 0, false
		}
		s, e := at+loc[0], at+loc[1]
		if !m.word || byteWordBounds(line, s, e) {
			return s, e, true
		}
		next := e
		if next <= s {
			next = s + 1
		}
		if next > len(line) {
			return 0, 0, false
		}
		at = next
	}
	return 0, 0, false
}

// findLiteral locates the query as a plain string, optionally folding
// case and requiring whole-word bounds.
func (m *searchMatcher) findLiteral(line string) (int, int, bool) {
	if !m.ci {
		for at := 0; at <= len(line); {
			i := strings.Index(line[at:], m.query)
			if i < 0 {
				return 0, 0, false
			}
			s, e := at+i, at+i+len(m.query)
			if !m.word || byteWordBounds(line, s, e) {
				return s, e, true
			}
			next := s + 1
			if next > len(line) {
				return 0, 0, false
			}
			at = next
		}
		return 0, 0, false
	}
	// Case-insensitive: compare rune by rune, but report byte offsets.
	lr, qr := []rune(line), []rune(m.query)
	offsets := make([]int, len(lr)+1)
	at := 0
	for i, r := range lr {
		offsets[i] = at
		at += len(string(r))
	}
	offsets[len(lr)] = at
	for i := 0; i+len(qr) <= len(lr); i++ {
		match := true
		for k := range qr {
			if unicode.ToLower(lr[i+k]) != unicode.ToLower(qr[k]) {
				match = false
				break
			}
		}
		if !match {
			continue
		}
		if m.word && !runeWordBounds(lr, i, i+len(qr)) {
			continue
		}
		return offsets[i], offsets[i+len(qr)], true
	}
	return 0, 0, false
}

func isSearchWordRune(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

// byteWordBounds reports whether [start, end) sits on word boundaries.
func byteWordBounds(s string, start, end int) bool {
	if start > 0 {
		if r, _ := lastRuneOf(s[:start]); isSearchWordRune(r) {
			return false
		}
	}
	if end < len(s) {
		if r, _ := firstRuneOf(s[end:]); isSearchWordRune(r) {
			return false
		}
	}
	return true
}

// runeWordBounds is byteWordBounds over runes.
func runeWordBounds(rs []rune, start, end int) bool {
	if start > 0 && isSearchWordRune(rs[start-1]) {
		return false
	}
	if end < len(rs) && isSearchWordRune(rs[end]) {
		return false
	}
	return true
}

// matchBufferContent finds the query in an in-memory buffer text,
// returning one hit per matching line with 1-based line numbers and
// the match's byte offset in the (space-trimmed) row text.
func matchBufferContent(rel, text string, m *searchMatcher, limit int) []searchHit {
	if m == nil || m.query == "" || limit <= 0 {
		return nil
	}
	var hits []searchHit
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimSuffix(line, "\r")
		s, e, ok := m.find(line)
		if !ok {
			continue
		}
		row, col, n := trimSearchLine(line, s, e)
		hits = append(hits, searchHit{
			ID:    fmt.Sprintf("%s:%d:%s", rel, i+1, row),
			Rel:   rel,
			Line:  i + 1,
			Text:  row,
			Col:   col,
			Len:   n,
			Dirty: true,
		})
		if len(hits) >= limit {
			break
		}
	}
	return hits
}

// trimSearchLine trims a result line like the rg rows do, moving the
// match range along with the kept text. A match wholly in the trimmed
// space is dropped (Len 0).
func trimSearchLine(line string, start, end int) (text string, col, n int) {
	lead := 0
	for lead < len(line) && (line[lead] == ' ' || line[lead] == '\t') {
		lead++
	}
	text = strings.TrimSpace(line)
	col, n = start-lead, end-start
	if col < 0 || col >= len(text) || col+n > len(text) {
		return text, 0, 0
	}
	return text, col, n
}

// splitHighlight splits a result line for rendering into the text
// before the match (context-cropped so the hit stays visible), the
// match itself, and the rest.
func splitHighlight(text string, col, n int) (pre, hit, post string) {
	if col < 0 || n <= 0 || col >= len(text) || col+n > len(text) {
		return text, "", ""
	}
	pre, hit, post = text[:col], text[col:col+n], text[col+n:]
	if rs := []rune(pre); len(rs) > searchContextRunes {
		pre = "…" + string(rs[len(rs)-searchContextRunes:])
	}
	return pre, hit, post
}

// matchFileFilters applies include/exclude globs to a project-relative
// path, mirroring rg -g's basename rule for slashless patterns.
func matchFileFilters(rel string, includes, excludes []string) bool {
	if len(includes) > 0 {
		ok := false
		for _, p := range includes {
			if globMatchPath(p, rel) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	for _, p := range excludes {
		if globMatchPath(strings.TrimPrefix(p, "!"), rel) {
			return false
		}
	}
	return true
}

func globMatchPath(pattern, rel string) bool {
	pattern = strings.TrimPrefix(strings.TrimSpace(pattern), "./")
	if pattern == "" {
		return false
	}
	target := rel
	if !strings.Contains(pattern, "/") {
		target = path.Base(rel)
	}
	re, err := globRegexp(pattern)
	if err != nil {
		return false
	}
	return re.MatchString(target)
}

// globRegexp translates an rg-style glob (** crossing directories,
// * and ? within one) into a regexp.
func globRegexp(pat string) (*regexp.Regexp, error) {
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(pat); i++ {
		switch pat[i] {
		case '*':
			if i+1 < len(pat) && pat[i+1] == '*' {
				i++
				if i+1 < len(pat) && pat[i+1] == '/' {
					i++
					b.WriteString("(?:.*/)?")
				} else {
					b.WriteString(".*")
				}
			} else {
				b.WriteString("[^/]*")
			}
		case '?':
			b.WriteString("[^/]")
		case '[':
			j := i + 1
			if j < len(pat) && (pat[j] == '!' || pat[j] == '^') {
				j++
			}
			if j < len(pat) && pat[j] == ']' {
				j++
			}
			for j < len(pat) && pat[j] != ']' {
				j++
			}
			if j >= len(pat) {
				b.WriteString(`\[`)
				continue
			}
			cls := pat[i+1 : j]
			if strings.HasPrefix(cls, "!") {
				cls = "^" + cls[1:]
			}
			b.WriteByte('[')
			b.WriteString(cls)
			b.WriteByte(']')
			i = j
		default:
			b.WriteString(regexp.QuoteMeta(string(pat[i])))
		}
	}
	b.WriteString("$")
	return regexp.Compile(b.String())
}

// compileReplaceRegex compiles one regex replace-all pattern.
//
// Replace uses Go's regexp (RE2 syntax), while search runs rg (PCRE
// by default): lookaround and backreferences that rg accepts will
// not compile here, and vice versa. The replacement still expands
// $1/${name} via regexp.ExpandString. Mapping: match-case off adds
// a (?i) prefix; whole-word wraps the pattern in \b(?:…)\b — RE2's
// \b is an ASCII word boundary, so a pattern/line boundary next to a
// non-ASCII word rune behaves differently from rg -w there.
func compileReplaceRegex(o searchOptions) (*regexp.Regexp, error) {
	pat := o.Query
	if o.Word {
		pat = `\b(?:` + pat + `)\b`
	}
	if !o.MatchCase {
		pat = "(?i)" + pat
	}
	return regexp.Compile(pat)
}

// compileLiteralReplaceRegex compiles a literal (non-regex) query
// with exactly compileReplaceRegex's MatchCase/Word mapping: the
// query is QuoteMeta'd, whole-word wraps it in \b(?:…)\b, and
// match-case off adds (?i). The compiled pattern is matched
// literally; callers must replace with expand=false so $ sequences
// in the replacement stay verbatim.
func compileLiteralReplaceRegex(o searchOptions) (*regexp.Regexp, error) {
	pat := regexp.QuoteMeta(o.Query)
	if o.Word {
		pat = `\b(?:` + pat + `)\b`
	}
	if !o.MatchCase {
		pat = "(?i)" + pat
	}
	return regexp.Compile(pat)
}

// regexReplaceTextLFMode replaces re per line in LF-normalized text
// (multiline mode is off, so a match never spans lines — the same
// line-by-line shape rg search reports), expanding $ in with when
// expand is true (regex mode) and inserting it verbatim when false
// (literal search mode). Returns the new text and match count.
func regexReplaceTextLFMode(text string, re *regexp.Regexp, with string, expand bool) (string, int) {
	lines := strings.Split(text, "\n")
	total := 0
	for i, line := range lines {
		total += len(re.FindAllStringIndex(line, -1))
		if expand {
			lines[i] = re.ReplaceAllString(line, with)
		} else {
			lines[i] = re.ReplaceAllLiteralString(line, with)
		}
	}
	return strings.Join(lines, "\n"), total
}

// replaceRegexInBuffer replaces all (per-line) regex matches in d as
// one undo step, expanding $ in with. Must run on the UI thread.
func replaceRegexInBuffer(d *buffers.Doc, re *regexp.Regexp, with string) int {
	return replaceMatchesInBuffer(d, re, with, true)
}

// replaceMatchesInBuffer is the shared per-line replace engine:
// expand=true expands $ groups (regex mode); expand=false inserts
// with verbatim (literal mode, whose re came from
// compileLiteralReplaceRegex).
func replaceMatchesInBuffer(d *buffers.Doc, re *regexp.Regexp, with string, expand bool) int {
	text := d.Buffer.String()
	type repl struct {
		start, end int
		text       string
	}
	var edits []repl
	for start := 0; start <= len(text); {
		lineEnd := len(text)
		if i := strings.IndexByte(text[start:], '\n'); i >= 0 {
			lineEnd = start + i
		}
		coreEnd := lineEnd
		if coreEnd > start && text[coreEnd-1] == '\r' {
			coreEnd--
		}
		line := text[start:coreEnd]
		for _, loc := range re.FindAllStringSubmatchIndex(line, -1) {
			replText := with
			if expand {
				replText = string(re.ExpandString(nil, with, line, loc))
			}
			edits = append(edits, repl{start + loc[0], start + loc[1], replText})
		}
		if lineEnd == len(text) {
			break
		}
		start = lineEnd + 1
	}
	if len(edits) == 0 {
		return 0
	}
	d.Buffer.Transact(func() {
		for i := len(edits) - 1; i >= 0; i-- {
			e := edits[i]
			d.Buffer.Edit(editor.Edit{Start: e.start, End: e.end, Text: e.text})
		}
	})
	return len(edits)
}

// replaceClosedText applies literal (re == nil) or regex replacement
// to a closed file's text, preserving its dominant CRLF line ending
// the way the original literal path did: normalize to LF, replace,
// restore CRLF when the file used it.
func replaceClosedText(text, q, with string, re *regexp.Regexp) (string, int) {
	return replaceClosedTextMode(text, q, with, re, true)
}

// replaceClosedTextMode is replaceClosedText with literal
// ($-verbatim) replacement when expand is false.
func replaceClosedTextMode(text, q, with string, re *regexp.Regexp, expand bool) (string, int) {
	crlf := strings.Contains(text, "\r\n")
	if crlf {
		text = strings.ReplaceAll(text, "\r\n", "\n")
	}
	var n int
	if re != nil {
		text, n = regexReplaceTextLFMode(text, re, with, expand)
	} else {
		n = strings.Count(text, q)
		if n > 0 {
			text = strings.ReplaceAll(text, q, with)
		}
	}
	if crlf {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	return text, n
}
