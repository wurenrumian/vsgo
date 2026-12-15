package buffers

import (
	"path"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui/editor"
)

// SyntaxLanguageFor returns the syntax definition for filename, extending
// mygo's built-in set with CUDA (.cu/.cuh), C++ template/inline headers, and
// JSX-aware JavaScript/TypeScript (.jsx/.tsx).
func SyntaxLanguageFor(filename string) *editor.Language {
	return SyntaxLanguageForText(filename, "")
}

// SyntaxLanguageForText resolves syntax by filename and falls back to shebang
// detection on text when filename has no matching extension.
func SyntaxLanguageForText(filename, text string) *editor.Language {
	base := path.Base(strings.ReplaceAll(filename, "\\", "/"))
	switch strings.ToLower(path.Ext(base)) {
	case ".cu", ".cuh":
		return cudaSyntaxLanguage()
	case ".tpp", ".ipp", ".inl", ".ixx", ".txx", ".c++", ".h++":
		return cppTemplateSyntaxLanguage()
	case ".jsx":
		return jsxSyntaxLanguage("JavaScript")
	case ".tsx":
		return jsxSyntaxLanguage("TypeScript")
	}
	if text != "" {
		return editor.LanguageForText(filename, text)
	}
	return editor.LanguageFor(filename)
}

var (
	cudaLangOnce sync.Once
	cudaLang     *editor.Language
	cppTmplOnce  sync.Once
	cppTmplLang  *editor.Language
)

func cudaSyntaxLanguage() *editor.Language {
	cudaLangOnce.Do(func() {
		cpp := editor.LanguageNamed("cpp")
		if cpp == nil {
			return
		}
		clone := *cpp
		clone.Name = "CUDA"
		clone.Extensions = []string{".cu", ".cuh"}
		if cpp.Tokenizer != nil {
			clone.Tokenizer = cudaTokenizer{base: cpp.Tokenizer}
		}
		cudaLang = &clone
	})
	return cudaLang
}

// cppTemplateSyntaxLanguage clones C++ with CUDA qualifier highlighting so
// .tpp/.ipp/.inl headers used in CUDA projects color __device__/__host__ too.
func cppTemplateSyntaxLanguage() *editor.Language {
	cppTmplOnce.Do(func() {
		cpp := editor.LanguageNamed("cpp")
		if cpp == nil {
			return
		}
		clone := *cpp
		if cpp.Tokenizer != nil {
			clone.Tokenizer = cudaTokenizer{base: cpp.Tokenizer}
		}
		cppTmplLang = &clone
	})
	return cppTmplLang
}

type cudaTokenizer struct {
	base editor.Tokenizer
}

var cudaTokenKinds = map[string]editor.TokenKind{
	// CUDA execution space / memory / launch qualifiers.
	"__global__":        editor.TokenKeyword,
	"__device__":        editor.TokenKeyword,
	"__host__":          editor.TokenKeyword,
	"__shared__":        editor.TokenKeyword,
	"__constant__":      editor.TokenKeyword,
	"__managed__":       editor.TokenKeyword,
	"__grid_constant__": editor.TokenKeyword,
	"__restrict__":      editor.TokenKeyword,
	"__forceinline__":   editor.TokenKeyword,
	"__noinline__":      editor.TokenKeyword,
	"__launch_bounds__": editor.TokenKeyword,
	"__align__":         editor.TokenKeyword,
	// Built-in CUDA coordinate / warp variables.
	"threadIdx": editor.TokenConstant,
	"blockIdx":  editor.TokenConstant,
	"blockDim":  editor.TokenConstant,
	"gridDim":   editor.TokenConstant,
	"warpSize":  editor.TokenConstant,
	// Common CUDA runtime & vector types.
	"dim3":           editor.TokenType,
	"cudaStream_t":   editor.TokenType,
	"cudaEvent_t":    editor.TokenType,
	"cudaError_t":    editor.TokenType,
	"cudaDeviceProp": editor.TokenType,
	"half":           editor.TokenType,
	"half2":          editor.TokenType,
	"float2":         editor.TokenType,
	"float3":         editor.TokenType,
	"float4":         editor.TokenType,
	"double2":        editor.TokenType,
	"double3":        editor.TokenType,
	"double4":        editor.TokenType,
	"int2":           editor.TokenType,
	"int3":           editor.TokenType,
	"int4":           editor.TokenType,
	"uint2":          editor.TokenType,
	"uint3":          editor.TokenType,
	"uint4":          editor.TokenType,
	"uchar2":         editor.TokenType,
	"uchar3":         editor.TokenType,
	"uchar4":         editor.TokenType,
	"short2":         editor.TokenType,
	"short3":         editor.TokenType,
	"short4":         editor.TokenType,
	"ushort2":        editor.TokenType,
	"ushort3":        editor.TokenType,
	"ushort4":        editor.TokenType,
	"longlong2":      editor.TokenType,
	"ulonglong2":     editor.TokenType,
}

