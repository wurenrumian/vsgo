package app

import (
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
	"vsgo/internal/buffers"

	"github.com/egoist/mygo/ui/editor"
)

// searchMatcher applies one search's literal/case/word/regex semantics
type searchMatcher struct {
	query    string
	ci       bool
	word     bool
	literal  bool
	re       *regexp.Regexp
	folded   []rune
	asciiQry bool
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
		return m, nil
	}
	if m.ci && o.Query != "" {
		qr := []rune(o.Query)
		m.folded = make([]rune, len(qr))
		ascii := true
		for i, r := range qr {
			if r >= utf8.RuneSelf {
				ascii = false
			}
			m.folded[i] = unicode.ToLower(r)
		}
		m.asciiQry = ascii
	}
	return m, nil
}

func isASCIIString(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

func lowerASCII(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		return b + ('a' - 'A')
	}
	return b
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
	if len(m.folded) == 0 {
		return 0, 0, false
	}
	if m.asciiQry && isASCIIString(line) {
		return m.findLiteralASCIIFold(line)
	}
	return m.findLiteralFold(line)
}

func (m *searchMatcher) findLiteralASCIIFold(line string) (int, int, bool) {
	q := m.query
	n := len(q)
	for i := 0; i+n <= len(line); i++ {
		match := true
		for k := 0; k < n; k++ {
			if lowerASCII(line[i+k]) != lowerASCII(q[k]) {
				match = false
				break
			}
		}
		if match && (!m.word || byteWordBounds(line, i, i+n)) {
			return i, i + n, true
		}
	}
	return 0, 0, false
}

func (m *searchMatcher) findLiteralFold(line string) (int, int, bool) {
	qn := len(m.folded)
	for start := 0; start < len(line); {
		pos := start
		match := true
		for k := 0; k < qn; k++ {
			if pos >= len(line) {
				match = false
				break
			}
			r, size := utf8.DecodeRuneInString(line[pos:])
			if unicode.ToLower(r) != m.folded[k] {
				match = false
				break
			}
			pos += size
		}
		if match && (!m.word || byteWordBounds(line, start, pos)) {
			return start, pos, true
		}
		_, size := utf8.DecodeRuneInString(line[start:])
		if size == 0 {
			break
		}
		start += size
	}
	return 0, 0, false
}

func isSearchWordRune(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

// byteWordBounds reports whether [start, end) sits on word boundaries.
func byteWordBounds(s string, start, end int) bool {
	if start > 0 {
		r, _ := utf8.DecodeLastRuneInString(s[:start])
		if isSearchWordRune(r) {
			return false
		}
	}
	if end < len(s) {
		r, _ := utf8.DecodeRuneInString(s[end:])
		if isSearchWordRune(r) {
			return false
		}
	}
	return true
}

// matchBufferContent finds query hits in text with 1-based line numbers.
func matchBufferContent(rel, text string, m *searchMatcher, limit int) []searchHit {
	if m == nil || m.query == "" || limit <= 0 {
		return nil
	}
	var hits []searchHit
	lineNo := 0
	for start := 0; start <= len(text); {
		lineNo++
		end, more := len(text), false
		if i := strings.IndexByte(text[start:], '\n'); i >= 0 {
			end = start + i
			more = true
		}
		line := text[start:end]
		if len(line) > 0 && line[len(line)-1] == '\r' {
			line = line[:len(line)-1]
		}
		if s, e, ok := m.find(line); ok {
			lead := 0
			for lead < len(line) && (line[lead] == ' ' || line[lead] == '\t') {
				lead++
			}
			row, col, n := trimSearchLine(line, s, e)
			hits = append(hits, searchHit{
				ID:    rel + ":" + strconv.Itoa(lineNo) + ":" + row,
				Rel:   rel,
				Line:  lineNo,
				Text:  row,
				Lead:  lead,
				Col:   col,
				Len:   n,
				Dirty: true,
			})
			if len(hits) >= limit {
				break
			}
		}
		if !more {
			break
		}
		start = end + 1
	}
	return hits
}

// trimSearchLine trims a result line like the rg rows do, moving the
// match range along with the kept text. A match wholly in the trimmed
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

// replaceRegexInBuffer replaces all per-line regex matches in d.
func replaceRegexInBuffer(d *buffers.Doc, re *regexp.Regexp, with string) int {
	return replaceMatchesInBuffer(d, re, with, true)
}

// replaceMatchesInBuffer is the shared per-line replace engine:
// expand=true expands $ groups (regex mode); expand=false inserts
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
func replaceClosedText(text, q, with string, re *regexp.Regexp) (string, int) {
	return replaceClosedTextMode(text, q, with, re, true)
}

// replaceClosedTextMode is replaceClosedText with literal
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
