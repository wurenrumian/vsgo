package buffers

import (
	"testing"

	"github.com/egoist/mygo/ui/editor"
)

func TestSyntaxLanguageForCUDAAndCPPHeaders(t *testing.T) {
	for _, name := range []string{"kernel.cu", "kernel.cuh", "src/AGILE/AGILE_TRANSPORT.CU"} {
		lang := SyntaxLanguageFor(name)
		if lang == nil {
			t.Fatalf("SyntaxLanguageFor(%q) = nil, want CUDA language", name)
		}
		if lang.Name != "CUDA" {
			t.Errorf("SyntaxLanguageFor(%q).Name = %q, want CUDA", name, lang.Name)
		}
		if lang.LineComment != "//" || lang.Tokenizer == nil {
			t.Errorf("SyntaxLanguageFor(%q) missing C++ comment/tokenizer metadata", name)
		}
	}
	for _, name := range []string{"agile_cache_hierarchy.tpp", "impl.ipp", "fast.inl", "mod.ixx"} {
		lang := SyntaxLanguageFor(name)
		if lang == nil || lang.Name != "C++" {
			t.Errorf("SyntaxLanguageFor(%q) = %v, want C++", name, lang)
		}
	}
	if lang := SyntaxLanguageFor("main.go"); lang == nil || lang.Name != "Go" {
		t.Errorf("SyntaxLanguageFor(main.go) = %v, want Go", lang)
	}
}

func TestCUDATokenizerHighlightsQualifiersAndBuiltins(t *testing.T) {
	lang := SyntaxLanguageFor("kernel.cu")
	if lang == nil || lang.Tokenizer == nil {
		t.Fatal("missing CUDA tokenizer")
	}

	line := `__global__ void add(dim3 g, float4* out) { int i = threadIdx.x; /* __device__ */ }`
	toks, _ := lang.Tokenizer.Tokenize(line, 0, nil)
	kindOf := func(substr string) editor.TokenKind {
		pos := 0
		for _, tok := range toks {
			if line[pos:tok.End] == substr {
				return tok.Kind
			}
			pos = tok.End
		}
		t.Fatalf("token %q not found in %v", substr, toks)
		return editor.TokenText
	}

	if got := kindOf("__global__"); got != editor.TokenKeyword {
		t.Errorf("__global__ kind = %v, want TokenKeyword", got)
	}
	if got := kindOf("void"); got != editor.TokenType && got != editor.TokenKeyword {
		t.Errorf("void kind = %v, want C++ keyword/type", got)
	}
	if got := kindOf("dim3"); got != editor.TokenType {
		t.Errorf("dim3 kind = %v, want TokenType", got)
	}
	if got := kindOf("float4"); got != editor.TokenType {
		t.Errorf("float4 kind = %v, want TokenType", got)
	}
	if got := kindOf("threadIdx"); got != editor.TokenConstant {
		t.Errorf("threadIdx kind = %v, want TokenConstant", got)
	}
	// Comment containing __device__ must remain a comment token, never split.
	if got := kindOf("/* __device__ */"); got != editor.TokenComment {
		t.Errorf("comment kind = %v, want TokenComment", got)
	}
}
