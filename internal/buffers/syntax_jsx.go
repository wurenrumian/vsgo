package buffers

import (
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/egoist/mygo/ui/editor"
)

// JSX highlighting wraps the framework's JavaScript/TypeScript lexer: tag
// and attribute names get their own token kinds, and JSX children are taken
// verbatim instead of being mistaken for JS strings, comments or comparisons.
// The wrapper keeps its state in the bits the lexer leaves free (low 40).

const (
	jsxCtxJS = iota
	jsxCtxChildren
	jsxCtxExpr
)

const (
	jsxBaseBits      = 40
	jsxBaseMask      = uint64(1)<<jsxBaseBits - 1
	jsxCtxBits       = 2
	jsxCtxMax        = 6
	jsxCtxShift      = jsxBaseBits
	jsxDepthShift    = jsxCtxShift + jsxCtxBits*jsxCtxMax
	jsxTagDepthShift = jsxDepthShift + 3
	jsxInTagBit      = jsxTagDepthShift + 3
	jsxClosingBit    = jsxInTagBit + 1
	jsxNameBit       = jsxClosingBit + 1
)

// jsxState is the JSX nesting: the context stack (JS, children, expression)
// and the stack depth where the open tag began.
type jsxState struct {
	ctx         [jsxCtxMax]uint8
	depth       int
	tagDepth    int
	inTag       bool
	closingTag  bool
	namePending bool
}

func decodeJSXState(s uint64) jsxState {
	var st jsxState
	st.depth = int((s >> jsxDepthShift) & 0x7)
	if st.depth > jsxCtxMax {
		st.depth = jsxCtxMax
	}
	for i := 0; i < st.depth; i++ {
		st.ctx[i] = uint8((s >> (jsxCtxShift + jsxCtxBits*i)) & 0x3)
	}
	st.tagDepth = int((s >> jsxTagDepthShift) & 0x7)
	st.inTag = s&(uint64(1)<<jsxInTagBit) != 0
	st.closingTag = s&(uint64(1)<<jsxClosingBit) != 0
	st.namePending = s&(uint64(1)<<jsxNameBit) != 0
	return st
}

func (st jsxState) encode(base uint64) uint64 {
	s := base & jsxBaseMask
	for i := 0; i < st.depth && i < jsxCtxMax; i++ {
		s |= uint64(st.ctx[i]&0x3) << (jsxCtxShift + jsxCtxBits*i)
	}
	s |= uint64(st.depth&0x7) << jsxDepthShift
	s |= uint64(st.tagDepth&0x7) << jsxTagDepthShift
	if st.inTag {
		s |= 1 << jsxInTagBit
	}
	if st.closingTag {
		s |= 1 << jsxClosingBit
	}
	if st.namePending {
		s |= 1 << jsxNameBit
	}
	return s
}

func (st *jsxState) top() uint8 {
	if st.depth == 0 {
		return jsxCtxJS
	}
	return st.ctx[st.depth-1]
}

func (st *jsxState) push(ctx uint8) {
	if st.depth < jsxCtxMax {
		st.ctx[st.depth] = ctx
		st.depth++
	}
}

func (st *jsxState) pop() {
	if st.depth > 0 {
		st.depth--
	}
}

type jsxTokenizer struct {
	base editor.Tokenizer
}

func (t jsxTokenizer) Tokenize(line string, state uint64, tokens []editor.Token) ([]editor.Token, uint64) {
	st := decodeJSXState(state)
	baseState := state & jsxBaseMask
	out := tokens
	var scratch []editor.Token
	inJS := true
	for pos := 0; pos < len(line); {
		switch {
		case st.inTag && st.depth == st.tagDepth:
			pos = t.tag(line, &st, &out, pos)
			inJS = false
		case st.top() == jsxCtxExpr || st.top() == jsxCtxJS:
			if !inJS {
				baseState = 0
			}
			pos = t.js(line, &st, &out, pos, &baseState, &scratch)
			inJS = true
		default:
			pos = t.children(line, &st, &out, pos)
			inJS = false
		}
	}
	if st.inTag || st.top() == jsxCtxChildren {
		baseState = 0
	}
	return out, st.encode(baseState)
}

