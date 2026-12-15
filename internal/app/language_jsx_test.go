package app

import (
	"testing"

	"github.com/egoist/mygo/ui/editor"
)

func TestReactLanguageOverridesKeepJSXHighlighting(t *testing.T) {
	for id, want := range map[string]string{"javascriptreact": "JavaScript", "typescriptreact": "TypeScript"} {
		lang := syntaxLanguageForID(id)
		if lang == nil || lang.Name != want || lang.Tokenizer == nil {
			t.Fatalf("syntaxLanguageForID(%q) = %v, want %s with tokenizer", id, lang, want)
		}
		line := `<div className="x">hi</div>`
		toks, _ := lang.Tokenizer.Tokenize(line, 0, nil)
		foundTag := false
		for _, tok := range toks {
			if tok.Kind == editor.TokenTag {
				foundTag = true
			}
		}
		if !foundTag {
			t.Errorf("syntaxLanguageForID(%q) lost JSX tag highlighting: %v", id, toks)
		}
	}
}