func (ct cudaTokenizer) Tokenize(line string, state uint64, tokens []editor.Token) ([]editor.Token, uint64) {
	startIdx := len(tokens)
	baseToks, nextState := ct.base.Tokenize(line, state, tokens)
	if len(baseToks) == startIdx {
		return baseToks, nextState
	}
	// Fast path: rewrite single-identifier tokens in place; split only if
	// a TokenText span packs multiple words around a CUDA identifier.
	needsSplit := false
	pos := 0
	for i := startIdx; i < len(baseToks); i++ {
		tok := baseToks[i]
		seg := line[pos:tok.End]
		if tok.Kind == editor.TokenVariable || tok.Kind == editor.TokenText {
			if kind, ok := cudaTokenKinds[seg]; ok {
				baseToks[i].Kind = kind
			} else if tok.Kind == editor.TokenText && spanHasCUDAWord(seg) {
				needsSplit = true
			}
		}
		pos = tok.End
	}
	if !needsSplit {
		return baseToks, nextState
	}

	out := make([]editor.Token, startIdx, len(baseToks)+4)
	copy(out, baseToks[:startIdx])
	pos = 0
	for _, tok := range baseToks[startIdx:] {
		if tok.Kind != editor.TokenText {
			out = append(out, tok)
			pos = tok.End
			continue
		}
		out = splitCUDASegment(out, line[pos:tok.End], pos)
		pos = tok.End
	}
	return out, nextState
}

func isIdentByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

func spanHasCUDAWord(seg string) bool {
	for i := 0; i < len(seg); {
		if !isIdentByte(seg[i]) {
			i++
			continue
		}
		j := i + 1
		for j < len(seg) && isIdentByte(seg[j]) {
			j++
		}
		if _, ok := cudaTokenKinds[seg[i:j]]; ok {
			return true
		}
		i = j
	}
	return false
}

func splitCUDASegment(out []editor.Token, seg string, baseOff int) []editor.Token {
	emit := func(end int, kind editor.TokenKind) {
		if len(out) > 0 && out[len(out)-1].Kind == kind {
			out[len(out)-1].End = end
			return
		}
		out = append(out, editor.Token{End: end, Kind: kind})
	}
	textStart := 0
	for i := 0; i < len(seg); {
		if !isIdentByte(seg[i]) {
			i++
			continue
		}
		j := i + 1
		for j < len(seg) && isIdentByte(seg[j]) {
			j++
		}
		if kind, ok := cudaTokenKinds[seg[i:j]]; ok {
			if i > textStart {
				emit(baseOff+i, editor.TokenText)
			}
			emit(baseOff+j, kind)
			textStart = j
		}
		i = j
	}
	if textStart < len(seg) {
		emit(baseOff+len(seg), editor.TokenText)
	}
	return out
}