// js lexes one run of JavaScript from pos with the framework's lexer, stopping
// where JSX starts or an enclosing expression ends. It tokenizes up to the next
// '<' when that byte is a standalone JS operator, so minified lines with many
// sibling JSX elements scan each tail once instead of once per element.
func (t jsxTokenizer) js(line string, st *jsxState, out *[]editor.Token, pos int, baseState *uint64, scratch *[]editor.Token) int {
	cur := pos
	var prevKind editor.TokenKind
	var prevText string
	havePrev := false
	for cur < len(line) {
		rest := line[cur:]
		dst := (*scratch)[:0]
		var toks []editor.Token
		var nextState uint64
		if idx := strings.IndexByte(rest, '<'); idx >= 0 {
			prefix := rest[:idx+1]
			ptoks, pnext := t.base.Tokenize(prefix, *baseState, dst)
			if n := len(ptoks); n > 0 && ptoks[n-1].Kind == editor.TokenOperator && ptoks[n-1].End == len(prefix) {
				toks, nextState = ptoks, pnext
			} else {
				toks, nextState = t.base.Tokenize(rest, *baseState, dst)
			}
		} else {
			toks, nextState = t.base.Tokenize(rest, *baseState, dst)
		}
		*scratch = toks[:0]
		baseOff := cur
		for _, tok := range toks {
			end := baseOff + tok.End
			seg := line[cur:end]
			if tok.Kind == editor.TokenOperator {
				if at := jsxStart(line, cur, seg, prevKind, prevText, havePrev); at >= 0 {
					if at > cur {
						addJSXToken(out, at, editor.TokenOperator)
					}
					addJSXToken(out, at+1, editor.TokenPunctuation)
					st.inTag, st.namePending, st.closingTag = true, true, false
					st.tagDepth = st.depth
					return at + 1
				}
			}
			if tok.Kind == editor.TokenPunctuation && st.top() == jsxCtxExpr {
				// A template literal's closing "}" is a TokenEscape, never
				// punctuation, so only real code braces count here.
				for k := 0; k < len(seg); k++ {
					switch seg[k] {
					case '{':
						st.push(jsxCtxExpr)
					case '}':
						if st.top() == jsxCtxExpr {
							st.pop()
							if st.top() != jsxCtxExpr {
								addJSXToken(out, cur+k+1, tok.Kind)
								return cur + k + 1
							}
						}
					}
				}
				addJSXToken(out, end, tok.Kind)
			} else {
				addJSXToken(out, end, tok.Kind)
			}
			if tok.Kind != editor.TokenText || strings.TrimSpace(seg) != "" {
				prevKind, prevText, havePrev = tok.Kind, seg, true
			}
			cur = end
		}
		*baseState = nextState
		if cur == baseOff {
			return len(line)
		}
	}
	return len(line)
}

// jsxStart reports where a JSX element starts in an operator token at pos, or
// -1 when the < is a comparison or a type parameter.
func jsxStart(line string, at int, seg string, prevKind editor.TokenKind, prevText string, havePrev bool) int {
	k := strings.IndexByte(seg, '<')
	if k < 0 {
		return -1
	}
	start := at + k
	if !jsxTagAhead(line, start) {
		return -1
	}
	if k > 0 {
		switch seg[k-1] {
		case '=', '&', '|', '!', '+', '-', '*', '%', '^', '?', ':', '~':
			return start
		}
		return -1
	}
	if !havePrev {
		return start
	}
	switch prevKind {
	case editor.TokenOperator, editor.TokenComment:
		return start
	case editor.TokenEscape:
		if strings.HasSuffix(prevText, "${") {
			return start
		}
	case editor.TokenPunctuation:
		switch prevText[len(prevText)-1] {
		case '(', '[', '{', ',', ';', ':':
			return start
		}
	case editor.TokenKeyword:
		if jsxAfterKeyword(prevText) {
			return start
		}
	}
	return -1
}

func jsxAfterKeyword(word string) bool {
	switch word {
	case "return", "default", "case", "yield", "await", "else", "do",
		"typeof", "void", "delete", "new", "throw", "in", "of",
		"instanceof", "extends", "as", "satisfies":
		return true
	}
	return false
}

// jsxTagAhead reports whether a tag at at is plausibly JSX rather than a
// TypeScript type parameter list: a type argument has no attributes, and the
// generic arrow form <T,>(…) is disambiguated by its comma.
func jsxTagAhead(line string, at int) bool {
	i := at + 1
	n := len(line)
	if i < n && line[i] == '>' {
		return true
	}
	if i >= n || !isJSXNameStart(line[i]) {
		return false
	}
	i++
	for i < n && isJSXNameByte(line[i]) {
		i++
	}
	for i < n {
		switch c := line[i]; {
		case c == ' ' || c == '\t' || c == '\r':
			i++
		case c == '>' || strings.HasPrefix(line[i:], "/>"):
			return true
		case c == '{':
			j := jsxSkipBraces(line, i)
			if j < 0 {
				return true
			}
			i = j
		case c == '"' || c == '\'':
			i = jsxStringEnd(line, i)
		case c == '=':
			i++
		case isJSXNameStart(c):
			i++
			for i < n && isJSXNameByte(line[i]) {
				i++
			}
		default:
			return false
		}
	}
	return true
}

func jsxSkipBraces(line string, i int) int {
	depth := 0
	for j := i; j < len(line); j++ {
		switch line[j] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return j + 1
			}
		case '\'', '"', '`':
			j = jsxStringEnd(line, j) - 1
		}
	}
	return -1
}

