package langid

import "testing"

func TestForPath(t *testing.T) {
	cases := []struct {
		path string
		want string
	}{
		{"main.go", "go"},
		{"pkg/SUB/FILE.GO", "go"},
		{"app.py", "python"},
		{"types.pyi", "python"},
		{"src/index.ts", "typescript"},
		{"src/App.tsx", "typescriptreact"},
		{"src/mod.mts", "typescript"},
		{"src/mod.cts", "typescript"},
		{"src/index.js", "javascript"},
		{"src/App.jsx", "javascriptreact"},
		{"src/mod.mjs", "javascript"},
		{"src/mod.cjs", "javascript"},
		{"native/a.c", "c"},
		{"native/a.h", "c"},
		{"native/a.cpp", "cpp"},
		{"native/a.cc", "cpp"},
		{"native/a.cxx", "cpp"},
		{"native/a.c++", "cpp"},
		{"native/a.ixx", "cpp"},
		{"native/a.hpp", "cpp"},
		{"native/a.hh", "cpp"},
		{"native/a.hxx", "cpp"},
		{"native/a.h++", "cpp"},
		{"native/a.tpp", "cpp"},
		{"native/a.ipp", "cpp"},
		{"native/a.inl", "cpp"},
		{"native/a.txx", "cpp"},
		{"kernel/a.cu", "cpp"},
		{"kernel/a.cuh", "cpp"},
		{"Program.cs", "csharp"},
		{"Main.java", "java"},
		{"foo.test.go", "go"},
		{"README.md", ""},
		{"Makefile", ""},
		{"dir/noext", ""},
		{"", ""},
		{".", ""},
	}
	for _, tc := range cases {
		if got := ForPath(tc.path); got != tc.want {
			t.Errorf("ForPath(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}
}
