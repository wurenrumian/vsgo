package buffers

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui/editor"
)

type jsxTestLine struct {
	text string
	toks []editor.Token
}

func jsxTokenize(t *testing.T, name string, lines ...string) ([]jsxTestLine, uint64) {
	t.Helper()
	lang := SyntaxLanguageFor(name)
	if lang == nil || lang.Tokenizer == nil {
		t.Fatalf("SyntaxLanguageFor(%q) has no tokenizer", name)
	}
	var state uint64
	out := make([]jsxTestLine, 0, len(lines))
	for _, line := range lines {
		toks, next := lang.Tokenizer.Tokenize(line, state, nil)
		out = append(out, jsxTestLine{text: line, toks: toks})
		state = next
	}
	return out, state
}

func (l jsxTestLine) kindsOf(t *testing.T, sub string) []editor.TokenKind {
	t.Helper()
	var kinds []editor.TokenKind
	pos := 0
	for _, tok := range l.toks {
		if l.text[pos:tok.End] == sub {
			kinds = append(kinds, tok.Kind)
		}
		pos = tok.End
	}
	return kinds
}

func (l jsxTestLine) kindAt(t *testing.T, sub string, nth int) editor.TokenKind {
	t.Helper()
	kinds := l.kindsOf(t, sub)
	if nth >= len(kinds) {
		t.Fatalf("%q #%d not found in %q, kinds found: %v", sub, nth, l.text, kinds)
	}
	return kinds[nth]
}

func (l jsxTestLine) hasKind(t *testing.T, kind editor.TokenKind) bool {
	t.Helper()
	for _, tok := range l.toks {
		if tok.Kind == kind {
			return true
		}
	}
	return false
}

func TestJSXSyntaxLanguageWrapping(t *testing.T) {
	if lang := SyntaxLanguageFor("Button.jsx"); lang == nil || lang.Name != "JavaScript" {
		t.Fatalf("SyntaxLanguageFor(Button.jsx) = %v, want JavaScript", lang)
	}
	if lang := SyntaxLanguageFor("Button.tsx"); lang == nil || lang.Name != "TypeScript" {
		t.Fatalf("SyntaxLanguageFor(Button.tsx) = %v, want TypeScript", lang)
	}
	if SyntaxLanguageFor("Button.tsx").LineComment != "//" {
		t.Error("tsx language lost its line comment metadata")
	}
}

func TestJSXHighlightsTagAndAttributes(t *testing.T) {
	lines, state := jsxTokenize(t, "Button.jsx",
		`const el = <div className="x" onClick={go}>Hello </div>;`,
	)
	l := lines[0]
	if got := l.kindAt(t, "<", 0); got != editor.TokenPunctuation {
		t.Errorf("open < kind = %v, want TokenPunctuation", got)
	}
	if got := l.kindAt(t, "div", 0); got != editor.TokenTag {
		t.Errorf("open tag kind = %v, want TokenTag", got)
	}
	if got := l.kindAt(t, "div", 1); got != editor.TokenTag {
		t.Errorf("closing tag kind = %v, want TokenTag", got)
	}
	if got := l.kindAt(t, "className", 0); got != editor.TokenAttribute {
		t.Errorf("className kind = %v, want TokenAttribute", got)
	}
	if got := l.kindAt(t, "onClick", 0); got != editor.TokenAttribute {
		t.Errorf("onClick kind = %v, want TokenAttribute", got)
	}
	if got := l.kindAt(t, `"x"`, 0); got != editor.TokenString {
		t.Errorf("attribute value kind = %v, want TokenString", got)
	}
	if got := l.kindAt(t, "go", 0); got != editor.TokenVariable {
		t.Errorf("expression identifier kind = %v, want TokenVariable", got)
	}
	if got := l.kindAt(t, "Hello ", 0); got != editor.TokenText {
		t.Errorf("children text kind = %v, want TokenText", got)
	}
	if state != 0 {
		t.Errorf("state after a closed element = %d, want 0", state)
	}
}

func TestJSXChildrenTextIsNotCode(t *testing.T) {
	lines, _ := jsxTokenize(t, "Note.jsx",
		`const a = <p>Don't stop</p>;`,
		`const b = <p>http://example.com/x</p>;`,
	)

	apos := lines[0]
	if got := apos.kindAt(t, "Don't stop", 0); got != editor.TokenText {
		t.Errorf("text with apostrophe kind = %v, want TokenText", got)
	}
	if apos.hasKind(t, editor.TokenString) {
		t.Error("text with apostrophe was lexed as a string")
	}
	if got := apos.kindAt(t, "p", 1); got != editor.TokenTag {
		t.Errorf("closing tag after apostrophe kind = %v, want TokenTag", got)
	}

	url := lines[1]
	if got := url.kindAt(t, "http://example.com/x", 0); got != editor.TokenText {
		t.Errorf("text with // kind = %v, want TokenText", got)
	}
	if url.hasKind(t, editor.TokenComment) {
		t.Error("text with // was lexed as a comment")
	}
	if got := url.kindAt(t, "p", 1); got != editor.TokenTag {
		t.Errorf("closing tag after // kind = %v, want TokenTag", got)
	}
}