// tag lexes the inside of a tag, from its < to > or the end of the line.
func (t jsxTokenizer) tag(line string, st *jsxState, out *[]editor.Token, pos int) int {
	n := len(line)
	for i := pos; i < n; {
		c := line[i]
		switch {
		case c == ' ' || c == '\t' || c == '\r':
			j := i + 1
			for j < n && (line[j] == ' ' || line[j] == '\t' || line[j] == '\r') {
				j++
			}
			addJSXToken(out, j, editor.TokenText)
			i = j
		case strings.HasPrefix(line[i:], "/>"):
			addJSXToken(out, i+2, editor.TokenOperator)
			st.inTag, st.namePending, st.closingTag = false, false, false
			st.tagDepth = 0
			return i + 2
		case c == '>':
			addJSXToken(out, i+1, editor.TokenOperator)
			if st.closingTag {
				if st.top() == jsxCtxChildren {
					st.pop()
				}
			} else {
				st.push(jsxCtxChildren)
			}
			st.inTag, st.namePending, st.closingTag = false, false, false
			st.tagDepth = 0
			return i + 1
		case c == '{':
			addJSXToken(out, i+1, editor.TokenPunctuation)
			st.push(jsxCtxExpr)
			return i + 1
		case c == '"' || c == '\'':
			j := jsxStringEnd(line, i)
			addJSXToken(out, j, editor.TokenString)
			i = j
		case c == '=':
			addJSXToken(out, i+1, editor.TokenOperator)
			i++
		case isJSXNameStart(c):
			j := i + 1
			for j < n && isJSXNameByte(line[j]) {
				j++
			}
			if st.namePending {
				addJSXToken(out, j, editor.TokenTag)
				st.namePending = false
			} else {
				addJSXToken(out, j, editor.TokenAttribute)
			}
			i = j
		default:
			_, size := utf8.DecodeRuneInString(line[i:])
			addJSXToken(out, i+size, editor.TokenPunctuation)
			st.namePending = false
			i += size
		}
	}
	return n
}

// children lexes JSX text up to the next element or expression.
func (t jsxTokenizer) children(line string, st *jsxState, out *[]editor.Token, pos int) int {
	n := len(line)
	for i := pos; i < n; {
		switch c := line[i]; {
		case c == '{':
			addJSXToken(out, i+1, editor.TokenPunctuation)
			st.push(jsxCtxExpr)
			return i + 1
		case c == '<':
			if strings.HasPrefix(line[i:], "</") {
				addJSXToken(out, i+2, editor.TokenPunctuation)
				st.inTag, st.namePending, st.closingTag = true, true, true
				st.tagDepth = st.depth
				return i + 2
			}
			addJSXToken(out, i+1, editor.TokenPunctuation)
			st.inTag, st.namePending, st.closingTag = true, true, false
			st.tagDepth = st.depth
			return i + 1
		default:
			j := i + 1
			for j < n && line[j] != '<' && line[j] != '{' {
				j++
			}
			addJSXToken(out, j, editor.TokenText)
			i = j
		}
	}
	return n
}

func addJSXToken(out *[]editor.Token, end int, kind editor.TokenKind) {
	if n := len(*out); n > 0 {
		last := &(*out)[n-1]
		if last.End >= end {
			return
		}
		if last.Kind == kind {
			last.End = end
			return
		}
	}
	*out = append(*out, editor.Token{End: end, Kind: kind})
}

func jsxStringEnd(line string, i int) int {
	quote := line[i]
	for j := i + 1; j < len(line); j++ {
		switch line[j] {
		case '\\':
			j++
		case quote:
			return j + 1
		}
	}
	return len(line)
}

func isJSXNameStart(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c == '$'
}

func isJSXNameByte(c byte) bool {
	return isJSXNameStart(c) || c >= '0' && c <= '9' || c == '-' || c == ':' || c == '.'
}

var (
	jsxJSLangOnce sync.Once
	jsxJSLang     *editor.Language
	jsxTSLangOnce sync.Once
	jsxTSLang     *editor.Language
)

func jsxSyntaxLanguage(name string) *editor.Language {
	if name == "TypeScript" {
		jsxTSLangOnce.Do(func() { jsxTSLang = wrapJSX(editor.LanguageNamed("TypeScript")) })
		return jsxTSLang
	}
	jsxJSLangOnce.Do(func() { jsxJSLang = wrapJSX(editor.LanguageNamed("JavaScript")) })
	return jsxJSLang
}

func wrapJSX(base *editor.Language) *editor.Language {
	if base == nil || base.Tokenizer == nil {
		return base
	}
	clone := *base
	clone.Tokenizer = jsxTokenizer{base: base.Tokenizer}
	return &clone
}
