package app

import "unicode"

// fuzzyMatcher holds a query's runes so filtering many candidates
// converts the query once and avoids per-candidate allocations on ASCII.
type fuzzyMatcher struct {
	query  string
	raw    []rune
	folded []rune
	ascii  bool
}

func newFuzzyMatcher(query string) fuzzyMatcher {
	m := fuzzyMatcher{query: query, ascii: isASCIIString(query)}
	m.raw = []rune(query)
	m.folded = make([]rune, len(m.raw))
	for i, r := range m.raw {
		m.folded[i] = unicode.ToLower(r)
	}
	return m
}

// fuzzyScore scores query as a case-insensitive subsequence of text:
// matches at the start, after separators/camel bumps, and consecutive
func fuzzyScore(text, query string) (int, bool) {
	return newFuzzyMatcher(query).score(text)
}

func (m fuzzyMatcher) score(text string) (int, bool) {
	if m.ascii && isASCIIString(text) {
		return m.scoreASCII(text)
	}
	return m.scoreFoldedRunes([]rune(text))
}

func (m fuzzyMatcher) scoreASCII(text string) (int, bool) {
	q := m.query
	if len(q) == 0 {
		return 0, true
	}
	score := 0
	ti := 0
	prev := -2
	for qi := 0; qi < len(q); qi++ {
		qc := q[qi]
		ql := lowerASCII(qc)
		found := false
		for ti < len(text) {
			c := text[ti]
			if lowerASCII(c) == ql {
				pts := 1
				switch {
				case ti == 0:
					pts += 8
				case ti == prev+1:
					pts += 5
				case isBoundaryASCII(text[ti-1], c):
					pts += 4
				}
				if c == qc {
					pts++
				}
				score += pts*16 - ti
				prev = ti
				ti++
				found = true
				break
			}
			ti++
		}
		if !found {
			return 0, false
		}
	}
	score -= len(text) - len(q)
	return score, true
}

func (m fuzzyMatcher) scoreFoldedRunes(tr []rune) (int, bool) {
	q := m.raw
	if len(q) == 0 {
		return 0, true
	}
	score := 0
	ti := 0
	prev := -2
	for k, qr := range q {
		ql := m.folded[k]
		found := false
		for ti < len(tr) {
			c := tr[ti]
			if unicode.ToLower(c) == ql {
				pts := 1
				switch {
				case ti == 0:
					pts += 8
				case ti == prev+1:
					pts += 5
				case isBoundary(tr[ti-1], c):
					pts += 4
				}
				if c == qr {
					pts++
				}
				score += pts*16 - ti
				prev = ti
				ti++
				found = true
				break
			}
			ti++
		}
		if !found {
			return 0, false
		}
	}
	score -= len(tr) - len(q)
	return score, true
}

func isBoundaryASCII(prev, c byte) bool {
	if prev == '/' || prev == '\\' || prev == '_' || prev == '-' || prev == '.' || prev == ' ' {
		return true
	}
	return c >= 'A' && c <= 'Z' && prev >= 'a' && prev <= 'z'
}

func isBoundary(prev, c rune) bool {
	if prev == '/' || prev == '\\' || prev == '_' || prev == '-' || prev == '.' || prev == ' ' {
		return true
	}
	return unicode.IsUpper(c) && unicode.IsLower(prev)
}
