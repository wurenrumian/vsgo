package lsp

import "testing"

// Extension audit (T-0051): CUDA sources ride the cpp languageID
// through clangd (no server recognises a "cuda" ID), .hxx is a
// C++ header, .pyi stubs are python, and .mts/.cts are typescript.
func TestLanguageIDForPathExtensions(t *testing.T) {
	cases := map[string]string{
		"kernel.cu":     "cpp",
		"kernel.cuh":    "cpp",
		"src/Kernel.CU": "cpp",
		"main.cpp":      "cpp",
		"main.hpp":      "cpp",
		"main.hxx":      "cpp",
		"main.c":        "c",
		"main.h":        "c",
		"script.py":     "python",
		"stub.pyi":      "python",
		"mod.ts":        "typescript",
		"mod.mts":       "typescript",
		"mod.cts":       "typescript",
		"mod.tsx":       "typescriptreact",
		"mod.js":        "javascript",
		"mod.mjs":       "javascript",
		"mod.cjs":       "javascript",
		"Main.java":     "java",
		"mystery.xyz":   "",
		"Makefile":      "",
		"script.tpp":    "cpp",
		"header.inl":    "cpp",
		"impl.ipp":      "cpp",
		"mod.ixx":       "cpp",
		"tmpl.txx":      "cpp",
		"main.c++":      "cpp",
		"header.h++":    "cpp",
	}
	for path, want := range cases {
		if got := LanguageIDForPath(path); got != want {
			t.Errorf("LanguageIDForPath(%q) = %q, want %q", path, got, want)
		}
	}
}

// Every spec in a preference chain must serve the chain's extensions:
// LanguageIDForPath only sees the first match, so a chain member
// missing .pyi/.mts would silently never serve those files.
func TestRegistryChainExtensions(t *testing.T) {
	byName := map[string]Spec{}
	for _, s := range registry {
		byName[s.Name] = s
	}
	mustHave := func(spec, ext, wantID string) {
		s, ok := byName[spec]
		if !ok {
			t.Fatalf("registry has no spec %q", spec)
		}
		if got := s.Extensions[ext]; got != wantID {
			t.Errorf("%s.Extensions[%q] = %q, want %q", spec, ext, got, wantID)
		}
	}
	for _, name := range []string{"ty", "pyrefly", "pyright"} {
		mustHave(name, ".pyi", "python")
	}
	for _, name := range []string{"vtsls", "typescript-language-server"} {
		mustHave(name, ".mts", "typescript")
		mustHave(name, ".cts", "typescript")
	}
	mustHave("clangd", ".cu", "cpp")
	mustHave("clangd", ".cuh", "cpp")
	mustHave("clangd", ".hxx", "cpp")

	// .cu/.cuh resolve to cpp, whose first-choice spec is clangd.
	if spec, ok := SpecForLanguage(LanguageIDForPath("kernel.cu")); !ok || spec.Name != "clangd" {
		t.Errorf("first spec for kernel.cu = %+v, %v; want clangd", spec, ok)
	}
}