func TestJSXMultilineTag(t *testing.T) {
	lines, state := jsxTokenize(t, "Toolbar.tsx",
		`return (`,
		`  <Button`,
		`    kind="primary"`,
		`    onPress={() => save()} />`,
		`);`,
	)
	if got := lines[1].kindAt(t, "Button", 0); got != editor.TokenTag {
		t.Errorf("multiline tag name kind = %v, want TokenTag", got)
	}
	if got := lines[2].kindAt(t, "kind", 0); got != editor.TokenAttribute {
		t.Errorf("continued attribute kind = %v, want TokenAttribute", got)
	}
	if got := lines[3].kindAt(t, "onPress", 0); got != editor.TokenAttribute {
		t.Errorf("attribute with expression kind = %v, want TokenAttribute", got)
	}
	if got := lines[3].kindAt(t, "save", 0); got != editor.TokenFunction {
		t.Errorf("expression call kind = %v, want TokenFunction", got)
	}
	if state != 0 {
		t.Errorf("state after the tag closed = %d, want 0", state)
	}
}

func TestJSXChildrenAndNestedExpressions(t *testing.T) {
	lines, state := jsxTokenize(t, "List.jsx",
		`<div>`,
		`  {items.map((i) => <Item key={i} />)}`,
		`</div>`,
	)
	if got := lines[0].kindAt(t, "div", 0); got != editor.TokenTag {
		t.Errorf("container tag kind = %v, want TokenTag", got)
	}
	nested := lines[1]
	if got := nested.kindAt(t, "Item", 0); got != editor.TokenTag {
		t.Errorf("nested element kind = %v, want TokenTag", got)
	}
	if got := nested.kindAt(t, "key", 0); got != editor.TokenAttribute {
		t.Errorf("nested attribute kind = %v, want TokenAttribute", got)
	}
	if got := nested.kindAt(t, "items", 0); got != editor.TokenVariable {
		t.Errorf("element inside expression kind = %v, want TokenVariable", got)
	}
	if got := lines[2].kindAt(t, "div", 0); got != editor.TokenTag {
		t.Errorf("closing container tag kind = %v, want TokenTag", got)
	}
	if state != 0 {
		t.Errorf("state after the container closed = %d, want 0", state)
	}
}

func TestJSXFragmentAndTemplateInterpolation(t *testing.T) {
	lines, state := jsxTokenize(t, "Frag.jsx",
		"const v = <>{a && <span/>}</>;",
		"const t = <p>{`a${x}`}</p>;",
	)
	frag := lines[0]
	if got := frag.kindAt(t, ">", 0); got != editor.TokenOperator {
		t.Errorf("fragment open kind = %v, want TokenOperator", got)
	}
	if got := frag.kindAt(t, "span", 0); got != editor.TokenTag {
		t.Errorf("element in fragment kind = %v, want TokenTag", got)
	}
	tmpl := lines[1]
	if got := tmpl.kindAt(t, "p", 1); got != editor.TokenTag {
		t.Errorf("tag after template literal kind = %v, want TokenTag", got)
	}
	if got := tmpl.kindAt(t, "x", 0); got != editor.TokenVariable {
		t.Errorf("interpolated identifier kind = %v, want TokenVariable", got)
	}
	if state != 0 {
		t.Errorf("state after template line = %d, want 0", state)
	}
}

func TestTSXTypeArgumentsAreNotJSX(t *testing.T) {
	lines, _ := jsxTokenize(t, "Types.tsx",
		`const f = <T,>(x: T) => x;`,
		`const g: Array<T> = [];`,
		`const h = a < b;`,
		`function f2<T>(x: T) { return x < 3; }`,
	)
	for i, l := range lines {
		if l.hasKind(t, editor.TokenTag) || l.hasKind(t, editor.TokenAttribute) {
			t.Errorf("line %d %q was mistaken for JSX: %v", i, l.text, l.toks)
		}
	}
}

func TestJSXTagNamesWithDotsAndDashes(t *testing.T) {
	lines, _ := jsxTokenize(t, "Motion.tsx",
		`const m = <motion.div data-id="hero" aria-hidden />;`,
	)
	l := lines[0]
	if got := l.kindAt(t, "motion.div", 0); got != editor.TokenTag {
		t.Errorf("dotted tag kind = %v, want TokenTag", got)
	}
	if got := l.kindAt(t, "data-id", 0); got != editor.TokenAttribute {
		t.Errorf("dashed attribute kind = %v, want TokenAttribute", got)
	}
	if got := l.kindAt(t, "aria-hidden", 0); got != editor.TokenAttribute {
		t.Errorf("boolean attribute kind = %v, want TokenAttribute", got)
	}
}

func TestPlainJSStillUsesFrameworkLexer(t *testing.T) {
	lines, _ := jsxTokenize(t, "plain.js",
		`const el = <div className="x">Hello</div>;`,
	)
	if lines[0].hasKind(t, editor.TokenTag) {
		t.Error("plain .js files must not get JSX tag colors")
	}
}

type countingBaseTokenizer struct {
	base    editor.Tokenizer
	scanned int
}

func (c *countingBaseTokenizer) Tokenize(line string, state uint64, toks []editor.Token) ([]editor.Token, uint64) {
	c.scanned += len(line)
	return c.base.Tokenize(line, state, toks)
}

// A minified line with many sibling JSX elements must not re-lex the whole
// tail once per element.
func TestJSXMinifiedSiblingsTokenizeWithoutTailRescan(t *testing.T) {
	base := &countingBaseTokenizer{base: editor.LanguageNamed("JavaScript").Tokenizer}
	tok := jsxTokenizer{base: base}
	var b strings.Builder
	b.WriteString("const x = [")
	const n = 300
	for i := 0; i < n; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString("<A/>")
	}
	b.WriteString("];")
	line := b.String()
	toks, _ := tok.Tokenize(line, 0, nil)
	if len(toks) == 0 {
		t.Fatal("no tokens")
	}
	if base.scanned > 4*len(line) {
		t.Fatalf("base tokenizer scanned %d bytes for a %d-byte line, want linear", base.scanned, len(line))
	}
}
