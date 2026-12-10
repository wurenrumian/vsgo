package app

import "testing"

// Catppuccin icon mapping: known types and special file names map
// to their sheet, everything else falls back to the generic file.
func TestFileIconName(t *testing.T) {
	cases := map[string]string{
		"main.go":            "go.svg",
		"go.mod":             "go-mod.svg",
		"go.sum":             "go-mod.svg",
		"README.md":          "readme.svg",
		"docs/guide.md":      "markdown.svg",
		"data.json":          "json.svg",
		"icon.png":           "image.svg",
		"photo.jpeg":         "image.svg",
		"favicon.ico":        "favicon.svg",
		"vsgo.exe":           "exe.svg",
		"lib.dll":            "binary.svg",
		"archive.tar.gz":     "zip.svg",
		"index.html":         "html.svg",
		"style.css":          "css.svg",
		"app.js":             "javascript.svg",
		"comp.jsx":           "javascript-react.svg",
		"app.ts":             "typescript.svg",
		"comp.tsx":           "typescript-react.svg",
		"script.py":          "python.svg",
		"lib.rs":             "rust.svg",
		"Cargo.toml":         "cargo.svg",
		"Cargo.lock":         "cargo-lock.svg",
		"main.c":             "c.svg",
		"main.h":             "c-header.svg",
		"main.cpp":           "cpp.svg",
		"main.hpp":           "cpp-header.svg",
		"main.hxx":           "cpp-header.svg",
		"kernel.cu":          "cpp.svg",
		"kernel.cuh":         "cpp-header.svg",
		"KERNEL.CU":          "cpp.svg",
		"stub.pyi":           "python.svg",
		"mod.mts":            "typescript.svg",
		"mod.cts":            "typescript.svg",
		"Program.cs":         "csharp.svg",
		"Main.java":          "java.svg",
		"run.sh":             "bash.svg",
		"setup.ps1":          "powershell.svg",
		"notes.txt":          "text.svg",
		"config.yaml":        "yaml.svg",
		"settings.toml":      "toml.svg",
		".gitignore":         "git.svg",
		".env.local":         "env.svg",
		"Dockerfile":         "docker.svg",
		"docker-compose.yml": "docker.svg",
		"Makefile":           "makefile.svg",
		"LICENSE":            "license.svg",
		"data.csv":           "csv.svg",
		"doc.pdf":            "pdf.svg",
		"mystery.xyz":        "_file.svg",
		"noext":              "_file.svg",
	}
	for name, want := range cases {
		if got := fileIconName(name); got != want {
			t.Errorf("fileIconName(%q) = %q, want %q", name, got, want)
		}
	}
}

// Every embedded sheet must parse, in both flavours.
func TestCatppuccinIconsParse(t *testing.T) {
	loadCatppuccin()
	if len(catppuccinDark) == 0 || len(catppuccinLite) == 0 {
		t.Fatal("catppuccin flavour maps empty")
	}
	for name := range catppuccinDark {
		if catppuccinDark[name] == nil {
			t.Errorf("dark %s parsed to nil", name)
		}
		if catppuccinLite[name] == nil {
			t.Errorf("lite %s missing", name)
		}
	}
}
